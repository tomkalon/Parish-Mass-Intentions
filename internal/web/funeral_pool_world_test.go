package web

import (
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"go-parafia/internal/funeral"
	"go-parafia/internal/intentions"
)

type poolWorld struct {
	t     *testing.T
	h     *handler
	now   time.Time
	total intentions.Grosze
}

func newPoolWorld(t *testing.T) *poolWorld {
	t.Helper()

	w := &poolWorld{t: t, now: funeralNow}
	w.h = newTestHandler(t, funeralNow)
	w.h.now = func() time.Time { return w.now }

	return w
}

func (w *poolWorld) at(value string) {
	w.t.Helper()

	parsed, err := time.ParseInLocation(intentions.MassAtLayout, value, intentions.TimeZone)
	if err != nil {
		w.t.Fatal(err)
	}
	w.now = parsed
}

func (w *poolWorld) deceased(name string) funeral.Deceased {
	w.t.Helper()

	return seedDeceased(w.t, w.h, name, "2026-11-28", "", funeralNow)
}

func (w *poolWorld) addOrders(d funeral.Deceased, orders ...funeral.Order) []funeral.Order {
	w.t.Helper()

	before, err := funeral.Orders(w.h.db, d.ID)
	if err != nil {
		w.t.Fatal(err)
	}
	for i := range orders {
		if orders[i].AcceptedOn == "" {
			orders[i].AcceptedOn = "2026-12-01"
		}
		w.total += orders[i].Amount
	}
	if err := funeral.AddOrders(w.h.db, d.ID, orders, w.now); err != nil {
		w.t.Fatalf("adding orders: %v", err)
	}
	after, err := funeral.Orders(w.h.db, d.ID)
	if err != nil {
		w.t.Fatal(err)
	}

	var added []funeral.Order
	for _, o := range after {
		if !slices.ContainsFunc(before, func(b funeral.Order) bool { return b.ID == o.ID }) {
			added = append(added, o)
		}
	}

	return added
}

func (w *poolWorld) order(id int) funeral.Order {
	w.t.Helper()

	var o funeral.Order
	if err := w.h.db.Unscoped().First(&o, id).Error; err != nil {
		w.t.Fatalf("loading order %d: %v", id, err)
	}

	return o
}

func (w *poolWorld) lastIntention() intentions.Intention {
	w.t.Helper()

	var last intentions.Intention
	if err := w.h.db.Order("id DESC").First(&last).Error; err != nil {
		w.t.Fatal(err)
	}

	return last
}

func massForm(d funeral.Deceased, massAt string, values map[string]string) url.Values {
	day, clock, _ := strings.Cut(massAt, " ")
	form := funeralForm(values)
	form.Set("day", day)
	form.Set("time", clock)
	form.Set("content", "+ "+d.Name)
	form.Set("deceased_id", strconv.Itoa(d.ID))

	return form
}

func (w *poolWorld) save(form url.Values) *http.Response {
	w.t.Helper()

	return postIntention(w.t, w.h, form).Result()
}

func (w *poolWorld) plan(d funeral.Deceased, o funeral.Order, massAt string, gregorian bool) intentions.Intention {
	w.t.Helper()

	form := massForm(d, massAt, map[string]string{"order": strconv.Itoa(o.ID), "ordered_by": o.OrderedBy, "amount": o.Amount.FormValue(), "accepted": o.AcceptedOn})
	if gregorian {
		form.Set("gregorian", "on")
	}
	if rec := postIntention(w.t, w.h, form); rec.Code != http.StatusSeeOther {
		w.t.Fatalf("planning %q on %s: %d: %s", o.OrderedBy, massAt, rec.Code, rec.Body.String())
	}

	return w.lastIntention()
}

func (w *poolWorld) compose(d funeral.Deceased, orders []funeral.Order, massAt string) intentions.Intention {
	w.t.Helper()

	var total intentions.Grosze
	var by []string
	form := massForm(d, massAt, map[string]string{"gregorian": "on", "accepted": "2026-12-01"})
	for _, o := range orders {
		total += o.Amount
		by = append(by, o.OrderedBy)
		form.Add("orders", strconv.Itoa(o.ID))
	}
	form.Set("ordered_by", strings.Join(by, ", "))
	form.Set("amount", total.FormValue())
	if rec := postIntention(w.t, w.h, form); rec.Code != http.StatusSeeOther {
		w.t.Fatalf("composing a gregorian on %s: %d: %s", massAt, rec.Code, rec.Body.String())
	}

	return w.lastIntention()
}

