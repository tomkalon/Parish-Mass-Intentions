package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"go-parafia/internal/funeral"
	"go-parafia/internal/gregorian"
	"go-parafia/internal/intentions"
	"go-parafia/internal/website"
)

func withoutFragment(target string) string {
	page, _, _ := strings.Cut(target, "#")

	return page
}

func poolForm(day, clock string) url.Values {
	return url.Values{"week": {"2026-12-07"}, "day": {day}, "time": {clock}, "content": {"+ Jan Kowalski"}, "accepted": {"2026-12-01"}}
}

func TestCopyOfAPoolMassHasNoOfferingButKeepsTheDeceased(t *testing.T) {
	w := newPoolWorld(t)
	jan := w.deceased("Jan Kowalski")
	order := w.addOrders(jan, funeral.Order{OrderedBy: "od sąsiadów", Amount: 10000})[0]
	mass := w.plan(jan, order, "2026-12-08 18:00", false)

	panel := getWeek(t, w.h, "/?week=2026-12-07&edit="+strconv.Itoa(mass.ID)).Body.String()
	checkBody(t, panel, `<input type="hidden" name="funeral" value="on">`, `<input type="hidden" name="deceased_id" value="`+strconv.Itoa(jan.ID)+`">`)

	form := poolForm("2026-12-09", "18:00")
	form.Set("funeral", "on")
	form.Set("deceased_id", strconv.Itoa(jan.ID))
	form.Set("ordered_by", "od sąsiadów")
	form.Set("amount", "100")
	form.Set("copy", "1")
	if rec := postIntention(t, w.h, form); rec.Code != http.StatusSeeOther {
		t.Fatalf("copy: %d", rec.Code)
	}
	if got := w.lastIntention(); got.ID == mass.ID || got.Amount != 0 || got.DeceasedID != jan.ID || got.OrderedBy != "" {
		t.Errorf("copy = %+v, want Jan's Mass without an offering", got)
	}
	w.check("copied")
}

func TestReusedFormTokenSavesOtherData(t *testing.T) {
	w := newPoolWorld(t)
	jan := w.deceased("Jan Kowalski")
	count := func() int64 {
		var n int64
		w.h.db.Model(&intentions.Intention{}).Count(&n)
		return n
	}

	form := poolForm("2026-12-08", "18:00")
	form.Set("draft_token", "t1")
	postIntention(t, w.h, form)
	postIntention(t, w.h, form)
	if n := count(); n != 1 {
		t.Fatalf("a double click saved %d intentions, want 1", n)
	}
	form.Set("content", "Dziękczynna")
	postIntention(t, w.h, form)
	if n := count(); n != 2 {
		t.Errorf("another intention from the same form: %d saved, want 2", n)
	}

	id := strconv.Itoa(jan.ID)
	orders := url.Values{"week": {"2026-12-07"}, "accepted": {"2026-12-02"}, "form_token": {"t2"}, "ordered_by": {"od rodziny"}, "amount": {"10"}}
	add := func() { postRoute(t, "/funerals/{id}/orders", "/funerals/"+id+"/orders", w.h.addOrders, orders) }
	add()
	add()
	orders.Set("ordered_by", "od chóru")
	add()
	if list, _ := funeral.Orders(w.h.db, jan.ID); len(list) != 2 {
		t.Errorf("orders = %d, want 2", len(list))
	}
}

func TestSeriesOrdersKeepATypedPayer(t *testing.T) {
	w := newPoolWorld(t)
	jan := w.deceased("Jan Kowalski")
	series, err := gregorian.Create(w.h.db, "+ Jan Kowalski", false)
	if err != nil {
		t.Fatal(err)
	}
	first := newIntention(t, 0, "2026-12-08 18:00", false, "+ Jan Kowalski")
	first.SeriesID, first.IsGregorian, first.DeceasedID, first.Amount, first.OrderedBy = series.ID, true, jan.ID, 150000, "od żony, od dzieci"
	if err := w.h.db.Create(&first).Error; err != nil {
		t.Fatal(err)
	}
	order := w.addOrders(jan, funeral.Order{OrderedBy: "od sąsiadów", Amount: 5000})[0]
	target := "/funerals/" + strconv.Itoa(jan.ID) + "/series/" + strconv.Itoa(series.ID) + "/orders"

	for _, step := range []struct {
		orders []string
		by     string
		amount intentions.Grosze
	}{
		{[]string{strconv.Itoa(order.ID)}, "od żony, od dzieci, od sąsiadów", 155000},
		{nil, "od żony, od dzieci", 150000},
	} {
		rec := postRoute(t, "/funerals/{id}/series/{series}/orders", target, w.h.saveSeriesOrders, url.Values{"week": {"2026-12-07"}, "order": step.orders})
		if got := loadIntentionByID(t, w.h.db, first.ID); rec.Code != http.StatusSeeOther || got.OrderedBy != step.by || got.Amount != step.amount {
			t.Errorf("orders %v: %d, %q %d, want %q %d", step.orders, rec.Code, got.OrderedBy, got.Amount, step.by, step.amount)
		}
	}
}

