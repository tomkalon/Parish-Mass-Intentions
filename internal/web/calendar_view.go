package web

import (
	"strconv"
	"strings"
	"time"

	"go-parafia/internal/intentions"
	"go-parafia/internal/masses"
)

const maxCalendarLevel = 5

var monthNames = [...]string{
	"Styczeń",
	"Luty",
	"Marzec",
	"Kwiecień",
	"Maj",
	"Czerwiec",
	"Lipiec",
	"Sierpień",
	"Wrzesień",
	"Październik",
	"Listopad",
	"Grudzień",
}

type calendarView struct {
	Year     int
	PrevURL  string
	NextURL  string
	CloseURL string
	Months   []calendarMonth

	HasCurrent   bool
	YearPrintURL string
}

type calendarMonth struct {
	Name  string
	Weeks []calendarWeek
}

type calendarWeek struct {
	URL   string
	Label string
	Days  []calendarDay

	IsCurrent bool
}

type calendarDay struct {
	Day   int
	Count int
	Level int
	Tip   *dayTip

	InMonth  bool
	HasEmpty bool
	IsToday  bool
}

func newCalendarView(year int, current, today time.Time, counts map[string]intentions.DayCount, byDay map[string][]masses.Mass) calendarView {
	week := current.Format(intentions.DateLayout)
	todayDate := today.In(intentions.TimeZone).Format(intentions.DateLayout)

	view := calendarView{
		Year:     year,
		PrevURL:  calendarURL(week, year-1),
		NextURL:  calendarURL(week, year+1),
		CloseURL: weekURL(current),
		Months:   make([]calendarMonth, 0, 12),
	}

	for month := time.January; month <= time.December; month++ {
		first := time.Date(year, month, 1, 0, 0, 0, 0, intentions.TimeZone)
		next := first.AddDate(0, 1, 0)

		var weeks []calendarWeek
		for start := intentions.WeekStart(first); start.Before(next); start = start.AddDate(0, 0, 7) {
			w := newCalendarWeek(start, month, todayDate, counts, byDay)
			w.IsCurrent = start.Equal(current)
			view.HasCurrent = view.HasCurrent || w.IsCurrent
			weeks = append(weeks, w)
		}

		view.Months = append(view.Months, calendarMonth{Name: monthNames[month-1], Weeks: weeks})
	}

	return view
}

func newCalendarWeek(start time.Time, month time.Month, today string, counts map[string]intentions.DayCount, byDay map[string][]masses.Mass) calendarWeek {
	end := start.AddDate(0, 0, 6)
	total := 0
	hasEmpty := false

	days := make([]calendarDay, 0, 7)
	for i := range 7 {
		day := start.AddDate(0, 0, i)
		date := day.Format(intentions.DateLayout)
		count := counts[date]
		total += count.Filled
		hasEmpty = hasEmpty || count.Empty > 0

		if day.Month() != month {
			days = append(days, calendarDay{})
			continue
		}

		days = append(days, calendarDay{
			Day:      day.Day(),
			Count:    count.Filled,
			Level:    min(count.Filled, maxCalendarLevel),
			InMonth:  true,
			HasEmpty: count.Empty > 0,
			IsToday:  date == today,
			Tip:      newDayTip(day, byDay[date]),
		})
	}

	label := "Tydzień " + start.Format("2.1") + " – " + end.Format("2.1.2006") + ": " + intentionsCount(total)
	if hasEmpty {
		label += ", są msze do uzupełnienia"
	}

	return calendarWeek{URL: weekURL(start), Label: label, Days: days}
}

func (d calendarDay) Title() string {
	title := intentionsCount(d.Count)
	if d.HasEmpty {
		title += " · msze do uzupełnienia"
	}

	return title
}

func calendarRange(year int) (time.Time, time.Time) {
	first := time.Date(year, time.January, 1, 0, 0, 0, 0, intentions.TimeZone)
	last := time.Date(year, time.December, 31, 0, 0, 0, 0, intentions.TimeZone)

	return intentions.WeekStart(first), intentions.WeekStart(last).AddDate(0, 0, 7)
}

func calendarURL(week string, year int) string {
	return "/?week=" + week + "&calendar=" + strconv.Itoa(year)
}

func yearHasIntentions(year int, counts map[string]intentions.DayCount) bool {
	prefix := strconv.Itoa(year) + "-"
	for date, count := range counts {
		if count.Filled > 0 && strings.HasPrefix(date, prefix) {
			return true
		}
	}

	return false
}

func (c *calendarView) keepMode(mode planMode) {
	c.PrevURL = withMode(c.PrevURL, mode)
	c.NextURL = withMode(c.NextURL, mode)
	c.CloseURL = withMode(c.CloseURL, mode)
	for i := range c.Months {
		for j := range c.Months[i].Weeks {
			c.Months[i].Weeks[j].URL = withMode(c.Months[i].Weeks[j].URL, mode)
		}
	}
}