func (w *poolWorld) extend(seriesID int, massAt string) intentions.Intention {
	w.t.Helper()

	day, clock, _ := strings.Cut(massAt, " ")
	form := url.Values{"week": {"2026-12-07"}, "day": {day}, "time": {clock}, "series": {strconv.Itoa(seriesID)}}
	if rec := postIntention(w.t, w.h, form); rec.Code != http.StatusSeeOther {
		w.t.Fatalf("adding %s to series %d: %d: %s", massAt, seriesID, rec.Code, rec.Body.String())
	}

	return w.lastIntention()
}

func (w *poolWorld) batchFrom(rec *http.Response, what string) int64 {
	w.t.Helper()

	if rec.StatusCode != http.StatusSeeOther {
		w.t.Fatalf("%s: status %d", what, rec.StatusCode)
	}
	location := rec.Header.Get("Location")
	if !strings.Contains(location, "deleted=") {
		return 0
	}

	return deletedBatch(w.t, location)
}

func (w *poolWorld) deleteMass(id int) int64 {
	w.t.Helper()

	rec := postRoute(w.t, "/intentions/{id}/delete", "/intentions/"+strconv.Itoa(id)+"/delete", w.h.delete, url.Values{})
	return w.batchFrom(rec.Result(), "deleting Mass "+strconv.Itoa(id))
}

func (w *poolWorld) deleteSeries(id int) int64 {
	w.t.Helper()

	rec := postRoute(w.t, "/series/{id}/delete", "/series/"+strconv.Itoa(id)+"/delete", w.h.deleteSeries, url.Values{"week": {"2026-12-07"}})
	return w.batchFrom(rec.Result(), "deleting series "+strconv.Itoa(id))
}

func (w *poolWorld) stop(id int, future string) int64 {
	w.t.Helper()

	rec := postRoute(w.t, "/series/{id}/stop", "/series/"+strconv.Itoa(id)+"/stop", w.h.stopSeries, url.Values{"week": {"2026-12-07"}, "future": {future}})
	return w.batchFrom(rec.Result(), "stopping series "+strconv.Itoa(id))
}

func (w *poolWorld) clear(week string) int64 {
	w.t.Helper()

	return w.batchFrom(postClear(w.t, w.h, url.Values{"week": {week}}).Result(), "clearing week "+week)
}

func (w *poolWorld) undo(batch int64) int {
	w.t.Helper()

	id := strconv.FormatInt(batch, 10)
	return postRoute(w.t, "/trash/{batch}/restore", "/trash/"+id+"/restore", w.h.restoreTrash, url.Values{}).Code
}

func (w *poolWorld) handOver(d funeral.Deceased, to string, orders ...funeral.Order) {
	w.t.Helper()

	form := url.Values{"week": {"2026-12-07"}, "to": {to}, "on": {"2026-12-03"}}
	for _, o := range orders {
		form.Add("order", strconv.Itoa(o.ID))
	}
	id := strconv.Itoa(d.ID)
	if rec := postRoute(w.t, "/funerals/{id}/orders/handover", "/funerals/"+id+"/orders/handover", w.h.handOverOrders, form); rec.Code != http.StatusSeeOther {
		w.t.Fatalf("handing over: %d: %s", rec.Code, rec.Body.String())
	}
}

func (w *poolWorld) takeBack(d funeral.Deceased, o funeral.Order) {
	w.t.Helper()

	id := strconv.Itoa(d.ID)
	target := "/funerals/" + id + "/orders/" + strconv.Itoa(o.ID) + "/return"
	if rec := postRoute(w.t, "/funerals/{id}/orders/{order}/return", target, w.h.returnOrder, url.Values{"week": {"2026-12-07"}}); rec.Code != http.StatusSeeOther {
		w.t.Fatalf("taking back %q: %d: %s", o.OrderedBy, rec.Code, rec.Body.String())
	}
}

func (w *poolWorld) removeOrder(d funeral.Deceased, o funeral.Order) {
	w.t.Helper()

	id := strconv.Itoa(d.ID)
	target := "/funerals/" + id + "/orders/" + strconv.Itoa(o.ID) + "/delete"
	if rec := postRoute(w.t, "/funerals/{id}/orders/{order}/delete", target, w.h.deleteOrder, url.Values{"week": {"2026-12-07"}}); rec.Code != http.StatusSeeOther {
		w.t.Fatalf("removing %q: %d", o.OrderedBy, rec.Code)
	}
	w.total -= o.Amount
}

