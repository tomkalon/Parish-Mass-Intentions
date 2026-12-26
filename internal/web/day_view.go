package web

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"go-parafia/internal/intentions"
)

var weekdayNames = [...]string{
	"Niedziela",
	"Poniedziałek",
	"Wtorek",
	"Środa",
	"Czwartek",
	"Piątek",
	"Sobota",
}

type dayView struct {
	Date     string
	Label    string
	Feast    string
	FeastURL string
	NewURL   string
	PrintURL string
	Masses   []massView

	SeriesDue []seriesDue

	IsSelected bool
}

func (d dayView) date() time.Time {
	day, err := time.ParseInLocation(intentions.DateLayout, d.Date, intentions.TimeZone)
	if err != nil {
		return time.Time{}
	}

	return day
}

func (d dayView) ShortName() string {
	return weekdayShortNames[d.date().Weekday()]
}

func (d dayView) DayNumber() int {
	return d.date().Day()
}

func (d dayView) Weekday() string {
	return weekdayNames[d.date().Weekday()]
}

func (d dayView) ShortDate() string {
	return d.date().Format("2.1.")
}

func (d dayView) Month() string {
	return monthsGenitive[d.date().Month()-1]
}

func (d dayView) StripStatus() string {
	stats := d.Stats()
	switch {
	case stats.Masses == 0:
		return "brak Mszy"
	case stats.Free > 0:
		return stats.FreeLabel()
	default:
		return "zajęte"
	}
}

func (d dayView) Stats() dayStats {
	stats := dayStats{Masses: len(d.Masses)}
	for _, mass := range d.Masses {
		filled := mass.ParishFilled()
		stats.Intentions += filled
		if filled == 0 {
			stats.Free++
		}
		stats.Outside += len(mass.Outside)
	}

	return stats
}

type dayStats struct {
	Masses     int
	Intentions int
	Free       int
	Outside    int
}

func (s dayStats) MassesLabel() string {
	return countOf(s.Masses, "Msza", "Msze", "Mszy")
}

func (s dayStats) IntentionsLabel() string {
	return intentionsCount(s.Intentions)
}

func (s dayStats) FreeLabel() string {
	return countOf(s.Free, "wolna", "wolne", "wolnych")
}

func (s dayStats) Summary() string {
	free := "wszystkie zajęte"
	if s.Free > 0 {
		free = s.FreeLabel()
	}

	return s.MassesLabel() + " · " + s.IntentionsLabel() + " · " + free
}

func (s dayStats) OutsideLabel() string {
	return outsideLabel(s.Outside, true)
}

func outsideLabel(n int, plus bool) string {
	if n == 0 {
		return ""
	}
	if plus {
		return "(+" + strconv.Itoa(n) + " poza parafią)"
	}

	return "(" + strconv.Itoa(n) + " poza parafią)"
}

type massView struct {
	Time      string
	TimeValue string
	NewURL    string
	Parish    []intentionView
	Outside   []intentionView

	IsSelected bool
}

func (m massView) ParishFilled() int {
	count := 0
	for _, intention := range m.Parish {
		if !intention.IsPlaceholder {
			count++
		}
	}

	return count
}

func (m massView) ParishGregorians() int {
	count := 0
	for _, intention := range m.Parish {
		if intention.IsGregorian && !intention.IsPlaceholder {
			count++
		}
	}

	return count
}

func (m massView) SharedWithGregorian() bool {
	return m.ParishGregorians() > 0 && m.ParishFilled() > 1
}

type intentionView struct {
	ID        int
	Number    int
	Content   string
	Amount    intentions.Grosze
	EditURL   string
	DeleteURL string

	SeriesID   int
	SeriesStep int
	SeriesURL  string

	DeceasedID int
	Bold       []bool

	OrderedBy  string
	IsFuneral  bool
	FuneralURL string

	FixedID  int
	FixedURL string

	IsUnpaid      bool
	IsSaved       bool
	IsEditing     bool
	IsPlaceholder bool
	IsGregorian   bool
	IsDeceased    bool
	IsHidden      bool
	IsOutside     bool
}

