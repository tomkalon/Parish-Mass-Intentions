package web

import (
	"cmp"
	"errors"
	"fmt"
	"log"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"go-parafia/internal/gregorian"
	"go-parafia/internal/intentions"
	"go-parafia/internal/settings"
)

const (
	seriesActive  = "active"
	seriesClosed  = "done"
	seriesArchive = "archive"

	closedPerPage = 20
)

var errInvalidGregorian = errors.New("invalid gregorian query")

type gregorianQuery struct {
	tab   string
	open  int
	stop  bool
	page  int
	saved int
}

func parseGregorianQuery(query url.Values) (gregorianQuery, error) {
	q := gregorianQuery{tab: cmp.Or(query.Get("tab"), seriesActive), stop: query.Get("stop") == "1", page: 1}
	if q.tab != seriesActive && q.tab != seriesClosed && q.tab != seriesArchive {
		return gregorianQuery{}, errInvalidGregorian
	}
	if param := query.Get("series"); param != "" {
		id, err := strconv.Atoi(param)
		if err != nil || id <= 0 {
			return gregorianQuery{}, errInvalidGregorian
		}
		q.open = id
	}
	if q.stop && q.open == 0 {
		return gregorianQuery{}, errInvalidGregorian
	}
	if param := query.Get("page"); param != "" {
		page, err := strconv.Atoi(param)
		if err != nil || page <= 0 {
			return gregorianQuery{}, errInvalidGregorian
		}
		q.page = page
	}
	q.saved, _ = strconv.Atoi(query.Get("saved"))

	return q, nil
}

func (q gregorianQuery) url(week string, open int) string {
	target := gregorianURL(week, q.tab, open)
	if q.tab == seriesClosed && open == 0 && q.page > 1 {
		target += "&page=" + strconv.Itoa(q.page)
	}

	return target
}

type closedList struct {
	Rows     []gregorian.Summary
	Recent   int
	Archived int
	Page     int
	Pages    int
	Stats    []gregorian.YearStats
}

func splitClosings(list []gregorian.Closing, now time.Time) (recent, archived []gregorian.Closing) {
	cutoff := now.AddDate(-1, 0, 0)
	for _, c := range list {
		if c.ClosedAt.Before(cutoff) {
			archived = append(archived, c)
		} else {
			recent = append(recent, c)
		}
	}

	return recent, archived
}

func closingIndex(list []gregorian.Closing, id int) int {
	return slices.IndexFunc(list, func(c gregorian.Closing) bool { return c.ID == id })
}

func (h *handler) seriesPage(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()

	start, err := h.weekStart(query)
	if err != nil {
		http.Error(w, "nieprawidłowa data tygodnia, oczekiwano RRRR-MM-DD", http.StatusBadRequest)
		return
	}
	q, err := parseGregorianQuery(query)
	if err != nil {
		http.Error(w, "nieprawidłowe parametry listy mszy gregoriańskich, oczekiwano tab=active|done|archive[&series=ID][&page=N]", http.StatusBadRequest)
		return
	}

	active, err := gregorian.Active(h.db, h.now())
	if err != nil {
		log.Printf("error loading gregorian series: %v", err)
		serverError(w)
		return
	}
	view, err := h.gregorianList(q, start, active)
	if err != nil {
		log.Printf("error loading closed gregorian series: %v", err)
		serverError(w)
		return
	}

	view.Undo = h.undoNotice(query.Get("deleted"))
	if view.Undo != nil {
		view.BackURL = deletedURL(start, view.Undo.Batch)
	}
	view.Saved = h.savedNotice(q.saved, listOrigin{Kind: fromSeries, ID: q.open})
	if origin, ok := parseListOrigin(query); ok && origin.Kind != fromSeries {
		view.keepOrigin(origin)
	}

	setting, err := settings.Load(h.db)
	if err != nil {
		log.Printf("error loading settings: %v", err)
	}
	view.Topbar = newTopbarView(setting, h.backups.State(), h.now())
	view.Topbar.Week = view.Week
	view.Topbar.Draft = h.draftNotice()
	view.Topbar.Nav = h.railNav(view.Week, railGregorian)

	render(w, http.StatusOK, seriesTemplate, view)
}

