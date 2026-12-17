package web

import (
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"go-parafia/internal/calendar"
	"go-parafia/internal/intentions"
)

func TestNewWeekView(t *testing.T) {
	start := time.Date(2026, 11, 2, 0, 0, 0, 0, intentions.TimeZone)

	got := newWeekView(start, nil)

	if !got.Start.Equal(start) {
		t.Errorf("Start = %v, want %v", got.Start, start)
	}
	if want := "2.11.2026 r. – 8.11.2026 r."; got.Range != want {
		t.Errorf("Range = %q, want %q", got.Range, want)
	}
	if want := "/?week=2026-10-26"; got.PrevURL() != want {
		t.Errorf("PrevURL() = %q, want %q", got.PrevURL(), want)
	}
	if want := "/?week=2026-11-09"; got.NextURL() != want {
		t.Errorf("NextURL() = %q, want %q", got.NextURL(), want)
	}

	wantDays := []dayView{
		{Date: "2026-11-02", Label: "Poniedziałek 2.11."},
		{Date: "2026-11-03", Label: "Wtorek 3.11."},
		{Date: "2026-11-04", Label: "Środa 4.11."},
		{Date: "2026-11-05", Label: "Czwartek 5.11."},
		{Date: "2026-11-06", Label: "Piątek 6.11."},
		{Date: "2026-11-07", Label: "Sobota 7.11."},
		{Date: "2026-11-08", Label: "Niedziela 8.11."},
	}
	if len(got.Days) != len(wantDays) {
		t.Fatalf("len(Days) = %d, want %d", len(got.Days), len(wantDays))
	}
	for i, want := range wantDays {
		if got.Days[i].Date != want.Date || got.Days[i].Label != want.Label {
			t.Errorf("Days[%d] = {%q, %q}, want {%q, %q}", i, got.Days[i].Date, got.Days[i].Label, want.Date, want.Label)
		}
	}
}

func TestNewWeekViewAcrossDSTChange(t *testing.T) {
	start := time.Date(2026, 10, 19, 0, 0, 0, 0, intentions.TimeZone)

	got := newWeekView(start, nil)

	if len(got.Days) != 7 {
		t.Fatalf("len(Days) = %d, want 7", len(got.Days))
	}
	if want := "2026-10-25"; got.Days[6].Date != want {
		t.Errorf("last day = %q, want %q", got.Days[6].Date, want)
	}
	if want := "/?week=2026-10-26"; got.NextURL() != want {
		t.Errorf("NextURL() = %q, want %q", got.NextURL(), want)
	}
}

func TestNewWeekViewGroupsIntentions(t *testing.T) {
	start := time.Date(2026, 11, 2, 0, 0, 0, 0, intentions.TimeZone)
	list := []intentions.Intention{
		newIntention(t, 1, "2026-11-02 06:30", false, "A"),
		newIntention(t, 2, "2026-11-02 06:30", false, "B"),
		newIntention(t, 3, "2026-11-02 06:30", true, "C"),
		newIntention(t, 4, "2026-11-02 18:00", true, "D"),
		newIntention(t, 5, "2026-11-04 07:00", false, "E"),
		newIntention(t, 6, "2026-11-09 07:00", false, "next week"),
	}

	got := newWeekView(start, list)

	if len(got.Days) != 7 {
		t.Fatalf("len(Days) = %d, want 7", len(got.Days))
	}

	monday := got.Days[0].Masses
	if len(monday) != 2 {
		t.Fatalf("monday has %d masses, want 2", len(monday))
	}
	checkMass(t, monday[0], massView{
		Time:    "6:30",
		Parish:  []intentionView{{ID: 1, Number: 1, Content: "A"}, {ID: 2, Number: 2, Content: "B"}},
		Outside: []intentionView{{ID: 3, Number: 1, Content: "C"}},
	})
	checkMass(t, monday[1], massView{
		Time:    "18:00",
		Parish:  []intentionView{{}},
		Outside: []intentionView{{ID: 4, Number: 1, Content: "D"}},
	})
	if slot := monday[1].Parish[0]; !slot.IsPlaceholder || slot.EditURL != "/?day=2026-11-02&new=1&time=18%3A00&week=2026-11-02" {
		t.Errorf("18:00 with only an outside intention: parish = %+v, want an empty slot to fill", slot)
	}

	if n := len(got.Days[1].Masses); n != 0 {
		t.Errorf("tuesday has %d masses, want 0", n)
	}

	wednesday := got.Days[2].Masses
	if len(wednesday) != 1 {
		t.Fatalf("wednesday has %d masses, want 1", len(wednesday))
	}
	checkMass(t, wednesday[0], massView{
		Time:   "7:00",
		Parish: []intentionView{{ID: 5, Number: 1, Content: "E"}},
	})

	if n := len(got.Days[6].Masses); n != 0 {
		t.Errorf("sunday has %d masses, want 0 (intention from next week must be ignored)", n)
	}
}