func TestPlanningReopensAnArchivedList(t *testing.T) {
	for _, greg := range []bool{false, true} {
		w := newPoolWorld(t)
		jan := w.deceased("Jan Kowalski")
		order := w.addOrders(jan, funeral.Order{OrderedBy: "od sąsiadów", Amount: 5000})[0]
		if err := funeral.Archive(w.h.db, jan.ID, w.now); err != nil {
			t.Fatal(err)
		}

		code := 0
		if greg {
			code = postStart(t, w.h, jan, startForm("2026-12-08", "18:00", false, order)).Code
		} else {
			code = w.place(jan, order, "2026-12-08 18:00").StatusCode
		}
		list, err := funeral.Load(w.h.db, jan.ID, w.now)
		if err != nil || code != http.StatusSeeOther || list.Status != funeral.StatusOpen {
			t.Errorf("gregorian %v: %d, status %v, %v; want an open list", greg, code, list.Status, err)
		}
	}
}

func TestFillingAnEmptyMassOffersNoUndo(t *testing.T) {
	h := newTestHandler(t, funeralNow)
	id := seedPlaceholder(t, h.db, "2026-12-08 18:00")
	rec := postEdit(t, h, id, poolForm("2026-12-08", "18:00"))
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("filling: %d", rec.Code)
	}
	if strings.Contains(getWeek(t, h, withoutFragment(rec.Header().Get("Location"))).Body.String(), "Cofnij zmianę") {
		t.Error("undo offered, although an empty Mass cannot be posted back")
	}
}

func TestStaleHandoverUndoLeavesAPlannedOrder(t *testing.T) {
	w := newPoolWorld(t)
	jan := w.deceased("Jan Kowalski")
	order := w.addOrders(jan, funeral.Order{OrderedBy: "od sąsiadów", Amount: 5000})[0]
	w.handOver(jan, "o. Paweł", order)
	id, orderID := strconv.Itoa(jan.ID), strconv.Itoa(order.ID)
	page := withoutFragment(undoURL("2026-12-07", jan.ID, "hand", []int{order.ID}, "o. Paweł", ""))
	checkBody(t, getFunerals(t, w.h, page).Body.String(), "Przekazano poza parafię: ")

	if rec := w.place(jan, order, "2026-12-08 18:00"); rec.StatusCode != http.StatusSeeOther {
		t.Fatalf("planning: %d", rec.StatusCode)
	}
	if strings.Contains(getFunerals(t, w.h, page).Body.String(), "Przekazano poza parafię: ") {
		t.Error("the undo bar still shows")
	}
	rec := postRoute(t, "/funerals/{id}/orders/return", "/funerals/"+id+"/orders/return", w.h.returnOrders, url.Values{"week": {"2026-12-07"}, "order": {orderID}})
	if got := w.order(order.ID); rec.Code != http.StatusConflict || got.HandedTo != "o. Paweł" {
		t.Errorf("stale undo: %d, handed to %q", rec.Code, got.HandedTo)
	}

	mass := w.lastIntention()
	form := poolForm("2026-12-08", "18:00")
	form.Set("amount", "50")
	form.Set("ordered_by", "od sąsiadów")
	postEdit(t, w.h, mass.ID, form)
	if got := loadIntentionByID(t, w.h.db, mass.ID); !got.IsOutsideParish {
		t.Error("a handed over Mass moved to the parish")
	}
	if code := w.undo(w.deleteMass(mass.ID)); code != http.StatusSeeOther {
		t.Errorf("restoring a handed over Mass: %d", code)
	}
}