func (w *poolWorld) masses(d funeral.Deceased) []intentions.Intention {
	w.t.Helper()

	list, err := funeral.Masses(w.h.db, d.ID)
	if err != nil {
		w.t.Fatal(err)
	}

	return list
}

func (w *poolWorld) expectPool(d funeral.Deceased, want ...string) {
	w.t.Helper()

	orders, err := funeral.Orders(w.h.db, d.ID)
	if err != nil {
		w.t.Fatal(err)
	}
	var got []string
	for _, o := range orders {
		if o.InPool() {
			got = append(got, o.OrderedBy)
		}
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		w.t.Errorf("pool of %s = %q, want %q", d.Name, got, want)
	}
}

func (w *poolWorld) check(step string) {
	w.t.Helper()

	var orders []funeral.Order
	if err := w.h.db.Find(&orders).Error; err != nil {
		w.t.Fatal(err)
	}

	var total intentions.Grosze
	singles := make(map[int]int)
	seriesOrders := make(map[int][]funeral.Order)
	pools := make(map[int][2]int)
	for _, o := range orders {
		total += o.Amount
		states := 0
		if o.InPool() {
			states++
			p := pools[o.DeceasedID]
			p[0]++
			pools[o.DeceasedID] = p
		}
		if o.HandedTo != "" {
			states++
			p := pools[o.DeceasedID]
			p[1]++
			pools[o.DeceasedID] = p
		}
		if o.IntentionID > 0 {
			states++
			singles[o.IntentionID]++
			var list []intentions.Intention
			if err := w.h.db.Where("id = ?", o.IntentionID).Find(&list).Error; err != nil {
				w.t.Fatal(err)
			}
			switch {
			case len(list) == 0:
				w.t.Errorf("%s: order %q points to Mass %d, which does not exist", step, o.OrderedBy, o.IntentionID)
			case list[0].DeceasedID != o.DeceasedID:
				w.t.Errorf("%s: order %q is planned for another deceased's Mass", step, o.OrderedBy)
			case list[0].SeriesID != 0:
				w.t.Errorf("%s: single order %q points to a gregorian Mass", step, o.OrderedBy)
			case list[0].Amount != o.Amount:
				w.t.Errorf("%s: Mass of %q carries %s, the order %s", step, o.OrderedBy, list[0].Amount, o.Amount)
			}
		}
		if o.SeriesID > 0 {
			states++
			seriesOrders[o.SeriesID] = append(seriesOrders[o.SeriesID], o)
		}
		if states != 1 {
			w.t.Errorf("%s: order %q is in %d states at once (%+v)", step, o.OrderedBy, states, o)
		}
	}
	if total != w.total {
		w.t.Errorf("%s: orders hold %s, want %s – an offering appeared or vanished", step, total, w.total)
	}
	for id, n := range singles {
		if n > 1 {
			w.t.Errorf("%s: %d orders point to the same Mass %d", step, n, id)
		}
	}
	for id, list := range seriesOrders {
		var masses []intentions.Intention
		if err := w.h.db.Where("series_id = ?", id).Order("mass_at").Find(&masses).Error; err != nil {
			w.t.Fatal(err)
		}
		if len(masses) == 0 {
			w.t.Errorf("%s: %d orders point to series %d, which has no Masses", step, len(list), id)
			continue
		}
		var want, got intentions.Grosze
		for _, o := range list {
			want += o.Amount
		}
		for i, m := range masses {
			got += m.Amount
			if i > 0 && m.Amount != 0 {
				w.t.Errorf("%s: series %d keeps an offering on Mass %d/30", step, id, i+1)
			}
			if m.DeceasedID != list[0].DeceasedID {
				w.t.Errorf("%s: series %d has a Mass of another deceased", step, id)
			}
		}
		if got != want {
			w.t.Errorf("%s: series %d carries %s, its orders %s", step, id, got, want)
		}
	}

	lists, err := funeral.Lists(w.h.db, w.now)
	if err != nil {
		w.t.Fatal(err)
	}
	for _, s := range lists {
		p := pools[s.Deceased.ID]
		if s.Pool != p[0] || s.Handed != p[1] {
			w.t.Errorf("%s: list of %s shows %d in the pool and %d handed over, the orders say %d and %d", step, s.Deceased.Name, s.Pool, s.Handed, p[0], p[1])
		}
	}
}

