package web

import (
	"fmt"
	"math"
	"net/url"
	"strconv"
	"time"

	"go-parafia/internal/intentions"
	"go-parafia/internal/masses"
)

type weekView struct {
	Undo        *undoView
	EditUndo    *editUndoView
	FeastImport *feastImportView
	Start       time.Time
	Range       string
	Days        []dayView
	Schedules   []masses.Schedule
	Topbar      topbarView

	SearchURL        string
	SearchRemembered bool
	Return           *searchReturn

	SelectedScheduleID int
	ParishName         string
	Address            string

	IsUpcoming  bool
	UpcomingURL string
	Relation    weekRelation
	Form        *formView
	Delete      *deleteView
	Clear       *clearView
	Feast       *feastView
	Calendar    *calendarView

	ShowUnpaid bool

	Placing       *placingView
	GregPlacing   *gregPlacing
	MassFor       *massForView
	Mode          planMode
	Notices       *noticesView
	Site          siteButton
	SiteDialog    *siteDialog
	TrashKept     string
	ActiveSeries  int
	SeriesNotices []seriesNotice

	ImportError string

	Theme         string
	HoursMissing  bool
	FeastsMissing bool
	WeekDone      bool
}

// WeekMenuAlert lights up the „Tydzień” menu while this or a later week still
// waits for its Mass hours or its feasts.

func (v weekView) WeekMenuAlert() bool {
	return v.HoursMissing || v.FeastsMissing
}

// WeekMenuCount is how many things still wait in the „Tydzień” menu.
func (v weekView) WeekMenuCount() int {
	count := 0
	if v.HoursMissing {
		count++
	}
	if v.FeastsMissing {
		count++
	}

	return count
}

func (v weekView) WeekMenuTitle() string {
	switch {
	case v.WeekDone && !v.WeekMenuAlert():
		return "Gotowe: godziny Mszy wczytane, święta pobrane"
	case v.HoursMissing && v.FeastsMissing:
		return "Do zrobienia: wczytaj godziny Mszy i pobierz święta"
	case v.HoursMissing:
		return "Do zrobienia: wczytaj godziny Mszy"
	case v.FeastsMissing:
		return "Do zrobienia: pobierz święta"
	}

	return ""
}

func newWeekView(start time.Time, intentionsList []intentions.Intention) weekView {
	end := start.AddDate(0, 0, 6)

	byDate := make(map[string][]intentions.Intention)
	for _, intention := range intentionsList {
		date := intention.MassAt.In(intentions.TimeZone).Format(intentions.DateLayout)
		byDate[date] = append(byDate[date], intention)
	}

	days := make([]dayView, 0, 7)
	for i := range 7 {
		day := start.AddDate(0, 0, i)
		days = append(days, newDayView(day, byDate[day.Format(intentions.DateLayout)]))
	}

	return weekView{
		Start: start,
		Range: fmt.Sprintf("%s r. – %s r.", start.Format("2.1.2006"), end.Format("2.1.2006")),
		Days:  days,
	}
}

func (v weekView) Week() string {
	return v.Start.Format(intentions.DateLayout)
}

func (v weekView) InWords() string {
	return weekInWords(v.Start)
}

// The week date in the header looks like a calendar page:
// „Tydzień 50” above „7 – 13 | Grudzień 2026”.
func (v weekView) WeekNumber() int {
	_, week := v.Start.ISOWeek()

	return week
}

func (v weekView) SheetDays() string {
	end := v.Start.AddDate(0, 0, 6)
	if end.Month() != v.Start.Month() {
		return v.Start.Format("2.1") + " – " + end.Format("2.1")
	}

	return fmt.Sprintf("%d – %d", v.Start.Day(), end.Day())
}

func (v weekView) SheetMonth() string {
	end := v.Start.AddDate(0, 0, 6)
	if end.Month() != v.Start.Month() {
		return monthNames[v.Start.Month()-1] + " – " + monthNames[end.Month()-1]
	}

	return monthNames[v.Start.Month()-1]
}

