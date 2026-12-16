package web

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"go-parafia/internal/funeral"
	"go-parafia/internal/intentions"
)

var funeralNow = time.Date(2026, 12, 3, 12, 0, 0, 0, intentions.TimeZone)

func seedDeceased(t *testing.T, h *handler, name, died, note string, created time.Time) funeral.Deceased {
	t.Helper()

	d := funeral.Deceased{Name: name, DiedOn: died, Note: note}
	if err := funeral.Create(h.db, &d, created); err != nil {
		t.Fatalf("creating deceased: %v", err)
	}

	return d
}

func seedFuneralMass(t *testing.T, h *handler, d funeral.Deceased, massAt, orderedBy string, amount intentions.Grosze) intentions.Intention {
	t.Helper()

	at, err := time.ParseInLocation(intentions.MassAtLayout, massAt, intentions.TimeZone)
	if err != nil {
		t.Fatal(err)
	}
	intention := intentions.Intention{MassAt: at, Content: "+ " + d.Name, IsDeceased: true, DeceasedID: d.ID, OrderedBy: orderedBy, Amount: amount}
	if err := h.db.Create(&intention).Error; err != nil {
		t.Fatalf("creating mass: %v", err)
	}

	return intention
}

func funeralForm(values map[string]string) url.Values {
	form := url.Values{"week": {"2026-12-07"}, "day": {"2026-12-08"}, "time": {"18:00"}, "content": {"+ Jan Kowalski"}, "funeral": {"on"}}
	for key, value := range values {
		form.Set(key, value)
	}

	return form
}

func TestPanelOffersFuneralFields(t *testing.T) {
	h := newTestHandler(t, funeralNow)
	jan := seedDeceased(t, h, "Jan Kowalski", "2026-11-28", "lat 84", funeralNow.AddDate(0, 0, -3))
	seedFuneralMass(t, h, jan, "2026-12-01 18:00", "od rodziny Bielów", 0)

	plain := getWeek(t, h, "/?week=2026-12-07&new=1").Body.String()
	checkBody(t, plain,
		`<div class="kind-sub is-funeral" id="funeral-sub" hidden>`,
		`<label class="checkbox checkbox-funeral"><input type="checkbox" name="funeral" id="funeral-box"><span class="kind-icon">`,
		`</span> Zamówiona po pogrzebie</label>`,
		`<fieldset class="field funeral-fields" id="funeral-fields" hidden>`,
		`<input type="radio" id="deceased-`+strconv.Itoa(jan.ID)+`" name="deceased_id" value="`+strconv.Itoa(jan.ID)+`" data-name="Jan Kowalski">`,
		`<span class="series-meta">zm. 28.11.2026 · lat 84 · 1 Msza</span>`,
		`<input type="radio" id="deceased-new" name="deceased_id" value="new">`,
	)

	chosen := getWeek(t, h, "/?week=2026-12-07&new=1&deceased_id="+strconv.Itoa(jan.ID)).Body.String()
	checkBody(t, chosen,
		`<div class="kind-sub is-funeral" id="funeral-sub">`,
		`name="funeral" id="funeral-box" checked>`,
		`<fieldset class="field funeral-fields" id="funeral-fields">`,
		`value="`+strconv.Itoa(jan.ID)+`" checked data-name="Jan Kowalski">`,
		`<input type="checkbox" name="deceased" checked>`,
	)
}

