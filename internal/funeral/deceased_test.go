package funeral

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"go-parafia/internal/intentions"
)

func newTestDB(t *testing.T) *gorm.DB {
	t.Helper()

	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "test.db")), &gorm.Config{})
	if err != nil {
		t.Fatalf("opening test database: %v", err)
	}
	err = db.AutoMigrate(&intentions.Intention{}, &Deceased{}, &Order{})
	if err != nil {
		t.Fatalf("migrating test database: %v", err)
	}

	return db
}

func at(t *testing.T, value string) time.Time {
	t.Helper()

	parsed, err := time.ParseInLocation(intentions.MassAtLayout, value, intentions.TimeZone)
	if err != nil {
		t.Fatalf("parsing %q: %v", value, err)
	}

	return parsed
}

func newDeceased(t *testing.T, db *gorm.DB, name, died, note string, created time.Time) Deceased {
	t.Helper()

	d := Deceased{Name: name, DiedOn: died, Note: note}
	if err := Create(db, &d, created); err != nil {
		t.Fatalf("Create: %v", err)
	}

	return d
}

func addMass(t *testing.T, db *gorm.DB, d Deceased, massAt string, outside bool, amount intentions.Grosze) {
	t.Helper()

	intention := intentions.Intention{MassAt: at(t, massAt), Content: "+ " + d.Name, IsDeceased: true, IsOutsideParish: outside, Amount: amount, DeceasedID: d.ID, OrderedBy: "od rodziny"}
	if err := db.Create(&intention).Error; err != nil {
		t.Fatalf("creating mass: %v", err)
	}
}

func TestCheck(t *testing.T) {
	tests := []struct {
		name, died, note string
		want             []string
	}{
		{"Jan Kowalski", "2025-01-01", "", nil},
		{"", "", "", []string{"name", "died"}},
		{"Jan", "1.01.2025", "", []string{"died"}},
		{"Jan", "2026-12-04", "", []string{"died"}},
		{"Jan", "2025-01-01", string(make([]rune, NoteMax+1)), []string{"note"}},
	}

	for _, tt := range tests {
		errs := Check(tt.name, tt.died, tt.note, "2026-12-03")
		if len(errs) != len(tt.want) {
			t.Errorf("Check(%q, %q) = %v, want errors for %v", tt.name, tt.died, errs, tt.want)
			continue
		}
		for _, field := range tt.want {
			if errs[field] == "" {
				t.Errorf("Check(%q, %q) has no error for %s", tt.name, tt.died, field)
			}
		}
	}
}

func TestListsStatuses(t *testing.T) {
	db := newTestDB(t)
	now := at(t, "2026-12-03 12:00")

	planned := newDeceased(t, db, "Jan Kowalski", "2026-11-20", "lat 84", at(t, "2026-11-22 10:00"))
	addMass(t, db, planned, "2026-11-25 18:00", false, 10000)
	addMass(t, db, planned, "2027-01-10 18:00", false, 5000)
	addMass(t, db, planned, "2026-12-20 07:00", true, 0)

	fresh := newDeceased(t, db, "Anna Nowak", "2026-11-30", "", at(t, "2026-12-01 09:00"))

	closed := newDeceased(t, db, "Józef Biel", "2026-06-01", "", at(t, "2026-06-03 09:00"))
	addMass(t, db, closed, "2026-09-10 18:00", false, 0)

	archived := newDeceased(t, db, "Maria Wiśniewska", "2025-10-01", "", at(t, "2025-10-03 09:00"))
	addMass(t, db, archived, "2026-01-15 18:00", false, 0)

	list, err := Lists(db, now)
	if err != nil {
		t.Fatalf("Lists: %v", err)
	}
	want := []struct {
		id     int
		status Status
	}{
		{fresh.ID, StatusOpen},
		{planned.ID, StatusOpen},
		{closed.ID, StatusClosed},
		{archived.ID, StatusArchived},
	}
	if len(list) != len(want) {
		t.Fatalf("Lists = %d, want %d", len(list), len(want))
	}
	for i, w := range want {
		if list[i].Deceased.ID != w.id || list[i].Status != w.status {
			t.Errorf("list[%d] = %s %v, want id %d status %v", i, list[i].Deceased.Name, list[i].Status, w.id, w.status)
		}
	}

	jan := list[1]
	if jan.Masses != 3 || jan.Done != 1 || jan.Planned() != 2 || jan.Outside != 1 || jan.Amount != 15000 || !jan.Last.Equal(at(t, "2027-01-10 18:00")) {
		t.Errorf("Jan = %+v, want 3 masses, 1 done, 1 outside, 150 zł, last on 10.01.2027", jan)
	}
	if !list[2].ClosedAt.Equal(at(t, "2026-09-10 18:00")) {
		t.Errorf("Józef closed at %v, want his last Mass", list[2].ClosedAt)
	}
	if !list[1].ClosedAt.IsZero() || !list[0].Empty() {
		t.Error("an open list has a closing date or Anna has masses")
	}
}