func (v weekView) SheetYear() string {
	end := v.Start.AddDate(0, 0, 6)
	if end.Year() != v.Start.Year() {
		return fmt.Sprintf("%d/%02d", v.Start.Year(), end.Year()%100)
	}

	return strconv.Itoa(v.Start.Year())
}

type weekRelation struct {
	Text string
	Kind string
}

func newWeekRelation(start, now time.Time) weekRelation {
	weeks := int(math.Round(start.Sub(intentions.WeekStart(now)).Hours() / (7 * 24)))

	switch {
	case weeks == 0:
		return weekRelation{Text: "bieżący", Kind: "current"}
	case weeks == 1:
		return weekRelation{Text: "nadchodzący", Kind: "upcoming"}
	case weeks == -1:
		return weekRelation{Text: "poprzedni", Kind: "past"}
	case weeks > 1:
		return weekRelation{Text: "za " + distance(weeks), Kind: "future"}
	default:
		return weekRelation{Text: distance(-weeks) + " temu", Kind: "past"}
	}
}

// Past a year weeks stop meaning much and the label would push the toolbar onto a second line.
func distance(weeks int) string {
	if weeks <= 52 {
		return weeksCount(weeks)
	}

	years := weeks / 52
	if years == 1 {
		return "rok"
	}

	return strconv.Itoa(years) + " " + pluralForm(years, "rok", "lata", "lat")
}

func weeksCount(n int) string {
	if n%10 >= 2 && n%10 <= 4 && (n%100 < 12 || n%100 > 14) {
		return fmt.Sprintf("%d tygodnie", n)
	}

	return fmt.Sprintf("%d tygodni", n)
}

func (v weekView) PrevURL() string {
	return v.urlFor(v.Start.AddDate(0, 0, -7))
}

func (v weekView) NextURL() string {
	return v.urlFor(v.Start.AddDate(0, 0, 7))
}

func (v weekView) NewURL() string {
	return newIntentionURL(v.Start.Format(intentions.DateLayout), "", "")
}

func (v weekView) PDFURL() string {
	return "/pdf?week=" + v.Start.Format(intentions.DateLayout)
}

func (v weekView) PrintURL() string {
	return "/print?week=" + v.Start.Format(intentions.DateLayout)
}

func (v weekView) WeekURL() string {
	return withMode(weekURL(v.Start), v.Mode)
}

func weekURL(start time.Time) string {
	return "/?week=" + start.Format(intentions.DateLayout)
}

func (v weekView) SettingsURL() string {
	return settingsURL(v.Week(), false)
}

func (v weekView) ClearURL() string {
	return withMode("/?clear=1&week="+v.Start.Format(intentions.DateLayout), v.Mode)
}

func (v weekView) CalendarURL() string {
	return withMode(calendarURL(v.Week(), v.Start.Year()), v.Mode)
}

func (v weekView) railNav(now time.Time) railNav {
	active := railWeek
	switch {
	case v.Calendar != nil:
		active = railCalendar
	case v.Notices != nil:
		active = railNotices
	}

	nav := newRailNav(v.Start, now, active)
	nav.SearchURL, nav.SearchRemembered = v.SearchURL, v.SearchRemembered
	nav.ActiveSeries = v.ActiveSeries

	return nav
}

func (v weekView) HasDialog() bool {
	return v.Delete != nil || v.Clear != nil || v.Feast != nil || v.Calendar != nil || v.Notices != nil || v.SiteDialog != nil
}

