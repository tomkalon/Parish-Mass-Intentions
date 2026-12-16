package web

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"go-parafia/internal/funeral"
	"go-parafia/internal/intentions"
)

func TestSeveralGregoriansFromOnePool(t *testing.T) {
	h := newTestHandler(t, funeralNow)
	jan := seedDeceased(t, h, "Jan Kowalski", "2026-11-28", "", funeralNow)
	id := strconv.Itoa(jan.ID)
	o := seedPool(t, h, jan,
		funeral.Order{OrderedBy: "od rodziny", Amount: 100000},
		funeral.Order{OrderedBy: "od sąsiadów", Amount: 50000},
		funeral.Order{OrderedBy: "od chóru", Amount: 20000},
		funeral.Order{OrderedBy: "od wnuków", Amount: 30000},
		funeral.Order{OrderedBy: "od kolegów", Amount: 10000},
		funeral.Order{OrderedBy: "od Róży", Amount: 5000},
	)
	seedPlaceholder(t, h.db, "2026-12-08 18:00")
	seedPlaceholder(t, h.db, "2026-12-09 18:00")

	start := func(day, clock string, outside bool, orders ...funeral.Order) intentions.Intention {
		t.Helper()
		rec := postStart(t, h, jan, startForm(day, clock, outside, orders...))
		if rec.Code != http.StatusSeeOther {
			t.Fatalf("start on %s %s: %d %s", day, clock, rec.Code, rec.Body.String())
		}
		at, err := time.ParseInLocation(intentions.MassAtLayout, day+" "+clock, intentions.TimeZone)
		if err != nil {
			t.Fatal(err)
		}
		var first intentions.Intention
		if err := h.db.Where("mass_at = ? AND is_gregorian = ?", at, true).First(&first).Error; err != nil {
			t.Fatal(err)
		}
		return first
	}
	a := start("2026-12-08", "18:00", false, o[0], o[1], o[2])
	b := start("2026-12-08", "07:00", true, o[3], o[4])
	c := start("2026-12-09", "18:00", false, o[5])

	if a.SeriesID == b.SeriesID || b.SeriesID == c.SeriesID || a.SeriesID == c.SeriesID {
		t.Fatalf("series ids %d %d %d, want three different series", a.SeriesID, b.SeriesID, c.SeriesID)
	}
	check := func(label string, first intentions.Intention, amount intentions.Grosze, by string, orders ...funeral.Order) {
		t.Helper()
		mass := loadIntentionByID(t, h.db, first.ID)
		if mass.Amount != amount || mass.OrderedBy != by {
			t.Errorf("%s: 1/30 = %d gr, %q; want %d gr, %q", label, mass.Amount, mass.OrderedBy, amount, by)
		}
		in, _ := funeral.SeriesOrders(h.db, jan.ID, first.SeriesID)
		if len(in) != len(orders) {
			t.Fatalf("%s: %d orders, want %d", label, len(in), len(orders))
		}
		for i := range orders {
			if in[i].ID != orders[i].ID {
				t.Errorf("%s: order %d = %d, want %d", label, i, in[i].ID, orders[i].ID)
			}
		}
	}
	check("A", a, 170000, "od rodziny, od sąsiadów, od chóru", o[0], o[1], o[2])
	check("B", b, 40000, "od wnuków, od kolegów", o[3], o[4])
	check("C", c, 5000, "od Róży", o[5])
	if pool, _ := funeral.Orders(h.db, jan.ID); len(pool) != 0 {
		t.Errorf("pool after three gregorians = %d orders", len(pool))
	}

	list := getFunerals(t, h, "/funerals?week=2026-12-07&deceased="+id).Body.String()
	checkBody(t, list, `<span class="chip is-gregorian">`, `3 gregorianki</span>`)
	if got := strings.Count(list, `<tr class="is-gregorian">`); got != 3 {
		t.Errorf("gregorian rows = %d, want 3", got)
	}
	for _, sid := range []int{a.SeriesID, b.SeriesID, c.SeriesID} {
		checkBody(t, list, `&amp;gorders=`+strconv.Itoa(sid)+`#z-`+id+`">Zamówienia</a>`)
	}

	extra := seedPool(t, h, jan, funeral.Order{OrderedBy: "od sołectwa", Amount: 10000}, funeral.Order{OrderedBy: "od OSP", Amount: 10000})
	single, normal := extra[len(extra)-2], extra[len(extra)-1]
	seedPlaceholder(t, h.db, "2026-12-10 18:00")
	placed := postRoute(t, "/funerals/{id}/orders/{order}/place", "/funerals/"+id+"/orders/"+strconv.Itoa(normal.ID)+"/place", h.placeOrder, url.Values{"week": {"2026-12-07"}, "day": {"2026-12-10"}, "time": {"18:00"}})
	if placed.Code != http.StatusSeeOther {
		t.Fatalf("planning „od OSP” as a normal Mass: %d", placed.Code)
	}
	form := getFunerals(t, h, "/funerals?week=2026-12-07&deceased="+id+"&gorders="+strconv.Itoa(b.SeriesID)).Body.String()
	for _, mine := range []funeral.Order{o[3], o[4]} {
		checkBody(t, form, `<input type="checkbox" name="order" value="`+strconv.Itoa(mine.ID)+`" checked>`)
	}
	checkBody(t, form, `<input type="checkbox" name="order" value="`+strconv.Itoa(single.ID)+`"> od sołectwa`)
	for _, taken := range []funeral.Order{o[0], o[1], o[2], o[5], normal} {
		if strings.Contains(form, `name="order" value="`+strconv.Itoa(taken.ID)+`"`) {
			t.Errorf("B's orders form offers „%s”, which is already in another gregorian or a planned Mass", taken.OrderedBy)
		}
	}
	if code := postRoute(t, "/funerals/{id}/series/{series}/orders", "/funerals/"+id+"/series/"+strconv.Itoa(b.SeriesID)+"/orders", h.saveSeriesOrders, url.Values{"week": {"2026-12-07"}, "order": {strconv.Itoa(o[3].ID), strconv.Itoa(o[4].ID), strconv.Itoa(normal.ID)}}).Code; code != http.StatusConflict {
		t.Errorf("taking an order planned as a normal Mass into B: %d, want 409", code)
	}

	saveOrders := func(seriesID int, orders ...funeral.Order) int {
		t.Helper()
		values := url.Values{"week": {"2026-12-07"}}
		for _, order := range orders {
			values.Add("order", strconv.Itoa(order.ID))
		}
		target := "/funerals/" + id + "/series/" + strconv.Itoa(seriesID) + "/orders"
		return postRoute(t, "/funerals/{id}/series/{series}/orders", target, h.saveSeriesOrders, values).Code
	}
	if code := saveOrders(b.SeriesID, o[3], o[4], o[0]); code != http.StatusConflict {
		t.Errorf("taking A's order into B: %d, want 409", code)
	}
	check("A after a refused move", a, 170000, "od rodziny, od sąsiadów, od chóru", o[0], o[1], o[2])

	if code := saveOrders(a.SeriesID, o[0], o[1]); code != http.StatusSeeOther {
		t.Fatalf("releasing „od chóru” from A: %d", code)
	}
	if code := saveOrders(c.SeriesID, o[2], o[5]); code != http.StatusSeeOther {
		t.Fatalf("adding „od chóru” to C: %d", code)
	}
	check("A after the move", a, 150000, "od rodziny, od sąsiadów", o[0], o[1])
	check("C after the move", c, 25000, "od chóru, od Róży", o[2], o[5])

	deleted := postRoute(t, "/series/{id}/delete", "/series/"+strconv.Itoa(b.SeriesID)+"/delete", h.deleteSeries, url.Values{"week": {"2026-12-07"}})
	if deleted.Code != http.StatusSeeOther {
		t.Fatalf("deleting B: %d %s", deleted.Code, deleted.Body.String())
	}
	pool, _ := funeral.Orders(h.db, jan.ID)
	if len(pool) != 3 || pool[0].ID != o[3].ID || pool[1].ID != o[4].ID || pool[2].ID != single.ID {
		t.Fatalf("pool after deleting B = %+v, want B's orders and „od sołectwa”", pool)
	}
	check("A after deleting B", a, 150000, "od rodziny, od sąsiadów", o[0], o[1])
	check("C after deleting B", c, 25000, "od chóru, od Róży", o[2], o[5])
	checkBody(t, getFunerals(t, h, "/funerals?week=2026-12-07&deceased="+id).Body.String(), `2 gregorianki</span>`, `<span class="chip is-pool">3 bez terminu</span>`)

	batch := deleted.Header().Get("Location")
	batch = batch[strings.Index(batch, "deleted=")+len("deleted="):]
	if rec := postRoute(t, "/trash/{batch}/restore", "/trash/"+batch+"/restore", h.restoreTrash, url.Values{}); rec.Code != http.StatusSeeOther {
		t.Fatalf("undo: %d %s", rec.Code, rec.Body.String())
	}
	if pool, _ := funeral.Orders(h.db, jan.ID); len(pool) != 1 || pool[0].ID != single.ID {
		t.Errorf("after „Cofnij” the pool = %+v, want only „od sołectwa”", pool)
	}
	checkBody(t, getFunerals(t, h, "/funerals?week=2026-12-07&deceased="+id).Body.String(), `3 gregorianki</span>`)
}
