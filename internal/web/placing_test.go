package web

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"go-parafia/internal/funeral"
	"go-parafia/internal/intentions"
)

func (w *poolWorld) loadHours(week string) {
	w.t.Helper()

	if rec := postSlots(w.t, w.h, url.Values{"week": {week}, "schedule": {"1"}}); rec.Code != http.StatusSeeOther {
		w.t.Fatalf("loading hours for %s: %d", week, rec.Code)
	}
}

func (w *poolWorld) place(d funeral.Deceased, o funeral.Order, massAt string, next ...funeral.Order) *http.Response {
	w.t.Helper()

	day, clock, _ := strings.Cut(massAt, " ")
	form := url.Values{"week": {"2026-12-07"}, "day": {day}, "time": {clock}}
	for _, n := range next {
		form.Add("next", strconv.Itoa(n.ID))
	}
	target := "/funerals/" + strconv.Itoa(d.ID) + "/orders/" + strconv.Itoa(o.ID) + "/place"

	return postRoute(w.t, "/funerals/{id}/orders/{order}/place", target, w.h.placeOrder, form).Result()
}

func placeQuery(week string, orders ...funeral.Order) string {
	ids := make([]int, 0, len(orders))
	for _, o := range orders {
		ids = append(ids, o.ID)
	}

	return placingURL(week, ids)
}

func TestPlanningOneOrderWithThePurplePlus(t *testing.T) {
	w := newPoolWorld(t)
	jan := w.deceased("Jan Kowalski")
	orders := w.addOrders(jan, funeral.Order{OrderedBy: "od sąsiadów", Amount: 5000, AcceptedOn: "2026-11-30"})
	w.loadHours("2026-12-07")
	id := strconv.Itoa(jan.ID)

	window := getFunerals(t, w.h, "/funerals?week=2026-12-07&deceased="+id).Body.String()
	checkBody(t, window, `<a class="link-action" href="/?place=`+strconv.Itoa(orders[0].ID)+`&amp;week=2026-12-07">Zaplanuj</a>`)

	week := getWeek(t, w.h, placeQuery("2026-12-07", orders[0])).Body.String()
	checkBody(t, week,
		`<div class="toolbar-return placing-bar" role="status">`,
		`<strong>Planujesz Mszę po pogrzebie:</strong> &#43; Jan Kowalski – od sąsiadów · 50`+nbsp+`zł.`,
		`<a class="button placing-end" href="/funerals?week=2026-12-07&amp;deceased=`+id+`#z-`+id+`">Zakończ</a>`,
		`<form class="place-form" method="post" action="/funerals/`+id+`/orders/`+strconv.Itoa(orders[0].ID)+`/place">`,
		`<input type="hidden" name="day" value="2026-12-07">`,
		`<input type="hidden" name="time" value="06:30">`,
		`aria-label="Zaplanuj tu: Poniedziałek 7.12., godz. 6:30"`,
		`href="/?day=2026-12-07&amp;new=1&amp;week=2026-12-07&amp;deceased_id=`+id+`&amp;order=`+strconv.Itoa(orders[0].ID)+`&amp;place=`+strconv.Itoa(orders[0].ID)+`" aria-label="Dodaj intencję – Poniedziałek 7.12."`,
	)
	if strings.Contains(week, `placing-more`) || strings.Contains(week, `name="next"`) {
		t.Error("a single order shows a queue")
	}
	if strings.Contains(week, `<a class="add-mass"`) {
		t.Error("ordinary pluses are still shown in planning mode")
	}
	checkBody(t, week,
		`href="/?place=`+strconv.Itoa(orders[0].ID)+`&amp;week=2026-11-30" aria-label="Poprzedni tydzień"`,
		`href="/?place=`+strconv.Itoa(orders[0].ID)+`&amp;week=2026-12-14" aria-label="Następny tydzień"`,
	)

	rec := w.place(jan, orders[0], "2026-12-08 18:00")
	location := rec.Header.Get("Location")
	if rec.StatusCode != http.StatusSeeOther || !strings.HasPrefix(location, "/funerals?week=2026-12-07&deceased="+id+"&placed=") {
		t.Fatalf("placing: %d %q, want back to the funeral window", rec.StatusCode, location)
	}
	w.check("placed")
	w.expectPool(jan)
	masses := w.masses(jan)
	if len(masses) != 1 || masses[0].MassAt.Format(intentions.MassAtLayout) != "2026-12-08 18:00" || masses[0].Content != "+ Jan Kowalski" || masses[0].OrderedBy != "od sąsiadów" || masses[0].Amount != 5000 || masses[0].AcceptedOn != "2026-11-30" {
		t.Fatalf("placed Mass = %+v", masses)
	}
	back := getPage(t, w.h, strings.Split(location, "#")[0]).Body.String()
	checkBody(t, back, `<p class="funeral-placed" role="status">Zaplanowano „od sąsiadów” na wt 8.12.2026, godz. 18:00. <a href="/?week=2026-12-07&amp;saved=`)

	if rec := w.place(jan, orders[0], "2026-12-09 18:00"); rec.StatusCode != http.StatusConflict {
		t.Errorf("placing the same order twice: %d, want 409", rec.StatusCode)
	}
	if got := len(w.masses(jan)); got != 1 {
		t.Errorf("Masses after the refused second placing = %d, want 1", got)
	}
	gone := getWeek(t, w.h, placeQuery("2026-12-07", orders[0]))
	if gone.Code != http.StatusSeeOther || !strings.Contains(gone.Header().Get("Location"), "/funerals?week=2026-12-07&deceased="+id) {
		t.Errorf("planning mode for an order no longer in the pool: %d %q, want back to the window", gone.Code, gone.Header().Get("Location"))
	}
}

