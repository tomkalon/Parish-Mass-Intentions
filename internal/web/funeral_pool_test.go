package web

import (
	"net/http"
	"net/http/httptest"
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

	form := getFunerals(t, h, "/funerals?week=2026-12-07&deceased="+id+"&add=1").Body.String()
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
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/funerals?week=2026-12-07&deceased="+id+"#z-"+id {
		t.Fatalf("save: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	list, _ := funeral.Orders(h.db, jan.ID)
	if len(list) != 3 || list[1].OrderedBy != "od sąsiadów" || list[1].Amount != 5000 || list[2].Amount != 0 || list[0].AcceptedOn != "2026-12-02" {
		t.Fatalf("orders = %+v", list)
	}

	window := getFunerals(t, h, "/funerals?week=2026-12-07&deceased="+id).Body.String()
	checkBody(t, window,
		`<span class="chip is-pool">3 bez terminu</span>`,
		`Zamówienia bez terminu <span>· 3 zamówienia · razem 150`,
		`<input type="checkbox" name="order" value="`+strconv.Itoa(list[0].ID)+`" data-amount="10000" aria-label="Zaznacz: od rodziny Bielów">`,
		`href="/?place=`+strconv.Itoa(list[0].ID)+`&amp;week=2026-12-07">Zaplanuj</a>`,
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
	post := func(pattern, target string, fn http.HandlerFunc, form url.Values) *httptest.ResponseRecorder {
		t.Helper()
		form.Set("week", "2026-12-07")
		return postRoute(t, pattern, target, fn, form)
	}

	form := getFunerals(t, h, "/funerals?week=2026-12-07&deceased="+id+"&order="+first+"&order="+second+"&hand=1").Body.String()
	checkBody(t, form, `<p class="hand-title">Przekazać poza parafię: 2 zamówienia</p>`, `<input type="hidden" name="order" value="`+second+`">`, `name="order" value="`+first+`" data-amount="10000" checked`)

	bad := post("/funerals/{id}/orders/handover", "/funerals/"+id+"/orders/handover", h.handOverOrders, url.Values{"order": {first, second}, "to": {""}, "on": {"2026-12-03"}})
	if bad.Code != http.StatusUnprocessableEntity {
		t.Fatalf("no recipient: %d", bad.Code)
	}
	checkBody(t, bad.Body.String(), "Wpisz, komu przekazano Msze.")

	rec := post("/funerals/{id}/orders/handover", "/funerals/"+id+"/orders/handover", h.handOverOrders, url.Values{"order": {second}, "to": {"o. Paweł, Kraków"}, "on": {"2026-12-03"}})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("hand over: %d", rec.Code)
	}
	handed := getPage(t, h, strings.Split(rec.Header().Get("Location"), "#")[0]).Body.String()
	checkBody(t, handed,
		`<form class="series-undo" method="post" action="/funerals/`+id+`/orders/return" role="status">`,
		`<span>Przekazano poza parafię: 1 zamówienie (o. Paweł, Kraków).</span>`,
		`<span class="chip is-pool">1 bez terminu</span>`,
		`<span class="chip">1 przekazana poza parafię</span>`,
		`<tr><td class="num list-nr">1.</td><th scope="row">od sąsiadów</th><td class="num">50`+nbsp+`zł</td><td>o. Paweł, Kraków</td><td>3.12.2026</td>`,
	)
	if rec := post("/funerals/{id}/orders/handover", "/funerals/"+id+"/orders/handover", h.handOverOrders, url.Values{"order": {second}, "to": {"ktoś"}, "on": {"2026-12-03"}}); rec.Code != http.StatusConflict {
		t.Errorf("handing over twice: %d, want %d", rec.Code, http.StatusConflict)
	}

	if rec := post("/funerals/{id}/orders/return", "/funerals/"+id+"/orders/return", h.returnOrders, url.Values{"order": {second}}); rec.Code != http.StatusSeeOther {
		t.Fatalf("undo hand over: %d", rec.Code)
	}
	if s, _ := funeral.Load(h.db, jan.ID, funeralNow); s.Pool != 2 || s.Handed != 0 {
		t.Fatalf("after undo: pool %d, handed %d", s.Pool, s.Handed)
	}

	if err := funeral.HandOver(h.db, jan.ID, []int{list[1].ID}, "o. Paweł, Kraków", "2026-12-02"); err != nil {
		t.Fatal(err)
	}
	rec = post("/funerals/{id}/orders/{order}/return", "/funerals/"+id+"/orders/"+second+"/return", h.returnOrder, url.Values{})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("return: %d", rec.Code)
	}
	returned := getPage(t, h, strings.Split(rec.Header().Get("Location"), "#")[0]).Body.String()
	checkBody(t, returned,
		`<span>Zamówienie „od sąsiadów” wróciło do puli.</span>`,
		`<input type="hidden" name="to" value="o. Paweł, Kraków">`,
		`<input type="hidden" name="on" value="2026-12-02">`,
	)

	rec = post("/funerals/{id}/orders/{order}/delete", "/funerals/"+id+"/orders/"+first+"/delete", h.deleteOrder, url.Values{})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("delete: %d", rec.Code)
	}
	if list, _ := funeral.Orders(h.db, jan.ID); len(list) != 1 {
		t.Errorf("orders after delete = %d, want 1", len(list))
	}
	deleted := getPage(t, h, strings.Split(rec.Header().Get("Location"), "#")[0]).Body.String()
	checkBody(t, deleted, `action="/funerals/`+id+`/orders/`+first+`/restore"`, `<span>Usunięto z puli zamówienie „od rodziny Bielów”.</span>`)
	if rec := post("/funerals/{id}/orders/{order}/restore", "/funerals/"+id+"/orders/"+first+"/restore", h.restoreOrder, url.Values{}); rec.Code != http.StatusSeeOther {
		t.Fatalf("restore: %d", rec.Code)
	}
	if list, _ := funeral.Orders(h.db, jan.ID); len(list) != 2 {
		t.Errorf("orders after restore = %d, want 2", len(list))
	}

	window := getFunerals(t, h, "/funerals?week=2026-12-07&deceased="+id).Body.String()
	checkBody(t, window, `<a class="more-menu-item is-danger" href="/funerals?week=2026-12-07&amp;deceased=`+id+`&amp;delorder=`+first+`#z-`+id+`" aria-label="Usuń z puli: od rodziny Bielów">`, `Usuń z puli…</a>`)
	if strings.Contains(window, `formaction="/funerals/`+id+`/orders/`+first+`/delete"`) {
		t.Error("the pool still deletes an order with one click")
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
		`<fieldset class="pool-choice" data-pool-for="`+id+`">`,
		`<input type="radio" id="order-`+id+`-new" name="order" value="">`,
		`<input type="radio" id="order-`+id+`-`+second+`" name="order" value="`+second+`" data-ordered-by="od sąsiadów" data-amount="50" data-accepted="2026-11-30" checked>`,
		`<span class="series-name">od sąsiadów</span>`,
		`<span class="series-step-big pool-amount">50`+nbsp+`zł</span>`,
		`<span class="series-meta">przyjęto 30.11.2026</span>`,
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
	checkBody(t, preview, `list.pdf?greg=1&amp;handed=1&amp;pool=1&amp;set=1"`, `Zamówienia bez terminu`, `Przekazane poza parafię`)

	masses, _ := funeral.Masses(h.db, jan.ID)
	orders, _ := funeral.Orders(h.db, jan.ID)
	all := newFuneralListView(jan, masses, orders, nil, listOptions{amount: true, pool: true, handed: true})
	if len(all.Rows) != 3 || all.Rows[1].Note != "termin do ustalenia" || all.Rows[1].When != "" || all.Rows[2].Note != "przekazana: o. Paweł, Kraków, 2.12.2026" {
		t.Fatalf("rows = %+v", all.Rows)
	}
	if got, want := all.Summary(), "Razem: 3 Msze (1 z terminem; 1 bez terminu; 1 przekazana innym księżom) · ofiary: 350"+nbsp+"zł."; got != want {
		t.Errorf("Summary = %q, want %q", got, want)
	}
	if dated := newFuneralListView(jan, masses, orders, nil, listOptions{}); len(dated.Rows) != 1 {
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

func TestComposeGregorianFromPool(t *testing.T) {
	h := newTestHandler(t, funeralNow)
	jan := seedDeceased(t, h, "Jan Kowalski", "2026-11-28", "", funeralNow)
	id := strconv.Itoa(jan.ID)
	list := seedPool(t, h, jan,
		funeral.Order{OrderedBy: "od rodziny Bielów", Amount: 100000, AcceptedOn: "2026-12-01"},
		funeral.Order{OrderedBy: "od sąsiadów", Amount: 50000, AcceptedOn: "2026-11-30"},
		funeral.Order{OrderedBy: "od kolegów z pracy", Amount: 60000, AcceptedOn: "2026-12-02"},
		funeral.Order{OrderedBy: "od wnuków", Amount: 30000, AcceptedOn: "2026-12-02"},
	)
	a, b, c := strconv.Itoa(list[0].ID), strconv.Itoa(list[1].ID), strconv.Itoa(list[2].ID)

	window := getFunerals(t, h, "/funerals?week=2026-12-07&deceased="+id).Body.String()
	checkBody(t, window, `<button class="button-small button-compose" type="submit" name="compose" value="1">`, `Złóż gregoriankę z zaznaczonych</button>`)

	choice := getFunerals(t, h, "/funerals?week=2026-12-07&deceased="+id+"&order="+a+"&order="+b+"&order="+c+"&compose=1")
	if choice.Code != http.StatusOK {
		t.Fatalf("compose: %d", choice.Code)
	}
	checkBody(t, choice.Body.String(),
		`<div class="compose-choice" role="group" aria-label="Gregorianka z zaznaczonych">`,
		`Gregorianka z 3 zamówień · razem 2`+nbsp+`100`+nbsp+`zł</p>`,
		`<a class="compose-option" href="/?greg=`+a+`&amp;greg=`+b+`&amp;greg=`+c+`&amp;week=2026-12-07" autofocus><strong>W parafii</strong>`,
		`<a class="compose-option" href="/?gout=1&amp;greg=`+a+`&amp;greg=`+b+`&amp;greg=`+c+`&amp;week=2026-12-07"><strong>Poza parafią</strong>`,
	)

	mode := getWeek(t, h, "/?greg="+a+"&greg="+b+"&greg="+c+"&week=2026-12-07").Body.String()
	want := "/?new=1&week=2026-12-07&deceased_id=" + id + "&gregorian=1&orders=" + a + "&orders=" + b + "&orders=" + c + "&from=funerals&back=" + id
	checkBody(t, mode, `href="`+strings.ReplaceAll(want, "&", "&amp;")+`&amp;day=2026-12-07" aria-label="Dodaj intencję`)

	panel := getWeek(t, h, want).Body.String()
	checkBody(t, panel,
		`<p class="compose-title">Gregorianka z 3 zamówień z puli · razem <strong>2`+nbsp+`100`+nbsp+`zł</strong></p>`,
		`<li>od sąsiadów · 500`+nbsp+`zł</li>`,
		`<input type="hidden" name="orders" value="`+b+`">`,
		`<input type="checkbox" name="gregorian" checked>`,
		`id="ordered_by" name="ordered_by" value="od rodziny Bielów, od sąsiadów, od kolegów z pracy"`,
		`value="2100"`,
		`value="2026-11-30"`,
		`>&#43; Jan Kowalski</textarea>`,
	)
	if strings.Contains(panel, `class="pool-choice"`) {
		t.Error("the single-order pool choice is offered while composing a gregorian")
	}

	form := funeralForm(map[string]string{"deceased_id": id, "ordered_by": "od rodzin Bielów, sąsiadów i kolegów", "amount": "2100", "accepted": "2026-11-30"})
	form["orders"] = []string{a, b, c}

	notGregorian := postIntention(t, h, form)
	if notGregorian.Code != http.StatusUnprocessableEntity {
		t.Fatalf("without „Msza gregoriańska”: %d", notGregorian.Code)
	}
	checkBody(t, notGregorian.Body.String(), "Zamówienia z puli łączysz w gregoriankę")

	form.Set("gregorian", "on")
	if rec := postIntention(t, h, form); rec.Code != http.StatusSeeOther {
		t.Fatalf("save: %d: %s", rec.Code, rec.Body.String())
	}
	first := loadIntentionByID(t, h.db, 1)
	if first.SeriesID == 0 || first.Amount != 210000 || first.DeceasedID != jan.ID || first.OrderedBy != "od rodzin Bielów, sąsiadów i kolegów" {
		t.Errorf("1/30 = %+v, want a new series with 2 100 zł", first)
	}
	if left, _ := funeral.Orders(h.db, jan.ID); len(left) != 1 || left[0].OrderedBy != "od wnuków" {
		t.Errorf("pool after composing = %+v, want only „od wnuków”", left)
	}

	next := url.Values{"week": {"2026-12-07"}, "day": {"2026-12-09"}, "time": {"18:00"}, "series": {strconv.Itoa(first.SeriesID)}}
	if rec := postIntention(t, h, next); rec.Code != http.StatusSeeOther {
		t.Fatalf("2/30: %d", rec.Code)
	}

	listView := getFunerals(t, h, "/funerals?week=2026-12-07&deceased="+id).Body.String()
	checkBody(t, listView, `<tr class="is-gregorian">`, `<span class="greg-mark" aria-hidden="true">`, `Msze gregoriańskie (2/30) · 8.12 – 9.12.2026<progress class="greg-progress" value="2" max="30" aria-label="Msze gregoriańskie: 2 z 30"></progress></th><td>od rodzin Bielów, sąsiadów i kolegów</td><td class="num">2`+nbsp+`100`+nbsp+`zł</td>`, `&amp;gorders=`+strconv.Itoa(first.SeriesID)+`#z-`+id+`">Zamówienia</a>`, `>Pokaż serię</a>`)

	masses, _ := funeral.Masses(h.db, jan.ID)
	orders, _ := funeral.Orders(h.db, jan.ID)
	printed := newFuneralListView(jan, masses, orders, nil, listOptions{pool: true, amount: true})
	if len(printed.Rows) != 2 || printed.Rows[0].When != "Msze gregoriańskie" || printed.Rows[0].Note != "8.12 – 9.12.2026 · 2 z 30" {
		t.Errorf("printed rows = %+v", printed.Rows)
	}
	if got, want := printed.Summary(), "Razem: 3 Msze (2 z terminem; 1 bez terminu) · ofiary: 2"+nbsp+"400"+nbsp+"zł."; got != want {
		t.Errorf("Summary = %q, want %q", got, want)
	}
}
