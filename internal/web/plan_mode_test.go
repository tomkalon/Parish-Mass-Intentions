package web

import (
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"go-parafia/internal/funeral"
	"go-parafia/internal/intentions"
)

func findHref(t *testing.T, page, pattern string) string {
	t.Helper()

	match := regexp.MustCompile(pattern).FindStringSubmatch(page)
	if match == nil {
		t.Fatalf("no link matching %s", pattern)
	}

	return html.UnescapeString(match[1])
}

func formFields(t *testing.T, page, action string, want map[string]string) url.Values {
	t.Helper()

	for _, form := range regexp.MustCompile(`(?s)<form[^>]*action="`+regexp.QuoteMeta(action)+`"[^>]*>.*?</form>`).FindAllString(page, -1) {
		values := url.Values{}
		for _, input := range regexp.MustCompile(`<input type="hidden" name="([^"]+)" value="([^"]*)">`).FindAllStringSubmatch(form, -1) {
			values.Add(input[1], html.UnescapeString(input[2]))
		}
		matches := true
		for name, value := range want {
			matches = matches && values.Get(name) == value
		}
		if matches {
			return values
		}
	}
	t.Fatalf("no form posting to %s with %v", action, want)

	return nil
}

func walkToFebruaryWithHours(t *testing.T, h *handler, start, bar string) string {
	t.Helper()

	week := getWeek(t, h, start).Body.String()
	checkBody(t, week, bar)

	calendar := getWeek(t, h, findHref(t, week, `class="week-sheet" href="([^"]+)"`)).Body.String()
	checkBody(t, calendar, `class="dialog dialog-calendar"`, bar)
	if rail := findHref(t, calendar, `class="rail-link toolbar-calendar[^"]*" href="([^"]+)"`); !strings.Contains(rail, "&calendar=") || !strings.Contains(rail, start[strings.Index(start, "?")+1:strings.Index(start, "&week=")]) {
		t.Errorf("the calendar in the rail forgets the mode: %s", rail)
	}

	nextYear := getWeek(t, h, findHref(t, calendar, `href="([^"]+)" aria-label="Następny rok"`)).Body.String()
	checkBody(t, nextYear, `<h2 class="calendar-year" id="calendar-title">2027</h2>`, bar)

	february := getWeek(t, h, findHref(t, nextYear, `<a class="calendar-week" href="([^"]+)" aria-label="Tydzień 1\.2 – 7\.2\.2027`)).Body.String()
	checkBody(t, february, bar, `W tym tygodniu nie ma jeszcze godzin Mszy`)
	if strings.Contains(february, `class="dialog dialog-calendar"`) {
		t.Fatal("choosing a week left the calendar open")
	}

	form := formFields(t, february, "/slots", map[string]string{"week": "2027-02-01"})
	form.Set("schedule", "1")
	rec := postForm(t, h.createSlots, "/slots", form)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("loading the hours: %d", rec.Code)
	}

	loaded := getWeek(t, h, rec.Header().Get("Location")).Body.String()
	checkBody(t, loaded, bar)

	return loaded
}

func TestGregorianModeSurvivesCalendarAndLoadingHours(t *testing.T) {
	h := newTestHandler(t, funeralNow)
	jan, orders := composePool(t, h)
	a, b := strconv.Itoa(orders[0].ID), strconv.Itoa(orders[1].ID)

	page := walkToFebruaryWithHours(t, h, "/?gout=1&greg="+a+"&greg="+b+"&week=2026-12-07", `<strong>Gregorianka poza parafią:</strong>`)

	form := formFields(t, page, "/funerals/"+strconv.Itoa(jan.ID)+"/gregorian", map[string]string{"day": "2027-02-01", "time": "18:00"})
	if form.Get("outside") != "1" || len(form["order"]) != 2 {
		t.Fatalf("candle form = %v", form)
	}
	rec := postStart(t, h, jan, form)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("starting the gregorian: %d %s", rec.Code, rec.Body.String())
	}

	var first intentions.Intention
	if err := h.db.Where("is_gregorian = ?", true).First(&first).Error; err != nil {
		t.Fatal(err)
	}
	if got := first.MassAt.In(intentions.TimeZone).Format(intentions.MassAtLayout); got != "2027-02-01 18:00" || !first.IsOutsideParish || first.SeriesID == 0 {
		t.Errorf("1/30 = %s, outside %v, series %d; want 1.02.2027 18:00 outside the parish", got, first.IsOutsideParish, first.SeriesID)
	}
}

