package web

import (
	"fmt"
	"log"
	"time"

	"go-parafia/internal/backup"
	"go-parafia/internal/gregorian"
	"go-parafia/internal/intentions"
	"go-parafia/internal/settings"
)

const (
	noticeGregorian = "gregorian"
	noticeExport    = "export"
)

type notice struct {
	Kind    string
	Urgent  bool
	Title   string
	Text    string
	Actions []noticeAction
}

type noticeAction struct {
	Label   string
	URL     string
	Primary bool
	// Post sends a form to URL instead of following a link.
	Post bool
}

type noticesView struct {
	Saved       *savedNotice
	List        []notice
	CloseURL    string
	SettingsURL string
	Week        string
}

// gregorianNotices warns about series whose planned Masses run out within days,
// so the next Masses are added before the series would have a gap.
func gregorianNotices(series []gregorian.Summary, today time.Time, days int, week string) []notice {
	back := listOrigin{Kind: fromNotices}.param()
	var list []notice
	for _, s := range series {
		if s.Status != gregorian.StatusActive || s.Count() >= gregorian.Length || s.Count() == 0 {
			continue
		}

		last := startOfDay(s.Last())
		left := int(last.Sub(today).Hours() / 24)
		if left > days {
			continue
		}

		n := notice{Kind: noticeGregorian, Urgent: left < 0}
		if n.Urgent {
			n.Title = fmt.Sprintf("%s – brak zapisanych Mszy od %s", s.Series.Content, shortDate(last.AddDate(0, 0, 1)))
			n.Text = fmt.Sprintf("Seria ma zapisane %d z 30 Mszy, ostatnia była %s. Dodaj kolejne, żeby seria nie miała przerwy.", s.Count(), onDay(last))
		} else {
			n.Title = fmt.Sprintf("%s – zapisane Msze kończą się %s", s.Series.Content, onDay(last))
			n.Text = fmt.Sprintf("Zapisano %d z 30 Mszy. Dodaj kolejne, zanim minie %s.", s.Count(), shortDate(last))
		}
		if !s.NextDay.IsZero() {
			n.Actions = append(n.Actions, noticeAction{
				Label:   fmt.Sprintf("Dodaj %d/30", s.Count()+1),
				URL:     seriesIntentionURL(intentions.WeekStart(s.NextDay).Format(intentions.DateLayout), s.NextDay.Format(intentions.DateLayout), s.NextTime(), s.Series.ID) + back,
				Primary: true,
			})
		}
		n.Actions = append(n.Actions, noticeAction{Label: "Pokaż serię", URL: gregorianURL(week, seriesActive, s.Series.ID) + back})
		list = append(list, n)
	}

	return list
}

// exportNotice reminds about a copy of the data on a pendrive when the last export is older than days.
func exportNotice(state backup.State, now time.Time, days int) *notice {
	text := "Nie zapisano jeszcze kopii danych na pendrive ani na inny dysk."
	if !state.LastExport.IsZero() {
		ago := int(startOfDay(now).Sub(startOfDay(state.LastExport)).Hours() / 24)
		if ago < days {
			return nil
		}
		text = fmt.Sprintf("Ostatnia kopia na pendrive: %s (%s temu).", backupTime(state.LastExport, now), countOf(ago, "dzień", "dni", "dni"))
	}

	return &notice{
		Kind:    noticeExport,
		Title:   "Czas na kopię danych na pendrive",
		Text:    text + " Włóż pendrive i zapisz na nim kopię – przyda się, gdyby komputer odmówił posłuszeństwa.",
		Actions: []noticeAction{{Label: "Zapisz kopię teraz", URL: "/settings/export", Primary: true, Post: true}},
	}
}

func (h *handler) notices(week string) []notice {
	setting, err := settings.Load(h.db)
	if err != nil {
		log.Printf("error loading settings: %v", err)
	}
	now := h.now().In(intentions.TimeZone)

	var list []notice
	if !setting.GregorianNoticeOff {
		series, err := gregorian.Active(h.db, now)
		if err != nil {
			log.Printf("error loading gregorian series: %v", err)
		}
		list = append(list, gregorianNotices(series, startOfDay(now), setting.GregorianDays(), week)...)
	}
	if !setting.ExportReminderOff {
		if n := exportNotice(h.backups.State(), now, setting.ExportDays()); n != nil {
			list = append(list, *n)
		}
	}
	if n := h.websiteNotice(setting); n != nil {
		list = append(list, *n)
	}

	return list
}

func urgentNotices(list []notice) bool {
	for _, n := range list {
		if n.Urgent {
			return true
		}
	}

	return false
}

var onWeekday = [...]string{"w niedzielę", "w poniedziałek", "we wtorek", "w środę", "w czwartek", "w piątek", "w sobotę"}

// onDay names a day as in „kończą się we wtorek 8.12”.
func onDay(day time.Time) string {
	return onWeekday[day.Weekday()] + " " + shortDate(day)
}