func TestPlanningSeveralOrdersStaysInTheMode(t *testing.T) {
	w := newPoolWorld(t)
	jan := w.deceased("Jan Kowalski")
	orders := w.addOrders(jan,
		funeral.Order{OrderedBy: "od rodziny Bielów", Amount: 10000},
		funeral.Order{OrderedBy: "od sąsiadów", Amount: 5000},
		funeral.Order{OrderedBy: "od chóru"},
	)
	w.loadHours("2026-12-07")
	w.loadHours("2026-12-14")
	id := strconv.Itoa(jan.ID)

	ids := "&order=" + strconv.Itoa(orders[0].ID) + "&order=" + strconv.Itoa(orders[1].ID) + "&order=" + strconv.Itoa(orders[2].ID)
	jump := getFunerals(t, w.h, "/funerals?week=2026-12-07&deceased="+id+ids+"&plan=1")
	if want := placeQuery("2026-12-07", orders...); jump.Code != http.StatusSeeOther || jump.Header().Get("Location") != want {
		t.Fatalf("„Zaplanuj zaznaczone”: %d %q, want %q", jump.Code, jump.Header().Get("Location"), want)
	}
	window := getFunerals(t, w.h, "/funerals?week=2026-12-07&deceased="+id).Body.String()
	checkBody(t, window, `<button class="button-small button-plan" type="submit" name="plan" value="1">Zaplanuj zaznaczone</button>`)

	first := getWeek(t, w.h, placeQuery("2026-12-07", orders...)).Body.String()
	checkBody(t, first,
		`&#43; Jan Kowalski – od rodziny Bielów · 100`+nbsp+`zł <span class="placing-more">(potem jeszcze 2 zamówienia)</span>`,
		`<input type="hidden" name="next" value="`+strconv.Itoa(orders[1].ID)+`">`,
		`<input type="hidden" name="next" value="`+strconv.Itoa(orders[2].ID)+`">`,
	)

	rec := w.place(jan, orders[0], "2026-12-08 18:00", orders[1], orders[2])
	if rec.StatusCode != http.StatusSeeOther || !strings.HasPrefix(rec.Header.Get("Location"), placeQuery("2026-12-07", orders[1], orders[2])+"&saved=") {
		t.Fatalf("first of three: %d %q, want to stay in the mode with the other two", rec.StatusCode, rec.Header.Get("Location"))
	}
	w.check("first placed")

	next := getWeek(t, w.h, placeQuery("2026-12-14", orders[1], orders[2])).Body.String()
	checkBody(t, next, `– od sąsiadów · 50`+nbsp+`zł <span class="placing-more">(potem jeszcze 1 zamówienie)</span>`, `action="/funerals/`+id+`/orders/`+strconv.Itoa(orders[1].ID)+`/place"`)
	rec = w.place(jan, orders[1], "2026-12-15 06:30", orders[2])
	if rec.StatusCode != http.StatusSeeOther || !strings.HasPrefix(rec.Header.Get("Location"), placeQuery("2026-12-14", orders[2])+"&saved=") {
		t.Fatalf("second of three: %d %q, want the week of that Mass and the last order", rec.StatusCode, rec.Header.Get("Location"))
	}
	empty := getWeek(t, w.h, placeQuery("2026-12-21", orders[2])).Body.String()
	checkBody(t, empty, "W tym tygodniu nie ma jeszcze godzin Mszy – wczytaj je w menu „Tydzień” albo użyj „+ Dodaj” przy dniu.")
	w.removeOrder(jan, orders[2])
	skipped := getWeek(t, w.h, placeQuery("2026-12-14", orders[2]))
	if skipped.Code != http.StatusSeeOther {
		t.Errorf("queue whose last order was removed meanwhile: %d, want back to the window", skipped.Code)
	}
	w.check("end")
	w.expectPool(jan)
	if got := len(w.masses(jan)); got != 2 {
		t.Errorf("planned Masses = %d, want 2", got)
	}
}