func TestPlacingModeSurvivesCalendarAndLoadingHours(t *testing.T) {
	h := newTestHandler(t, funeralNow)
	jan, orders := composePool(t, h)
	a := strconv.Itoa(orders[0].ID)

	page := walkToFebruaryWithHours(t, h, "/?place="+a+"&week=2026-12-07", `<strong>Planujesz Mszę po pogrzebie:</strong>`)

	action := "/funerals/" + strconv.Itoa(jan.ID) + "/orders/" + a + "/place"
	form := formFields(t, page, action, map[string]string{"day": "2027-02-01", "time": "18:00"})
	rec := postRoute(t, "/funerals/{id}/orders/{order}/place", action, h.placeOrder, form)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("placing: %d %s", rec.Code, rec.Body.String())
	}
	if o, _ := funeral.FindOrder(h.db, jan.ID, orders[0].ID); o.IntentionID == 0 {
		t.Error("the order was not placed")
	}
}

func TestPlanModeSurvivesWeekMenuAndFeasts(t *testing.T) {
	h := newTestHandler(t, funeralNow)
	_, orders := composePool(t, h)
	mode := "&greg=" + strconv.Itoa(orders[0].ID)
	seedIntention(t, h.db, "2026-12-08 07:00", false, "Za parafian")

	week := getWeek(t, h, "/?week=2026-12-07"+mode).Body.String()
	checkBody(t, week,
		`href="/?clear=1&amp;week=2026-12-07`+strings.ReplaceAll(mode, "&", "&amp;")+`"`,
		`href="/?feast=2026-12-08&amp;week=2026-12-07`+strings.ReplaceAll(mode, "&", "&amp;")+`"`,
	)
	for _, action := range []string{"/slots", "/feasts/import"} {
		if form := formFields(t, week, action, map[string]string{"week": "2026-12-07"}); form.Get("greg") != strconv.Itoa(orders[0].ID) {
			t.Errorf("%s form has no mode: %v", action, form)
		}
	}

	feast := getWeek(t, h, "/?week=2026-12-07&feast=2026-12-08"+mode).Body.String()
	checkBody(t, feast, `<strong>Gregorianka w parafii:</strong>`, `<a class="button" href="/?week=2026-12-07`+strings.ReplaceAll(mode, "&", "&amp;")+`" data-close>Anuluj</a>`)
	form := formFields(t, feast, "/days/2026-12-08", map[string]string{"greg": strconv.Itoa(orders[0].ID)})
	form.Set("feast", "wspomnienie św. Mikołaja")
	rec := postRoute(t, "/days/{date}", "/days/2026-12-08", h.saveFeast, form)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/?week=2026-12-07"+mode+"#d-2026-12-08" {
		t.Errorf("saving a feast: %d %q", rec.Code, rec.Header().Get("Location"))
	}

	clear := getWeek(t, h, "/?clear=1&week=2026-12-07"+mode).Body.String()
	checkBody(t, clear, `<strong>Gregorianka w parafii:</strong>`)
}

func TestParsePlanMode(t *testing.T) {
	tests := []struct {
		query string
		ok    bool
		want  string
	}{
		{"week=2026-12-07", true, ""},
		{"place=3&place=4", true, "&place=3&place=4"},
		{"greg=3&gout=1", true, "&gout=1&greg=3"},
		{"greg=3", true, "&greg=3"},
		{"gout=1", true, ""},
		{"place=3&greg=4", false, ""},
		{"place=x", false, ""},
		{"greg=-1", false, ""},
		{"mass_for=5", true, "&mass_for=5"},
		{"mass_for=5&place=3", false, ""},
		{"mass_for=5&greg=3", false, ""},
		{"mass_for=5&mass_for=6", false, ""},
		{"mass_for=x", false, ""},
	}
	for _, tt := range tests {
		values, _ := url.ParseQuery(tt.query)
		mode, ok := parsePlanMode(values)
		if ok != tt.ok || mode.query() != tt.want {
			t.Errorf("%s: ok %v query %q, want %v %q", tt.query, ok, mode.query(), tt.ok, tt.want)
		}
	}

	mode := planMode{greg: []int{7}, outside: true}
	if got := withMode("/?week=2026-12-07#d-2026-12-08", mode); got != "/?week=2026-12-07&gout=1&greg=7#d-2026-12-08" {
		t.Errorf("withMode = %q", got)
	}
	if got := keepMode("/?week=2026-12-07", url.Values{"place": {"x"}}); got != "/?week=2026-12-07" {
		t.Errorf("keepMode with a broken mode = %q", got)
	}

	if rec := getWeek(t, newTestHandler(t, funeralNow), "/?week=2026-12-07&place=1&greg=2"); rec.Code != http.StatusBadRequest {
		t.Errorf("both modes at once: %d, want 400", rec.Code)
	}
}