func TestSaveWithNewDeceased(t *testing.T) {
	h := newTestHandler(t, funeralNow)

	rec := postIntention(t, h, funeralForm(map[string]string{
		"deceased_id": "new", "deceased_name": "Jan Kowalski", "deceased_died": "2026-11-28", "deceased_note": "lat 84",
		"ordered_by": "  od rodziny Bielów ", "amount": "100",
	}))
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want %d: %s", rec.Code, http.StatusSeeOther, rec.Body.String())
	}

	saved := loadIntentionByID(t, h.db, 1)
	if saved.DeceasedID == 0 || saved.OrderedBy != "od rodziny Bielów" || !saved.IsDeceased {
		t.Fatalf("saved = %+v, want linked, ordered by „od rodziny Bielów”, za zmarłych", saved)
	}
	d, err := funeral.Find(h.db, saved.DeceasedID)
	if err != nil || d.Name != "Jan Kowalski" || d.DiedOn != "2026-11-28" || d.Note != "lat 84" {
		t.Fatalf("deceased = %+v, %v", d, err)
	}

	body := getWeek(t, h, "/?week=2026-12-07").Body.String()
	checkBody(t, body,
		`&#43; Jan Kowalski <span class="ordered-by">– od rodziny Bielów</span>`,
		`<a class="kind kind-funeral" href="/funerals?week=2026-12-07&amp;deceased=`+strconv.Itoa(d.ID)+`#z-`+strconv.Itoa(d.ID)+`"`,
	)
	if strings.Contains(body, "badge-deceased") {
		t.Error("a Mass ordered after a funeral still shows the „za zmarłych” badge")
	}
}

func TestSaveFuneralValidation(t *testing.T) {
	h := newTestHandler(t, funeralNow)

	cases := map[string]struct {
		values map[string]string
		want   []string
	}{
		"nobody chosen":       {map[string]string{}, []string{"Wybierz zmarłego z listy albo dodaj nowego."}},
		"new without name":    {map[string]string{"deceased_id": "new", "deceased_died": "2026-11-28"}, []string{`name="deceased_name" value="" maxlength="120">`, intentions.RequiredMessage}},
		"missing deceased":    {map[string]string{"deceased_id": "99"}, []string{"Tego zmarłego nie ma już w programie"}},
		"ordered by too long": {map[string]string{"deceased_id": "new", "deceased_name": "Jan", "deceased_died": "2026-11-28", "ordered_by": strings.Repeat("x", 201)}, []string{"Maksymalnie 200 znaków."}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			rec := postIntention(t, h, funeralForm(tc.values))
			if rec.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnprocessableEntity)
			}
			checkBody(t, rec.Body.String(), tc.want...)
			checkBody(t, rec.Body.String(), `name="funeral" id="funeral-box" checked>`)
		})
	}

	var count int64
	h.db.Model(&funeral.Deceased{}).Count(&count)
	if count != 0 {
		t.Errorf("deceased created on a failed save: %d", count)
	}
}

func TestCopyKeepsDeceasedClearsOrderedBy(t *testing.T) {
	h := newTestHandler(t, funeralNow)
	jan := seedDeceased(t, h, "Jan Kowalski", "2026-11-28", "", funeralNow)

	rec := postIntention(t, h, funeralForm(map[string]string{"deceased_id": strconv.Itoa(jan.ID), "ordered_by": "od rodziny Bielów", "amount": "100", "copy": "1"}))
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d", rec.Code)
	}

	copied := loadIntentionByID(t, h.db, 1)
	if copied.DeceasedID != jan.ID || copied.OrderedBy != "" || copied.Amount != 0 {
		t.Errorf("copy = %+v, want the same deceased without „od kogo” and offering", copied)
	}
}

