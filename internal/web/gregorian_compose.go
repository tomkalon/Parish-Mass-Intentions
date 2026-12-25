package web

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"gorm.io/gorm"

	"go-parafia/internal/funeral"
	"go-parafia/internal/gregorian"
	"go-parafia/internal/intentions"
)

type composeChoice struct {
	Count      string
	Total      string
	Items      []string
	ParishURL  string
	OutsideURL string
	CloseURL   string
}

type gregPlacing struct {
	DeceasedID int
	Deceased   string
	Orders     string
	IDs        []int
	Outside    bool
	EndURL     string
	Action     string
}

func gregPlacingURL(week string, ids []int, outside bool) string {
	values := url.Values{"week": {week}}
	for _, id := range ids {
		values.Add("greg", strconv.Itoa(id))
	}
	if outside {
		values.Set("gout", "1")
	}

	return "/?" + values.Encode()
}

func (g *gregPlacing) URL(week string) string {
	return gregPlacingURL(week, g.IDs, g.Outside)
}

func (g *gregPlacing) PanelURL(week, date string) string {
	target := composeURL(week, g.DeceasedID, g.IDs) + listOrigin{Kind: fromFunerals, ID: g.DeceasedID}.param()
	if date != "" {
		target += "&day=" + date
	}
	if g.Outside {
		target += "&outside=1"
	}

	return target
}

func (g *gregPlacing) Blocked(m massView) string {
	switch {
	case g.Outside:
		return ""
	case m.ParishGregorians() > 0:
		return "Na tej Mszy jest już gregorianka – wybierz inną Mszę"
	case m.ParishFilled() > 0:
		return "Ta Msza jest zajęta – gregorianka powinna być jedyną intencją swojej Mszy"
	default:
		return ""
	}
}

func (h *handler) newGregPlacing(params []string, outside bool, week string) (*gregPlacing, int, error) {
	ids, ok := positiveInts(params)
	if !ok || len(ids) == 0 {
		return nil, 0, errInvalidFuneral
	}

	orders, err := funeral.LoadOrders(h.db, ids)
	if err != nil {
		return nil, 0, err
	}

	deceasedID := 0
	var pool []funeral.Order
	for _, o := range orders {
		if deceasedID != 0 && o.DeceasedID != deceasedID {
			return nil, 0, errMixedPlacing
		}
		deceasedID = o.DeceasedID
		if o.InPool() {
			pool = append(pool, o)
		}
	}
	if len(pool) == 0 {
		return nil, deceasedID, nil
	}

	d, err := funeral.Find(h.db, deceasedID)
	if err != nil {
		return nil, deceasedID, err
	}

	g := &gregPlacing{
		DeceasedID: deceasedID,
		Deceased:   deceasedName(d),
		Orders:     ordersSummary(pool),
		Outside:    outside,
		EndURL:     funeralURL(week, funeralOpen, deceasedID) + "#z-" + strconv.Itoa(deceasedID),
		Action:     "/funerals/" + strconv.Itoa(deceasedID) + "/gregorian",
	}
	for _, o := range pool {
		g.IDs = append(g.IDs, o.ID)
	}

	return g, deceasedID, nil
}

func ordersSummary(orders []funeral.Order) string {
	var total intentions.Grosze
	for _, o := range orders {
		total += o.Amount
	}

	text := countOf(len(orders), "zamówienie", "zamówienia", "zamówień")
	if total > 0 {
		text += " · razem " + total.String()
	}

	return text
}

func newComposeChoice(pool []poolOrder, orders []funeral.Order, upcoming, closeURL string) *composeChoice {
	var chosen []funeral.Order
	for _, p := range pool {
		if !p.Checked {
			continue
		}
		if i := slices.IndexFunc(orders, func(o funeral.Order) bool { return o.ID == p.ID }); i >= 0 {
			chosen = append(chosen, orders[i])
		}
	}
	if len(chosen) == 0 {
		return nil
	}

	var total intentions.Grosze
	for _, o := range chosen {
		total += o.Amount
	}
	count := countOf(len(chosen), "zamówienia", "zamówień", "zamówień")
	if total > 0 {
		count += " · razem " + total.String()
	}
	choice := &composeChoice{Count: count, CloseURL: closeURL}
	ids := make([]int, 0, len(chosen))
	for _, o := range chosen {
		ids = append(ids, o.ID)
		item := o.OrderedBy
		if o.Amount > 0 {
			item += " · " + o.Amount.String()
		}
		choice.Items = append(choice.Items, item)
	}
	choice.ParishURL = gregPlacingURL(upcoming, ids, false)
	choice.OutsideURL = gregPlacingURL(upcoming, ids, true)

	return choice
}