func (v *gregorianView) keepOrigin(origin listOrigin) {
	v.Return = &searchReturn{URL: origin.url(v.Week, ""), Title: origin.ReturnLabel(), Label: origin.ReturnLabel()}

	param := origin.param()
	for _, link := range []*string{&v.ActiveURL, &v.ClosedURL, &v.ArchiveURL} {
		*link += param
	}
	for i := range v.Rows {
		v.Rows[i].ToggleURL += param
		if v.Rows[i].StopURL != "" {
			v.Rows[i].StopURL += param
		}
	}
	if v.Pager != nil {
		for _, link := range []*string{&v.Pager.NewerURL, &v.Pager.OlderURL} {
			if *link != "" {
				*link += param
			}
		}
	}
	if v.Stop != nil {
		v.Stop.CloseURL += param
	}
}

func (h *handler) gregorianList(q gregorianQuery, current time.Time, active []gregorian.Summary) (gregorianView, error) {
	now := h.now()
	closings, err := gregorian.Closings(h.db, now)
	if err != nil {
		return gregorianView{}, err
	}
	recent, archived := splitClosings(closings, now)

	if q.open > 0 && !containsSeries(active, q.open) {
		if i := closingIndex(recent, q.open); i >= 0 {
			q.tab = seriesClosed
			q.page = i/closedPerPage + 1
		} else if closingIndex(archived, q.open) >= 0 {
			q.tab = seriesArchive
		}
	}

	closed := closedList{Recent: len(recent), Archived: len(archived), Page: 1, Pages: 1}
	var ids []int
	switch q.tab {
	case seriesClosed:
		closed.Pages = max(1, (len(recent)+closedPerPage-1)/closedPerPage)
		q.page = min(q.page, closed.Pages)
		closed.Page = q.page
		from := (q.page - 1) * closedPerPage
		for _, c := range recent[from:min(from+closedPerPage, len(recent))] {
			ids = append(ids, c.ID)
		}
	case seriesArchive:
		closed.Stats = gregorian.ArchiveStats(archived)
		if q.open > 0 && closingIndex(archived, q.open) >= 0 {
			ids = []int{q.open}
		}
	}

	closed.Rows, err = gregorian.LoadMany(h.db, ids, now)
	if err != nil {
		return gregorianView{}, err
	}

	return newGregorianView(q, current, now, active, closed), nil
}

func seriesIDs(list []intentions.Intention) []int {
	var ids []int
	for _, intention := range list {
		if intention.SeriesID > 0 && !slices.Contains(ids, intention.SeriesID) {
			ids = append(ids, intention.SeriesID)
		}
	}

	return ids
}

func setSeriesSteps(days []dayView, steps map[int]int) {
	forEachIntention(days, func(intention *intentionView) {
		if intention.SeriesID > 0 {
			intention.SeriesStep = steps[intention.ID]
		}
	})
}

func shortDate(day time.Time) string {
	return day.Format("2.1")
}

func gregorianURL(week, tab string, open int) string {
	target := "/series?week=" + week
	if tab != seriesActive {
		target += "&tab=" + tab
	}
	if open > 0 {
		target += "&series=" + strconv.Itoa(open)
	}

	return target
}

func seriesLink(week string, id int) string {
	if id == 0 {
		return ""
	}

	return gregorianURL(week, seriesActive, id) + "#s-" + strconv.Itoa(id)
}

func seriesIntentionURL(week, day, massTime string, id int) string {
	return newIntentionURL(week, day, massTime) + "&series=" + strconv.Itoa(id)
}

type seriesDue struct {
	Name string
	Step int
	URL  string
}

func markSeriesDue(days []dayView, active []gregorian.Summary, week string) {
	for _, s := range active {
		if s.NextDay.IsZero() {
			continue
		}
		date := s.NextDay.Format(intentions.DateLayout)
		for i := range days {
			if days[i].Date != date {
				continue
			}
			days[i].SeriesDue = append(days[i].SeriesDue, seriesDue{
				Name: s.Series.Content,
				Step: s.Count() + 1,
				URL:  seriesIntentionURL(week, date, s.NextTime(), s.Series.ID),
			})
		}
	}
}

type seriesNotice struct {
	Name string
	Text string
	URL  string
}

