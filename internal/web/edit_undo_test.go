package web

import (
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"go-parafia/internal/gregorian"
	"go-parafia/internal/intentions"
)

func undoFields(t *testing.T, page string) (string, url.Values) {
	t.Helper()

	form := regexp.MustCompile(`(?s)<form class="week-notice undo-bar" method="post" action="(/intentions/\d+)" role="status">(.*?)</form>`).FindStringSubmatch(page)
	if form == nil {
		t.Fatal("no „Cofnij zmianę” bar")
	}
	values := url.Values{}
	for _, input := range regexp.MustCompile(`<input type="hidden" name="([^"]+)" value="([^"]*)">`).FindAllStringSubmatch(form[2], -1) {
		values.Add(input[1], strings.NewReplacer("&#43;", "+", "&amp;", "&", "&#34;", `"`, "&#39;", "'").Replace(input[2]))
	}

	return form[1], values
}

func TestUndoTheLastEditOfAnIntention(t *testing.T) {
	h := newTestHandler(t, funeralNow)
	jan := seedDeceased(t, h, "Jan Kowalski", "2026-11-28", "", funeralNow)
	original := seedFuneralMass(t, h, jan, "2026-12-08 18:00", "od rodziny", 10000)
	h.db.Model(&intentions.Intention{}).Where("id = ?", original.ID).Update("is_hidden", true)
	id := strconv.Itoa(original.ID)

	edit := url.Values{"day": {"2026-12-09"}, "time": {"07:00"}, "content": {"+ Jan Kowalski i Anna"}, "amount": {"150"}, "deceased": {"on"}, "funeral": {"on"}, "deceased_id": {strconv.Itoa(jan.ID)}, "ordered_by": {"od sąsiadów"}}
	rec := postRoute(t, "/intentions/{id}", "/intentions/"+id, h.update, edit)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("edit: %d %s", rec.Code, rec.Body.String())
	}
	if changed := loadIntentionByID(t, h.db, original.ID); changed.OrderedBy != "od sąsiadów" || changed.IsHidden {
		t.Fatalf("after the edit = %+v", changed)
	}

	page := getWeek(t, h, strings.Split(rec.Header().Get("Location"), "#")[0]).Body.String()
	checkBody(t, page, `<span>Zapisano zmiany w intencji „&#43; Jan Kowalski i Anna”.</span>`, `<button class="button" type="submit">Cofnij zmianę</button>`)
	action, before := undoFields(t, page)
	if action != "/intentions/"+id || before.Get("content") != "+ Jan Kowalski" || before.Get("hidden") != "on" || before.Get("time") != "18:00" {
		t.Fatalf("undo form = %s %v", action, before)
	}

	rec = postRoute(t, "/intentions/{id}", action, h.update, before)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("undo: %d %s", rec.Code, rec.Body.String())
	}
	back := loadIntentionByID(t, h.db, original.ID)
	if back.Content != "+ Jan Kowalski" || back.Amount != 10000 || back.OrderedBy != "od rodziny" || !back.IsHidden || back.DeceasedID != jan.ID ||
		back.MassAt.In(intentions.TimeZone).Format(intentions.MassAtLayout) != "2026-12-08 18:00" {
		t.Errorf("after „Cofnij zmianę” = %+v", back)
	}

	h.db.Model(&intentions.Intention{}).Where("id = ?", original.ID).Update("content", "zmienione gdzie indziej")
	if strings.Contains(getWeek(t, h, "/?week=2026-12-07&saved="+id).Body.String(), "Cofnij zmianę") {
		t.Error("„Cofnij zmianę” is offered after the intention changed again")
	}

	same := url.Values{"day": {"2026-12-08"}, "time": {"18:00"}, "content": {"zmienione gdzie indziej"}, "amount": {"100"}, "deceased": {"on"}, "funeral": {"on"}, "deceased_id": {strconv.Itoa(jan.ID)}, "ordered_by": {"od rodziny"}, "hidden": {"on"}}
	if rec := postRoute(t, "/intentions/{id}", "/intentions/"+id, h.update, same); rec.Code != http.StatusSeeOther {
		t.Fatalf("saving without changes: %d", rec.Code)
	}
	if strings.Contains(getWeek(t, h, "/?week=2026-12-07&saved="+id).Body.String(), "Cofnij zmianę") {
		t.Error("„Cofnij zmianę” is offered for a save that changed nothing")
	}
}

func TestUndoRenamingAGregorianSeries(t *testing.T) {
	h := newTestHandler(t, funeralNow)
	series := seedSeries(t, h.db, "+ Józef Mazur", "2026-12-08 07:00", 3, 150000)
	var first intentions.Intention
	h.db.Where("series_id = ?", series.ID).Order("mass_at").First(&first)
	id := strconv.Itoa(first.ID)

	rename := url.Values{"day": {"2026-12-08"}, "time": {"07:00"}, "content": {"+ Józef Mazurek"}, "gregorian": {"on"}, "deceased": {"on"}, "amount": {"1500"}}
	rec := postRoute(t, "/intentions/{id}", "/intentions/"+id, h.update, rename)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("rename: %d %s", rec.Code, rec.Body.String())
	}
	if s, _ := gregorian.Load(h.db, series.ID, funeralNow); s.Series.Content != "+ Józef Mazurek" {
		t.Fatalf("series after rename = %q", s.Series.Content)
	}

	action, before := undoFields(t, getWeek(t, h, strings.Split(rec.Header().Get("Location"), "#")[0]).Body.String())
	if rec := postRoute(t, "/intentions/{id}", action, h.update, before); rec.Code != http.StatusSeeOther {
		t.Fatalf("undo: %d %s", rec.Code, rec.Body.String())
	}
	if s, _ := gregorian.Load(h.db, series.ID, funeralNow); s.Series.Content != "+ Józef Mazur" {
		t.Errorf("series after „Cofnij zmianę” = %q", s.Series.Content)
	}
	var masses []intentions.Intention
	h.db.Where("series_id = ?", series.ID).Find(&masses)
	for _, m := range masses {
		if m.Content != "+ Józef Mazur" {
			t.Errorf("Mass %d = %q, want the old name back", m.ID, m.Content)
		}
	}
}
