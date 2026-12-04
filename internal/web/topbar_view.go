package web

import (
	"log"
	"time"

	"go-parafia/internal/backup"
	"go-parafia/internal/gregorian"
	"go-parafia/internal/intentions"
	"go-parafia/internal/settings"
)

type topbarView struct {
	ParishName string
	Address    string
	HomeURL    string

	BackupLabel   string
	BackupPending bool
	BackupOK      bool

	Themes []themeOption
	Week   string

	Draft *draftNotice
	Nav   railNav
}

const (
	railWeek      = "week"
	railSearch    = "search"
	railCalendar  = "calendar"
	railPayments  = "payments"
	railGregorian = "gregorian"
	railFuneral   = "funeral"
	railSettings  = "settings"
	railNotices   = "notices"
)

type railNav struct {
	Active string

	UpcomingURL string
	IsUpcoming  bool

	SearchURL        string
	SearchRemembered bool
	CalendarURL      string
	PaymentsURL      string
	GregorianURL     string
	FuneralURL       string
	SettingsURL      string
	NoticesURL       string

	ActiveSeries  int
	Notices       int
	NoticesUrgent bool
}

func newRailNav(week time.Time, now time.Time, active string) railNav {
	date := week.Format(intentions.DateLayout)
	upcoming := intentions.NextWeekStart(now)

	return railNav{
		Active:       active,
		UpcomingURL:  weekURL(upcoming),
		IsUpcoming:   active == railWeek && week.Equal(upcoming),
		SearchURL:    "/search?week=" + date,
		CalendarURL:  calendarURL(date, week.Year()),
		PaymentsURL:  paymentsURL(date, paymentsWeek, ""),
		GregorianURL: gregorianURL(date, seriesActive, 0),
		FuneralURL:   funeralURL(date, funeralOpen, 0),
		SettingsURL:  settingsURL(date, false),
		NoticesURL:   "/?week=" + date + "&notices=1",
	}
}

func (n *railNav) setNotices(list []notice) {
	n.Notices = len(list)
	n.NoticesUrgent = urgentNotices(list)
}

func (n railNav) Is(name string) bool {
	return n.Active == name
}

func (h *handler) railNav(week string, active string) railNav {
	start, err := time.ParseInLocation(intentions.DateLayout, week, intentions.TimeZone)
	if err != nil {
		start = intentions.NextWeekStart(h.now())
	}
	start = intentions.WeekStart(start)

	nav := newRailNav(start, h.now(), active)
	nav.SearchURL, nav.SearchRemembered = h.searches.url(start.Format(intentions.DateLayout))
	if series, err := gregorian.Active(h.db, h.now()); err != nil {
		log.Printf("error loading gregorian series: %v", err)
	} else {
		nav.ActiveSeries = len(series)
	}
	nav.setNotices(h.notices(start.Format(intentions.DateLayout)))

	return nav
}

func newTopbarView(setting settings.Setting, state backup.State, now time.Time) topbarView {
	return topbarView{
		ParishName: setting.ParishName,
		Address:    setting.Address,
		HomeURL:    weekURL(intentions.WeekStart(now)),

		BackupLabel:   backupLabel(state, now),
		BackupPending: state.Pending(),
		BackupOK:      state.Dir != "" && !state.LastBackup.IsZero() && !state.Pending(),

		Themes: themeOptions(setting.Theme),
	}
}

func backupLabel(state backup.State, now time.Time) string {
	switch {
	case state.Dir == "":
		return "folder kopii nie jest wybrany"
	case state.LastBackup.IsZero():
		return "brak kopii"
	case state.Pending():
		return "zmiany bez kopii"
	default:
		return "kopia: " + backupTime(state.LastBackup, now)
	}
}

func backupTime(at, now time.Time) string {
	at = at.In(intentions.TimeZone)
	now = now.In(intentions.TimeZone)

	switch {
	case at.Format(intentions.DateLayout) == now.Format(intentions.DateLayout):
		return "dziś, " + clockLabel(at)
	case at.Year() == now.Year():
		return at.Format("2.1") + ", " + clockLabel(at)
	default:
		return at.Format("2.1.2006") + ", " + clockLabel(at)
	}
}