func seriesNotices(active []gregorian.Summary, start time.Time) []seriesNotice {
	week := start.Format(intentions.DateLayout)
	end := start.AddDate(0, 0, 7)

	var notices []seriesNotice
	for _, s := range active {
		if len(s.Gaps) == 0 || !s.First().Before(end) || (!s.End.IsZero() && s.End.Before(start)) {
			continue
		}

		var gaps []string
		for _, gap := range s.Gaps {
			gaps = append(gaps, shortDate(gap))
		}
		text := "ma przerwę " + gaps[0] + " (po " + strconv.Itoa(s.GapsAfter[0]) + "/30)"
		if len(gaps) > 1 {
			text = "ma przerwy: " + strings.Join(gaps, ", ")
		}
		if !s.End.IsZero() {
			text += " – zakończy się ok. " + shortDate(s.End)
		}

		notices = append(notices, seriesNotice{
			Name: s.Series.Content,
			Text: text + ".",
			URL:  gregorianURL(week, seriesActive, s.Series.ID),
		})
	}

	return notices
}

type seriesOption struct {
	ID       int
	Name     string
	Step     int
	Meta     string
	MetaKind string
	Disabled bool
	Hidden   bool
	Checked  bool

	Content string
	Time    string
	Outside bool
	Paid    string
	Days    string
	Next    string
	First   string
}

func newSeriesOptions(active []gregorian.Summary, day string, selected int) []seriesOption {
	options := make([]seriesOption, 0, len(active))
	for _, s := range active {
		option := seriesOption{
			ID:      s.Series.ID,
			Name:    s.Series.Content,
			Content: s.Series.Content,
			Time:    s.NextTime(),
			Outside: s.Series.IsOutsideParish,
			Paid:    paidLabel(s),
			Days:    strings.Join(s.Dates(), ","),
			First:   s.First().Format(intentions.DateLayout),
		}
		if !s.NextDay.IsZero() {
			option.Next = s.NextDay.Format(intentions.DateLayout)
		}
		option.Step, option.Meta, option.MetaKind, option.Disabled, option.Hidden = seriesOptionState(s, day)
		option.Checked = selected == s.Series.ID && !option.Disabled && !option.Hidden
		options = append(options, option)
	}

	return options
}

func seriesOptionState(s gregorian.Summary, day string) (step int, meta, kind string, disabled, hidden bool) {
	next := ""
	if !s.NextDay.IsZero() {
		next = s.NextDay.Format(intentions.DateLayout)
	}
	first := s.First().Format(intentions.DateLayout)
	step = s.StepOn(day)

	switch {
	case day == "":
		if next == "" {
			return s.Count(), "ma już 30 Mszy", "", true, false
		}
		return s.Count() + 1, "następna: " + shortDate(s.NextDay) + " · " + clockText(s.NextTime()), "", false, false
	case s.HasDay(day):
		return step, "już dodana na ten dzień", "", true, false
	case day < first:
		return 0, "", "", true, true
	case next == "":
		return s.Count(), "ma już 30 Mszy", "", true, false
	case day == next:
		return step, "na ten dzień · " + clockText(s.NextTime()), "due", false, false
	case day > next:
		return step, "zaległa od " + shortDate(s.NextDay), "late", false, false
	default:
		return step, "uzupełnia przerwę w serii", "gap", false, false
	}
}

func clockText(value string) string {
	t, err := time.Parse("15:04", value)
	if err != nil {
		return value
	}

	return clockLabel(t)
}

func paidLabel(s gregorian.Summary) string {
	if amount := s.Amount(); amount > 0 {
		return amount.String()
	}

	return ""
}

type gregorianView struct {
	Topbar topbarView
	Undo   *undoView
	Saved  *savedNotice
	Return *searchReturn

	Tab          string
	ActiveURL    string
	ClosedURL    string
	ArchiveURL   string
	BackURL      string
	ActiveCount  int
	ClosedCount  int
	ArchiveCount int
	Rows         []seriesRow
	Stop         *seriesStop
	Week         string
	Pager        *seriesPager
	Archive      []archiveYear
}

type seriesPager struct {
	Page     int
	Pages    int
	NewerURL string
	OlderURL string
}

type archiveYear struct {
	Year     int
	Series   int
	Finished int
	Stopped  int
	Masses   int
	Amount   string
}

type seriesStop struct {
	ID       int
	Name     string
	Done     int
	Count    int
	Future   int
	CloseURL string
}

