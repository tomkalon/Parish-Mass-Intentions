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
)

func composePool(t *testing.T, h *handler) (funeral.Deceased, []funeral.Order) {
	t.Helper()

	jan := seedDeceased(t, h, "Jan Kowalski", "2026-11-28", "", funeralNow)
	orders := seedPool(t, h, jan,
		funeral.Order{OrderedBy: "od rodziny", Amount: 100000, AcceptedOn: "2026-12-01"},
		funeral.Order{OrderedBy: "od sąsiadów", Amount: 50000, AcceptedOn: "2026-11-30"},
		funeral.Order{OrderedBy: "od chóru", Amount: 20000, AcceptedOn: "2026-12-02"},
		funeral.Order{OrderedBy: "od wnuków", AcceptedOn: "2026-12-02"},
	)

	return jan, orders
}

func startForm(day, clock string, outside bool, orders ...funeral.Order) url.Values {
	form := url.Values{"week": {"2026-12-07"}, "day": {day}, "time": {clock}}
	for _, o := range orders {
		form.Add("order", strconv.Itoa(o.ID))
	}
	if outside {
		form.Set("outside", "1")
	}

	return form
}

func postStart(t *testing.T, h *handler, d funeral.Deceased, form url.Values) *httptest.ResponseRecorder {
	t.Helper()

	return postRoute(t, "/funerals/{id}/gregorian", "/funerals/"+strconv.Itoa(d.ID)+"/gregorian", h.startGregorian, form)
}

func TestGregorianModeShowsCandlesOnFreeMasses(t *testing.T) {
	h := newTestHandler(t, funeralNow)
	jan, orders := composePool(t, h)
	seedIntention(t, h.db, "2026-12-08 07:00", false, "Za parafian")
	seedPlaceholder(t, h.db, "2026-12-08 18:00")
	a, b := strconv.Itoa(orders[0].ID), strconv.Itoa(orders[1].ID)

	page := getWeek(t, h, "/?greg="+a+"&greg="+b+"&week=2026-12-07").Body.String()
	checkBody(t, page,
		`<div class="toolbar-return placing-bar greg-bar" role="status">`,
		`<strong>Gregorianka w parafii:</strong> &#43; Jan Kowalski – 2 zamówienia · razem 1`+nbsp+`500`+nbsp+`zł.`,
		`<a class="button placing-end" href="/funerals?week=2026-12-07&amp;deceased=`+strconv.Itoa(jan.ID)+`#z-`+strconv.Itoa(jan.ID)+`">Anuluj</a>`,
		`<form class="place-form" method="post" action="/funerals/`+strconv.Itoa(jan.ID)+`/gregorian">`,
		`<button class="add-mass is-greg" type="submit" title="Zacznij tu gregoriankę (1/30)" aria-label="Zacznij gregoriankę: Wtorek 8.12., godz. 18:00">`,
		`<span class="add-mass is-greg is-blocked" title="Ta Msza jest zajęta – gregorianka powinna być jedyną intencją swojej Mszy">`,
		`<a class="button button-icon" href="/?greg=`+a+`&amp;greg=`+b+`&amp;week=2026-12-14" aria-label="Następny tydzień"`,
	)
	if strings.Contains(page, `name="outside"`) {
		t.Error("a parish gregorian sends outside=1")
	}

	outside := getWeek(t, h, "/?gout=1&greg="+a+"&week=2026-12-07").Body.String()
	checkBody(t, outside,
		`<strong>Gregorianka poza parafią:</strong>`,
		`<input type="hidden" name="outside" value="1">`,
		`&amp;day=2026-12-07&amp;outside=1" aria-label="Dodaj intencję`,
		`<a class="button button-icon" href="/?gout=1&amp;greg=`+a+`&amp;week=2026-12-14" aria-label="Następny tydzień"`,
	)
	if strings.Contains(outside, "is-greg is-blocked") {
		t.Error("an outside gregorian blocks busy parish Masses")
	}

	panel := getWeek(t, h, "/?new=1&week=2026-12-07&deceased_id="+strconv.Itoa(jan.ID)+"&gregorian=1&orders="+a+"&day=2026-12-07&outside=1").Body.String()
	checkBody(t, panel, `<input type="checkbox" name="outside" checked>`, `<input type="checkbox" name="gregorian" checked`)
}