func TestSeriesMassesShareTheDeceased(t *testing.T) {
	h := newTestHandler(t, funeralNow)
	jan := seedDeceased(t, h, "Jan Kowalski", "2026-11-28", "", funeralNow)

	first := funeralForm(map[string]string{"deceased_id": strconv.Itoa(jan.ID), "ordered_by": "od rodzin Bielów i Nowaków", "gregorian": "on", "amount": "2000"})
	if rec := postIntention(t, h, first); rec.Code != http.StatusSeeOther {
		t.Fatalf("1/30: status = %d: %s", rec.Code, rec.Body.String())
	}

	next := url.Values{"week": {"2026-12-07"}, "day": {"2026-12-09"}, "time": {"18:00"}, "series": {"1"}}
	if rec := postIntention(t, h, next); rec.Code != http.StatusSeeOther {
		t.Fatalf("2/30: status = %d: %s", rec.Code, rec.Body.String())
	}
	if second := loadIntentionByID(t, h.db, 2); second.DeceasedID != jan.ID || second.OrderedBy != "od rodzin Bielów i Nowaków" {
		t.Errorf("2/30 = %+v, want the deceased and „od kogo” of 1/30", second)
	}

	panel := getWeek(t, h, "/?week=2026-12-07&edit=2").Body.String()
	checkBody(t, panel, `id="funeral-box" checked disabled>`, `Zmarły i „Od kogo” pochodzą z pierwszej Mszy serii (1/30).`)

	edit := funeralForm(map[string]string{"deceased_id": strconv.Itoa(jan.ID), "ordered_by": "od rodziny Bielów", "amount": "2000"})
	if rec := postRoute(t, "/intentions/{id}", "/intentions/1", h.update, edit); rec.Code != http.StatusSeeOther {
		t.Fatalf("editing 1/30: status = %d: %s", rec.Code, rec.Body.String())
	}
	if second := loadIntentionByID(t, h.db, 2); second.OrderedBy != "od rodziny Bielów" {
		t.Errorf("2/30 after editing 1/30 = %q, want the new „od kogo”", second.OrderedBy)
	}
}

func TestFuneralDialog(t *testing.T) {
	h := newTestHandler(t, funeralNow)
	jan := seedDeceased(t, h, "Jan Kowalski", "2026-11-28", "lat 84", funeralNow.AddDate(0, 0, -5))
	seedFuneralMass(t, h, jan, "2026-12-01 18:00", "od rodziny Bielów", 10000)
	seedFuneralMass(t, h, jan, "2026-12-15 07:00", "od sąsiadów", 5000)
	twin := seedDeceased(t, h, "Jan Kowalski", "2026-11-28", "z Bratucic", funeralNow.AddDate(0, 0, -5))
	old := seedDeceased(t, h, "Józef Biel", "2026-05-01", "", funeralNow.AddDate(0, -7, 0))
	seedFuneralMass(t, h, old, "2026-09-10 18:00", "od rodziny", 0)
	archived := seedDeceased(t, h, "Maria Wiśniewska", "2025-10-01", "", funeralNow.AddDate(-1, 0, 0))
	seedFuneralMass(t, h, archived, "2025-12-20 18:00", "od wnuków", 0)

	open := getFunerals(t, h, "/funerals?week=2026-12-07&deceased="+strconv.Itoa(jan.ID)).Body.String()
	checkBody(t, open,
		`aria-current="page">Otwarte · 2</a>`,
		`>Zakończone · 1</a>`,
		`>Archiwum · 1</a>`,
		`<span class="series-sub">zm. 28.11.2026 · lat 84</span>`,
		`<span class="series-sub">zm. 28.11.2026 · z Bratucic</span>`,
		`<span class="chip">2 Msze · 1 odprawiona</span>`,
		`<span class="chip">ofiary 150`,
		`<tr class="is-done"><td class="num list-nr">1.</td><th scope="row"><span class="done-mark" aria-label="odprawiona">`,
		`Wt 1.12.2026, 18:00</th><td>od rodziny Bielów</td>`,
		`<a class="button button-compact" href="/funerals/`+strconv.Itoa(jan.ID)+`/print?week=2026-12-07">`,
		`<a class="more-menu-item is-danger" href="/funerals?week=2026-12-07&amp;deceased=`+strconv.Itoa(twin.ID)+`&amp;deldeceased=1#z-`+strconv.Itoa(twin.ID)+`">`,
	)
	if strings.Contains(open, `deceased=`+strconv.Itoa(jan.ID)+`&amp;deldeceased=1`) || strings.Contains(open, `action="/funerals/`+strconv.Itoa(twin.ID)+`/delete"`) {
		t.Error("a deceased with masses can be deleted, or an empty one goes with one click")
	}

	closed := getFunerals(t, h, "/funerals?week=2026-12-07&tab=done").Body.String()
	checkBody(t, closed, `<span class="series-status">zakończona 10.9.2026</span>`, `action="/funerals/`+strconv.Itoa(old.ID)+`/reopen"`)

	archive := getFunerals(t, h, "/funerals?week=2026-12-07&tab=archive&q=wisniewska").Body.String()
	checkBody(t, archive, `Maria Wiśniewska`, `<input class="input" type="search" name="q" value="wisniewska"`)
	if none := getFunerals(t, h, "/funerals?week=2026-12-07&tab=archive&q=nowak").Body.String(); !strings.Contains(none, "Nie znaleziono nikogo o takim nazwisku w archiwum.") {
		t.Error("an empty archive search has no hint")
	}

	jump := getFunerals(t, h, "/funerals?week=2026-12-07&deceased="+strconv.Itoa(old.ID)).Body.String()
	checkBody(t, jump, `aria-current="page">Zakończone · 1</a>`, `<li class="series-row funeral-row is-open" id="z-`+strconv.Itoa(old.ID)+`">`)

	for _, target := range []string{
		"/funerals?week=2026-12-07&tab=all",
		"/funerals?week=2026-12-07&deceased=x",
		"/funerals?week=2026-12-07&form=edit",
	} {
		if rec := getFunerals(t, h, target); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want %d", target, rec.Code, http.StatusBadRequest)
		}
	}
}

