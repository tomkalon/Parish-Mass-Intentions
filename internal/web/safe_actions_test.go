package web

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"go-parafia/internal/funeral"
)

func TestDeletingAPoolOrderAsksFirst(t *testing.T) {
	w := newPoolWorld(t)
	jan := w.deceased("Jan Kowalski")
	orders := w.addOrders(jan, funeral.Order{OrderedBy: "od rodziny Bielów", Amount: 10000}, funeral.Order{OrderedBy: "od sąsiadów"})
	id, first := strconv.Itoa(jan.ID), strconv.Itoa(orders[0].ID)
	window := "/?week=2026-12-07&funeral=open&deceased=" + id

	body := getWeek(t, w.h, window).Body.String()
	checkBody(t, body, `href="/?week=2026-12-07&amp;funeral=open&amp;deceased=`+id+`&amp;delorder=`+first+`#z-`+id+`" aria-label="Usuń z puli: od rodziny Bielów">Usuń…</a>`)
	if strings.Contains(body, `class="confirm-box"`) {
		t.Error("the window opens with a confirmation already showing")
	}

	ask := getWeek(t, w.h, window+"&delorder="+first).Body.String()
	checkBody(t, ask,
		`<form class="confirm-box" method="post" action="/funerals/`+id+`/orders/`+first+`/delete" role="alertdialog" aria-label="Usunąć z puli zamówienie „od rodziny Bielów” (100`+nbsp+`zł)?">`,
		`<p class="confirm-title">Usunąć z puli zamówienie „od rodziny Bielów” (100`+nbsp+`zł)?</p>`,
		`<button class="button button-danger" type="submit">Tak, usuń zamówienie</button>`,
		`<a class="button" href="/?week=2026-12-07&amp;funeral=open&amp;deceased=`+id+`#z-`+id+`" autofocus>Anuluj</a>`,
	)
	w.expectPool(jan, "od rodziny Bielów", "od sąsiadów")

	noAmount := getWeek(t, w.h, window+"&delorder="+strconv.Itoa(orders[1].ID)).Body.String()
	checkBody(t, noAmount, `<p class="confirm-title">Usunąć z puli zamówienie „od sąsiadów”?</p>`)

	w.removeOrder(jan, orders[0])
	w.check("deleted after confirming")
	w.expectPool(jan, "od sąsiadów")

	w.plan(jan, orders[1], "2026-12-08 18:00", false)
	planned := getWeek(t, w.h, window+"&delorder="+strconv.Itoa(orders[1].ID)).Body.String()
	if strings.Contains(planned, `class="confirm-box"`) {
		t.Error("a planned order can be deleted from the pool")
	}
	if rec := postRoute(t, "/funerals/{id}/orders/{order}/delete", "/funerals/"+id+"/orders/"+strconv.Itoa(orders[1].ID)+"/delete", w.h.deleteOrder, url.Values{"week": {"2026-12-07"}}); rec.Code != http.StatusConflict {
		t.Errorf("deleting a planned order directly: %d, want 409", rec.Code)
	}
	w.check("planned order untouched")

	for _, bad := range []string{"&delorder=abc", "&delorder=0", "&editorder=-3"} {
		if rec := getWeek(t, w.h, window+bad); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d, want 400", bad, rec.Code)
		}
	}
	if rec := getWeek(t, w.h, "/?week=2026-12-07&funeral=open&delorder="+first); rec.Code != http.StatusBadRequest {
		t.Errorf("delorder without a deceased: %d, want 400", rec.Code)
	}
}