func TestStartGregorianFromPool(t *testing.T) {
	h := newTestHandler(t, funeralNow)
	jan, orders := composePool(t, h)
	seedPlaceholder(t, h.db, "2026-12-08 18:00")
	id := strconv.Itoa(jan.ID)

	rec := postStart(t, h, jan, startForm("2026-12-08", "18:00", false, orders[0], orders[1], orders[2]))
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("start: %d %s", rec.Code, rec.Body.String())
	}

	var first intentions.Intention
	if err := h.db.Where("is_gregorian = ?", true).First(&first).Error; err != nil {
		t.Fatal(err)
	}
	want := "/funerals?week=2026-12-07&deceased=" + id + "&placed=" + strconv.Itoa(first.ID) + "#z-" + id
	if rec.Header().Get("Location") != want {
		t.Fatalf("Location = %q, want %q", rec.Header().Get("Location"), want)
	}
	if first.SeriesID == 0 || first.Content != "+ Jan Kowalski" || !first.IsDeceased || first.IsOutsideParish ||
		first.Amount != 170000 || first.OrderedBy != "od rodziny, od sąsiadów, od chóru" || first.AcceptedOn != "2026-11-30" || first.DeceasedID != jan.ID {
		t.Errorf("1/30 = %+v", first)
	}
	var slots int64
	h.db.Model(&intentions.Intention{}).Where("is_placeholder = ?", true).Count(&slots)
	if slots != 0 {
		t.Errorf("the empty slot at 18:00 is still there")
	}
	if in, _ := funeral.SeriesOrders(h.db, jan.ID, first.SeriesID); len(in) != 3 {
		t.Errorf("series orders = %d, want 3", len(in))
	}
	if left, _ := funeral.Orders(h.db, jan.ID); len(left) != 1 || left[0].OrderedBy != "od wnuków" {
		t.Errorf("pool = %+v, want only „od wnuków”", left)
	}

	list := getFunerals(t, h, strings.Split(want, "#")[0]).Body.String()
	checkBody(t, list, `Rozpoczęto gregoriankę od wt 8.12.2026, godz. 18:00. Kolejne Msze dodasz z przypomnień w tygodniu.`)

	s, err := gregorian.Load(h.db, first.SeriesID, funeralNow)
	if err != nil || s.Count() != 1 || s.NextDay.Format(intentions.DateLayout) != "2026-12-09" {
		t.Errorf("series = %+v, %v; want 1/30 waiting for 9.12", s, err)
	}

	if again := postStart(t, h, jan, startForm("2026-12-09", "18:00", false, orders[0])); again.Code != http.StatusConflict {
		t.Errorf("starting with an order that left the pool: %d, want 409", again.Code)
	}
}

func TestStartGregorianChecksTheMassOnlyInTheParish(t *testing.T) {
	h := newTestHandler(t, funeralNow)
	jan, orders := composePool(t, h)
	seedIntention(t, h.db, "2026-12-08 07:00", false, "Za parafian")

	if rec := postStart(t, h, jan, startForm("2026-12-08", "07:00", false, orders[0])); rec.Code != http.StatusConflict {
		t.Fatalf("busy parish Mass: %d, want 409", rec.Code)
	}
	if left, _ := funeral.Orders(h.db, jan.ID); len(left) != 4 {
		t.Fatalf("a refused start took orders: %d left", len(left))
	}

	rec := postStart(t, h, jan, startForm("2026-12-08", "07:00", true, orders[0]))
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("outside on a busy Mass: %d %s", rec.Code, rec.Body.String())
	}
	var first intentions.Intention
	if err := h.db.Where("is_gregorian = ?", true).First(&first).Error; err != nil {
		t.Fatal(err)
	}
	if !first.IsOutsideParish {
		t.Error("the gregorian is not outside the parish")
	}
	s, _ := gregorian.Load(h.db, first.SeriesID, funeralNow)
	if !s.Series.IsOutsideParish {
		t.Error("the series is not outside the parish")
	}
	list := getFunerals(t, h, "/funerals?week=2026-12-07&deceased="+strconv.Itoa(jan.ID)+"&placed="+strconv.Itoa(first.ID)).Body.String()
	checkBody(t, list, `Rozpoczęto gregoriankę (poza parafią) od wt 8.12.2026, godz. 7:00.`)
}