func TestSaveReopenAndDeleteDeceased(t *testing.T) {
	h := newTestHandler(t, funeralNow)

	form := getFunerals(t, h, "/funerals?week=2026-12-07&form=new").Body.String()
	checkBody(t, form, `<h2 class="dialog-title" id="dialog-title">Nowy zmarły</h2>`, `<form class="deceased-form" method="post" action="/funerals">`)

	bad := postRoute(t, "/funerals", "/funerals", h.saveDeceased, url.Values{"week": {"2026-12-07"}, "name": {""}, "died": {"2026-11-28"}})
	if bad.Code != http.StatusUnprocessableEntity {
		t.Fatalf("empty name: status = %d", bad.Code)
	}
	checkBody(t, bad.Body.String(), `<p class="field-error" id="d-name-error">Pole jest wymagane.</p>`, `value="2026-11-28"`)

	rec := postRoute(t, "/funerals", "/funerals", h.saveDeceased, url.Values{"week": {"2026-12-07"}, "name": {"Jan Kowalski"}, "died": {"2026-11-28"}, "note": {"lat 84"}})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/funerals?week=2026-12-07&deceased=1#z-1" {
		t.Fatalf("create: %d %q", rec.Code, rec.Header().Get("Location"))
	}

	rec = postRoute(t, "/funerals/{id}", "/funerals/1", h.saveDeceased, url.Values{"week": {"2026-12-07"}, "name": {"Jan Kowalski senior"}, "died": {"2026-11-28"}})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("update: %d", rec.Code)
	}
	if d, _ := funeral.Find(h.db, 1); d.Name != "Jan Kowalski senior" || d.Note != "" {
		t.Errorf("after update = %+v", d)
	}

	if rec := postRoute(t, "/funerals/{id}/reopen", "/funerals/1/reopen", h.reopenDeceased, url.Values{"week": {"2026-12-07"}}); rec.Code != http.StatusSeeOther {
		t.Errorf("reopen: %d", rec.Code)
	}

	d, _ := funeral.Find(h.db, 1)
	seedFuneralMass(t, h, d, "2026-12-10 18:00", "od rodziny", 0)
	if rec := postRoute(t, "/funerals/{id}/delete", "/funerals/1/delete", h.deleteDeceased, url.Values{"week": {"2026-12-07"}}); rec.Code != http.StatusConflict {
		t.Errorf("delete with a Mass: %d, want %d", rec.Code, http.StatusConflict)
	}
	if rec := postRoute(t, "/funerals/{id}/delete", "/funerals/9/delete", h.deleteDeceased, url.Values{"week": {"2026-12-07"}}); rec.Code != http.StatusNotFound {
		t.Errorf("delete missing: %d, want %d", rec.Code, http.StatusNotFound)
	}
}