func (v weekView) urlFor(start time.Time) string {
	week := start.Format(intentions.DateLayout)
	if v.Placing != nil && v.Form == nil {
		return placingURL(week, v.Placing.IDs)
	}
	if v.GregPlacing != nil && v.Form == nil {
		return v.GregPlacing.URL(week)
	}
	if v.Form == nil {
		return withMode("/?week="+week, v.Mode)
	}

	day := ""
	if v.Form.dayIndex >= 0 {
		day = start.AddDate(0, 0, v.Form.dayIndex).Format(intentions.DateLayout)
	}

	return withMode(formURL(week, day, v.Form.Time, v.Form.EditID)+v.Form.prefill(), v.Mode)
}

func (v weekView) IsEmpty() bool {
	for _, day := range v.Days {
		if len(day.Masses) > 0 {
			return false
		}
	}

	return true
}

func setFeasts(days []dayView, feasts map[string]string) {
	for i := range days {
		days[i].Feast = feasts[days[i].Date]
	}
}

func markSaved(days []dayView, id int) {
	forEachIntention(days, func(intention *intentionView) {
		intention.IsSaved = id > 0 && intention.ID == id
	})
}

func markEditing(days []dayView, id int) {
	forEachIntention(days, func(intention *intentionView) {
		intention.IsEditing = id > 0 && intention.ID == id
	})
}

func forEachIntention(days []dayView, fn func(intention *intentionView)) {
	for i := range days {
		for j := range days[i].Masses {
			mass := &days[i].Masses[j]
			for k := range mass.Parish {
				fn(&mass.Parish[k])
			}
			for k := range mass.Outside {
				fn(&mass.Outside[k])
			}
		}
	}
}

type weekTotals struct {
	Masses     int
	Days       int
	Intentions int
	Outside    int
	Free       int
}

func (v weekView) Totals() weekTotals {
	var t weekTotals
	for _, day := range v.Days {
		stats := day.Stats()
		t.Masses += stats.Masses
		t.Intentions += stats.Intentions + stats.Outside
		t.Outside += stats.Outside
		t.Free += stats.Free
		if stats.Masses > 0 {
			t.Days++
		}
	}

	return t
}

func (t weekTotals) DaysLabel() string {
	return "w " + countOf(t.Days, "dniu", "dniach", "dniach")
}

func (t weekTotals) OutsideLabel() string {
	if t.Outside == 0 {
		return "wszystkie w parafii"
	}

	return "w tym " + strconv.Itoa(t.Outside) + " poza parafią"
}

type emptyMassesNotice struct {
	Text string
	URL  string
}

func (v weekView) EmptyMasses() *emptyMassesNotice {
	count := 0
	first := ""
	for _, day := range v.Days {
		for _, mass := range day.Masses {
			if !withoutIntention(mass) {
				continue
			}
			count++
			if first == "" {
				first = day.Date
			}
		}
	}
	if count == 0 {
		return nil
	}

	return &emptyMassesNotice{Text: emptyMassesText(count), URL: "#d-" + first}
}

func withoutIntention(mass massView) bool {
	for _, intention := range mass.Parish {
		if !intention.IsPlaceholder {
			return false
		}
	}

	return len(mass.Parish) > 0
}

func emptyMassesText(n int) string {
	switch {
	case n == 1:
		return "1 msza nie ma uzupełnionej intencji."
	case n%10 >= 2 && n%10 <= 4 && (n%100 < 12 || n%100 > 14):
		return fmt.Sprintf("%d msze nie mają uzupełnionej intencji.", n)
	default:
		return fmt.Sprintf("%d mszy nie ma uzupełnionej intencji.", n)
	}
}

func setFixedLinks(days []dayView, schedules []masses.Schedule, week string) {
	owners := make(map[int]int)
	for _, s := range schedules {
		for _, f := range s.Fixed {
			owners[f.ID] = s.ID
		}
	}

	forEachIntention(days, func(intention *intentionView) {
		if scheduleID, ok := owners[intention.FixedID]; ok && intention.FixedID > 0 {
			intention.FixedURL = "/settings/schedules/" + strconv.Itoa(scheduleID) + "/fixed?week=" + url.QueryEscape(week)
		}
	})
}