func TestPlanningRespectsGregoriansAndBadInput(t *testing.T) {
	w := newPoolWorld(t)
	jan := w.deceased("Jan Kowalski")
	anna := w.deceased("Anna Nowak")
	orders := w.addOrders(jan, funeral.Order{OrderedBy: "od sąsiadów", Amount: 5000})
	annaOrders := w.addOrders(anna, funeral.Order{OrderedBy: "od syna", Amount: 8000})
	w.loadHours("2026-12-07")
	gregorian := intentions.Intention{MassAt: at(t, "2026-12-08 06:30"), Content: "+ Helena Wiśniewska", IsGregorian: true, IsDeceased: true}
	if err := intentions.Save(w.h.db, &gregorian); err != nil {
		t.Fatal(err)
	}

	week := getWeek(t, w.h, placeQuery("2026-12-07", orders[0])).Body.String()
	checkBody(t, week, `<span class="add-mass is-placing is-blocked" title="Na tej Mszy jest gregorianka – powinna być jedyną intencją swojej Mszy">`)
	if rec := w.place(jan, orders[0], "2026-12-08 06:30"); rec.StatusCode != http.StatusConflict {
		t.Errorf("placing on a gregorian Mass: %d, want 409", rec.StatusCode)
	}
	w.expectPool(jan, "od sąsiadów")

	for name, target := range map[string]string{
		"zły numer":           "/?week=2026-12-07&place=abc",
		"zero":                "/?week=2026-12-07&place=0",
		"dwóch zmarłych":      placeQuery("2026-12-07", orders[0], annaOrders[0]),
		"nieznane zamówienie": "/?week=2026-12-07&place=999",
	} {
		rec := getWeek(t, w.h, target)
		want := http.StatusBadRequest
		if name == "nieznane zamówienie" {
			want = http.StatusSeeOther
		}
		if rec.Code != want {
			t.Errorf("%s: %d, want %d", name, rec.Code, want)
		}
	}

	bad := url.Values{"week": {"2026-12-07"}, "day": {"2026-12-08"}, "time": {"18:07"}}
	target := "/funerals/" + strconv.Itoa(jan.ID) + "/orders/" + strconv.Itoa(orders[0].ID) + "/place"
	if rec := postRoute(t, "/funerals/{id}/orders/{order}/place", target, w.h.placeOrder, bad); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("placing at 18:07: %d, want 422", rec.Code)
	}
	through := "/funerals/" + strconv.Itoa(jan.ID) + "/orders/" + strconv.Itoa(annaOrders[0].ID) + "/place"
	if rec := postRoute(t, "/funerals/{id}/orders/{order}/place", through, w.h.placeOrder, url.Values{"week": {"2026-12-07"}, "day": {"2026-12-08"}, "time": {"18:00"}}); rec.Code != http.StatusConflict {
		t.Errorf("placing Anna's order through Jan: %d, want 409", rec.Code)
	}
	w.check("nothing placed")
}