func (h *handler) startGregorian(w http.ResponseWriter, r *http.Request) {
	id, start, ok := h.funeralForm(w, r)
	if !ok {
		return
	}
	ids, ok := positiveInts(r.PostForm["order"])
	if !ok || len(ids) == 0 {
		http.Error(w, "nieprawidłowe zamówienia, oczekiwano order=ID zamówień z puli", http.StatusBadRequest)
		return
	}
	massAt, err := time.ParseInLocation(intentions.MassAtLayout, r.PostForm.Get("day")+" "+r.PostForm.Get("time"), intentions.TimeZone)
	if err != nil {
		http.Error(w, "nieprawidłowy dzień albo godzina Mszy", http.StatusBadRequest)
		return
	}
	outside := r.PostForm.Get("outside") == "1"

	list, err := funeral.Load(h.db, id, h.now())
	if err != nil {
		h.funeralDone(w, r, start, id, err)
		return
	}
	orders, err := funeral.LoadOrders(h.db, ids)
	if err != nil {
		h.funeralDone(w, r, start, id, err)
		return
	}
	if len(orders) != len(ids) || slices.ContainsFunc(orders, func(o funeral.Order) bool { return o.DeceasedID != id || !o.InPool() }) {
		h.funeralDone(w, r, start, id, funeral.ErrOrderTaken)
		return
	}

	if !outside {
		var taken []intentions.Intention
		err = h.db.Select("is_gregorian").
			Where("mass_at = ? AND is_outside_parish = ? AND is_placeholder = ?", massAt, false, false).
			Find(&taken).Error
		if err != nil {
			log.Printf("error checking the Mass at %s: %v", massAt, err)
			serverError(w)
			return
		}
		if len(taken) > 0 {
			http.Error(w, "ta Msza jest już zajęta – gregorianka powinna być jedyną intencją swojej Mszy, wybierz inną Mszę", http.StatusConflict)
			return
		}
	}

	input := intentions.Input{
		MassAt:          massAt.Format(intentions.MassAtLayout),
		Content:         "+ " + list.Deceased.Name,
		IsOutsideParish: outside,
		IsDeceased:      true,
		IsGregorian:     true,
		AcceptedOn:      h.today(),
	}
	var by []string
	for _, o := range orders {
		input.Amount += o.Amount
		by = append(by, o.OrderedBy)
		if o.AcceptedOn != "" && o.AcceptedOn < input.AcceptedOn {
			input.AcceptedOn = o.AcceptedOn
		}
	}
	input.OrderedBy = joinOrderedBy(by)
	if err := h.validate.Struct(input); err != nil {
		messages, _ := intentions.ValidationMessages(err)
		http.Error(w, "nie można rozpocząć gregorianki: "+strings.Join(mapValues(messages), " "), http.StatusUnprocessableEntity)
		return
	}

	var first intentions.Intention
	first.Apply(input)
	first.DeceasedID = id

	err = h.db.Transaction(func(tx *gorm.DB) error {
		err := gregorian.Begin(tx, &first)
		if err != nil {
			return err
		}

		err = h.reopenClosed(tx, list)
		if err != nil {
			return err
		}

		return funeral.TakeOrders(tx, id, ids, first)
	})
	if err != nil {
		h.funeralDone(w, r, start, id, err)
		return
	}

	target := funeralURL(start.Format(intentions.DateLayout), funeralOpen, id) + "&placed=" + strconv.Itoa(first.ID) + "#z-" + strconv.Itoa(id)
	http.Redirect(w, r, target, http.StatusSeeOther)
}

func joinOrderedBy(names []string) string {
	text := strings.Join(names, ", ")
	if len([]rune(text)) <= maxOrderedBy {
		return text
	}

	return string([]rune(text)[:maxOrderedBy-1]) + "…"
}

func orderNames(orders []funeral.Order) []string {
	names := make([]string, 0, len(orders))
	for _, o := range orders {
		names = append(names, o.OrderedBy)
	}

	return names
}

// changeOrderedBy adds and removes names in a text that somebody typed or
// corrected by hand, leaving the rest of it alone.
func changeOrderedBy(text string, added, removed []string) string {
	var parts []string
	if text != "" {
		parts = strings.Split(text, ", ")
	}
	for _, name := range removed {
		gone := strings.Split(name, ", ")
		for i := 0; i+len(gone) <= len(parts); i++ {
			if slices.Equal(parts[i:i+len(gone)], gone) {
				parts = slices.Delete(parts, i, i+len(gone))
				break
			}
		}
	}

	return joinOrderedBy(append(parts, added...))
}

const maxOrderedBy = 200