func TestPoolOrdersThroughALongAdvent(t *testing.T) {
	w := newPoolWorld(t)
	jan := w.deceased("Jan Kowalski")
	anna := w.deceased("Anna Nowak")
	j := w.addOrders(jan,
		funeral.Order{OrderedBy: "od rodziny Bielów", Amount: 10000},
		funeral.Order{OrderedBy: "od sąsiadów", Amount: 5000},
		funeral.Order{OrderedBy: "od kolegów", Amount: 6000},
		funeral.Order{OrderedBy: "od wnuków", Amount: 3000},
		funeral.Order{OrderedBy: "od chóru", Amount: 4000},
	)
	a := w.addOrders(anna,
		funeral.Order{OrderedBy: "od syna", Amount: 8000},
		funeral.Order{OrderedBy: "od Koła Różańcowego", Amount: 2000},
	)
	bielow, sasiedzi, koledzy, wnuki, chor := j[0], j[1], j[2], j[3], j[4]
	w.check("start")

	single := w.plan(jan, bielow, "2026-12-08 18:00", false)
	w.plan(anna, a[0], "2026-12-08 07:00", false)
	first := w.compose(jan, []funeral.Order{sasiedzi, koledzy}, "2026-12-09 07:00")
	series := first.SeriesID
	w.extend(series, "2026-12-10 07:00")
	w.extend(series, "2026-12-11 07:00")
	w.extend(series, "2026-12-15 07:00")
	w.handOver(jan, "o. Paweł, Kraków", wnuki)
	w.check("planned")
	w.expectPool(jan, "od chóru")
	w.expectPool(anna, "od Koła Różańcowego")

	cleared := w.clear("2026-12-07")
	w.check("week cleared")
	w.expectPool(jan, "od chóru", "od rodziny Bielów")
	w.expectPool(anna, "od Koła Różańcowego", "od syna")
	if left := w.masses(jan); len(left) != 1 || left[0].Amount != 11000 {
		t.Fatalf("after clearing the week Jan keeps %+v, want only 15.12 carrying the whole 110 zł", left)
	}
	checkBody(t, getWeek(t, w.h, "/?week=2026-12-07&deleted="+strconv.FormatInt(cleared, 10)).Body.String(), "2 zamówienia wróciły do puli bez terminu.")

	if code := w.undo(cleared); code != http.StatusSeeOther {
		t.Fatalf("undoing the clear: %d", code)
	}
	w.check("clear undone")
	w.expectPool(jan, "od chóru")
	w.expectPool(anna, "od Koła Różańcowego")
	if got := len(w.masses(jan)); got != 5 {
		t.Fatalf("Jan has %d Masses after undo, want 5", got)
	}

	onlyFirst := w.deleteMass(first.ID)
	w.check("1/30 deleted")
	w.expectPool(jan, "od chóru")

	gone := w.deleteSeries(series)
	w.check("series deleted")
	w.expectPool(jan, "od chóru", "od sąsiadów", "od kolegów")

	again := w.compose(jan, []funeral.Order{sasiedzi, chor}, "2026-12-16 18:00")
	w.check("composed again")
	w.expectPool(jan, "od kolegów")

	if code := w.undo(gone); code != http.StatusConflict {
		t.Fatalf("undoing the deleted series while „od sąsiadów” is in another one: %d, want 409", code)
	}
	w.check("undo refused")
	if got := len(w.masses(jan)); got != 2 {
		t.Fatalf("the refused undo changed the Masses: %d, want 2", got)
	}

	koledzyMass := w.plan(jan, koledzy, "2026-12-17 18:00", false)
	w.deleteSeries(again.SeriesID)
	w.check("second series deleted")
	w.expectPool(jan, "od chóru", "od sąsiadów")
	if code := w.undo(gone); code != http.StatusConflict {
		t.Fatalf("undo while „od kolegów” has its own Mass: %d, want 409", code)
	}
	w.deleteMass(koledzyMass.ID)
	if code := w.undo(gone); code != http.StatusSeeOther {
		t.Fatalf("undo once all orders are free: %d", code)
	}
	w.check("old series back")
	w.expectPool(jan, "od chóru")
	if code := w.undo(onlyFirst); code != http.StatusSeeOther {
		t.Fatalf("restoring the old 1/30: %d", code)
	}
	w.check("old 1/30 back")
	if got := len(w.masses(jan)); got != 5 {
		t.Fatalf("Jan has %d Masses with the series restored, want 5", got)
	}

	w.at("2026-12-10 12:00")
	stopped := w.stop(series, "delete")
	w.check("stopped after two Masses")
	w.expectPool(jan, "od chóru")
	if got := len(w.masses(jan)); got != 3 {
		t.Fatalf("Jan has %d Masses after stopping, want the single one and two celebrated", got)
	}
	if code := w.undo(stopped); code != http.StatusSeeOther {
		t.Fatalf("undoing the stop: %d", code)
	}
	w.check("stop undone")

	w.takeBack(jan, wnuki)
	w.removeOrder(jan, chor)
	w.check("pool tidied")
	w.expectPool(jan, "od wnuków")

	stale := getWeek(t, w.h, "/?week=2026-12-07&funeral=open&deceased="+strconv.Itoa(jan.ID)+"&undo=delete&u="+strconv.Itoa(sasiedzi.ID)).Body.String()
	if strings.Contains(stale, "Usunięto z puli zamówienie") {
		t.Error("an old „Cofnij” link offers to put an order of a running series back into the pool")
	}
	if rec := postRoute(t, "/funerals/{id}/delete", "/funerals/"+strconv.Itoa(jan.ID)+"/delete", w.h.deleteDeceased, url.Values{"week": {"2026-12-07"}}); rec.Code != http.StatusConflict {
		t.Errorf("deleting Jan with Masses and orders: %d, want 409", rec.Code)
	}
	if single.ID == 0 || w.order(bielow.ID).IntentionID != single.ID {
		t.Errorf("„od rodziny Bielów” lost its Mass: %+v", w.order(bielow.ID))
	}
	w.check("end")
}