func (s seriesStop) KeepLabel() string {
	return "Przerwij i zostaw zaplanowane (" + strconv.Itoa(s.Future) + ")"
}

func (s seriesStop) DeleteLabel() string {
	if s.Done == 0 {
		return "Przerwij i usuń wszystkie Msze (" + strconv.Itoa(s.Future) + ")"
	}

	return "Przerwij i usuń " + countOf(s.Future, "nieodprawioną Mszę", "nieodprawione Msze", "nieodprawionych Mszy")
}

type seriesRow struct {
	ID        int
	Name      string
	Sub       string
	Done      int
	Count     int
	Segments  []string
	Plan      string
	Next      string
	Gap       string
	AddURL    string
	AddLabel  string
	Status    string
	IsStopped bool
	IsOpen    bool
	ToggleURL string
	Days      []seriesDay
	Paid      string
	EditURL   string
	StopURL   string
}

type seriesDay struct {
	Step    int
	Weekday string
	Date    string
	Class   string
	Title   string
	URL     string
}

func (r seriesRow) BarLabel() string {
	return fmt.Sprintf("%d odprawionych, %d zaplanowanych, %d do dodania", r.Done, r.Count-r.Done, gregorian.Length-r.Count)
}

const ringLength = 2 * math.Pi * 26

func ringDash(masses int) string {
	if masses <= 0 {
		return ""
	}

	return fmt.Sprintf("%.1f %.1f", ringLength*float64(min(masses, gregorian.Length))/gregorian.Length, ringLength)
}

func (r seriesRow) RingDone() string {
	return ringDash(r.Done)
}

func (r seriesRow) RingPlanned() string {
	return ringDash(r.Count)
}

func newGregorianView(q gregorianQuery, current, now time.Time, active []gregorian.Summary, closed closedList) gregorianView {
	week := current.Format(intentions.DateLayout)
	view := gregorianView{
		Tab:          q.tab,
		ActiveURL:    gregorianURL(week, seriesActive, 0),
		ClosedURL:    gregorianURL(week, seriesClosed, 0),
		ArchiveURL:   gregorianURL(week, seriesArchive, 0),
		BackURL:      weekURL(current),
		ActiveCount:  len(active),
		ClosedCount:  closed.Recent,
		ArchiveCount: closed.Archived,
		Week:         week,
	}

	list := active
	if q.tab != seriesActive {
		list = closed.Rows
	}
	for _, s := range list {
		view.Rows = append(view.Rows, newSeriesRow(s, q, week, now))
	}

	if q.tab == seriesClosed && closed.Pages > 1 {
		pager := &seriesPager{Page: closed.Page, Pages: closed.Pages}
		if closed.Page > 1 {
			pager.NewerURL = gregorianQuery{tab: seriesClosed, page: closed.Page - 1}.url(week, 0)
		}
		if closed.Page < closed.Pages {
			pager.OlderURL = gregorianQuery{tab: seriesClosed, page: closed.Page + 1}.url(week, 0)
		}
		view.Pager = pager
	}

	for _, y := range closed.Stats {
		year := archiveYear{Year: y.Year, Series: y.Series, Finished: y.Finished, Stopped: y.Stopped, Masses: y.Masses, Amount: "—"}
		if y.Amount > 0 {
			year.Amount = y.Amount.String()
		}
		view.Archive = append(view.Archive, year)
	}

	if q.stop {
		for _, s := range active {
			if s.Series.ID == q.open {
				view.Stop = &seriesStop{
					ID:       s.Series.ID,
					Name:     s.Series.Content,
					Done:     s.Done,
					Count:    s.Count(),
					Future:   s.Count() - s.Done,
					CloseURL: gregorianURL(week, q.tab, q.open),
				}
			}
		}
	}

	return view
}