func TestRestoringAWeekKeepsOnlyBusyOrdersInTheTrash(t *testing.T) {
	w := newPoolWorld(t)
	jan := w.deceased("Jan Kowalski")
	orders := w.addOrders(jan, funeral.Order{OrderedBy: "od sąsiadów", Amount: 5000}, funeral.Order{OrderedBy: "od chóru", Amount: 7000})
	seedIntention(t, w.h.db, "2026-12-07 07:00", false, "Za parafian")
	w.plan(jan, orders[0], "2026-12-08 18:00", false)
	w.plan(jan, orders[1], "2026-12-09 18:00", false)

	batch := w.clear("2026-12-07")
	moved := w.plan(jan, orders[0], "2026-12-15 18:00", false)

	id := strconv.FormatInt(batch, 10)
	rec := postRoute(t, "/trash/{batch}/restore", "/trash/"+id+"/restore", w.h.restoreTrash, url.Values{})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("restore: %d", rec.Code)
	}
	checkBody(t, getWeek(t, w.h, withoutFragment(rec.Header().Get("Location"))).Body.String(), "W koszu zostało: 1 intencja")
	if n := len(w.masses(jan)); n != 2 {
		t.Errorf("Jan has %d Masses, want 2", n)
	}
	w.check("partly restored")

	if code := w.undo(batch); code != http.StatusConflict {
		t.Errorf("restoring the busy one: %d, want 409", code)
	}
	w.deleteMass(moved.ID)
	if code := w.undo(batch); code != http.StatusSeeOther {
		t.Errorf("restoring once the order is free: %d", code)
	}
	w.check("all restored")
}

func TestRestoringAMassWhoseOrderWasDeleted(t *testing.T) {
	w := newPoolWorld(t)
	jan := w.deceased("Jan Kowalski")
	order := w.addOrders(jan, funeral.Order{OrderedBy: "od sąsiadów", Amount: 5000})[0]
	batch := w.deleteMass(w.plan(jan, order, "2026-12-08 18:00", false).ID)
	w.removeOrder(jan, order)
	if code := w.undo(batch); code != http.StatusSeeOther {
		t.Fatalf("restore: %d", code)
	}
	if list := w.masses(jan); len(list) != 1 || list[0].Amount != 5000 || list[0].OrderedBy != "od sąsiadów" {
		t.Errorf("restored = %+v", list)
	}
}

func TestPlanningSurvivesWeekChangeAndEmptyMass(t *testing.T) {
	w := newPoolWorld(t)
	jan := w.deceased("Jan Kowalski")
	order := w.addOrders(jan, funeral.Order{OrderedBy: "od sąsiadów", Amount: 5000})[0]
	id, orderID := strconv.Itoa(jan.ID), strconv.Itoa(order.ID)

	panel := (&placingView{DeceasedID: jan.ID, IDs: []int{order.ID}}).PanelURL("2026-12-07", "2026-12-08")
	checkBody(t, getWeek(t, w.h, panel).Body.String(),
		`href="/?day=2026-12-15&amp;new=1&amp;week=2026-12-14&amp;deceased_id=`+id+`&amp;order=`+orderID+`&amp;place=`+orderID+`"`)

	rec := postEmptyMass(t, w.h, url.Values{"week": {"2026-12-07"}, "day": {"2026-12-08"}, "time": {"18:00"}, "mass_for": {id}})
	if location := rec.Header().Get("Location"); !strings.Contains(location, "&mass_for="+id+"#") {
		t.Errorf("after an empty Mass: %q, want the planning mode kept", location)
	}
}

func TestPublishedWeekCanBeEmptied(t *testing.T) {
	h := newTestHandler(t, siteNow)
	s := newFakeSite(t)
	connectSite(t, h, s, "haslo aplikacji")
	seedSiteIntention(t, h.db, "2026-12-22 08:00", "Dziękczynna", nil)
	if rec := postSite(t, h, url.Values{"week": {siteWeek}, "id": {"0"}, "version": {"0"}, "publish": {"1"}}); rec.Code != http.StatusSeeOther {
		t.Fatalf("send: %d", rec.Code)
	}
	h.db.Model(&intentions.Intention{}).Where("1 = 1").Update("is_hidden", true)

	checkBody(t, getWeek(t, h, "/?week="+siteWeek).Body.String(), "site-button is-todo")
	checkBody(t, getWeek(t, h, "/?week="+siteWeek+"&site=1").Body.String(), "nie ma już intencji do pokazania", "Nadpisz…")
	checkBody(t, getWeek(t, h, "/?week="+siteWeek+"&site=confirm&id=1&version=1&publish=1").Body.String(), "Wszystkie intencje tego tygodnia znikną", "Tak, nadpisz")
	if rec := postSite(t, h, url.Values{"week": {siteWeek}, "id": {"1"}, "version": {"1"}, "publish": {"1"}}); rec.Code != http.StatusSeeOther {
		t.Fatalf("emptying: %d", rec.Code)
	}
	for _, day := range s.week(t, 1).Days {
		if len(day.Masses) > 0 {
			t.Errorf("%s still has Masses on the website", day.Date)
		}
	}
	checkBody(t, getWeek(t, h, "/?week="+siteWeek).Body.String(), "site-button is-sent")
}