type poolSetup struct {
	orders []funeral.Order
	masses []intentions.Intention
	series int
}

func TestPoolReturnMatrix(t *testing.T) {
	origins := []struct {
		name  string
		build func(w *poolWorld, d funeral.Deceased) poolSetup
	}{
		{"zwykła Msza z puli", func(w *poolWorld, d funeral.Deceased) poolSetup {
			o := w.addOrders(d, funeral.Order{OrderedBy: "od sąsiadów", Amount: 5000})
			return poolSetup{orders: o, masses: []intentions.Intention{w.plan(d, o[0], "2026-12-08 18:00", false)}}
		}},
		{"gregorianka z jednego zamówienia", func(w *poolWorld, d funeral.Deceased) poolSetup {
			o := w.addOrders(d, funeral.Order{OrderedBy: "od rodziny", Amount: 300000})
			first := w.plan(d, o[0], "2026-12-08 18:00", true)
			return poolSetup{orders: o, series: first.SeriesID, masses: []intentions.Intention{first, w.extend(first.SeriesID, "2026-12-09 18:00"), w.extend(first.SeriesID, "2026-12-14 18:00")}}
		}},
		{"gregorianka złożona z trzech", func(w *poolWorld, d funeral.Deceased) poolSetup {
			o := w.addOrders(d,
				funeral.Order{OrderedBy: "od rodziny Bielów", Amount: 10000},
				funeral.Order{OrderedBy: "od sąsiadów", Amount: 5000},
				funeral.Order{OrderedBy: "od kolegów"},
			)
			first := w.compose(d, o, "2026-12-08 18:00")
			return poolSetup{orders: o, series: first.SeriesID, masses: []intentions.Intention{first, w.extend(first.SeriesID, "2026-12-09 18:00"), w.extend(first.SeriesID, "2026-12-14 18:00")}}
		}},
	}

	all := func(s poolSetup) int { return len(s.orders) }
	none := func(poolSetup) int { return 0 }
	actions := []struct {
		name    string
		series  bool
		run     func(w *poolWorld, s poolSetup) int64
		returns func(s poolSetup) int
	}{
		{"usunięcie pierwszej Mszy", false, func(w *poolWorld, s poolSetup) int64 { return w.deleteMass(s.masses[0].ID) },
			func(s poolSetup) int {
				if s.series == 0 {
					return len(s.orders)
				}
				return 0
			}},
		{"usunięcie ostatniej Mszy serii", true, func(w *poolWorld, s poolSetup) int64 { return w.deleteMass(s.masses[len(s.masses)-1].ID) }, none},
		{"usunięcie całej serii", true, func(w *poolWorld, s poolSetup) int64 { return w.deleteSeries(s.series) }, all},
		{"wyczyszczenie tygodnia 7.12", false, func(w *poolWorld, s poolSetup) int64 { return w.clear("2026-12-07") },
			func(s poolSetup) int {
				if s.series == 0 {
					return len(s.orders)
				}
				return 0
			}},
		{"wyczyszczenie dwóch tygodni po kolei", true, func(w *poolWorld, s poolSetup) int64 {
			w.clear("2026-12-07")
			return w.clear("2026-12-14")
		}, all},
		{"przerwanie przed pierwszą Mszą z usunięciem", true, func(w *poolWorld, s poolSetup) int64 { return w.stop(s.series, "delete") }, all},
		{"przerwanie po pierwszej Mszy z usunięciem", true, func(w *poolWorld, s poolSetup) int64 {
			w.at("2026-12-08 20:00")
			return w.stop(s.series, "delete")
		}, none},
		{"przerwanie z zachowaniem Mszy", true, func(w *poolWorld, s poolSetup) int64 { return w.stop(s.series, "keep") }, none},
		{"próba odpięcia od zmarłego w edycji", false, func(w *poolWorld, s poolSetup) int64 {
			m := s.masses[0]
			form := url.Values{"week": {"2026-12-07"}, "day": {"2026-12-08"}, "time": {"18:00"}, "content": {m.Content}, "ordered_by": {m.OrderedBy}, "amount": {m.Amount.FormValue()}, "accepted": {m.AcceptedOn}}
			if s.series > 0 {
				form.Set("gregorian", "on")
			}
			if rec := postRoute(w.t, "/intentions/{id}", "/intentions/"+strconv.Itoa(m.ID), w.h.update, form); rec.Code != http.StatusSeeOther {
				w.t.Fatalf("editing: %d: %s", rec.Code, rec.Body.String())
			}
			if got := loadIntentionByID(w.t, w.h.db, m.ID); got.DeceasedID != m.DeceasedID {
				w.t.Errorf("the Mass was detached from the deceased: %+v", got)
			}
			return 0
		}, none},
	}

	for _, origin := range origins {
		for _, action := range actions {
			for _, then := range []string{"bez cofania", "Cofnij", "Cofnij po ponownym zaplanowaniu"} {
				if action.series && origin.name == "zwykła Msza z puli" {
					continue
				}
				t.Run(origin.name+"/"+action.name+"/"+then, func(t *testing.T) {
					w := newPoolWorld(t)
					d := w.deceased("Jan Kowalski")
					w.addOrders(w.deceased("Anna Nowak"), funeral.Order{OrderedBy: "od syna", Amount: 8000})
					s := origin.build(w, d)
					before := len(w.masses(d))
					w.check("setup")
					w.expectPool(d)

					batch := action.run(w, s)
					w.check(action.name)
					want := action.returns(s)
					pool, _ := funeral.Orders(w.h.db, d.ID)
					returned := 0
					for _, o := range pool {
						if o.InPool() {
							returned++
						}
					}
					if returned != want {
						t.Fatalf("%d orders back in the pool, want %d", returned, want)
					}

					switch {
					case then == "Cofnij" && batch > 0:
						if code := w.undo(batch); code != http.StatusSeeOther {
							t.Fatalf("Cofnij: %d", code)
						}
						w.check("Cofnij")
						w.expectPool(d)
						if after := len(w.masses(d)); after < before && !strings.Contains(action.name, "dwóch tygodni") {
							t.Errorf("%d Masses after Cofnij, want %d", after, before)
						}
						if code := w.undo(batch); code != http.StatusNotFound {
							t.Errorf("second Cofnij: %d, want 404", code)
						}
						w.check("second Cofnij")
					case then == "Cofnij po ponownym zaplanowaniu" && batch > 0 && want > 0:
						var free funeral.Order
						for _, o := range pool {
							if o.InPool() {
								free = o
								break
							}
						}
						w.plan(d, free, "2026-12-22 18:00", false)
						masses := len(w.masses(d))
						if code := w.undo(batch); code != http.StatusConflict {
							t.Fatalf("Cofnij with an order planned again: %d, want 409", code)
						}
						w.check("refused Cofnij")
						if got := len(w.masses(d)); got != masses {
							t.Errorf("refused Cofnij changed the Masses: %d, want %d", got, masses)
						}
					}
					w.expectPool(w.mustFindDeceased("Anna Nowak"), "od syna")
				})
			}
		}
	}
}

func (w *poolWorld) mustFindDeceased(name string) funeral.Deceased {
	w.t.Helper()

	var d funeral.Deceased
	if err := w.h.db.Where("name = ?", name).First(&d).Error; err != nil {
		w.t.Fatal(err)
	}

	return d
}
