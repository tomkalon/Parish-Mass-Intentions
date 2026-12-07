package web

import (
	"fmt"
	"log"
	"net/url"
	"strconv"
	"strings"

	"go-parafia/internal/intentions"
)

const (
	fromSeries   = "series"
	fromFunerals = "funerals"
	fromPayments = "payments"
	fromNotices  = "notices"
)

type listOrigin struct {
	Kind string
	ID   int
}

func parseListOrigin(values url.Values) (listOrigin, bool) {
	kind := values.Get("from")
	if kind != fromSeries && kind != fromFunerals && kind != fromPayments && kind != fromNotices {
		return listOrigin{}, false
	}

	id, err := strconv.Atoi(values.Get("back"))
	if err != nil || id < 0 {
		id = 0
	}

	return listOrigin{Kind: kind, ID: id}, true
}

func (o listOrigin) param() string {
	if o.ID == 0 {
		return "&from=" + o.Kind
	}

	return "&from=" + o.Kind + "&back=" + strconv.Itoa(o.ID)
}

func (o listOrigin) url(week, extra string) string {
	switch o.Kind {
	case fromPayments:
		return paymentsURL(week, paymentsWeek, "") + extra
	case fromNotices:
		return "/?week=" + week + "&notices=1" + extra
	}
	if o.Kind == fromSeries {
		target := gregorianURL(week, seriesActive, o.ID) + extra
		if o.ID > 0 {
			target += "#s-" + strconv.Itoa(o.ID)
		}
		return target
	}

	target := funeralURL(week, funeralOpen, o.ID) + extra
	if o.ID > 0 {
		target += "#z-" + strconv.Itoa(o.ID)
	}

	return target
}

func (o listOrigin) ReturnLabel() string {
	switch o.Kind {
	case fromNotices:
		return "Wróć do powiadomień"
	case fromPayments:
		return "Wróć do wpłat"
	case fromSeries:
		return "Wróć do mszy gregoriańskich"
	}

	return "Wróć do listy „Po pogrzebie”"
}

func (o listOrigin) Note() string {
	switch o.Kind {
	case fromNotices:
		return "Z powiadomień – po zapisaniu wrócisz do powiadomień."
	case fromPayments:
		return "Z podsumowania wpłat – po zapisaniu wrócisz do wpłat."
	case fromSeries:
		return "Z mszy gregoriańskich – po zapisaniu wrócisz do listy serii."
	}

	return "Z listy „Po pogrzebie” – po zapisaniu wrócisz do listy."
}

func openedFromList(f *formView, origin listOrigin) {
	f.FromList = &origin
	f.CloseURL = origin.url(f.Week, "")
}

func listReturn(origin listOrigin, week string) *searchReturn {
	return &searchReturn{URL: origin.url(week, ""), Title: origin.ReturnLabel(), Label: origin.ReturnLabel()}
}

func savedListURL(origin listOrigin, week string, saved int) string {
	return origin.url(week, "&saved="+strconv.Itoa(saved))
}

type savedNotice struct {
	Text string
	URL  string
}

func (h *handler) savedNotice(id int, origin listOrigin) *savedNotice {
	if id <= 0 {
		return nil
	}

	found, err := intentions.ByIDs(h.db, []int{id})
	if err != nil {
		log.Printf("error loading saved intention %d: %v", id, err)
		return nil
	}
	intention, ok := found[id]
	if !ok || intention.IsPlaceholder {
		return nil
	}

	at := intention.MassAt.In(intentions.TimeZone)
	week := intentions.WeekStart(at).Format(intentions.DateLayout)

	return &savedNotice{
		Text: fmt.Sprintf("Zapisano „%s” – %s %s, godz. %s.", shorten(intention.Content, trashPreviewSize), strings.ToLower(weekdayShortNames[at.Weekday()]), at.Format("2.1.2006"), clockLabel(at)),
		URL:  shownInWeekURL(week, intention.ID, origin),
	}
}

func shownInWeekURL(week string, id int, origin listOrigin) string {
	return fmt.Sprintf("/?week=%s&saved=%d%s#i-%d", week, id, origin.param(), id)
}

func (h *handler) markOrigin(f *formView, values url.Values) {
	if values.Get("from") == fromSearch {
		h.openedFromSearch(f)
		return
	}
	if origin, ok := parseListOrigin(values); ok {
		openedFromList(f, origin)
	}
}

func movedURL(path string, query url.Values, tabParam, defaultTab string) string {
	moved := url.Values{}
	for name, values := range query {
		if name == tabParam {
			name = "tab"
		}
		moved[name] = values
	}
	if moved.Get("tab") == defaultTab {
		moved.Del("tab")
	}

	return path + "?" + moved.Encode()
}