func TestFuneralListPrint(t *testing.T) {
	h := newTestHandler(t, funeralNow)
	jan := seedDeceased(t, h, "Jan Kowalski", "2026-11-28", "lat 84", funeralNow)
	seedFuneralMass(t, h, jan, "2026-12-01 18:00", "od rodziny Bielów", 10000)
	outside := seedFuneralMass(t, h, jan, "2026-12-02 07:00", "od sąsiadów", 5000)
	h.db.Model(&outside).Update("is_outside_parish", true)

	preview := serveRouter(t, h.db, http.MethodGet, "/funerals/"+strconv.Itoa(jan.ID)+"/print?week=2026-12-07&set=1&amount=1", nil)
	checkBody(t, preview.Body.String(), `src="/funerals/`+strconv.Itoa(jan.ID)+`/list.pdf?amount=1&amp;greg=1&amp;set=1"`, `Ofiary`)

	pdf := serveRouter(t, h.db, http.MethodGet, "/funerals/"+strconv.Itoa(jan.ID)+"/list.pdf?amount=1", nil)
	if pdf.Code != http.StatusOK || !strings.HasPrefix(pdf.Body.String(), "%PDF-") {
		t.Fatalf("pdf: %d", pdf.Code)
	}
	if got := pdf.Header().Get("Content-Disposition"); got != `inline; filename="msze-za-jan-kowalski.pdf"` {
		t.Errorf("Content-Disposition = %q", got)
	}

	masses, _ := funeral.Masses(h.db, jan.ID)
	view := newFuneralListView(jan, masses, nil, nil, listOptions{amount: true})
	if got, want := view.Summary(), "Razem: 2 Msze (w tym 1 poza parafią) · ofiary: 150"+nbsp+"zł."; got != want {
		t.Errorf("Summary = %q, want %q", got, want)
	}
	if view.Rows[0].When != "wt. 1.12.2026, 18:00" || view.Rows[1].Note != "poza parafią" {
		t.Errorf("rows = %+v", view.Rows)
	}
	page := layoutFuneralList(view, fakeMeasurer{})
	texts := strings.Join(pageTexts(page[0]), "|")
	for _, want := range []string{"MSZE ŚWIĘTE ZAMÓWIONE ZA ZMARŁEGO", "+ Jan Kowalski", "zm. 28 listopada 2026 r. · lat 84", "od rodziny Bielów", "Ofiara"} {
		if !strings.Contains(texts, want) {
			t.Errorf("list has no %q", want)
		}
	}

	if missing := serveRouter(t, h.db, http.MethodGet, "/funerals/99/list.pdf", nil); missing.Code != http.StatusNotFound {
		t.Errorf("missing deceased: %d", missing.Code)
	}
}

func TestOrderedByInPrintAndSearch(t *testing.T) {
	if got := printedContent(intentionView{Content: "Jan Kowalski", IsDeceased: true, OrderedBy: "od rodziny Bielów"}); got != "+ Jan Kowalski – od rodziny Bielów" {
		t.Errorf("printedContent = %q", got)
	}

	h := newTestHandler(t, searchNow)
	jan := seedDeceased(t, h, "Jan Kowalski", "2026-11-10", "", searchNow)
	seedFuneralMass(t, h, jan, "2026-11-20 18:00", "od rodziny Bielów", 0)

	hits, err := intentions.Search(h.db, "bielow")
	if err != nil || len(hits) != 1 {
		t.Fatalf("Search(bielow) = %v, %v; want the Mass ordered by the Bielów", hits, err)
	}
}

func TestDraftKeepsFuneralFields(t *testing.T) {
	form := funeralForm(map[string]string{"draft_token": "abc", "deceased_id": "new", "deceased_name": "Jan Kowalski", "deceased_died": "2026-11-28", "deceased_note": "lat 84", "ordered_by": "od rodziny Bielów"})
	d, ok := draftFromForm(form)
	if !ok || !d.Funeral || d.DeceasedID != "new" || d.DeceasedName != "Jan Kowalski" || d.DeceasedDied != "2026-11-28" || d.DeceasedNote != "lat 84" || d.OrderedBy != "od rodziny Bielów" {
		t.Errorf("draft = %+v", d)
	}
}
