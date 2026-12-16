package web

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"go-parafia/internal/funeral"
	"go-parafia/internal/intentions"
)

const addModeBar = `<strong>Dodajesz Mszę po pogrzebie:</strong> &#43; Jan Kowalski.`

func TestAddMassModeSurvivesCalendarAndLoadingHours(t *testing.T) {
	h := newTestHandler(t, funeralNow)
	jan := seedDeceased(t, h, "Jan Kowalski", "2026-11-28", "", funeralNow)
	id := strconv.Itoa(jan.ID)

	card := getFunerals(t, h, "/funerals?week=2026-12-07&deceased="+id).Body.String()
	start := findHref(t, card, `<a class="button button-compact button-accent" href="([^"]+)">`)
	if start != "/?mass_for="+id+"&week=2026-12-07" {
		t.Fatalf("„+ Dodaj Mszę” opens %q, want the week in the add mode", start)
	}

	page := walkToFebruaryWithHours(t, h, start, addModeBar)
	panelURL := findHref(t, page, `<a class="add-mass is-placing" href="([^"]+)"[^>]*aria-label="Dodaj tu Mszę po pogrzebie: Poniedziałek 1\.2\., godz\. 18:00"`)
	if want := "/?day=2027-02-01&new=1&time=18%3A00&week=2027-02-01&mass_for=" + id; panelURL != want {
		t.Fatalf("plus opens %q, want %q", panelURL, want)
	}

	panel := getWeek(t, h, panelURL).Body.String()
	checkBody(t, panel,
		`name="funeral" id="funeral-box" checked`,
		`name="deceased_id" value="`+id+`" checked data-name="Jan Kowalski">`,
		`id="day-2027-02-01" name="day" value="2027-02-01" checked required`,
		`<option value="18:00" selected>`,
		`<input type="hidden" name="mass_for" value="`+id+`">`,
		`href="/?week=2027-02-01&amp;mass_for=`+id+`" aria-label="Zamknij" data-close data-discard`,
	)
	if strings.Contains(panel, addModeBar) {
		t.Error("the mode bar is still shown over the open panel")
	}
	next := getWeek(t, h, findHref(t, panel, `<a class="button button-icon" href="([^"]+)" aria-label="Następny tydzień"`)).Body.String()
	checkBody(t, next, `name="funeral" id="funeral-box" checked`, `name="deceased_id" value="`+id+`" checked`)

	form := url.Values{"week": {"2027-02-01"}, "day": {"2027-02-01"}, "time": {"18:00"}, "content": {"+ Jan Kowalski"}, "deceased": {"on"}, "funeral": {"on"}, "deceased_id": {id}, "ordered_by": {"od sąsiadów"}, "amount": {"100"}, "mass_for": {id}}
	rec := postIntention(t, h, form)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("saving: %d %s", rec.Code, rec.Body.String())
	}
	masses, _ := funeral.Masses(h.db, jan.ID)
	if len(masses) != 1 || masses[0].OrderedBy != "od sąsiadów" || masses[0].Amount != 10000 || masses[0].MassAt.In(intentions.TimeZone).Format(intentions.MassAtLayout) != "2027-02-01 18:00" {
		t.Fatalf("masses of the deceased = %+v", masses)
	}
	if got, want := rec.Header().Get("Location"), "/funerals?week=2027-02-01&deceased="+id+"&saved="+strconv.Itoa(masses[0].ID)+"#z-"+id; got != want {
		t.Errorf("after saving: %q, want back to the list %q", got, want)
	}
}

func TestAddMassModeInTheWeek(t *testing.T) {
	h := newTestHandler(t, funeralNow)
	jan := seedDeceased(t, h, "Jan Kowalski", "2026-11-28", "", funeralNow)
	id := strconv.Itoa(jan.ID)
	seedIntention(t, h.db, "2026-12-08 07:00", false, "Za parafian")
	seedSeries(t, h.db, "+ Anna Nowak", "2026-12-08 18:00", 1, 0)

	week := getWeek(t, h, "/?mass_for="+id+"&week=2026-12-07").Body.String()
	checkBody(t, week,
		addModeBar,
		`<a class="button placing-end" href="/funerals?week=2026-12-07&amp;deceased=`+id+`#z-`+id+`">Anuluj</a>`,
		`<a class="add-mass is-placing" href="/?day=2026-12-08&amp;new=1&amp;time=07%3A00&amp;week=2026-12-07&amp;mass_for=`+id+`"`,
		`<span class="add-mass is-placing is-blocked" title="Na tej Mszy jest gregorianka`,
		`<a class="button-small" href="/?day=2026-12-09&amp;new=1&amp;week=2026-12-07&amp;mass_for=`+id+`" aria-label="Dodaj intencję`,
		`<a class="button button-icon" href="/?week=2026-12-14&amp;mass_for=`+id+`" aria-label="Następny tydzień"`,
	)
	if strings.Contains(week, `aria-label="Dodaj tu Mszę po pogrzebie: Wtorek 8.12., godz. 18:00"`) {
		t.Error("a plus is offered on the gregorian Mass")
	}

	bad := postIntention(t, h, url.Values{"week": {"2026-12-07"}, "day": {"2026-12-08"}, "time": {""}, "content": {"+ Jan Kowalski"}, "funeral": {"on"}, "deceased_id": {id}, "mass_for": {id}})
	if bad.Code != http.StatusUnprocessableEntity {
		t.Fatalf("invalid form: %d", bad.Code)
	}
	checkBody(t, bad.Body.String(), `<input type="hidden" name="mass_for" value="`+id+`">`)

	other := postIntention(t, h, url.Values{"week": {"2026-12-07"}, "day": {"2026-12-09"}, "time": {"18:00"}, "content": {"Za parafian"}, "mass_for": {id}})
	if loc := other.Header().Get("Location"); other.Code != http.StatusSeeOther || !strings.HasPrefix(loc, "/?week=2026-12-07&saved=") || !strings.Contains(loc, "&mass_for="+id) {
		t.Errorf("an intention not for the deceased: %d %q, want back to the week in the mode", other.Code, loc)
	}

	if rec := getWeek(t, h, "/?mass_for=99&week=2026-12-07"); rec.Code != http.StatusNotFound {
		t.Errorf("missing deceased: %d, want 404", rec.Code)
	}
	if rec := getWeek(t, h, "/?mass_for="+id+"&place=1&week=2026-12-07"); rec.Code != http.StatusBadRequest {
		t.Errorf("two modes: %d, want 400", rec.Code)
	}
}