func (i intentionView) Kinds() string {
	var kinds []string
	if i.IsGregorian {
		kinds = append(kinds, "gregorian")
	}
	if i.IsFuneral {
		kinds = append(kinds, "funeral")
	}
	if i.IsDeceased {
		kinds = append(kinds, "deceased")
	}
	if i.FixedID > 0 {
		kinds = append(kinds, "fixed")
	}
	if i.IsOutside {
		kinds = append(kinds, "outside")
	}
	if i.IsHidden {
		kinds = append(kinds, "hidden")
	}

	return strings.Join(kinds, " ")
}

func (i intentionView) DeceasedOnly() bool {
	return i.IsDeceased && !i.IsGregorian && !i.IsFuneral
}

func (i intentionView) countsForPayments() bool {
	return !i.IsPlaceholder && (i.FixedID == 0 || i.Amount > 0)
}

func (i intentionView) owesOffering() bool {
	return i.countsForPayments() && i.Amount == 0 && i.SeriesStep <= 1
}

func newDayView(day time.Time, list []intentions.Intention) dayView {
	date := day.Format(intentions.DateLayout)
	week := intentions.WeekStart(day).Format(intentions.DateLayout)

	var masses []massView
	for _, intention := range list {
		at := intention.MassAt.In(intentions.TimeZone)
		massTime := clockLabel(at)

		if len(masses) == 0 || masses[len(masses)-1].Time != massTime {
			timeValue := at.Format("15:04")
			masses = append(masses, massView{
				Time:      massTime,
				TimeValue: timeValue,
				NewURL:    newIntentionURL(week, date, timeValue),
			})
		}
		mass := &masses[len(masses)-1]

		if intention.IsOutsideParish {
			mass.Outside = appendIntention(mass.Outside, intention, week)
		} else {
			mass.Parish = appendIntention(mass.Parish, intention, week)
		}
	}

	for i := range masses {
		if len(masses[i].Parish) == 0 {
			masses[i].Parish = []intentionView{{IsPlaceholder: true, EditURL: masses[i].NewURL}}
		}
	}

	return dayView{
		Date:     date,
		Label:    dayLabel(day),
		FeastURL: feastURL(week, date),
		NewURL:   newIntentionURL(week, date, ""),
		PrintURL: "/print?week=" + week + "&day=" + date,
		Masses:   masses,
	}
}

func appendIntention(list []intentionView, intention intentions.Intention, week string) []intentionView {
	view := intentionView{
		ID:        intention.ID,
		Content:   intention.Content,
		Amount:    intention.Amount,
		SeriesID:  intention.SeriesID,
		SeriesURL: seriesLink(week, intention.SeriesID),
		EditURL:   editURL(week, intention.ID),
		DeleteURL: deleteURL(week, intention.ID),

		DeceasedID: intention.DeceasedID,
		Bold:       intention.BoldRunes(),

		OrderedBy:  intention.OrderedBy,
		IsFuneral:  intention.DeceasedID > 0,
		FuneralURL: funeralLink(week, intention.DeceasedID),

		FixedID: max(intention.FixedID, 0),

		IsPlaceholder: intention.IsPlaceholder,
		IsGregorian:   intention.IsGregorian,
		IsDeceased:    intention.IsDeceased,
		IsHidden:      intention.IsHidden,
		IsOutside:     intention.IsOutsideParish,
	}

	if intention.IsPlaceholder {
		at := intention.MassAt.In(intentions.TimeZone)
		view.EditURL = newIntentionURL(week, at.Format(intentions.DateLayout), at.Format("15:04"))
	} else {
		view.Number = 1
		for _, previous := range list {
			if !previous.IsPlaceholder {
				view.Number++
			}
		}
	}

	return append(list, view)
}

func dayLabel(day time.Time) string {
	return weekdayNames[day.Weekday()] + " " + day.Format("2.1.")
}

func clockLabel(at time.Time) string {
	return fmt.Sprintf("%d:%02d", at.Hour(), at.Minute())
}
