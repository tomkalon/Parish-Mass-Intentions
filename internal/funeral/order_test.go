package funeral

import (
	"errors"
	"testing"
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

	taken, err := TakeOrders(db, jan.ID, []int{list[0].ID, list[1].ID, list[0].ID})
	if err != nil || len(taken) != 2 || taken[0].OrderedBy != "od rodziny Bielów" {
		t.Fatalf("TakeOrders = %+v, %v", taken, err)
	}
	if _, err := TakeOrders(db, jan.ID, []int{list[0].ID}); !errors.Is(err, ErrOrderTaken) {
		t.Errorf("taking twice = %v, want ErrOrderTaken", err)
	}
	if _, err := TakeOrders(db, jan.ID, []int{list[2].ID}); !errors.Is(err, ErrOrderTaken) {
		t.Errorf("taking a handed over order = %v, want ErrOrderTaken", err)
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