func TestReopenKeepsTheListOpenFor30Days(t *testing.T) {
	db := newTestDB(t)
	d := newDeceased(t, db, "Józef Biel", "2026-06-01", "", at(t, "2026-06-03 09:00"))
	addMass(t, db, d, "2026-09-10 18:00", false, 0)

	if err := Reopen(db, d.ID, at(t, "2026-12-03 12:00")); err != nil {
		t.Fatalf("Reopen: %v", err)
	}
	for when, want := range map[string]Status{
		"2026-12-20 12:00": StatusOpen,
		"2027-01-03 12:00": StatusClosed,
	} {
		s, err := Load(db, d.ID, at(t, when))
		if err != nil {
			t.Fatal(err)
		}
		if s.Status != want {
			t.Errorf("on %s status = %v, want %v", when, s.Status, want)
		}
	}

	addMass(t, db, d, "2027-02-01 18:00", false, 0)
	if s, _ := Load(db, d.ID, at(t, "2027-01-20 12:00")); s.Status != StatusOpen {
		t.Error("a Mass added after reopening does not keep the list open until it")
	}

	if err := Reopen(db, 999, at(t, "2026-12-03 12:00")); !errors.Is(err, ErrNotFound) {
		t.Errorf("Reopen(missing) = %v, want ErrNotFound", err)
	}
}

func TestSameNameSameDayStaySeparate(t *testing.T) {
	db := newTestDB(t)
	now := at(t, "2025-01-10 12:00")
	first := newDeceased(t, db, "Jan Kowalski", "2025-01-01", "lat 84", now)
	second := newDeceased(t, db, "Jan Kowalski", "2025-01-01", "z Bratucic", now)
	addMass(t, db, first, "2025-01-20 18:00", false, 0)
	addMass(t, db, second, "2025-01-21 18:00", false, 0)
	addMass(t, db, second, "2025-01-22 18:00", false, 0)

	for id, want := range map[int]int{first.ID: 1, second.ID: 2} {
		masses, err := Masses(db, id)
		if err != nil || len(masses) != want {
			t.Errorf("Masses(%d) = %d, %v; want %d", id, len(masses), err, want)
		}
	}
}

