package funeral

import (
	"errors"
	"slices"
	"testing"

	"go-parafia/internal/intentions"
)

func TestOrdersPool(t *testing.T) {
	db := newTestDB(t)
	now := at(t, "2026-12-03 12:00")
	jan := newDeceased(t, db, "Jan Kowalski", "2026-11-28", "", at(t, "2026-11-29 10:00"))
	other := newDeceased(t, db, "Anna Nowak", "2026-11-29", "", at(t, "2026-11-29 10:00"))

	err := AddOrders(db, jan.ID, []Order{
		{OrderedBy: "od rodziny Bielów", Amount: 10000, AcceptedOn: "2026-11-30"},
		{OrderedBy: "od sąsiadów", Amount: 5000, AcceptedOn: "2026-11-30"},
		{OrderedBy: "od kolegów z pracy", Amount: 20000, AcceptedOn: "2026-11-30"},
	}, now)
	if err != nil {
		t.Fatalf("AddOrders: %v", err)
	}
	if err := AddOrders(db, 99, []Order{{OrderedBy: "x"}}, now); !errors.Is(err, ErrNotFound) {
		t.Errorf("AddOrders(missing deceased) = %v, want ErrNotFound", err)
	}

	list, err := Orders(db, jan.ID)
	if err != nil || len(list) != 3 || list[0].DeceasedID != jan.ID || !list[0].InPool() {
		t.Fatalf("Orders = %+v, %v", list, err)
	}

	if err := HandOver(db, jan.ID, []int{list[1].ID, list[2].ID}, "o. Paweł, Kraków", "2026-12-02"); err != nil {
		t.Fatalf("HandOver: %v", err)
	}
	if err := HandOver(db, jan.ID, []int{list[1].ID}, "ktoś", "2026-12-02"); !errors.Is(err, ErrOrderTaken) {
		t.Errorf("handing over twice = %v, want ErrOrderTaken", err)
	}
	if err := HandOver(db, other.ID, []int{list[0].ID}, "ktoś", "2026-12-02"); !errors.Is(err, ErrOrderTaken) {
		t.Errorf("handing over another deceased's order = %v, want ErrOrderTaken", err)
	}

	s, err := Load(db, jan.ID, now)
	if err != nil {
		t.Fatal(err)
	}
	if s.Pool != 1 || s.PoolAmount != 10000 || s.Handed != 2 || s.HandedAmount != 25000 || s.Empty() {
		t.Errorf("summary = %+v, want 1 in the pool (100 zł) and 2 handed over (250 zł)", s)
	}

	if err := ReturnToPool(db, jan.ID, list[1].ID); err != nil {
		t.Fatalf("ReturnToPool: %v", err)
	}
	if err := ReturnToPool(db, jan.ID, list[0].ID); !errors.Is(err, ErrOrderTaken) {
		t.Errorf("returning an order already in the pool = %v, want ErrOrderTaken", err)
	}

	planned := intentions.Intention{ID: 7}
	if err := TakeOrders(db, jan.ID, []int{list[0].ID, list[1].ID, list[0].ID}, planned); err != nil {
		t.Fatalf("TakeOrders: %v", err)
	}
	if left, _ := Orders(db, jan.ID); len(left) != 1 || left[0].ID != list[2].ID {
		t.Errorf("Orders after planning = %+v, want only the handed over one", left)
	}
	if err := TakeOrders(db, jan.ID, []int{list[0].ID}, planned); !errors.Is(err, ErrOrderTaken) {
		t.Errorf("taking twice = %v, want ErrOrderTaken", err)
	}
	if err := TakeOrders(db, jan.ID, []int{list[2].ID}, planned); !errors.Is(err, ErrOrderTaken) {
		t.Errorf("taking a handed over order = %v, want ErrOrderTaken", err)
	}
	if err := DeleteOrder(db, jan.ID, list[0].ID); !errors.Is(err, ErrOrderTaken) {
		t.Errorf("deleting a planned order = %v, want ErrOrderTaken", err)
	}
	if err := HandOver(db, jan.ID, []int{list[0].ID}, "ktoś", "2026-12-02"); !errors.Is(err, ErrOrderTaken) {
		t.Errorf("handing over a planned order = %v, want ErrOrderTaken", err)
	}
	if _, err := FindDeletedOrder(db, jan.ID, list[0].ID); !errors.Is(err, ErrOrderTaken) {
		t.Errorf("a planned order looks deleted: %v", err)
	}
	if orders, err := PlannedOrders(db, planned); err != nil || len(orders) != 2 {
		t.Errorf("PlannedOrders = %+v, %v, want two orders", orders, err)
	}

	if err := DeleteOrder(db, jan.ID, list[2].ID); err != nil {
		t.Fatalf("DeleteOrder: %v", err)
	}
	if err := DeleteOrder(db, jan.ID, list[2].ID); !errors.Is(err, ErrOrderTaken) {
		t.Errorf("deleting twice = %v, want ErrOrderTaken", err)
	}
}

