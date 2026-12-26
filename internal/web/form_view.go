package web

import (
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"time"

	"go-parafia/internal/intentions"
)

var weekdayShortNames = [...]string{"Nd", "Pn", "Wt", "Śr", "Cz", "Pt", "So"}

type formView struct {
	Week     string
	Legend   string
	CloseURL string
	Mode     planMode
	Days     []dayOption
	Times    []timeOption

	Day             string
	Time            string
	Content         string
	Bold            string
	IsOutsideParish bool
	IsGregorian     bool
	IsDeceased      bool
	IsHidden        bool
	FromFixed       bool
	FixedReplaced   bool
	SavedContent    string
	Amount          string
	AcceptedOn      string
	Today           string
	QuickAmounts    []quickAmount
	Errors          map[string]string
	EditID          int

	IsFuneral       bool
	FuneralLocked   bool
	DeceasedSearch  bool
	PoolLocked      bool
	HandedLocked    bool
	DeceasedID      int
	NewDeceased     bool
	DeceasedName    string
	DeceasedDied    string
	DeceasedNote    string
	DeceasedOptions []deceasedOption
	OrderedBy       string
	OrderID         int
	ComposeOrders   []int
	Compose         *composeView
	prefillOrder    bool

	SeriesID      int
	SeriesOptions []seriesOption
	SeriesStep    int
	SeriesPaid    string
	SeriesLocked  bool
	SharedWarning bool

	DraftToken string
	Restored   string
	OtherDraft *draftNotice
	FromSearch bool
	FromList   *listOrigin

	dayIndex    int
	placeholder bool
}

func (f formView) Title() string {
	if f.EditID > 0 {
		return "Edycja intencji"
	}

	return "Nowa intencja"
}

func (f formView) StepLabel() string {
	switch {
	case f.SeriesID > 0 && f.SeriesStep > 0:
		return fmt.Sprintf("gregoriańska %d/30", f.SeriesStep)
	case f.StartsSeries():
		return "gregoriańska 1/30"
	default:
		return ""
	}
}

func (f formView) StartsSeries() bool {
	return f.EditID == 0 && f.SeriesID == 0 && f.IsGregorian
}

func (f formView) OffersEmptyMass() bool {
	return f.EditID == 0 && !f.SeriesLocked
}

func (f formView) OffersPool() bool {
	return f.EditID == 0 && !f.SeriesLocked && len(f.ComposeOrders) == 0
}

func (f formView) OutsideLocked() bool {
	return f.HandedLocked || f.SeriesID > 0 && f.SeriesStep != 1
}

// prefill repeats in a link what a new form was opened for.
func (f formView) prefill() string {
	if f.EditID > 0 || !f.IsFuneral || f.DeceasedID == 0 {
		return ""
	}

	target := "&deceased_id=" + strconv.Itoa(f.DeceasedID)
	if f.OrderID > 0 {
		target += "&order=" + strconv.Itoa(f.OrderID)
	}
	target += ordersParam(f.ComposeOrders)
	if len(f.ComposeOrders) > 0 && f.IsOutsideParish {
		target += "&outside=1"
	}
	if f.FromList != nil {
		target += f.FromList.param()
	}

	return target
}

func (f formView) OutsideForSeries() bool {
	return f.SeriesID > 0 && f.SeriesStep == 1
}

func (f formView) ContentLocked() bool {
	return f.SeriesID > 0 && f.SeriesStep != 1
}

func (f formView) ShowSeriesPaid() bool {
	return f.SeriesID > 0 && f.SeriesStep != 1
}

func (f formView) AmountForSeries() bool {
	return f.StartsSeries() || (f.SeriesID > 0 && f.SeriesStep == 1)
}

func (f formView) AcceptedLabel() string {
	day, err := time.ParseInLocation(intentions.DateLayout, f.AcceptedOn, intentions.TimeZone)
	if err != nil {
		return ""
	}

	return day.Format("2.1.2006")
}

func (f formView) AmountLabel() string {
	if f.AmountForSeries() {
		return "Ofiara za całą serię (30 Mszy)"
	}

	return "Wpłata"
}