func newSeriesRow(s gregorian.Summary, q gregorianQuery, week string, now time.Time) seriesRow {
	row := seriesRow{
		ID:    s.Series.ID,
		Name:  s.Series.Content,
		Done:  s.Done,
		Count: s.Count(),
		Paid:  paidLabel(s),
	}
	back := listOrigin{Kind: fromSeries, ID: s.Series.ID}.param()
	row.IsOpen = q.open == s.Series.ID
	row.ToggleURL = q.url(week, s.Series.ID)
	if row.IsOpen {
		row.ToggleURL = q.url(week, 0)
	}

	sub := "od " + s.First().Format("2.1.2006")
	if s.Status != gregorian.StatusActive {
		sub = s.First().Format("2.1") + " – " + s.Last().Format("2.1.2006")
	} else if !s.NextDay.IsZero() {
		sub += " · zwykle " + clockText(s.NextTime())
	}
	if s.Series.IsOutsideParish {
		sub += " · poza parafią"
	}
	row.Sub = sub

	for i := 1; i <= gregorian.Length; i++ {
		class := "seg todo"
		switch {
		case i <= s.Done:
			class = "seg done"
		case i <= s.Count():
			class = "seg planned"
		}
		if slices.Contains(s.GapsAfter, i-1) {
			class += " gap-before"
		}
		row.Segments = append(row.Segments, class)
	}

	switch s.Status {
	case gregorian.StatusActive:
		row.Plan = fmt.Sprintf("%d zapisanych · koniec ok. %s", s.Count(), shortDate(s.End))
		if !s.NextDay.IsZero() {
			step := s.Count() + 1
			row.Next = fmt.Sprintf("%s %s · %d/30", strings.ToLower(weekdayShortNames[s.NextDay.Weekday()]), shortDate(s.NextDay), step)
			row.AddURL = seriesIntentionURL(intentions.WeekStart(s.NextDay).Format(intentions.DateLayout), s.NextDay.Format(intentions.DateLayout), s.NextTime(), s.Series.ID) + back
			row.AddLabel = fmt.Sprintf("Dodaj %d/30", step)
		} else {
			row.Plan = "Wszystkie 30 Mszy zapisane · koniec " + shortDate(s.End)
		}
		if len(s.Gaps) > 0 {
			row.Gap = fmt.Sprintf("Przerwa %s (po %d/30) – seria się wydłuża", shortDate(s.Gaps[0]), s.GapsAfter[0])
			if len(s.Gaps) > 1 {
				row.Gap = fmt.Sprintf("Przerwy w serii: %d – seria się wydłuża", len(s.Gaps))
			}
		}
		row.StopURL = gregorianURL(week, seriesActive, s.Series.ID) + "&stop=1"
	case gregorian.StatusFinished:
		row.Status = "zakończona " + shortDate(s.Last())
	case gregorian.StatusStopped:
		row.Status = fmt.Sprintf("przerwana po %d/30", s.Count())
		row.IsStopped = true
	}

	if first := s.FirstID(); first > 0 {
		row.EditURL = editURL(intentions.WeekStart(s.First()).Format(intentions.DateLayout), first) + back
	}

	today := now.In(intentions.TimeZone).Format(intentions.DateLayout)
	for i, m := range s.Masses {
		if i >= gregorian.Length {
			break
		}
		class := "series-day planned"
		what := "zaplanowana"
		if m.MassAt.Before(now) {
			class, what = "series-day done", "odprawiona"
		}
		if m.Date() == today {
			class += " is-today"
		}
		row.Days = append(row.Days, seriesDay{
			Step:    i + 1,
			Weekday: weekdayShortNames[m.MassAt.In(intentions.TimeZone).Weekday()],
			Date:    shortDate(m.MassAt),
			Class:   class,
			Title:   fmt.Sprintf("%d/30 · %s %s · %s – kliknij, aby edytować", i+1, shortDate(m.MassAt), clockLabel(m.MassAt), what),
			URL:     editURL(intentions.WeekStart(m.MassAt).Format(intentions.DateLayout), m.ID) + back,
		})
	}
	if s.Status == gregorian.StatusActive {
		for i, day := range s.Planned() {
			step := s.Count() + i + 1
			class := "series-day todo"
			if i == 0 {
				class += " is-next"
			}
			row.Days = append(row.Days, seriesDay{
				Step:    step,
				Weekday: weekdayShortNames[day.Weekday()],
				Date:    shortDate(day),
				Class:   class,
				Title:   fmt.Sprintf("%d/30 · %s · do dodania (przewidywana data)", step, shortDate(day)),
			})
		}
	}

	return row
}

func containsSeries(list []gregorian.Summary, id int) bool {
	for _, s := range list {
		if s.Series.ID == id {
			return true
		}
	}

	return false
}
