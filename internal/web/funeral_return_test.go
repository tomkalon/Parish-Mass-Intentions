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

func composeFromPool(t *testing.T, h *handler, d funeral.Deceased) ([]funeral.Order, intentions.Intention) {
	t.Helper()

	list := seedPool(t, h, d,
		funeral.Order{OrderedBy: "od rodziny Bielów", Amount: 10000, AcceptedOn: "2026-12-01"},
		funeral.Order{OrderedBy: "od sąsiadów", Amount: 5000, AcceptedOn: "2026-11-30"},
		funeral.Order{OrderedBy: "od kolegów", Amount: 6000, AcceptedOn: "2026-12-02"},
	)
	form := funeralForm(map[string]string{"deceased_id": strconv.Itoa(d.ID), "ordered_by": "od Bielów, sąsiadów i kolegów", "amount": "210", "accepted": "2026-11-30", "gregorian": "on"})
	form["orders"] = []string{strconv.Itoa(list[0].ID), strconv.Itoa(list[1].ID), strconv.Itoa(list[2].ID)}
	if rec := postIntention(t, h, form); rec.Code != http.StatusSeeOther {
		t.Fatalf("compose: %d: %s", rec.Code, rec.Body.String())
	}
	first := loadIntentionByID(t, h.db, 1)
	next := url.Values{"week": {"2026-12-07"}, "day": {"2026-12-09"}, "time": {"18:00"}, "series": {strconv.Itoa(first.SeriesID)}}
	if rec := postIntention(t, h, next); rec.Code != http.StatusSeeOther {
		t.Fatalf("2/30: %d", rec.Code)
	}
	if pool, _ := funeral.Orders(h.db, d.ID); len(pool) != 0 {
		t.Fatalf("pool after composing = %+v, want empty", pool)
	}

	return list, first
}

func TestDeletingAComposedGregorianReturnsItsOrders(t *testing.T) {
	h := newTestHandler(t, funeralNow)
	jan := seedDeceased(t, h, "Jan Kowalski", "2026-11-28", "", funeralNow)
	list, first := composeFromPool(t, h, jan)
	firstID := strconv.Itoa(first.ID)

	only := getWeek(t, h, "/?week=2026-12-07&delete="+firstID).Body.String()
	if strings.Contains(only, "dialog-pool") {
		t.Error("deleting only 1/30 of a longer series promises to return the orders")
	}
	all := getWeek(t, h, "/?week=2026-12-07&delete="+firstID+"&all=1").Body.String()
	checkBody(t, all, `<p class="hint dialog-pool">3 zamówienia z puli (razem 210`+nbsp+`zł) wrócą do puli bez terminu – każde osobno, z kwotą i „od kogo”.</p>`)

	rec := postRoute(t, "/series/{id}/delete", "/series/"+strconv.Itoa(first.SeriesID)+"/delete", h.deleteSeries, url.Values{"week": {"2026-12-07"}})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("delete series: %d", rec.Code)
	}
	pool, _ := funeral.Orders(h.db, jan.ID)
	if len(pool) != 3 || pool[1].OrderedBy != "od sąsiadów" || pool[1].Amount != 5000 || pool[1].AcceptedOn != "2026-11-30" || !pool[2].InPool() {
		t.Fatalf("pool after deleting the series = %+v, want the three orders as they were", pool)
	}
	week := getWeek(t, h, rec.Header().Get("Location")).Body.String()
	checkBody(t, week, "3 zamówienia wróciły do puli bez terminu.")

	batch := strconv.FormatInt(deletedBatch(t, rec.Header().Get("Location")), 10)
	if rec := postRoute(t, "/trash/{batch}/restore", "/trash/"+batch+"/restore", h.restoreTrash, url.Values{}); rec.Code != http.StatusSeeOther {
		t.Fatalf("undo: %d: %s", rec.Code, rec.Body.String())
	}
	if pool, _ := funeral.Orders(h.db, jan.ID); len(pool) != 0 {
		t.Errorf("pool after undo = %+v, want the orders back in the series", pool)
	}
	restored := loadIntentionByID(t, h.db, first.ID)
	if orders, _ := funeral.PlannedOrders(h.db, restored); len(orders) != len(list) {
		t.Errorf("orders of the restored series = %+v", orders)
	}
}

func TestStoppingAComposedGregorianBeforeItStartsReturnsItsOrders(t *testing.T) {
	h := newTestHandler(t, funeralNow)
	jan := seedDeceased(t, h, "Jan Kowalski", "2026-11-28", "", funeralNow)
	_, first := composeFromPool(t, h, jan)

	rec := postRoute(t, "/series/{id}/stop", "/series/"+strconv.Itoa(first.SeriesID)+"/stop", h.stopSeries, url.Values{"week": {"2026-12-07"}, "future": {"delete"}})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("stop: %d", rec.Code)
	}
	if pool, _ := funeral.Orders(h.db, jan.ID); len(pool) != 3 {
		t.Errorf("pool after stopping before the first Mass = %+v, want all three orders", pool)
	}
}

