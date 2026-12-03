package web

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"go-parafia/internal/funeral"
)

func seedPool(t *testing.T, h *handler, d funeral.Deceased, orders ...funeral.Order) []funeral.Order {
	t.Helper()

	if err := funeral.AddOrders(h.db, d.ID, orders, funeralNow); err != nil {
		t.Fatalf("adding orders: %v", err)
	}
	list, err := funeral.Orders(h.db, d.ID)
	if err != nil {
		t.Fatal(err)
	}

	return list
}

func TestQuickTableAddsOrders(t *testing.T) {
	h := newTestHandler(t, funeralNow)
	jan := seedDeceased(t, h, "Jan Kowalski", "2026-11-28", "", funeralNow)
	id := strconv.Itoa(jan.ID)

	form := getWeek(t, h, "/?week=2026-12-07&funeral=open&deceased="+id+"&add=1").Body.String()
	checkBody(t, form, `<form class="orders-form" method="post" action="/funerals/`+id+`/orders" data-orders>`, `value="2026-12-03" max="2026-12-03"`, `<datalist id="quick-amounts">`)
	if got := strings.Count(form, `name="ordered_by"`); got != 5 {
		t.Errorf("quick table rows = %d, want 5", got)
	}

	bad := postRoute(t, "/funerals/{id}/orders", "/funerals/"+id+"/orders", h.addOrders, url.Values{
		"week": {"2026-12-07"}, "accepted": {"2026-12-03"},
		"ordered_by": {"od rodziny Bielów", "", "od sąsiadów"},
		"amount":     {"100", "50", "abc"},
	})
	if bad.Code != http.StatusUnprocessableEntity {
		t.Fatalf("invalid rows: status = %d", bad.Code)
	}
	checkBody(t, bad.Body.String(), "Wpisz, od kogo jest zamówienie.", `value="od sąsiadów"`, `value="abc"`, "Wpisz kwotę cyframi")
	if list, _ := funeral.Orders(h.db, jan.ID); len(list) != 0 {
		t.Fatal("orders saved although a row was invalid")
	}

	empty := postRoute(t, "/funerals/{id}/orders", "/funerals/"+id+"/orders", h.addOrders, url.Values{"week": {"2026-12-07"}, "accepted": {"2026-12-03"}, "ordered_by": {"", ""}, "amount": {"", ""}})
	checkBody(t, empty.Body.String(), "Wpisz przynajmniej jedno zamówienie.")

	rec := postRoute(t, "/funerals/{id}/orders", "/funerals/"+id+"/orders", h.addOrders, url.Values{
		"week": {"2026-12-07"}, "accepted": {"2026-12-02"},
		"ordered_by": {"od rodziny Bielów", " od sąsiadów ", "", "od kolegów z pracy"},
		"amount":     {"100", "50 zł", "", ""},
	})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/?week=2026-12-07&funeral=open&deceased="+id+"#z-"+id {
		t.Fatalf("save: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	list, _ := funeral.Orders(h.db, jan.ID)
	if len(list) != 3 || list[1].OrderedBy != "od sąsiadów" || list[1].Amount != 5000 || list[2].Amount != 0 || list[0].AcceptedOn != "2026-12-02" {
		t.Fatalf("orders = %+v", list)
	}

	window := getWeek(t, h, "/?week=2026-12-07&funeral=open&deceased="+id).Body.String()
	checkBody(t, window,
		`<span class="funeral-counts">3 bez terminu</span>`,
		`Zamówienia bez terminu <span>· 3 zamówienia · razem 150`,
		`<input type="checkbox" name="order" value="`+strconv.Itoa(list[0].ID)+`" data-amount="10000" aria-label="Zaznacz: od rodziny Bielów">`,
		`href="/?new=1&amp;week=2026-12-07&amp;deceased_id=`+id+`&amp;order=`+strconv.Itoa(list[0].ID)+`">Zaplanuj</a>`,
	)
}

func TestHandOverAndReturnOrders(t *testing.T) {
	h := newTestHandler(t, funeralNow)
	jan := seedDeceased(t, h, "Jan Kowalski", "2026-11-28", "", funeralNow)
	id := strconv.Itoa(jan.ID)
	list := seedPool(t, h, jan,
		funeral.Order{OrderedBy: "od rodziny Bielów", Amount: 10000, AcceptedOn: "2026-12-01"},
		funeral.Order{OrderedBy: "od sąsiadów", Amount: 5000, AcceptedOn: "2026-12-01"},
	)
	first, second := strconv.Itoa(list[0].ID), strconv.Itoa(list[1].ID)

	form := getWeek(t, h, "/?week=2026-12-07&funeral=open&deceased="+id+"&order="+first+"&order="+second+"&hand=1").Body.String()
	checkBody(t, form, `<p class="hand-title">Przekazać poza parafię: 2 zamówienia</p>`, `<input type="hidden" name="order" value="`+second+`">`, `name="order" value="`+first+`" data-amount="10000" checked`)

	bad := postRoute(t, "/funerals/{id}/orders/handover", "/funerals/"+id+"/orders/handover", h.handOverOrders, url.Values{"week": {"2026-12-07"}, "order": {first, second}, "to": {""}, "on": {"2026-12-03"}})
	if bad.Code != http.StatusUnprocessableEntity {
		t.Fatalf("no recipient: %d", bad.Code)
	}
	checkBody(t, bad.Body.String(), "Wpisz, komu przekazano Msze.")

	rec := postRoute(t, "/funerals/{id}/orders/handover", "/funerals/"+id+"/orders/handover", h.handOverOrders, url.Values{"week": {"2026-12-07"}, "order": {second}, "to": {"o. Paweł, Kraków"}, "on": {"2026-12-03"}})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("hand over: %d", rec.Code)
	}
	window := getWeek(t, h, "/?week=2026-12-07&funeral=open&deceased="+id).Body.String()
	checkBody(t, window,
		`1 bez terminu · 1 przekazana poza parafię`,
		`<tr><th scope="row">od sąsiadów</th><td class="num">50`+nbsp+`zł</td><td>o. Paweł, Kraków</td><td>3.12.2026</td>`,
		`action="/funerals/`+id+`/orders/`+second+`/return"`,
	)

	if rec := postRoute(t, "/funerals/{id}/orders/handover", "/funerals/"+id+"/orders/handover", h.handOverOrders, url.Values{"week": {"2026-12-07"}, "order": {second}, "to": {"ktoś"}, "on": {"2026-12-03"}}); rec.Code != http.StatusConflict {
		t.Errorf("handing over twice: %d, want %d", rec.Code, http.StatusConflict)
	}

	if rec := postRoute(t, "/funerals/{id}/orders/{order}/return", "/funerals/"+id+"/orders/"+second+"/return", h.returnOrder, url.Values{"week": {"2026-12-07"}}); rec.Code != http.StatusSeeOther {
		t.Fatalf("return: %d", rec.Code)
	}
	if s, _ := funeral.Load(h.db, jan.ID, funeralNow); s.Pool != 2 || s.Handed != 0 {
		t.Errorf("after return: pool %d, handed %d", s.Pool, s.Handed)
	}

	confirm := getWeek(t, h, "/?week=2026-12-07&funeral=open&deceased="+id+"&remove="+first).Body.String()
	checkBody(t, confirm, `<form class="pool-remove" method="post" action="/funerals/`+id+`/orders/`+first+`/delete" role="alert">`, `Usunąć z puli zamówienie „od rodziny Bielów” (100`+nbsp+`zł)?`)
	if rec := postRoute(t, "/funerals/{id}/orders/{order}/delete", "/funerals/"+id+"/orders/"+first+"/delete", h.deleteOrder, url.Values{"week": {"2026-12-07"}}); rec.Code != http.StatusSeeOther {
		t.Fatalf("delete: %d", rec.Code)
	}
	if list, _ := funeral.Orders(h.db, jan.ID); len(list) != 1 {
		t.Errorf("orders after delete = %d, want 1", len(list))
	}
}