func TestPlanModeSurvivesEditAndDelete(t *testing.T) {
	h := newTestHandler(t, funeralNow)
	_, orders := composePool(t, h)
	greg := strconv.Itoa(orders[0].ID)
	bar := `<strong>Gregorianka w parafii:</strong>`
	seedIntention(t, h.db, "2026-12-08 07:00", false, "Za parafian")
	seedIntention(t, h.db, "2026-12-09 07:00", false, "O zdrowie dla Anny")

	week := getWeek(t, h, "/?greg="+greg+"&week=2026-12-07").Body.String()

	panel := getWeek(t, h, findHref(t, week, `<a class="action" href="([^"]+)" aria-label="Edytuj intencję 1\. z godz\. 7:00"`)).Body.String()
	form := formFields(t, panel, "/intentions/1", map[string]string{"greg": greg})
	if close := findHref(t, panel, `<a class="button" href="([^"]+)" data-discard>Anuluj</a>`); !strings.Contains(close, "greg="+greg) {
		t.Errorf("„Anuluj” in the panel forgets the mode: %s", close)
	}
	if arrow := findHref(t, panel, `href="([^"]+)" aria-label="Następny tydzień"`); !strings.Contains(arrow, "edit=1") || !strings.Contains(arrow, "greg="+greg) {
		t.Errorf("the week arrow with the panel open = %s", arrow)
	}

	form.Set("day", "2026-12-08")
	form.Set("time", "07:00")
	form.Set("content", "")
	rejected := postRoute(t, "/intentions/{id}", "/intentions/1", h.update, form)
	if rejected.Code != http.StatusUnprocessableEntity {
		t.Fatalf("empty content: %d", rejected.Code)
	}
	formFields(t, rejected.Body.String(), "/intentions/1", map[string]string{"greg": greg})

	form.Set("content", "Za parafian i dobrodziejów")
	saved := postRoute(t, "/intentions/{id}", "/intentions/1", h.update, form)
	if saved.Code != http.StatusSeeOther || !strings.Contains(saved.Header().Get("Location"), "greg="+greg) {
		t.Fatalf("saving: %d %q", saved.Code, saved.Header().Get("Location"))
	}
	checkBody(t, getWeek(t, h, strings.Split(saved.Header().Get("Location"), "#")[0]).Body.String(), bar, "Za parafian i dobrodziejów")

	ask := getWeek(t, h, findHref(t, week, `<a class="action action-delete" href="([^"]+)" aria-label="Usuń intencję 1\. z godz\. 7:00"`)).Body.String()
	checkBody(t, ask, bar)
	if close := findHref(t, ask, `<a class="button" href="([^"]+)" data-close>Anuluj</a>`); !strings.Contains(close, "greg="+greg) {
		t.Errorf("„Anuluj” in the delete dialog forgets the mode: %s", close)
	}
	deleteForm := formFields(t, ask, "/intentions/1/delete", map[string]string{"greg": greg})
	deleted := postRoute(t, "/intentions/{id}/delete", "/intentions/1/delete", h.delete, deleteForm)
	if deleted.Code != http.StatusSeeOther || !strings.Contains(deleted.Header().Get("Location"), "greg="+greg) {
		t.Fatalf("deleting: %d %q", deleted.Code, deleted.Header().Get("Location"))
	}

	undoPage := getWeek(t, h, strings.Split(deleted.Header().Get("Location"), "#")[0]).Body.String()
	checkBody(t, undoPage, bar, `class="week-notice undo-bar"`)
	undoAction := findHref(t, undoPage, `<form class="week-notice undo-bar" method="post" action="([^"]+)"`)
	undo := formFields(t, undoPage, undoAction, map[string]string{"greg": greg})
	restored := postRoute(t, "/trash/{batch}/restore", undoAction, h.restoreTrash, undo)
	if restored.Code != http.StatusSeeOther || !strings.Contains(restored.Header().Get("Location"), "greg="+greg) {
		t.Fatalf("undo: %d %q", restored.Code, restored.Header().Get("Location"))
	}
	checkBody(t, getWeek(t, h, strings.Split(restored.Header().Get("Location"), "#")[0]).Body.String(), bar, "Za parafian i dobrodziejów")
}