func TestStoppingAStartedComposedGregorianKeepsItsOrders(t *testing.T) {
	h := newTestHandler(t, funeralNow)
	jan := seedDeceased(t, h, "Jan Kowalski", "2026-11-28", "", funeralNow)
	_, first := composeFromPool(t, h, jan)

	h.now = func() time.Time { return funeralNow.AddDate(0, 0, 5).Add(12 * time.Hour) }
	rec := postRoute(t, "/series/{id}/stop", "/series/"+strconv.Itoa(first.SeriesID)+"/stop", h.stopSeries, url.Values{"week": {"2026-12-07"}, "future": {"delete"}})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("stop: %d", rec.Code)
	}
	if pool, _ := funeral.Orders(h.db, jan.ID); len(pool) != 0 {
		t.Errorf("pool after stopping a started series = %+v, want the orders kept with the series", pool)
	}
}

func TestDeletingAPlannedOrderReturnsItToThePool(t *testing.T) {
	h := newTestHandler(t, funeralNow)
	jan := seedDeceased(t, h, "Jan Kowalski", "2026-11-28", "", funeralNow)
	id := strconv.Itoa(jan.ID)
	list := seedPool(t, h, jan, funeral.Order{OrderedBy: "od sąsiadów", Amount: 5000, AcceptedOn: "2026-11-30"})
	order := strconv.Itoa(list[0].ID)
	plan := funeralForm(map[string]string{"deceased_id": id, "order": order, "ordered_by": "od sąsiadów", "amount": "50", "accepted": "2026-11-30"})
	if rec := postIntention(t, h, plan); rec.Code != http.StatusSeeOther {
		t.Fatalf("plan: %d", rec.Code)
	}

	stale := getWeek(t, h, "/?week=2026-12-07&funeral=open&deceased="+id+"&undo=delete&u="+order).Body.String()
	if strings.Contains(stale, "Usunięto z puli zamówienie") {
		t.Error("an old „Cofnij” link offers to put a planned order back into the pool")
	}

	edit := getWeek(t, h, "/?week=2026-12-07&edit=1").Body.String()
	checkBody(t, edit, `name="funeral" id="funeral-box" checked disabled>`, "Ta Msza powstała z zamówienia z puli")
	unlink := url.Values{"week": {"2026-12-07"}, "day": {"2026-12-08"}, "time": {"18:00"}, "content": {"+ Jan Kowalski"}, "ordered_by": {"od sąsiadów z bloku"}, "amount": {"50"}, "accepted": {"2026-11-30"}}
	if rec := postRoute(t, "/intentions/{id}", "/intentions/1", h.update, unlink); rec.Code != http.StatusSeeOther {
		t.Fatalf("edit: %d: %s", rec.Code, rec.Body.String())
	}
	if saved := loadIntentionByID(t, h.db, 1); saved.DeceasedID != jan.ID || saved.OrderedBy != "od sąsiadów z bloku" {
		t.Errorf("after editing without the funeral box: %+v, want still linked to the deceased", saved)
	}

	dialog := getWeek(t, h, "/?week=2026-12-07&delete=1").Body.String()
	checkBody(t, dialog, `<p class="hint dialog-pool">Zamówienie „od sąsiadów” (50`+nbsp+`zł) wróci do puli bez terminu`)

	rec := postRoute(t, "/intentions/{id}/delete", "/intentions/1/delete", h.delete, url.Values{})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("delete: %d", rec.Code)
	}
	if pool, _ := funeral.Orders(h.db, jan.ID); len(pool) != 1 || !pool[0].InPool() {
		t.Fatalf("pool after deleting the Mass = %+v, want the order back", pool)
	}
	checkBody(t, getWeek(t, h, rec.Header().Get("Location")).Body.String(), "Zamówienie wróciło do puli bez terminu.")

	plan.Set("day", "2026-12-10")
	if rec := postIntention(t, h, plan); rec.Code != http.StatusSeeOther {
		t.Fatalf("plan again: %d", rec.Code)
	}
	batch := strconv.FormatInt(deletedBatch(t, rec.Header().Get("Location")), 10)
	conflict := postRoute(t, "/trash/{batch}/restore", "/trash/"+batch+"/restore", h.restoreTrash, url.Values{})
	if conflict.Code != http.StatusConflict {
		t.Fatalf("restoring a Mass whose order was planned again: %d, want 409", conflict.Code)
	}
	if masses, _ := funeral.Masses(h.db, jan.ID); len(masses) != 1 {
		t.Errorf("Masses after the refused restore = %d, want 1", len(masses))
	}
}

func TestDeceasedWithMassesInTheTrashCannotBeDeleted(t *testing.T) {
	h := newTestHandler(t, funeralNow)
	jan := seedDeceased(t, h, "Jan Kowalski", "2026-11-28", "", funeralNow)
	seedFuneralMass(t, h, jan, "2026-12-08 18:00", "od rodziny", 0)
	if rec := postRoute(t, "/intentions/{id}/delete", "/intentions/1/delete", h.delete, url.Values{}); rec.Code != http.StatusSeeOther {
		t.Fatalf("delete: %d", rec.Code)
	}

	id := strconv.Itoa(jan.ID)
	rec := postRoute(t, "/funerals/{id}/delete", "/funerals/"+id+"/delete", h.deleteDeceased, url.Values{"week": {"2026-12-07"}})
	if rec.Code != http.StatusConflict {
		t.Fatalf("deleting a deceased with Masses in the trash: %d, want 409", rec.Code)
	}
	if _, err := funeral.Find(h.db, jan.ID); err != nil {
		t.Errorf("deceased gone: %v", err)
	}
}