func TestEditingOrders(t *testing.T) {
	w := newPoolWorld(t)
	jan := w.deceased("Jan Kowalski")
	anna := w.deceased("Anna Nowak")
	orders := w.addOrders(jan,
		funeral.Order{OrderedBy: "od sasiadow", Amount: 5000},
		funeral.Order{OrderedBy: "od kolegow", Amount: 6000},
		funeral.Order{OrderedBy: "od chóru", Amount: 4000},
	)
	w.addOrders(anna, funeral.Order{OrderedBy: "od syna", Amount: 8000})
	pool, handed, planned := orders[0], orders[1], orders[2]
	w.handOver(jan, "o. Paweł", handed)
	w.plan(jan, planned, "2026-12-08 18:00", false)
	id := strconv.Itoa(jan.ID)
	window := "/?week=2026-12-07&funeral=open&deceased=" + id
	save := func(o funeral.Order, form url.Values) int {
		form.Set("week", "2026-12-07")
		target := "/funerals/" + id + "/orders/" + strconv.Itoa(o.ID)
		return postRoute(t, "/funerals/{id}/orders/{order}", target, w.h.saveOrder, form).Code
	}

	body := getWeek(t, w.h, window).Body.String()
	checkBody(t, body,
		`<a class="link-action" href="/?week=2026-12-07&amp;funeral=open&amp;deceased=`+id+`&amp;editorder=`+strconv.Itoa(pool.ID)+`#z-`+id+`" aria-label="Edytuj zamówienie: od sasiadow">Edytuj</a>`,
		`aria-label="Edytuj zamówienie: od kolegow">Edytuj</a> <form class="inline-form" method="post" action="/funerals/`+id+`/orders/`+strconv.Itoa(handed.ID)+`/return">`,
	)
	form := getWeek(t, w.h, window+"&editorder="+strconv.Itoa(pool.ID)).Body.String()
	checkBody(t, form,
		`<form class="order-edit" method="post" action="/funerals/`+id+`/orders/`+strconv.Itoa(pool.ID)+`">`,
		`<p class="hand-title">Popraw zamówienie w puli</p>`,
		`name="ordered_by" value="od sasiadow"`, `name="amount" value="50"`, `name="accepted" value="2026-12-01"`,
	)
	if strings.Contains(form, `name="to"`) {
		t.Error("a pool order offers „Komu”")
	}
	handedForm := getWeek(t, w.h, window+"&editorder="+strconv.Itoa(handed.ID)).Body.String()
	checkBody(t, handedForm, `<p class="hand-title">Popraw zamówienie przekazane poza parafię</p>`, `name="to" value="o. Paweł"`, `name="on" value="2026-12-03"`)
	if strings.Index(handedForm, `class="order-edit"`) < strings.Index(handedForm, `Przekazane poza parafię</h3>`) {
		t.Error("the form for a handed order is not shown under „Przekazane poza parafię”")
	}
	if strings.Index(form, `class="order-edit"`) > strings.Index(form, `class="pool-form"`) {
		t.Error("the form for a pool order is not shown above the pool")
	}

	valid := url.Values{"ordered_by": {"od sąsiadów"}, "amount": {"70"}, "accepted": {"2026-11-30"}}
	invalid := []struct {
		name  string
		order funeral.Order
		field string
		value string
		want  string
	}{
		{"puste „od kogo”", pool, "ordered_by", "  ", "Wpisz, od kogo jest zamówienie."},
		{"za długie „od kogo”", pool, "ordered_by", strings.Repeat("a", 201), "Maksymalnie 200 znaków."},
		{"kwota literami", pool, "amount", "sto", "Wpisz kwotę cyframi"},
		{"brak daty przyjęcia", pool, "accepted", "", "Podaj datę przyjęcia (RRRR-MM-DD)."},
		{"data przyjęcia z przyszłości", pool, "accepted", "2026-12-24", "Data przyjęcia nie może być późniejsza niż dzisiaj."},
		{"przekazane bez „komu”", handed, "to", "", "Wpisz, komu przekazano Msze."},
		{"przekazane jutro", handed, "on", "2026-12-04", "Data przekazania nie może być późniejsza niż dzisiaj."},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			form := url.Values{}
			for k, v := range valid {
				form[k] = v
			}
			if tc.order.ID == handed.ID {
				form.Set("to", "o. Paweł")
				form.Set("on", "2026-12-02")
			}
			form.Set(tc.field, tc.value)
			rec := postRoute(t, "/funerals/{id}/orders/{order}", "/funerals/"+id+"/orders/"+strconv.Itoa(tc.order.ID), w.h.saveOrder, inWeek(form))
			if rec.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status %d, want 422", rec.Code)
			}
			checkBody(t, rec.Body.String(), tc.want, `<form class="order-edit"`)
			if tc.field != "ordered_by" {
				checkBody(t, rec.Body.String(), `name="ordered_by" value="od sąsiadów"`)
			}
			if got := w.order(tc.order.ID); got.OrderedBy != tc.order.OrderedBy || got.Amount != tc.order.Amount {
				t.Errorf("a refused edit changed the order: %+v", got)
			}
		})
	}

	if code := save(pool, url.Values{"ordered_by": {" od sąsiadów "}, "amount": {"70 zł"}, "accepted": {"2026-11-30"}}); code != http.StatusSeeOther {
		t.Fatalf("saving the pool order: %d", code)
	}
	if got := w.order(pool.ID); got.OrderedBy != "od sąsiadów" || got.Amount != 7000 || got.AcceptedOn != "2026-11-30" || !got.InPool() {
		t.Errorf("pool order after editing = %+v", got)
	}
	w.total += 2000
	if code := save(handed, url.Values{"ordered_by": {"od kolegów"}, "amount": {"60"}, "accepted": {"2026-12-01"}, "to": {"o. Paweł, Kraków"}, "on": {"2026-12-02"}}); code != http.StatusSeeOther {
		t.Fatalf("saving the handed order: %d", code)
	}
	if got := w.order(handed.ID); got.OrderedBy != "od kolegów" || got.HandedTo != "o. Paweł, Kraków" || got.HandedOn != "2026-12-02" {
		t.Errorf("handed order after editing = %+v", got)
	}
	w.check("edited")

	if code := save(planned, url.Values{"ordered_by": {"x"}, "amount": {"1"}, "accepted": {"2026-12-01"}}); code != http.StatusConflict {
		t.Errorf("editing a planned order: %d, want 409", code)
	}
	annaOrder, _ := funeral.Orders(w.h.db, anna.ID)
	if code := save(annaOrder[0], url.Values{"ordered_by": {"x"}, "amount": {"1"}, "accepted": {"2026-12-01"}}); code != http.StatusConflict {
		t.Errorf("editing another deceased's order through Jan: %d, want 409", code)
	}
	w.check("refused edits")
}