func TestPoolKeepsTheListOpenAndBlocksDelete(t *testing.T) {
	db := newTestDB(t)
	d := newDeceased(t, db, "Józef Biel", "2026-01-01", "", at(t, "2026-01-02 10:00"))
	if err := AddOrders(db, d.ID, []Order{{OrderedBy: "od rodziny"}}, at(t, "2026-01-02 10:00")); err != nil {
		t.Fatal(err)
	}

	s, err := Load(db, d.ID, at(t, "2026-12-03 12:00"))
	if err != nil {
		t.Fatal(err)
	}
	if s.Status != StatusOpen {
		t.Errorf("status = %v, want open while orders wait in the pool", s.Status)
	}
	if err := Delete(db, d.ID); !errors.Is(err, ErrNotEmpty) {
		t.Errorf("Delete with an order = %v, want ErrNotEmpty", err)
	}
}

func TestReleaseReturnsOrdersOfDeletedMasses(t *testing.T) {
	db := newTestDB(t)
	now := at(t, "2026-12-03 12:00")
	jan := newDeceased(t, db, "Jan Kowalski", "2026-11-28", "", now)
	err := AddOrders(db, jan.ID, []Order{
		{OrderedBy: "od sąsiadów", Amount: 5000},
		{OrderedBy: "od rodziny Bielów", Amount: 10000},
		{OrderedBy: "od kolegów", Amount: 6000},
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	list, _ := Orders(db, jan.ID)

	save := func(massAt string, series int) intentions.Intention {
		intention := intentions.Intention{MassAt: at(t, massAt), Content: "+ Jan Kowalski", IsDeceased: true, IsGregorian: series > 0, SeriesID: series, DeceasedID: jan.ID}
		if err := intentions.Save(db, &intention); err != nil {
			t.Fatal(err)
		}
		return intention
	}
	single := save("2026-12-07 07:00", 0)
	first := save("2026-12-08 18:00", 5)
	second := save("2026-12-09 18:00", 5)
	if err := TakeOrders(db, jan.ID, []int{list[0].ID}, single); err != nil {
		t.Fatal(err)
	}
	if err := TakeOrders(db, jan.ID, []int{list[1].ID, list[2].ID}, first); err != nil {
		t.Fatal(err)
	}
	if orders, _ := PlannedOrders(db, second); len(orders) != 2 {
		t.Errorf("orders of a later Mass of a series made from the pool = %+v, want both", orders)
	}

	released, err := Release(db, []intentions.Intention{first})
	if err != nil || len(released) != 0 {
		t.Fatalf("deleting 1/30 while the series goes on released %v, %v", released, err)
	}

	err = db.Delete(&first).Error
	if err != nil {
		t.Fatal(err)
	}
	released, err = Release(db, []intentions.Intention{second, single})
	if err != nil {
		t.Fatal(err)
	}
	if len(released[single.ID]) != 1 || len(released[second.ID]) != 2 {
		t.Fatalf("released = %v, want the single order on its Mass and both series orders on the series' first deleted Mass", released)
	}
	if pool, _ := Orders(db, jan.ID); len(pool) != 3 || !pool[0].InPool() || !pool[2].InPool() {
		t.Errorf("pool after deleting = %+v, want all three orders back", pool)
	}
}

func TestUpdateOrderOnlyWhileNotPlanned(t *testing.T) {
	db := newTestDB(t)
	now := at(t, "2026-12-03 12:00")
	jan := newDeceased(t, db, "Jan Kowalski", "2026-11-28", "", now)
	anna := newDeceased(t, db, "Anna Nowak", "2026-11-28", "", now)
	err := AddOrders(db, jan.ID, []Order{
		{OrderedBy: "od sąsiadow", Amount: 5000, AcceptedOn: "2026-12-01"},
		{OrderedBy: "od kolegów", Amount: 6000, AcceptedOn: "2026-12-01"},
		{OrderedBy: "od chóru", Amount: 4000, AcceptedOn: "2026-12-01"},
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	list, _ := Orders(db, jan.ID)
	pool, handed, planned := list[0], list[1], list[2]
	if err := HandOver(db, jan.ID, []int{handed.ID}, "o. Paweł", "2026-12-02"); err != nil {
		t.Fatal(err)
	}
	if err := TakeOrders(db, jan.ID, []int{planned.ID}, intentions.Intention{ID: 9}); err != nil {
		t.Fatal(err)
	}

	pool.OrderedBy, pool.Amount, pool.AcceptedOn = "od sąsiadów", 7000, "2026-11-30"
	if err := UpdateOrder(db, jan.ID, pool); err != nil {
		t.Fatalf("UpdateOrder(pool): %v", err)
	}
	handed.OrderedBy, handed.HandedTo, handed.HandedOn = "od kolegów z pracy", "o. Paweł, Kraków", "2026-12-03"
	if err := UpdateOrder(db, jan.ID, handed); err != nil {
		t.Fatalf("UpdateOrder(handed): %v", err)
	}
	got, _ := Orders(db, jan.ID)
	if got[0].OrderedBy != "od sąsiadów" || got[0].Amount != 7000 || got[0].AcceptedOn != "2026-11-30" || !got[0].InPool() {
		t.Errorf("pool order = %+v", got[0])
	}
	if got[1].OrderedBy != "od kolegów z pracy" || got[1].HandedTo != "o. Paweł, Kraków" || got[1].HandedOn != "2026-12-03" {
		t.Errorf("handed order = %+v", got[1])
	}

	for name, o := range map[string]Order{
		"a planned order":                  planned,
		"another deceased's order":         {ID: pool.ID, OrderedBy: "x"},
		"a pool order as if handed":        {ID: pool.ID, OrderedBy: "x", HandedTo: "ktoś"},
		"a handed order as if in the pool": {ID: handed.ID, OrderedBy: "x"},
	} {
		deceased := jan.ID
		if name == "another deceased's order" {
			deceased = anna.ID
		}
		if err := UpdateOrder(db, deceased, o); !errors.Is(err, ErrOrderTaken) {
			t.Errorf("updating %s = %v, want ErrOrderTaken", name, err)
		}
	}
	if after, _ := Orders(db, jan.ID); len(after) != 2 || after[0].OrderedBy != "od sąsiadów" || after[1].OrderedBy != "od kolegów z pracy" || after[1].HandedTo != "o. Paweł, Kraków" {
		t.Errorf("a refused update changed something: %+v", after)
	}
}

func TestSetSeriesOrders(t *testing.T) {
	db := newTestDB(t)
	now := at(t, "2026-12-03 12:00")
	jan := newDeceased(t, db, "Jan Kowalski", "2026-11-28", "", now)
	anna := newDeceased(t, db, "Anna Nowak", "2026-11-28", "", now)
	if err := AddOrders(db, jan.ID, []Order{{OrderedBy: "od rodziny", Amount: 10000}, {OrderedBy: "od sąsiadów", Amount: 5000}, {OrderedBy: "od chóru", Amount: 2000}, {OrderedBy: "od wnuków"}}, now); err != nil {
		t.Fatal(err)
	}
	if err := AddOrders(db, anna.ID, []Order{{OrderedBy: "od syna"}}, now); err != nil {
		t.Fatal(err)
	}
	pool, _ := Orders(db, jan.ID)
	if err := TakeOrders(db, jan.ID, []int{pool[0].ID, pool[1].ID}, intentions.Intention{SeriesID: 7}); err != nil {
		t.Fatal(err)
	}

	added, removed, err := SetSeriesOrders(db, jan.ID, 7, []int{pool[1].ID, pool[2].ID})
	if err != nil {
		t.Fatalf("SetSeriesOrders: %v", err)
	}
	if len(added) != 1 || added[0].ID != pool[2].ID || len(removed) != 1 || removed[0].ID != pool[0].ID {
		t.Fatalf("added %+v, removed %+v", added, removed)
	}
	in, _ := SeriesOrders(db, jan.ID, 7)
	if len(in) != 2 || in[0].ID != pool[1].ID || in[1].ID != pool[2].ID {
		t.Errorf("series orders = %+v", in)
	}
	if o, _ := FindOrder(db, jan.ID, pool[0].ID); !o.InPool() {
		t.Errorf("removed order is not back in the pool: %+v", o)
	}

	other, _ := Orders(db, anna.ID)
	if _, _, err := SetSeriesOrders(db, jan.ID, 7, []int{pool[1].ID, other[0].ID}); !errors.Is(err, ErrOrderTaken) {
		t.Errorf("adding another deceased's order = %v, want ErrOrderTaken", err)
	}
	if err := TakeOrders(db, jan.ID, []int{pool[3].ID}, intentions.Intention{SeriesID: 8}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := SetSeriesOrders(db, jan.ID, 7, []int{pool[3].ID}); !errors.Is(err, ErrOrderTaken) {
		t.Errorf("taking an order of another series = %v, want ErrOrderTaken", err)
	}

	if _, removed, err := SetSeriesOrders(db, jan.ID, 7, nil); err != nil || len(removed) != 2 {
		t.Errorf("emptying: removed %d, err %v", len(removed), err)
	}
}

func TestOrdersInSeries(t *testing.T) {
	db := newTestDB(t)
	now := at(t, "2026-12-03 12:00")
	jan := newDeceased(t, db, "Jan Kowalski", "2026-11-28", "", now)
	anna := newDeceased(t, db, "Anna Nowak", "2026-11-28", "", now)
	if err := AddOrders(db, jan.ID, []Order{{OrderedBy: "od rodziny"}, {OrderedBy: "od sąsiadów"}, {OrderedBy: "od chóru"}, {OrderedBy: "od wnuków"}, {OrderedBy: "od koleżanek"}}, now); err != nil {
		t.Fatal(err)
	}
	if err := AddOrders(db, anna.ID, []Order{{OrderedBy: "od syna"}}, now); err != nil {
		t.Fatal(err)
	}
	pool, _ := Orders(db, jan.ID)
	other, _ := Orders(db, anna.ID)
	for _, take := range []struct {
		deceased int
		ids      []int
		planned  intentions.Intention
	}{
		{jan.ID, []int{pool[2].ID, pool[0].ID}, intentions.Intention{SeriesID: 7}},
		{jan.ID, []int{pool[1].ID}, intentions.Intention{SeriesID: 9}},
		{jan.ID, []int{pool[3].ID}, intentions.Intention{ID: 40}},
		{anna.ID, []int{other[0].ID}, intentions.Intention{SeriesID: 7}},
	} {
		if err := TakeOrders(db, take.deceased, take.ids, take.planned); err != nil {
			t.Fatal(err)
		}
	}
	if err := DeleteOrder(db, jan.ID, pool[4].ID); err != nil {
		t.Fatal(err)
	}

	got, err := OrdersInSeries(db, jan.ID)
	if err != nil {
		t.Fatalf("OrdersInSeries: %v", err)
	}
	names := func(list []Order) []string {
		var out []string
		for _, o := range list {
			out = append(out, o.OrderedBy)
		}
		return out
	}
	if len(got) != 2 || !slices.Equal(names(got[7]), []string{"od rodziny", "od chóru"}) || !slices.Equal(names(got[9]), []string{"od sąsiadów"}) {
		t.Errorf("orders in series = %v / %v (%d series), want series 7: rodziny, chóru; series 9: sąsiadów", names(got[7]), names(got[9]), len(got))
	}
}

func TestHandedOrdersOnlyForMassesOutsideTheParish(t *testing.T) {
	db := newTestDB(t)
	now := at(t, "2026-12-03 12:00")
	jan := newDeceased(t, db, "Jan Kowalski", "2026-11-28", "", now)
	if err := AddOrders(db, jan.ID, []Order{{OrderedBy: "od wnuków"}}, now); err != nil {
		t.Fatal(err)
	}
	list, _ := Orders(db, jan.ID)
	if err := HandOver(db, jan.ID, []int{list[0].ID}, "o. Paweł", "2026-12-02"); err != nil {
		t.Fatal(err)
	}
	if o, _ := FindOrder(db, jan.ID, list[0].ID); !o.Handed() || o.InPool() {
		t.Fatalf("handed order = %+v", o)
	}

	if err := TakeOrders(db, jan.ID, []int{list[0].ID}, intentions.Intention{ID: 5}); !errors.Is(err, ErrOrderTaken) {
		t.Errorf("a parish Mass took a handed order: %v", err)
	}
	if err := TakeOrders(db, jan.ID, []int{list[0].ID}, intentions.Intention{ID: 5, IsOutsideParish: true}); err != nil {
		t.Fatalf("an outside Mass could not take a handed order: %v", err)
	}
	o, _ := FindOrder(db, jan.ID, list[0].ID)
	if o.Handed() || o.IntentionID != 5 || o.HandedTo != "o. Paweł" {
		t.Errorf("planned handed order = %+v", o)
	}
	handed, err := HandedMasses(db, jan.ID)
	if err != nil || handed[5] != "o. Paweł" {
		t.Errorf("HandedMasses = %v, %v", handed, err)
	}

	if _, err := Release(db, []intentions.Intention{{ID: 5}}); err != nil {
		t.Fatal(err)
	}
	if o, _ := FindOrder(db, jan.ID, list[0].ID); !o.Handed() {
		t.Errorf("after deleting its Mass the order is not handed again: %+v", o)
	}
}