type seriesOrdersForm struct {
	Action   string
	Week     string
	Title    string
	Orders   []seriesOrderChoice
	CloseURL string
}

type seriesOrderChoice struct {
	ID        int
	OrderedBy string
	Amount    string
	Checked   bool
	InSeries  bool
}

func (h *handler) newSeriesOrdersForm(deceasedID, seriesID int, week, closeURL string) (*seriesOrdersForm, error) {
	in, err := funeral.SeriesOrders(h.db, deceasedID, seriesID)
	if err != nil {
		return nil, err
	}
	pool, err := funeral.Orders(h.db, deceasedID)
	if err != nil {
		return nil, err
	}

	form := &seriesOrdersForm{
		Action:   "/funerals/" + strconv.Itoa(deceasedID) + "/series/" + strconv.Itoa(seriesID) + "/orders",
		Week:     week,
		Title:    "Zamówienia opłacające tę gregoriankę",
		CloseURL: closeURL,
	}
	add := func(o funeral.Order, inSeries bool) {
		choice := seriesOrderChoice{ID: o.ID, OrderedBy: o.OrderedBy, Checked: inSeries, InSeries: inSeries}
		if o.Amount > 0 {
			choice.Amount = o.Amount.String()
		}
		form.Orders = append(form.Orders, choice)
	}
	for _, o := range in {
		add(o, true)
	}
	for _, o := range pool {
		if o.InPool() {
			add(o, false)
		}
	}

	return form, nil
}

func (h *handler) saveSeriesOrders(w http.ResponseWriter, r *http.Request) {
	id, start, ok := h.funeralForm(w, r)
	if !ok {
		return
	}
	seriesID, err := strconv.Atoi(chi.URLParam(r, "series"))
	if err != nil || seriesID <= 0 {
		http.Error(w, "nieprawidłowy identyfikator serii", http.StatusBadRequest)
		return
	}
	ids, ok := positiveInts(r.PostForm["order"])
	if !ok {
		http.Error(w, "nieprawidłowy identyfikator zamówienia", http.StatusBadRequest)
		return
	}

	err = h.db.Transaction(func(tx *gorm.DB) error {
		var masses []intentions.Intention
		err := tx.Where("series_id = ? AND deceased_id = ?", seriesID, id).Order("mass_at, id").Find(&masses).Error
		if err != nil {
			return err
		}
		if len(masses) == 0 {
			return gregorian.ErrSeriesNotFound
		}

		previous, err := funeral.SeriesOrders(tx, id, seriesID)
		if err != nil {
			return err
		}
		added, removed, err := funeral.SetSeriesOrders(tx, id, seriesID, ids)
		if err != nil {
			return err
		}
		if len(added) == 0 && len(removed) == 0 {
			return nil
		}

		total := intentions.Grosze(0)
		for _, m := range masses {
			total += m.Amount
		}
		for _, o := range added {
			total += o.Amount
		}
		for _, o := range removed {
			total -= o.Amount
		}
		err = tx.Model(&intentions.Intention{}).Where("id = ?", masses[0].ID).Update("amount", max(total, 0)).Error
		if err != nil {
			return err
		}
		err = gregorian.Normalize(tx, seriesID)
		if err != nil {
			return err
		}

		current, err := funeral.SeriesOrders(tx, id, seriesID)
		if err != nil {
			return err
		}
		by := joinOrderedBy(orderNames(current))
		if masses[0].OrderedBy != joinOrderedBy(orderNames(previous)) {
			by = changeOrderedBy(masses[0].OrderedBy, orderNames(added), orderNames(removed))
		}

		return tx.Model(&intentions.Intention{}).Where("series_id = ?", seriesID).Update("ordered_by", by).Error
	})
	if errors.Is(err, gregorian.ErrSeriesNotFound) {
		http.Error(w, "ta gregorianka nie należy do tego zmarłego", http.StatusNotFound)
		return
	}
	if err != nil {
		h.funeralDone(w, r, start, id, err)
		return
	}

	target := funeralURL(start.Format(intentions.DateLayout), funeralOpen, id) + "#z-" + strconv.Itoa(id)
	http.Redirect(w, r, target, http.StatusSeeOther)
}

func gregorianPlacedText(intention intentions.Intention) string {
	at := intention.MassAt.In(intentions.TimeZone)
	where := ""
	if intention.IsOutsideParish {
		where = " (poza parafią)"
	}

	return fmt.Sprintf("Rozpoczęto gregoriankę%s od %s %s, godz. %s. Kolejne Msze dodasz z przypomnień w tygodniu.", where, strings.ToLower(weekdayShortNames[at.Weekday()]), at.Format("2.1.2006"), clockLabel(at))
}