func inWeek(form url.Values) url.Values {
	form.Set("week", "2026-12-07")
	return form
}

func TestCorrectedMassGoesBackToThePoolCorrected(t *testing.T) {
	w := newPoolWorld(t)
	jan := w.deceased("Jan Kowalski")
	orders := w.addOrders(jan, funeral.Order{OrderedBy: "od sasiadow", Amount: 5000})
	mass := w.plan(jan, orders[0], "2026-12-08 18:00", false)

	edit := url.Values{"week": {"2026-12-07"}, "day": {"2026-12-08"}, "time": {"18:00"}, "content": {"+ Jan Kowalski"}, "ordered_by": {"od sąsiadów z bloku"}, "amount": {"80"}, "accepted": {"2026-11-29"}}
	if rec := postRoute(t, "/intentions/{id}", "/intentions/"+strconv.Itoa(mass.ID), w.h.update, edit); rec.Code != http.StatusSeeOther {
		t.Fatalf("correcting the Mass: %d: %s", rec.Code, rec.Body.String())
	}
	batch := w.deleteMass(mass.ID)
	got := w.order(orders[0].ID)
	if got.OrderedBy != "od sąsiadów z bloku" || got.Amount != 8000 || got.AcceptedOn != "2026-11-29" || !got.InPool() {
		t.Fatalf("order back in the pool = %+v, want the corrected details", got)
	}
	w.total = 8000
	w.check("corrected order back")

	if code := w.undo(batch); code != http.StatusSeeOther {
		t.Fatalf("undo: %d", code)
	}
	if restored := loadIntentionByID(t, w.h.db, mass.ID); restored.Amount != 8000 || restored.OrderedBy != "od sąsiadów z bloku" {
		t.Errorf("restored Mass = %+v", restored)
	}
	w.check("undone")
}

func TestDeletingAnEmptyDeceasedAsksFirst(t *testing.T) {
	h := newTestHandler(t, funeralNow)
	empty := seedDeceased(t, h, "Jan Kowalski", "2026-11-28", "", funeralNow)
	busy := seedDeceased(t, h, "Anna Nowak", "2026-11-28", "", funeralNow)
	seedFuneralMass(t, h, busy, "2026-12-08 18:00", "od syna", 0)
	id := strconv.Itoa(empty.ID)

	list := getWeek(t, h, "/?week=2026-12-07&funeral=open").Body.String()
	checkBody(t, list, `<a class="button-small is-danger" href="/?week=2026-12-07&amp;funeral=open&amp;deceased=`+id+`&amp;deldeceased=1#z-`+id+`">Usuń…</a>`)
	if strings.Contains(list, `action="/funerals/`+id+`/delete"`) {
		t.Error("the deceased can still be deleted with one click")
	}

	ask := getWeek(t, h, "/?week=2026-12-07&funeral=open&deceased="+id+"&deldeceased=1").Body.String()
	checkBody(t, ask,
		`<form class="confirm-box" method="post" action="/funerals/`+id+`/delete"`,
		`<p class="confirm-title">Usunąć zmarłego „Jan Kowalski” z listy?</p>`,
		`tego nie da się cofnąć.`,
		`<button class="button button-danger" type="submit">Tak, usuń zmarłego</button>`,
	)
	if _, err := funeral.Find(h.db, empty.ID); err != nil {
		t.Fatalf("showing the question deleted the deceased: %v", err)
	}

	busyAsk := getWeek(t, h, "/?week=2026-12-07&funeral=open&deceased="+strconv.Itoa(busy.ID)+"&deldeceased=1").Body.String()
	if strings.Contains(busyAsk, `class="confirm-box"`) {
		t.Error("a deceased with Masses is offered for deletion")
	}

	if rec := postRoute(t, "/funerals/{id}/delete", "/funerals/"+id+"/delete", h.deleteDeceased, url.Values{"week": {"2026-12-07"}}); rec.Code != http.StatusSeeOther {
		t.Fatalf("deleting after confirming: %d", rec.Code)
	}
	if _, err := funeral.Find(h.db, empty.ID); err == nil {
		t.Error("the deceased is still there")
	}
}

