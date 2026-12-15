package demo

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"go-parafia/internal/calendar"
	"go-parafia/internal/funeral"
	"go-parafia/internal/gregorian"
	"go-parafia/internal/intentions"
	"go-parafia/internal/masses"
	"go-parafia/internal/settings"
	"go-parafia/internal/trash"
)

var now = time.Date(2026, 12, 15, 10, 0, 0, 0, intentions.TimeZone)

func newDB(t *testing.T) (*gorm.DB, masses.Schedule) {
	t.Helper()

	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "test.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	err = db.AutoMigrate(&intentions.Intention{}, &settings.Setting{}, &calendar.Day{}, &calendar.FeastImport{}, &gregorian.Series{}, &trash.Entry{}, &funeral.Deceased{}, &funeral.Order{})
	if err != nil {
		t.Fatal(err)
	}
	if err := masses.Migrate(db); err != nil {
		t.Fatal(err)
	}
	if err := masses.SeedDefaults(db); err != nil {
		t.Fatal(err)
	}
	list, err := masses.Load(db)
	if err != nil || len(list) == 0 {
		t.Fatalf("schedules: %v, %v", list, err)
	}

	return db, list[0]
}

func TestSeedBuildsARichParish(t *testing.T) {
	db, schedule := newDB(t)

	summary, err := Seed(db, now, schedule)
	if err != nil {
		t.Fatalf("Seed: %v", err)
	}
	if summary.Intentions < 200 || summary.Series != 3 || summary.Deceased != 5 || summary.Orders != 14 || summary.Feasts < 10 {
		t.Errorf("summary = %+v", summary)
	}
	var stored int64
	db.Model(&intentions.Intention{}).Where("is_placeholder = ?", false).Count(&stored)
	if int(stored) != summary.Intentions {
		t.Errorf("stored %d intentions, summary says %d", stored, summary.Intentions)
	}

	validate := intentions.NewValidator()
	var all []intentions.Intention
	db.Where("is_placeholder = ?", false).Find(&all)
	byMass := map[int64][]intentions.Intention{}
	for _, i := range all {
		input := intentions.Input{
			MassAt:     i.MassAt.In(intentions.TimeZone).Format(intentions.MassAtLayout),
			Content:    i.Content,
			Amount:     i.Amount,
			AcceptedOn: i.AcceptedOn,
			OrderedBy:  i.OrderedBy,
		}
		if err := validate.Struct(input); err != nil {
			t.Errorf("intention %d %q is not valid: %v", i.ID, i.Content, err)
		}
		if i.AcceptedOn > now.Format(intentions.DateLayout) {
			t.Errorf("intention %d accepted in the future: %s", i.ID, i.AcceptedOn)
		}
		if !i.IsOutsideParish {
			byMass[i.MassAt.Unix()] = append(byMass[i.MassAt.Unix()], i)
		}
	}
	for _, list := range byMass {
		for _, i := range list {
			if i.IsGregorian && len(list) > 1 {
				t.Errorf("gregorian %q shares its Mass at %s with %d other intentions", i.Content, i.MassAt, len(list)-1)
			}
		}
	}

	series, err := gregorian.Active(db, now)
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for _, s := range series {
		counts[s.Series.Content] = s.Count()
		if s.Count() > gregorian.Length {
			t.Errorf("series %q has %d Masses", s.Series.Content, s.Count())
		}
	}
	if counts["+ Józef Mazur"] != 30 || counts["+ Maria Nowak"] != 9 {
		t.Errorf("active series = %v, want Józef 30/30 and Maria 9/30", counts)
	}

	lists, err := funeral.Lists(db, now)
	if err != nil {
		t.Fatal(err)
	}
	status := map[string]funeral.Status{}
	pool := map[string]int{}
	for _, l := range lists {
		status[l.Deceased.Name], pool[l.Deceased.Name] = l.Status, l.Pool
	}
	want := map[string]funeral.Status{
		"Jan Kowalski": funeral.StatusOpen, "Maria Nowak": funeral.StatusOpen, "Krzysztof Lewandowski": funeral.StatusOpen,
		"Stanisław Wiśniewski": funeral.StatusClosed, "Helena Zielińska": funeral.StatusArchived,
	}
	for name, s := range want {
		if status[name] != s {
			t.Errorf("%s: status %v, want %v", name, status[name], s)
		}
	}
	if pool["Jan Kowalski"] != 4 || pool["Maria Nowak"] != 1 {
		t.Errorf("pool = %v, want Jan 4 and Maria 1", pool)
	}

	var loaded int64
	db.Table("loaded_weeks").Count(&loaded)
	if loaded != 2*weeksAround+1 {
		t.Errorf("loaded weeks = %d, want %d", loaded, 2*weeksAround+1)
	}
}

func TestSeedRefusesARealDatabaseAndIsRepeatable(t *testing.T) {
	db, schedule := newDB(t)
	first, err := Seed(db, now, schedule)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Seed(db, now, schedule); !errors.Is(err, ErrNotEmpty) {
		t.Errorf("second Seed = %v, want ErrNotEmpty", err)
	}

	other, schedule2 := newDB(t)
	second, err := Seed(other, now, schedule2)
	if err != nil {
		t.Fatal(err)
	}
	if first != second {
		t.Errorf("seeding twice gave %+v and %+v", first, second)
	}

	empty, schedule3 := newDB(t)
	if err := empty.Create(&funeral.Deceased{Name: "Prawdziwy wpis"}).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := Seed(empty, now, schedule3); !errors.Is(err, ErrNotEmpty) {
		t.Errorf("Seed over a deceased = %v, want ErrNotEmpty", err)
	}
}