func TestPlanOrderFromPool(t *testing.T) {
	h := newTestHandler(t, funeralNow)
	jan := seedDeceased(t, h, "Jan Kowalski", "2026-11-28", "", funeralNow)
	id := strconv.Itoa(jan.ID)
	list := seedPool(t, h, jan,
		funeral.Order{OrderedBy: "od rodziny Bielów", Amount: 10000, AcceptedOn: "2026-12-01"},
		funeral.Order{OrderedBy: "od sąsiadów", Amount: 5000, AcceptedOn: "2026-11-30"},
	)
	second := strconv.Itoa(list[1].ID)

	panel := getWeek(t, h, "/?week=2026-12-07&new=1&deceased_id="+id+"&order="+second).Body.String()
	checkBody(t, panel,
		`<div class="pool-choice" data-pool-for="`+id+`">`,
		`<option value="`+second+`" data-ordered-by="od sąsiadów" data-amount="50" data-accepted="2026-11-30" selected>od sąsiadów · 50`+nbsp+`zł · przyjęto 30.11.2026</option>`,
		`id="ordered_by" name="ordered_by" value="od sąsiadów"`,
		`>&#43; Jan Kowalski</textarea>`,
		`name="amount"`, `value="50"`,
		`value="2026-11-30"`,
	)

	form := funeralForm(map[string]string{"deceased_id": id, "order": second, "ordered_by": "od sąsiadów", "amount": "50", "accepted": "2026-11-30"})
	if rec := postIntention(t, h, form); rec.Code != http.StatusSeeOther {
		t.Fatalf("save: %d: %s", rec.Code, rec.Body.String())
	}
	saved := loadIntentionByID(t, h.db, 1)
	if saved.DeceasedID != jan.ID || saved.OrderedBy != "od sąsiadów" || saved.Amount != 5000 || saved.AcceptedOn != "2026-11-30" {
		t.Errorf("saved = %+v", saved)
	}
	if left, _ := funeral.Orders(h.db, jan.ID); len(left) != 1 || left[0].ID != list[0].ID {
		t.Errorf("pool after planning = %+v, want only the first order", left)
	}

	again := postIntention(t, h, form)
	if again.Code != http.StatusUnprocessableEntity {
		t.Fatalf("planning the same order twice: %d", again.Code)
	}
	checkBody(t, again.Body.String(), "Tego zamówienia nie ma już w puli")
}