func TestPanelAsksBeforeDiscardingChanges(t *testing.T) {
	h := newTestHandler(t, fixedNow)
	seedIntention(t, h.db, "2026-11-02 18:00", false, "O zdrowie dla Anny")

	for _, target := range []string{"/?week=2026-11-02&new=1", "/?week=2026-11-02&edit=1"} {
		body := getWeek(t, h, target).Body.String()
		checkBody(t, body,
			`<div class="dialog-backdrop" data-discard-confirm hidden>`,
			`<h2 class="dialog-title" id="discard-title">Odrzucić zmiany?</h2>`,
			`<button class="button button-primary" type="button" data-discard-keep>Wróć do edycji</button>`,
			`<button class="button button-danger" type="button" data-discard-go>Odrzuć zmiany</button>`,
			`aria-label="Zamknij" data-close data-discard><svg class="close-icon"`,
			`data-discard>Anuluj</a>`,
		)
		if strings.Contains(body, "data-restored") {
			t.Errorf("%s: a fresh panel is marked as a restored draft", target)
		}
	}

	week := getWeek(t, h, "/?week=2026-11-02").Body.String()
	if strings.Contains(week, "data-discard-confirm") {
		t.Error("the week without a panel carries the discard question")
	}
}

func TestFuneralListsAreNumbered(t *testing.T) {
	w := newPoolWorld(t)
	jan := w.deceased("Jan Kowalski")
	orders := w.addOrders(jan,
		funeral.Order{OrderedBy: "od rodziny Bielów", Amount: 10000},
		funeral.Order{OrderedBy: "od sąsiadów", Amount: 5000},
		funeral.Order{OrderedBy: "od kolegów", Amount: 6000},
		funeral.Order{OrderedBy: "od chóru"},
		funeral.Order{OrderedBy: "od wnuków"},
	)
	w.plan(jan, orders[0], "2026-12-08 18:00", false)
	first := w.compose(jan, orders[1:3], "2026-12-09 07:00")
	w.extend(first.SeriesID, "2026-12-10 07:00")
	w.handOver(jan, "o. Paweł", orders[4])
	id := strconv.Itoa(jan.ID)

	body := getWeek(t, w.h, "/?week=2026-12-07&funeral=open&deceased="+id).Body.String()
	masses := body[strings.Index(body, `class="payments-table funeral-masses"`):strings.Index(body, `class="funeral-pool"`)]
	if got := strings.Count(masses, `<td class="num list-nr">`); got != 2 {
		t.Errorf("numbered Mass rows = %d, want 2 (one Mass and one gregorian)", got)
	}
	checkBody(t, masses, `<td class="num list-nr">1.</td>`, `<td class="num list-nr">2.</td>`)
	checkBody(t, body,
		`aria-label="Zaznacz: od chóru"></td><td class="num list-nr">1.</td><th scope="row">od chóru</th>`,
		`<tr><td class="num list-nr">1.</td><th scope="row">od wnuków</th>`,
	)

	quick := getWeek(t, w.h, "/?week=2026-12-07&funeral=open&deceased="+id+"&add=1").Body.String()
	for n := 1; n <= 5; n++ {
		num := strconv.Itoa(n)
		checkBody(t, quick, `<td class="orders-nr">`+num+`.</td>`, `aria-label="Od kogo, wiersz `+num+`"`, `aria-label="Ofiara, wiersz `+num+`"`)
	}
	checkBody(t, quick, `<p class="orders-count" data-orders-count aria-live="polite">Nie wpisano jeszcze żadnego zamówienia.</p>`)
	if strings.Contains(quick, "wiersz 0") {
		t.Error("rows are counted from 0")
	}

	rows := url.Values{"week": {"2026-12-07"}, "accepted": {"2026-12-02"}}
	for i := range 7 {
		by := "od rodziny " + strconv.Itoa(i+1)
		if i == 3 {
			by = ""
		}
		rows.Add("ordered_by", by)
		rows.Add("amount", "")
	}
	rows.Set("accepted", "2026-12-24")
	rec := postRoute(t, "/funerals/{id}/orders", "/funerals/"+id+"/orders", w.h.addOrders, rows)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("future date: %d, want 422", rec.Code)
	}
	again := rec.Body.String()
	checkBody(t, again, `<td class="orders-nr">7.</td>`, `>Wpisano 6 zamówień.</p>`)
	if strings.Contains(again, `<td class="orders-nr">8.</td>`) {
		t.Error("the re-shown table grew past the rows that were sent")
	}
}