func (f formView) Action() string {
	if f.EditID > 0 {
		return "/intentions/" + strconv.Itoa(f.EditID)
	}

	return "/intentions"
}

func (f formView) ReceiptURL() string {
	if f.EditID == 0 || f.placeholder {
		return ""
	}

	return receiptURL(f.EditID)
}

func (f formView) DeleteURL() string {
	return deleteURL(f.Week, f.EditID)
}

type dayOption struct {
	Value   string
	Short   string
	Date    string
	Day     int
	Month   string
	Checked bool
}

var monthsShort = [...]string{"sty", "lut", "mar", "kwi", "maj", "cze", "lip", "sie", "wrz", "paź", "lis", "gru"}

type quickAmount struct {
	Value   string
	Label   string
	Pressed bool
}

func quickAmountOptions(amounts []intentions.Grosze, current string) []quickAmount {
	selected, err := intentions.ParseGrosze(current)
	if err != nil {
		selected = 0
	}

	options := make([]quickAmount, 0, len(amounts))
	for _, amount := range amounts {
		options = append(options, quickAmount{
			Value:   amount.FormValue(),
			Label:   amount.String(),
			Pressed: selected != 0 && amount == selected,
		})
	}

	return options
}

type timeOption struct {
	Value    string
	Label    string
	Selected bool
}

func newFormView(start time.Time, day, massTime string) formView {
	week := start.Format(intentions.DateLayout)
	form := formView{
		Week:     week,
		Legend:   start.Format("2.1") + " – " + start.AddDate(0, 0, 6).Format("2.1.2006"),
		CloseURL: "/?week=" + week,
		dayIndex: -1,
	}

	for i := range 7 {
		date := start.AddDate(0, 0, i)
		option := dayOption{
			Value: date.Format(intentions.DateLayout),
			Short: weekdayShortNames[date.Weekday()],
			Date:  date.Format("2.1"),
			Day:   date.Day(),
			Month: monthsShort[date.Month()-1],
		}
		if option.Value == day {
			option.Checked = true
			form.Day = day
			form.dayIndex = i
		}
		form.Days = append(form.Days, option)
	}

	if t, err := time.Parse("15:04", massTime); err == nil {
		form.Time = t.Format("15:04")
	}
	form.Times = timeOptions(form.Time)

	return form
}

func timeOptions(selected string) []timeOption {
	var options []timeOption
	found := false
	for minutes := 6 * 60; minutes <= 21*60; minutes += 15 {
		value := fmt.Sprintf("%02d:%02d", minutes/60, minutes%60)
		options = append(options, timeOption{
			Value:    value,
			Label:    fmt.Sprintf("%d:%02d", minutes/60, minutes%60),
			Selected: value == selected,
		})
		if value == selected {
			found = true
		}
	}

	if selected != "" && !found {
		options = slices.Insert(options, 0, timeOption{Value: selected, Label: selected, Selected: true})
	}

	return options
}

func markSelected(days []dayView, date, massTime string) {
	for i := range days {
		if days[i].Date != date {
			continue
		}

		days[i].IsSelected = true
		for j := range days[i].Masses {
			days[i].Masses[j].IsSelected = days[i].Masses[j].TimeValue == massTime
		}
	}
}

func newIntentionURL(week, day, massTime string) string {
	return formURL(week, day, massTime, 0)
}

func editURL(week string, id int) string {
	return formURL(week, "", "", id)
}

func formURL(week, day, massTime string, editID int) string {
	query := url.Values{}
	query.Set("week", week)
	if editID > 0 {
		query.Set("edit", strconv.Itoa(editID))
	} else {
		query.Set("new", "1")
	}
	if massTime != "" {
		query.Set("time", massTime)
	}
	if day != "" {
		query.Set("day", day)
	}

	return "/?" + query.Encode()
}

func deleteURL(week string, id int) string {
	query := url.Values{}
	query.Set("week", week)
	query.Set("delete", strconv.Itoa(id))

	return "/?" + query.Encode()
}