func TestPrintListWithPoolAndHanded(t *testing.T) {
	h := newTestHandler(t, funeralNow)
	jan := seedDeceased(t, h, "Jan Kowalski", "2026-11-28", "", funeralNow)
	seedFuneralMass(t, h, jan, "2026-12-01 18:00", "od rodziny Bielów", 10000)
	list := seedPool(t, h, jan,
		funeral.Order{OrderedBy: "od sąsiadów", Amount: 5000, AcceptedOn: "2026-12-01"},
		funeral.Order{OrderedBy: "od kolegów z pracy", Amount: 20000, AcceptedOn: "2026-12-01"},
	)
	if err := funeral.HandOver(h.db, jan.ID, []int{list[1].ID}, "o. Paweł, Kraków", "2026-12-02"); err != nil {
		t.Fatal(err)
	}

	preview := serveRouter(t, h.db, http.MethodGet, "/funerals/"+strconv.Itoa(jan.ID)+"/print?week=2026-12-07", nil).Body.String()
	checkBody(t, preview, `list.pdf?handed=1&amp;pool=1&amp;set=1"`, `Zamówienia bez terminu`, `Przekazane poza parafię`)

	masses, _ := funeral.Masses(h.db, jan.ID)
	orders, _ := funeral.Orders(h.db, jan.ID)
	all := newFuneralListView(jan, masses, orders, listOptions{amount: true, pool: true, handed: true})
	if len(all.Rows) != 3 || all.Rows[1].Note != "termin do ustalenia" || all.Rows[1].When != "" || all.Rows[2].Note != "przekazana: o. Paweł, Kraków, 2.12.2026" {
		t.Fatalf("rows = %+v", all.Rows)
	}
	if got, want := all.Summary(), "Razem: 3 Msze (1 z terminem; 1 bez terminu; 1 przekazana innym księżom) · ofiary: 350"+nbsp+"zł."; got != want {
		t.Errorf("Summary = %q, want %q", got, want)
	}
	if dated := newFuneralListView(jan, masses, orders, listOptions{}); len(dated.Rows) != 1 {
		t.Errorf("without pool and handed: %d rows, want 1", len(dated.Rows))
	}

	pages := layoutFuneralList(all, fakeMeasurer{})
	texts := strings.Join(pageTexts(pages[0]), "|")
	for _, want := range []string{"termin do ustalenia", "przekazana:", "od kolegów z pracy"} {
		if !strings.Contains(texts, want) {
			t.Errorf("list has no %q", want)
		}
	}

	pdf := serveRouter(t, h.db, http.MethodGet, "/funerals/"+strconv.Itoa(jan.ID)+"/list.pdf?set=1&pool=1&handed=1&amount=1", nil)
	if pdf.Code != http.StatusOK || !strings.HasPrefix(pdf.Body.String(), "%PDF-") {
		t.Errorf("pdf: %d", pdf.Code)
	}
}