func TestNewWeekViewUsesPolishTimeZone(t *testing.T) {
	start := time.Date(2026, 11, 2, 0, 0, 0, 0, intentions.TimeZone)
	list := []intentions.Intention{
		{ID: 1, MassAt: time.Date(2026, 11, 2, 23, 30, 0, 0, time.UTC), Content: "A"},
	}

	got := newWeekView(start, list)

	if n := len(got.Days[0].Masses); n != 0 {
		t.Errorf("monday has %d masses, want 0", n)
	}

	tuesday := got.Days[1].Masses
	if len(tuesday) != 1 {
		t.Fatalf("tuesday has %d masses, want 1", len(tuesday))
	}
	if want := "0:30"; tuesday[0].Time != want {
		t.Errorf("mass time = %q, want %q", tuesday[0].Time, want)
	}
}

func newIntention(t *testing.T, id int, massAt string, outside bool, content string) intentions.Intention {
	t.Helper()

	at, err := time.ParseInLocation(intentions.MassAtLayout, massAt, intentions.TimeZone)
	if err != nil {
		t.Fatalf("parsing mass time %q: %v", massAt, err)
	}

	return intentions.Intention{ID: id, MassAt: at, Content: content, IsOutsideParish: outside}
}

func checkMass(t *testing.T, got, want massView) {
	t.Helper()

	if got.Time != want.Time {
		t.Errorf("mass time = %q, want %q", got.Time, want.Time)
	}
	if !slices.EqualFunc(got.Parish, want.Parish, sameIntention) {
		t.Errorf("%s parish = %v, want %v", want.Time, got.Parish, want.Parish)
	}
	if !slices.EqualFunc(got.Outside, want.Outside, sameIntention) {
		t.Errorf("%s outside = %v, want %v", want.Time, got.Outside, want.Outside)
	}
}

func sameIntention(a, b intentionView) bool {
	return a.ID == b.ID && a.Number == b.Number && a.Content == b.Content
}

func TestMarkSaved(t *testing.T) {
	start := time.Date(2026, 11, 2, 0, 0, 0, 0, intentions.TimeZone)
	view := newWeekView(start, []intentions.Intention{
		newIntention(t, 1, "2026-11-02 06:30", false, "A"),
		newIntention(t, 2, "2026-11-02 06:30", true, "B"),
	})

	markSaved(view.Days, 2)

	mass := view.Days[0].Masses[0]
	if mass.Parish[0].IsSaved {
		t.Error("intention 1 is saved, want only 2")
	}
	if !mass.Outside[0].IsSaved {
		t.Error("intention 2 is not saved")
	}
}

func TestMarkEditing(t *testing.T) {
	start := time.Date(2026, 11, 2, 0, 0, 0, 0, intentions.TimeZone)
	view := newWeekView(start, []intentions.Intention{
		newIntention(t, 1, "2026-11-02 06:30", false, "A"),
		newIntention(t, 2, "2026-11-02 06:30", true, "B"),
	})

	markEditing(view.Days, 1)

	mass := view.Days[0].Masses[0]
	if !mass.Parish[0].IsEditing {
		t.Error("intention 1 is not marked as edited")
	}
	if mass.Outside[0].IsEditing {
		t.Error("intention 2 is marked as edited, want only 1")
	}
}