func TestUpdateAndDelete(t *testing.T) {
	db := newTestDB(t)
	now := at(t, "2025-01-10 12:00")
	d := newDeceased(t, db, "Jan Kowalski", "2025-01-01", "", now)

	d.Name, d.Note = "Jan Kowalski senior", "lat 84"
	if err := Update(db, d); err != nil {
		t.Fatalf("Update: %v", err)
	}
	if found, _ := Find(db, d.ID); found.Name != "Jan Kowalski senior" || found.Note != "lat 84" {
		t.Errorf("after Update = %+v", found)
	}
	if err := Update(db, Deceased{ID: 99, Name: "x"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("Update(missing) = %v, want ErrNotFound", err)
	}

	addMass(t, db, d, "2025-01-20 18:00", false, 0)
	if err := Delete(db, d.ID); !errors.Is(err, ErrNotEmpty) {
		t.Errorf("Delete with a Mass = %v, want ErrNotEmpty", err)
	}

	empty := newDeceased(t, db, "Anna Nowak", "2025-01-02", "", now)
	if err := Delete(db, empty.ID); err != nil {
		t.Errorf("Delete(empty) = %v", err)
	}
	if _, err := Find(db, empty.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("Find after Delete = %v, want ErrNotFound", err)
	}
}

func TestArchiveByHand(t *testing.T) {
	db := newTestDB(t)
	now := at(t, "2026-12-15 12:00")

	open := newDeceased(t, db, "Jan Kowalski", "2026-12-01", "", at(t, "2026-12-02 10:00"))
	addMass(t, db, open, "2027-01-10 18:00", false, 0)
	if err := AddOrders(db, open.ID, []Order{{OrderedBy: "od sąsiadów"}}, now); err != nil {
		t.Fatal(err)
	}
	closed := newDeceased(t, db, "Józef Biel", "2026-06-01", "", at(t, "2026-06-03 09:00"))
	addMass(t, db, closed, "2026-09-10 18:00", false, 0)

	status := func(id int) Summary {
		t.Helper()
		s, err := Load(db, id, now)
		if err != nil {
			t.Fatalf("Load(%d): %v", id, err)
		}
		return s
	}

	for _, d := range []Deceased{open, closed} {
		if err := Archive(db, d.ID, now); err != nil {
			t.Fatalf("Archive(%s): %v", d.Name, err)
		}
		s := status(d.ID)
		if s.Status != StatusArchived || !s.Manual || !s.ClosedAt.Equal(now) {
			t.Errorf("%s after Archive = status %v, manual %v, closed %v; want archived by hand now", d.Name, s.Status, s.Manual, s.ClosedAt)
		}
	}
	if s := status(open.ID); s.Pool != 1 || s.Masses != 1 {
		t.Errorf("archiving changed the list: %d Masses, %d in the pool", s.Masses, s.Pool)
	}

	if err := Unarchive(db, closed.ID); err != nil {
		t.Fatalf("Unarchive: %v", err)
	}
	if s := status(closed.ID); s.Status != StatusClosed || s.Manual {
		t.Errorf("after Unarchive = %v manual %v, want back to closed", s.Status, s.Manual)
	}

	if err := Reopen(db, open.ID, now); err != nil {
		t.Fatalf("Reopen: %v", err)
	}
	if s := status(open.ID); s.Status != StatusOpen || s.Manual {
		t.Errorf("after Reopen = %v manual %v, want open", s.Status, s.Manual)
	}

	for name, err := range map[string]error{"Archive": Archive(db, 99, now), "Unarchive": Unarchive(db, 99), "Reopen": Reopen(db, 99, now)} {
		if !errors.Is(err, ErrNotFound) {
			t.Errorf("%s(missing) = %v, want ErrNotFound", name, err)
		}
	}
}

func TestDeleteRefusesAListWithOnlyOrders(t *testing.T) {
	db := newTestDB(t)
	now := at(t, "2026-12-15 12:00")
	d := newDeceased(t, db, "Jan Kowalski", "2026-12-01", "", now)
	if err := AddOrders(db, d.ID, []Order{{OrderedBy: "od sąsiadów"}}, now); err != nil {
		t.Fatal(err)
	}

	if err := Delete(db, d.ID); !errors.Is(err, ErrNotEmpty) {
		t.Errorf("Delete with an order in the pool = %v, want ErrNotEmpty", err)
	}
	if _, err := Find(db, d.ID); err != nil {
		t.Errorf("deceased gone: %v", err)
	}
	if err := Delete(db, 99); !errors.Is(err, ErrNotFound) {
		t.Errorf("Delete(missing) = %v, want ErrNotFound", err)
	}
}

func TestRenameInMasses(t *testing.T) {
	db := newTestDB(t)
	if err := db.AutoMigrate(&seriesRow{}); err != nil {
		t.Fatal(err)
	}
	now := at(t, "2026-12-03 12:00")
	jan := newDeceased(t, db, "Jan Kowlaski", "2026-11-28", "", now)
	anna := newDeceased(t, db, "Anna Kowlaski", "2026-11-28", "", now)
	addMass(t, db, jan, "2026-12-08 18:00", false, 0)
	addMass(t, db, jan, "2026-12-09 18:00", false, 0)
	addMass(t, db, anna, "2026-12-10 18:00", false, 0)
	db.Create(&seriesRow{ID: 7, Content: "+ Jan Kowlaski"})
	db.Create(&seriesRow{ID: 8, Content: "+ Jan Kowlaski"})
	db.Model(&intentions.Intention{}).Where("deceased_id = ? AND mass_at > ?", jan.ID, at(t, "2026-12-09 00:00")).Updates(map[string]any{"series_id": 7, "content": "+ Jan Kowlaski w 30. dzień"})

	if n, err := MassesNamed(db, jan.ID, "Jan Kowlaski"); err != nil || n != 2 {
		t.Fatalf("MassesNamed = %d, %v; want 2", n, err)
	}

	changed, err := RenameInMasses(db, jan.ID, "Jan Kowlaski", "Jan Kowalski")
	if err != nil || changed != 2 {
		t.Fatalf("RenameInMasses = %d, %v; want 2", changed, err)
	}
	var masses []intentions.Intention
	db.Order("mass_at").Find(&masses)
	want := []string{"+ Jan Kowalski", "+ Jan Kowalski w 30. dzień", "+ Anna Kowlaski"}
	for i, m := range masses {
		if m.Content != want[i] {
			t.Errorf("Mass %d = %q, want %q", i+1, m.Content, want[i])
		}
	}
	var series []seriesRow
	db.Order("id").Find(&series)
	if series[0].Content != "+ Jan Kowalski" || series[1].Content != "+ Jan Kowlaski" {
		t.Errorf("series = %+v, want only Jan's renamed", series)
	}

	if n, _ := RenameInMasses(db, jan.ID, "Jan Kowalski", "Jan Kowalski"); n != 0 {
		t.Errorf("renaming to the same name changed %d", n)
	}
}

type seriesRow struct {
	ID      int
	Content string
}

func (seriesRow) TableName() string {
	return "gregorian_series"
}

func TestReplaceName(t *testing.T) {
	tests := []struct{ text, old, name, want string }{
		{"+ Anna Nowak", "Anna Nowak", "Anna Nowakowska", "+ Anna Nowakowska"},
		{"+ Anna Nowakowska", "Anna Nowak", "Anna Nowakowska", "+ Anna Nowakowska"},
		{"+ Anna Nowak-Lis i Anna Nowak", "Anna Nowak", "Anna Nowak-Lis", "+ Anna Nowak-Lis i Anna Nowak-Lis"},
		{"+ ks. Jan Lis, Jan Lis", "Jan Lis", "ks. Jan Lis", "+ ks. Jan Lis, ks. Jan Lis"},
		{"+ Jan Kowalski senior", "Jan Kowalski", "Jan Kowalski senior", "+ Jan Kowalski senior"},
		{"+Józef Żak.", "Józef Żak", "Józef Rak", "+Józef Rak."},
	}
	for _, tt := range tests {
		if got := replaceName(tt.text, tt.old, tt.name); got != tt.want {
			t.Errorf("replaceName(%q, %q, %q) = %q, want %q", tt.text, tt.old, tt.name, got, tt.want)
		}
	}
}
