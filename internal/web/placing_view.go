package web

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"

	"go-parafia/internal/funeral"
	"go-parafia/internal/intentions"
)

var errMixedPlacing = errors.New("orders of different deceased")

type placingView struct {
	DeceasedID int
	Deceased   string
	Order      string
	IDs        []int
	EndURL     string
	Action     string
}

func (p *placingView) Rest() []int {
	return p.IDs[1:]
}

func (p *placingView) More() string {
	if len(p.IDs) < 2 {
		return ""
	}

	return countOf(len(p.IDs)-1, "zamówienie", "zamówienia", "zamówień")
}

func (p *placingView) PanelURL(week, date string) string {
	target := newIntentionURL(week, date, "") + "&deceased_id=" + strconv.Itoa(p.DeceasedID) + "&order=" + strconv.Itoa(p.IDs[0])

	return withMode(target, planMode{place: p.IDs})
}

type massForView struct {
	DeceasedID int
	Deceased   string
	EndURL     string
}

func massForURL(week string, deceasedID int) string {
	return "/?" + url.Values{"week": {week}, "mass_for": {strconv.Itoa(deceasedID)}}.Encode()
}

func (v *massForView) PanelURL(week, date, massTime string) string {
	return withMode(newIntentionURL(week, date, massTime), planMode{deceased: v.DeceasedID})
}

func placingURL(week string, ids []int) string {
	values := url.Values{"week": {week}}
	for _, id := range ids {
		values.Add("place", strconv.Itoa(id))
	}

	return "/?" + values.Encode()
}

// newPlacing reads the queue of pool orders waiting for a Mass. Orders that
// left the pool meanwhile are skipped; nil means nothing is left to place.
func (h *handler) newPlacing(params []string, week string) (*placingView, int, error) {
	ids, ok := positiveInts(params)
	if !ok || len(ids) == 0 {
		return nil, 0, errInvalidFuneral
	}

	orders, err := funeral.LoadOrders(h.db, ids)
	if err != nil {
		return nil, 0, err
	}

	deceasedID := 0
	var queue []funeral.Order
	for _, o := range orders {
		if deceasedID != 0 && o.DeceasedID != deceasedID {
			return nil, 0, errMixedPlacing
		}
		deceasedID = o.DeceasedID
		if o.InPool() {
			queue = append(queue, o)
		}
	}
	if len(queue) == 0 {
		return nil, deceasedID, nil
	}

	d, err := funeral.Find(h.db, deceasedID)
	if err != nil {
		return nil, deceasedID, err
	}

	first := queue[0]
	label := first.OrderedBy
	if first.Amount > 0 {
		label += " · " + first.Amount.String()
	}
	view := &placingView{
		DeceasedID: deceasedID,
		Deceased:   deceasedName(d),
		Order:      label,
		EndURL:     funeralURL(week, funeralOpen, deceasedID) + "#z-" + strconv.Itoa(deceasedID),
		Action:     "/funerals/" + strconv.Itoa(deceasedID) + "/orders/" + strconv.Itoa(first.ID) + "/place",
	}
	for _, o := range queue {
		view.IDs = append(view.IDs, o.ID)
	}

	return view, deceasedID, nil
}

func (h *handler) placeOrder(w http.ResponseWriter, r *http.Request) {
	id, start, ok := h.funeralForm(w, r)
	if !ok {
		return
	}
	orderID, ok := h.orderID(w, r)
	if !ok {
		return
	}
	next, ok := positiveInts(r.PostForm["next"])
	if !ok {
		http.Error(w, "nieprawidłowy identyfikator zamówienia", http.StatusBadRequest)
		return
	}

	massAt, err := time.ParseInLocation(intentions.MassAtLayout, r.PostForm.Get("day")+" "+r.PostForm.Get("time"), intentions.TimeZone)
	if err != nil {
		http.Error(w, "nieprawidłowy dzień albo godzina Mszy", http.StatusBadRequest)
		return
	}

	order, err := funeral.FindOrder(h.db, id, orderID)
	if err == nil && !order.InPool() && !order.Handed() {
		err = funeral.ErrOrderTaken
	}
	if err != nil {
		h.funeralDone(w, r, start, id, err)
		return
	}
	list, err := funeral.Load(h.db, id, h.now())
	if err != nil {
		h.funeralDone(w, r, start, id, err)
		return
	}

	outside := order.Handed()
	var gregorians int64
	err = h.db.Model(&intentions.Intention{}).
		Where("mass_at = ? AND is_gregorian = ? AND is_outside_parish = ? AND is_placeholder = ?", massAt, true, false, false).
		Count(&gregorians).Error
	if err != nil {
		log.Printf("error checking gregorian Masses at %s: %v", massAt, err)
		serverError(w)
		return
	}
	if gregorians > 0 && !outside {
		http.Error(w, "na tej Mszy jest gregorianka – powinna być jedyną intencją swojej Mszy, wybierz inną Mszę", http.StatusConflict)
		return
	}

	accepted := order.AcceptedOn
	if accepted == "" {
		accepted = h.today()
	}
	input := intentions.Input{
		MassAt:          massAt.Format(intentions.MassAtLayout),
		Content:         "+ " + list.Deceased.Name,
		IsOutsideParish: outside,
		IsDeceased:      true,
		Amount:          order.Amount,
		AcceptedOn:      accepted,
		OrderedBy:       order.OrderedBy,
	}
	if err := h.validate.Struct(input); err != nil {
		messages, _ := intentions.ValidationMessages(err)
		http.Error(w, "nie można zaplanować tej Mszy: "+strings.Join(mapValues(messages), " "), http.StatusUnprocessableEntity)
		return
	}

	var intention intentions.Intention
	err = h.db.Transaction(func(tx *gorm.DB) error {
		intention.Apply(input)
		intention.DeceasedID = id
		err := intentions.Save(tx, &intention)
		if err != nil {
			return err
		}

		err = h.reopenClosed(tx, list)
		if err != nil {
			return err
		}

		return funeral.TakeOrders(tx, id, []int{orderID}, intention)
	})
	if err != nil {
		h.funeralDone(w, r, start, id, err)
		return
	}

	week := intentions.WeekStart(intention.MassAt).Format(intentions.DateLayout)
	if len(next) > 0 {
		target := placingURL(week, next) + "&saved=" + strconv.Itoa(intention.ID) + "#i-" + strconv.Itoa(intention.ID)
		http.Redirect(w, r, target, http.StatusSeeOther)
		return
	}

	target := funeralURL(start.Format(intentions.DateLayout), funeralOpen, id) + "&placed=" + strconv.Itoa(intention.ID) + "#z-" + strconv.Itoa(id)
	http.Redirect(w, r, target, http.StatusSeeOther)
}

func (h *handler) reopenClosed(tx *gorm.DB, list funeral.Summary) error {
	if list.Status == funeral.StatusOpen {
		return nil
	}

	return funeral.Reopen(tx, list.Deceased.ID, h.now())
}

func mapValues(messages map[string]string) []string {
	values := make([]string, 0, len(messages))
	for _, message := range messages {
		values = append(values, message)
	}

	return values
}

func placedText(intention intentions.Intention) string {
	at := intention.MassAt.In(intentions.TimeZone)

	where := ""
	if intention.IsOutsideParish {
		where = " poza parafią"
	}

	return fmt.Sprintf("Zaplanowano „%s”%s na %s %s, godz. %s.", intention.OrderedBy, where, strings.ToLower(weekdayShortNames[at.Weekday()]), at.Format("2.1.2006"), clockLabel(at))
}