func TestNewWeekViewDoesNotNumberPlaceholders(t *testing.T) {
	start := time.Date(2026, 11, 2, 0, 0, 0, 0, intentions.TimeZone)
	slot := newIntention(t, 1, "2026-11-02 18:00", false, "")
	slot.IsPlaceholder = true

	view := newWeekView(start, []intentions.Intention{
		slot,
		newIntention(t, 2, "2026-11-02 18:00", false, "+ Jan Kowalski"),
		newIntention(t, 3, "2026-11-02 18:00", false, "+ Anna Nowak"),
	})

	var numbers []int
	for _, intention := range view.Days[0].Masses[0].Parish {
		numbers = append(numbers, intention.Number)
	}
	if want := []int{0, 1, 2}; !slices.Equal(numbers, want) {
		t.Errorf("numbers = %v, want %v (placeholder without a number)", numbers, want)
	}
}

func TestEmptyMassesText(t *testing.T) {
	tests := []struct {
		n    int
		want string
	}{
		{n: 1, want: "1 msza nie ma uzupełnionej intencji."},
		{n: 3, want: "3 msze nie mają uzupełnionej intencji."},
		{n: 5, want: "5 mszy nie ma uzupełnionej intencji."},
		{n: 12, want: "12 mszy nie ma uzupełnionej intencji."},
		{n: 22, want: "22 msze nie mają uzupełnionej intencji."},
	}

	for _, tt := range tests {
		if got := emptyMassesText(tt.n); got != tt.want {
			t.Errorf("emptyMassesText(%d) = %q, want %q", tt.n, got, tt.want)
		}
	}
}

func TestWeekViewEmptyMasses(t *testing.T) {
	start := time.Date(2026, 11, 2, 0, 0, 0, 0, intentions.TimeZone)
	slot := func(id int, massAt string) intentions.Intention {
		s := newIntention(t, id, massAt, false, "")
		s.IsPlaceholder = true
		return s
	}

	view := newWeekView(start, []intentions.Intention{
		newIntention(t, 1, "2026-11-02 06:30", false, "+ Jan Kowalski"),
		slot(2, "2026-11-02 18:00"),
		slot(3, "2026-11-03 18:00"),
		newIntention(t, 4, "2026-11-03 18:00", false, "+ Anna Nowak"),
		slot(5, "2026-11-04 06:30"),
		slot(6, "2026-11-04 18:00"),
		newIntention(t, 7, "2026-11-04 18:00", true, "+ Piotr Wiśniewski"),
	})

	got := view.EmptyMasses()
	if got == nil {
		t.Fatal("EmptyMasses = nil, want a notice")
	}
	if want := "3 msze nie mają uzupełnionej intencji."; got.Text != want {
		t.Errorf("Text = %q, want %q (Pn 18:00, Śr 6:30 and Śr 18:00, where the outside intention does not count)", got.Text, want)
	}
	if got.URL != "#d-2026-11-02" {
		t.Errorf("URL = %q, want the first such day", got.URL)
	}

	full := newWeekView(start, []intentions.Intention{newIntention(t, 1, "2026-11-02 06:30", false, "+ Jan Kowalski")})
	if notice := full.EmptyMasses(); notice != nil {
		t.Errorf("EmptyMasses = %+v, want nil when every mass has an intention", notice)
	}
}