func TestRedirectingWebsiteIsNotMarkedAsSent(t *testing.T) {
	h := newTestHandler(t, siteNow)
	s := newFakeSite(t)
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, s.server.URL+r.URL.String(), http.StatusMovedPermanently)
	}))
	defer redirect.Close()
	connectSite(t, h, s, "haslo aplikacji")
	if err := website.SaveConfig(h.siteConfigPath(), website.Config{Host: redirect.URL, Login: "kancelaria", Password: "haslo aplikacji"}); err != nil {
		t.Fatal(err)
	}
	seedSiteIntention(t, h.db, "2026-12-22 08:00", "Dziękczynna", nil)

	rec := postSite(t, h, url.Values{"week": {siteWeek}, "id": {"5"}, "version": {"1"}})
	if rec.Code != http.StatusBadGateway {
		t.Errorf("status = %d, want 502", rec.Code)
	}
	checkBody(t, rec.Body.String(), "przekierowuje pod inny adres")
	if _, found, _ := website.FindSent(h.db, siteWeek); found {
		t.Error("the week is remembered as sent")
	}
}

func TestReplacingAFixedIntention(t *testing.T) {
	h := newTestHandler(t, funeralNow)
	mass := newIntention(t, 0, "2026-12-08 18:00", false, "Za parafian")
	mass.FixedID = 7
	if err := h.db.Create(&mass).Error; err != nil {
		t.Fatal(err)
	}
	edit := "/?week=2026-12-07&edit=" + strconv.Itoa(mass.ID)
	const box = `name="fixed_replaced" data-saved-content="`
	unpaid := func() int {
		counts, err := intentions.CountByDay(h.db, mass.MassAt.AddDate(0, 0, -1), mass.MassAt.AddDate(0, 0, 1))
		if err != nil {
			t.Fatal(err)
		}
		return counts["2026-12-08"].Unpaid
	}
	save := func(content string, replaced bool) string {
		t.Helper()
		form := poolForm("2026-12-08", "18:00")
		form.Set("content", content)
		form.Set("from_fixed", "1")
		if replaced {
			form.Set("fixed_replaced", "on")
		}
		rec := postEdit(t, h, mass.ID, form)
		if rec.Code != http.StatusSeeOther {
			t.Fatalf("saving %q: %d", content, rec.Code)
		}
		return withoutFragment(rec.Header().Get("Location"))
	}

	checkBody(t, getWeek(t, h, edit).Body.String(), box+`Za parafian"> To już`)
	save("Za parafian i dobrodziejów", false)
	if got := loadIntentionByID(t, h.db, mass.ID); got.FixedID != 7 || unpaid() != 0 {
		t.Errorf("a corrected text: fixed %d, unpaid %d; want 7, 0", got.FixedID, unpaid())
	}

	page := getWeek(t, h, save("+ Jan Bielak", true)).Body.String()
	if got := loadIntentionByID(t, h.db, mass.ID); got.FixedID != -7 || unpaid() != 1 {
		t.Errorf("replaced: fixed %d, unpaid %d; want -7, 1", got.FixedID, unpaid())
	}
	if strings.Contains(page, `class="kind kind-fixed"`) {
		t.Error("a replaced intention still has the badge of a fixed one")
	}
	checkBody(t, page, `name="from_fixed" value="1"`, "Cofnij zmianę")
	checkBody(t, getWeek(t, h, edit).Body.String(), box+`&#43; Jan Bielak" checked>`)

	save("+ Jan Bielak", true)
	if got := loadIntentionByID(t, h.db, mass.ID); got.FixedID != -7 {
		t.Errorf("saved again: fixed %d, want -7", got.FixedID)
	}
	save("Za parafian", false)
	if got := loadIntentionByID(t, h.db, mass.ID); got.FixedID != 7 || unpaid() != 0 {
		t.Errorf("back to fixed: %d, unpaid %d; want 7, 0", got.FixedID, unpaid())
	}
}