func TestStartGregorianRejectsBadInput(t *testing.T) {
	h := newTestHandler(t, funeralNow)
	jan, orders := composePool(t, h)
	anna := seedDeceased(t, h, "Anna Nowak", "2026-11-29", "", funeralNow)
	other := seedPool(t, h, anna, funeral.Order{OrderedBy: "od syna"})

	tests := map[string]struct {
		form url.Values
		want int
	}{
		"no orders":           {startForm("2026-12-08", "18:00", false), http.StatusBadRequest},
		"bad day":             {startForm("8.12.2026", "18:00", false, orders[0]), http.StatusBadRequest},
		"another deceased":    {startForm("2026-12-08", "18:00", false, other[0]), http.StatusConflict},
		"not a quarter hour":  {startForm("2026-12-08", "18:07", false, orders[0]), http.StatusUnprocessableEntity},
		"missing week":        {url.Values{"day": {"2026-12-08"}, "time": {"18:00"}, "order": {strconv.Itoa(orders[0].ID)}}, http.StatusBadRequest},
		"missing order in db": {startForm("2026-12-08", "18:00", false, funeral.Order{ID: 999}), http.StatusConflict},
	}
	for name, tt := range tests {
		if rec := postStart(t, h, jan, tt.form); rec.Code != tt.want {
			t.Errorf("%s: %d, want %d", name, rec.Code, tt.want)
		}
	}
	if left, _ := funeral.Orders(h.db, jan.ID); len(left) != 4 {
		t.Errorf("rejected starts took orders: %d left", len(left))
	}
}

func TestEditOrdersOfAGregorian(t *testing.T) {
	h := newTestHandler(t, funeralNow)
	jan, orders := composePool(t, h)
	id := strconv.Itoa(jan.ID)
	if rec := postStart(t, h, jan, startForm("2026-12-08", "18:00", false, orders[0], orders[1])); rec.Code != http.StatusSeeOther {
		t.Fatalf("start: %d", rec.Code)
	}
	var first intentions.Intention
	h.db.Where("is_gregorian = ?", true).First(&first)
	sid := strconv.Itoa(first.SeriesID)
	if rec := postIntention(t, h, url.Values{"week": {"2026-12-07"}, "day": {"2026-12-09"}, "time": {"18:00"}, "series": {sid}}); rec.Code != http.StatusSeeOther {
		t.Fatalf("2/30: %d", rec.Code)
	}

	form := getFunerals(t, h, "/funerals?week=2026-12-07&deceased="+id+"&gorders="+sid).Body.String()
	checkBody(t, form,
		`<form class="series-orders" method="post" action="/funerals/`+id+`/series/`+sid+`/orders">`,
		`<input type="checkbox" name="order" value="`+strconv.Itoa(orders[0].ID)+`" checked> od rodziny <span class="series-orders-amount">· 1`+nbsp+`000`+nbsp+`zł</span></label>`,
		`<input type="checkbox" name="order" value="`+strconv.Itoa(orders[2].ID)+`"> od chóru <span class="series-orders-amount">· 200`+nbsp+`zł</span> <span class="badge">z puli</span></label>`,
	)

	save := func(ids ...funeral.Order) {
		t.Helper()
		values := url.Values{"week": {"2026-12-07"}}
		for _, o := range ids {
			values.Add("order", strconv.Itoa(o.ID))
		}
		rec := postRoute(t, "/funerals/{id}/series/{series}/orders", "/funerals/"+id+"/series/"+sid+"/orders", h.saveSeriesOrders, values)
		if rec.Code != http.StatusSeeOther {
			t.Fatalf("save orders: %d %s", rec.Code, rec.Body.String())
		}
	}
	masses := func() []intentions.Intention {
		var list []intentions.Intention
		h.db.Where("series_id = ?", first.SeriesID).Order("mass_at").Find(&list)
		return list
	}

	save(orders[1], orders[2])
	list := masses()
	if list[0].Amount != 70000 || list[1].Amount != 0 {
		t.Errorf("amounts = %d, %d; want 700 zł on 1/30", list[0].Amount, list[1].Amount)
	}
	for _, m := range list {
		if m.OrderedBy != "od sąsiadów, od chóru" {
			t.Errorf("ordered_by = %q", m.OrderedBy)
		}
	}
	if o, _ := funeral.FindOrder(h.db, jan.ID, orders[0].ID); !o.InPool() {
		t.Error("„od rodziny” did not go back to the pool")
	}

	if rec := postStart(t, h, jan, startForm("2026-12-10", "07:00", true, orders[0], orders[3])); rec.Code != http.StatusSeeOther {
		t.Fatalf("second gregorian from the rest of the pool: %d", rec.Code)
	}
	if left, _ := funeral.Orders(h.db, jan.ID); len(left) != 0 {
		t.Errorf("pool after two gregorians = %d, want empty", len(left))
	}

	other := postRoute(t, "/funerals/{id}/series/{series}/orders", "/funerals/"+id+"/series/999/orders", h.saveSeriesOrders, url.Values{"week": {"2026-12-07"}})
	if other.Code != http.StatusNotFound {
		t.Errorf("unknown series: %d, want 404", other.Code)
	}
}