func TestNewWeekRelation(t *testing.T) {
	now := time.Date(2026, 11, 3, 10, 0, 0, 0, intentions.TimeZone)

	tests := []struct {
		start string
		want  weekRelation
	}{
		{start: "2026-11-02", want: weekRelation{Text: "bieżący", Kind: "current"}},
		{start: "2026-11-09", want: weekRelation{Text: "nadchodzący", Kind: "upcoming"}},
		{start: "2026-10-26", want: weekRelation{Text: "poprzedni", Kind: "past"}},
		{start: "2026-11-23", want: weekRelation{Text: "za 3 tygodnie", Kind: "future"}},
		{start: "2027-01-04", want: weekRelation{Text: "za 9 tygodni", Kind: "future"}},
		{start: "2026-10-19", want: weekRelation{Text: "2 tygodnie temu", Kind: "past"}},
		{start: "2026-08-03", want: weekRelation{Text: "13 tygodni temu", Kind: "past"}},
		{start: "2027-04-05", want: weekRelation{Text: "za 22 tygodnie", Kind: "future"}},
		{start: "2027-11-01", want: weekRelation{Text: "za 52 tygodnie", Kind: "future"}},
		{start: "2027-11-08", want: weekRelation{Text: "za rok", Kind: "future"}},
		{start: "2028-11-06", want: weekRelation{Text: "za 2 lata", Kind: "future"}},
		{start: "2030-09-30", want: weekRelation{Text: "za 3 lata", Kind: "future"}},
		{start: "2025-11-03", want: weekRelation{Text: "52 tygodnie temu", Kind: "past"}},
		{start: "2025-10-27", want: weekRelation{Text: "rok temu", Kind: "past"}},
		{start: "2021-11-01", want: weekRelation{Text: "5 lat temu", Kind: "past"}},
		{start: "2007-10-01", want: weekRelation{Text: "19 lat temu", Kind: "past"}},
		{start: "1914-11-02", want: weekRelation{Text: "112 lat temu", Kind: "past"}},
	}

	for _, tt := range tests {
		t.Run(tt.start, func(t *testing.T) {
			start, err := time.ParseInLocation(intentions.DateLayout, tt.start, intentions.TimeZone)
			if err != nil {
				t.Fatalf("parsing %q: %v", tt.start, err)
			}

			if got := newWeekRelation(start, now); got != tt.want {
				t.Errorf("newWeekRelation(%s) = %+v, want %+v", tt.start, got, tt.want)
			}
		})
	}
}

func TestWeekShowsTilesWithTotals(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))
	seedIntention(t, h.db, "2026-11-03 18:00", false, "+ Jan Kowalski")
	seedIntention(t, h.db, "2026-11-03 18:00", false, "+ Anna Nowak")
	seedIntention(t, h.db, "2026-11-03 18:00", true, "+ Piotr Zieliński")
	seedPlaceholder(t, h.db, "2026-11-05 06:30")

	body := getWeek(t, h, "/?week=2026-11-02").Body.String()

	checkBody(t, body,
		`<dt>Msze w tygodniu</dt>
				<dd class="week-tile-value">2</dd>
				<dd class="week-tile-note">w 2 dniach</dd>`,
		`<dt>Intencje</dt>
				<dd class="week-tile-value">3</dd>
				<dd class="week-tile-note">w tym 1 poza parafią</dd>`,
		`<dt>Msze bez intencji</dt>
				<dd class="week-tile-value">1</dd>`,
	)
}

func TestEmptyWeekHasNoTiles(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))

	if body := getWeek(t, h, "/?week=2026-11-02").Body.String(); strings.Contains(body, "week-tiles") {
		t.Error("an empty week shows the tiles")
	}
}

func TestWeekTitleOpensCalendar(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))

	body := getWeek(t, h, "/?week=2026-11-09").Body.String()

	checkBody(t, body, `<h1 class="week-title"><a class="week-sheet" href="/?week=2026-11-09&amp;calendar=2026" title="Otwórz kalendarz">`)
}

func TestWeekHeaderHasNoAddButton(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))

	body := getWeek(t, h, "/?week=2026-11-02").Body.String()

	if strings.Contains(body, "toolbar-add") || strings.Contains(body, "+ Intencja") {
		t.Error("the week header still has the „+ Intencja” button")
	}
	checkBody(t, body, `aria-label="Dodaj intencję – Poniedziałek 2.11."`)
}

func TestWeekMenuLightsUpUntilHoursAndFeastsAreThere(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))

	checkBody(t, getWeek(t, h, "/?week=2026-11-02").Body.String(),
		`<summary class="button week-menu-button is-alert" title="Do zrobienia: wczytaj godziny Mszy i pobierz święta">Tydzień<span class="week-menu-count" aria-label="do zrobienia: 2">2</span>`)

	postSlots(t, h, url.Values{"week": {"2026-11-02"}, "schedule": {"1"}})
	checkBody(t, getWeek(t, h, "/?week=2026-11-02").Body.String(),
		`<summary class="button week-menu-button is-alert" title="Do zrobienia: pobierz święta">Tydzień<span class="week-menu-count" aria-label="do zrobienia: 1">1</span>`)

	err := calendar.MarkImported(h.db, time.Date(2026, 11, 2, 0, 0, 0, 0, intentions.TimeZone), 0, h.now())
	if err != nil {
		t.Fatal(err)
	}
	body := getWeek(t, h, "/?week=2026-11-02").Body.String()
	checkBody(t, body, `<summary class="button week-menu-button is-done" title="Gotowe: godziny Mszy wczytane, święta pobrane">Tydzień`, `<span class="state-badge is-done" aria-hidden="true">`)
	if strings.Contains(body, "is-todo") || strings.Contains(body, "week-menu-count") {
		t.Error("menu items stay marked after loading hours and feasts")
	}
}

func TestPastWeekMenuDoesNotLightUp(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))

	checkBody(t, getWeek(t, h, "/?week=2026-10-19").Body.String(), `<summary class="button week-menu-button">Tydzień`)
}

func TestWeekSheet(t *testing.T) {
	tests := []struct {
		start             string
		number            int
		days, month, year string
	}{
		{"2026-12-07", 50, "7 – 13", "Grudzień", "2026"},
		{"2026-11-30", 49, "30.11 – 6.12", "Listopad – Grudzień", "2026"},
		{"2026-12-28", 53, "28.12 – 3.1", "Grudzień – Styczeń", "2026/27"},
	}
	for _, tt := range tests {
		start, err := time.ParseInLocation(intentions.DateLayout, tt.start, intentions.TimeZone)
		if err != nil {
			t.Fatal(err)
		}
		v := weekView{Start: start}
		if v.WeekNumber() != tt.number || v.SheetDays() != tt.days || v.SheetMonth() != tt.month || v.SheetYear() != tt.year {
			t.Errorf("%s: %d, %q, %q, %q; want %d, %q, %q, %q", tt.start, v.WeekNumber(), v.SheetDays(), v.SheetMonth(), v.SheetYear(), tt.number, tt.days, tt.month, tt.year)
		}
	}
}

func TestWeekSheetCarriesHowFarTheWeekIs(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 12, 4, 10, 0, 0, 0, intentions.TimeZone))

	for week, want := range map[string]string{
		"2026-11-30": `<span class="week-sheet-relation is-current">`,
		"2026-12-07": `<span class="week-sheet-relation is-upcoming">`,
		"2030-09-30": `<span class="week-sheet-relation is-future">`,
		"2025-12-01": `<span class="week-sheet-relation is-past">`,
	} {
		body := getWeek(t, h, "/?week="+week).Body.String()
		sheet := body[strings.Index(body, `<a class="week-sheet"`):]
		sheet = sheet[:strings.Index(sheet, "</a>")]
		if !strings.Contains(sheet, want) {
			t.Errorf("%s: the sheet has no %s band", week, want)
		}
		if strings.Contains(body, `class="week-relation`) {
			t.Errorf("%s: the old pill beside the sheet is still there", week)
		}
	}
	if body := getWeek(t, h, "/?week=2030-09-30").Body.String(); !strings.Contains(body, `za 3 lata</span>`) {
		t.Error("a week years ahead does not say „za 3 lata”")
	}
}
