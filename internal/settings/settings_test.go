package settings

import (
	"path/filepath"
	"reflect"
	"slices"
	"testing"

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

	err = db.AutoMigrate(&Setting{})
	if err != nil {
		t.Fatalf("migrating test database: %v", err)
	}

	return db
}

func TestLoadFromEmptyDatabase(t *testing.T) {
	setting, err := Load(newTestDB(t))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	if setting.SelectedScheduleID != 0 {
		t.Errorf("SelectedScheduleID = %d, want 0", setting.SelectedScheduleID)
	}
}

func TestSaveScheduleAndLoad(t *testing.T) {
	db := newTestDB(t)

	err := SaveSchedule(db, 2)
	if err != nil {
		t.Fatalf("SaveSchedule: %v", err)
	}

	setting, err := Load(db)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if setting.SelectedScheduleID != 2 {
		t.Errorf("SelectedScheduleID = %d, want 2", setting.SelectedScheduleID)
	}
}

func TestSaveScheduleTwiceKeepsOneRow(t *testing.T) {
	db := newTestDB(t)

	for _, id := range []int{2, 1} {
		err := SaveSchedule(db, id)
		if err != nil {
			t.Fatalf("SaveSchedule(%d): %v", id, err)
		}
	}

	var count int64
	err := db.Model(&Setting{}).Count(&count).Error
	if err != nil {
		t.Fatalf("counting settings: %v", err)
	}
	if count != 1 {
		t.Errorf("rows = %d, want 1", count)
	}

	setting, err := Load(db)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if setting.SelectedScheduleID != 1 {
		t.Errorf("SelectedScheduleID = %d, want the last saved 1", setting.SelectedScheduleID)
	}
}

func TestLoadDatabaseError(t *testing.T) {
	db := newTestDB(t)

	err := db.Migrator().DropTable(&Setting{})
	if err != nil {
		t.Fatalf("dropping settings table: %v", err)
	}

	_, err = Load(db)
	if err == nil {
		t.Error("Load error = nil, want an error without the settings table")
	}
}

func TestLoadDefaultParishName(t *testing.T) {
	setting, err := Load(newTestDB(t))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	if setting.ParishName != DefaultParishName {
		t.Errorf("ParishName = %q, want the default %q", setting.ParishName, DefaultParishName)
	}
}

func TestSaveScheduleKeepsParish(t *testing.T) {
	db := newTestDB(t)
	parish := Setting{
		ParishName:  "Parafia św. Jana",
		Address:     "ul. Kościelna 1, 32-765 Rzezawa",
		FeastImport: FeastImport{SkipOtherDays: true},
	}

	err := SaveParish(db, parish)
	if err != nil {
		t.Fatalf("SaveParish: %v", err)
	}
	err = SaveSchedule(db, 2)
	if err != nil {
		t.Fatalf("SaveSchedule: %v", err)
	}

	got, err := Load(db)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	want := parish
	want.ID = settingID
	want.SelectedScheduleID = 2
	want.QuickAmounts = DefaultQuickAmounts
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Load = %+v, want %+v", got, want)
	}
}

func TestSaveParishKeepsSchedule(t *testing.T) {
	db := newTestDB(t)

	err := SaveSchedule(db, 2)
	if err != nil {
		t.Fatalf("SaveSchedule: %v", err)
	}
	err = SaveParish(db, Setting{ParishName: "Parafia św. Jana", FeastImport: FeastImport{SkipFeasts: true, SkipMemorials: true}})
	if err != nil {
		t.Fatalf("SaveParish: %v", err)
	}
	err = SaveParish(db, Setting{ParishName: "Parafia św. Jana", FeastImport: FeastImport{SkipMemorials: true}})
	if err != nil {
		t.Fatalf("SaveParish: %v", err)
	}

	got, err := Load(db)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got.SelectedScheduleID != 2 {
		t.Errorf("SelectedScheduleID = %d, want 2 (SaveParish must not touch it)", got.SelectedScheduleID)
	}
	if want := (FeastImport{SkipMemorials: true}); got.FeastImport != want {
		t.Errorf("FeastImport = %+v, want %+v (unchecked again → false saved)", got.FeastImport, want)
	}
}

func TestLoadDefaultQuickAmounts(t *testing.T) {
	db := newTestDB(t)

	setting, err := Load(db)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !slices.Equal(setting.QuickAmounts, DefaultQuickAmounts) {
		t.Errorf("QuickAmounts = %v, want the defaults %v", setting.QuickAmounts, DefaultQuickAmounts)
	}

	setting.QuickAmounts[0] = 1
	again, err := Load(db)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if again.QuickAmounts[0] != DefaultQuickAmounts[0] || DefaultQuickAmounts[0] != 5000 {
		t.Error("changing the loaded quick amounts changed the defaults")
	}
}

func TestSaveParishQuickAmounts(t *testing.T) {
	db := newTestDB(t)
	amounts := []intentions.Grosze{7000, 10000, 30000}

	err := SaveParish(db, Setting{ParishName: "Parafia św. Jana", QuickAmounts: amounts})
	if err != nil {
		t.Fatalf("SaveParish: %v", err)
	}
	err = SaveSchedule(db, 2)
	if err != nil {
		t.Fatalf("SaveSchedule: %v", err)
	}

	got, err := Load(db)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !slices.Equal(got.QuickAmounts, amounts) {
		t.Errorf("QuickAmounts = %v, want %v (SaveSchedule must not touch them)", got.QuickAmounts, amounts)
	}

	err = SaveParish(db, Setting{ParishName: "Parafia św. Jana"})
	if err != nil {
		t.Fatalf("SaveParish: %v", err)
	}
	got, err = Load(db)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !slices.Equal(got.QuickAmounts, DefaultQuickAmounts) {
		t.Errorf("QuickAmounts = %v after saving none, want the defaults %v", got.QuickAmounts, DefaultQuickAmounts)
	}
}

func TestQuickAmountsColumnIsJSON(t *testing.T) {
	db := newTestDB(t)

	err := SaveParish(db, Setting{ParishName: "Parafia św. Jana", QuickAmounts: []intentions.Grosze{5000, 15050}})
	if err != nil {
		t.Fatalf("SaveParish: %v", err)
	}

	var raw string
	err = db.Raw("SELECT quick_amounts FROM settings WHERE id = ?", settingID).Scan(&raw).Error
	if err != nil {
		t.Fatalf("reading quick_amounts: %v", err)
	}
	if raw != "[5000,15050]" {
		t.Errorf("quick_amounts column = %q, want %q", raw, "[5000,15050]")
	}
}

func TestSavePrintHiddenKeepsOtherSettings(t *testing.T) {
	db := newTestDB(t)

	err := SaveParish(db, Setting{ParishName: "Parafia św. Jana"})
	if err != nil {
		t.Fatalf("SaveParish: %v", err)
	}
	err = SaveSchedule(db, 3)
	if err != nil {
		t.Fatalf("SaveSchedule: %v", err)
	}
	err = SavePrintHidden(db, "only")
	if err != nil {
		t.Fatalf("SavePrintHidden: %v", err)
	}
	err = SaveParish(db, Setting{ParishName: "Parafia św. Jana"})
	if err != nil {
		t.Fatalf("SaveParish: %v", err)
	}

	got, err := Load(db)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got.PrintHidden != "only" || got.ParishName != "Parafia św. Jana" || got.SelectedScheduleID != 3 {
		t.Errorf("setting = %+v, want PrintHidden only, the parish name and schedule 3 kept", got)
	}
}

func TestSaveCalendarMarksKeepsOtherSettings(t *testing.T) {
	db := newTestDB(t)

	err := SavePrintHidden(db, "only")
	if err != nil {
		t.Fatalf("SavePrintHidden: %v", err)
	}
	err = SaveCalendarMarks(db, "dots")
	if err != nil {
		t.Fatalf("SaveCalendarMarks: %v", err)
	}

	got, err := Load(db)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got.CalendarMarks != "dots" || got.PrintHidden != "only" {
		t.Errorf("CalendarMarks, PrintHidden = %q, %q, want dots, only", got.CalendarMarks, got.PrintHidden)
	}
}

func TestSaveThemeKeepsSchedule(t *testing.T) {
	db := newTestDB(t)
	if err := SaveSchedule(db, 2); err != nil {
		t.Fatalf("SaveSchedule: %v", err)
	}

	if err := SaveTheme(db, "night"); err != nil {
		t.Fatalf("SaveTheme: %v", err)
	}

	setting, err := Load(db)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if setting.Theme != "night" || setting.SelectedScheduleID != 2 {
		t.Errorf("Theme = %q, SelectedScheduleID = %d; want night, 2", setting.Theme, setting.SelectedScheduleID)
	}
}

func TestSavePrintLook(t *testing.T) {
	db := newTestDB(t)
	if err := SaveTheme(db, "night"); err != nil {
		t.Fatalf("SaveTheme: %v", err)
	}

	setting, err := Load(db)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if setting.PrintFont != "" || setting.PrintPercent() != 100 {
		t.Fatalf("default print look = %q %d%%, want built-in font at 100%%", setting.PrintFont, setting.PrintPercent())
	}

	tests := []struct {
		font      string
		scale     int
		wantScale int
	}{
		{font: "Georgia", scale: 130, wantScale: 130},
		{font: "Times New Roman", scale: 150, wantScale: 150},
		{font: "Arial", scale: 135, wantScale: 100},
		{font: "Arial", scale: 400, wantScale: 100},
		{font: "", scale: 100, wantScale: 100},
	}
	for _, tt := range tests {
		if err := SavePrintLook(db, tt.font, tt.scale); err != nil {
			t.Fatalf("SavePrintLook(%q, %d): %v", tt.font, tt.scale, err)
		}
		setting, err := Load(db)
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if setting.PrintFont != tt.font || setting.PrintPercent() != tt.wantScale {
			t.Errorf("after SavePrintLook(%q, %d): %q %d%%, want %q %d%%", tt.font, tt.scale, setting.PrintFont, setting.PrintPercent(), tt.font, tt.wantScale)
		}
		if setting.Theme != "night" {
			t.Errorf("Theme = %q, want night kept", setting.Theme)
		}
	}
}

func TestSaveFuneralGregJoinedKeepsOtherSettings(t *testing.T) {
	db := newTestDB(t)

	if got, _ := Load(db); got.FuneralGregJoined {
		t.Fatal("a new database prints gregorian orders joined, want split by default")
	}
	err := SavePrintHidden(db, "only")
	if err != nil {
		t.Fatalf("SavePrintHidden: %v", err)
	}
	err = SaveFuneralGregJoined(db, true)
	if err != nil {
		t.Fatalf("SaveFuneralGregJoined: %v", err)
	}

	got, err := Load(db)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !got.FuneralGregJoined || got.PrintHidden != "only" {
		t.Errorf("FuneralGregJoined, PrintHidden = %v, %q, want true, only", got.FuneralGregJoined, got.PrintHidden)
	}

	err = SaveFuneralGregJoined(db, false)
	if err != nil {
		t.Fatalf("SaveFuneralGregJoined: %v", err)
	}
	if got, _ := Load(db); got.FuneralGregJoined {
		t.Error("FuneralGregJoined stayed true after saving false")
	}
}

func TestSavePrintAddressHidden(t *testing.T) {
	db := newTestDB(t)
	if err := SaveParish(db, Setting{ParishName: "Parafia", Address: "Rzezawa 1"}); err != nil {
		t.Fatal(err)
	}

	if got, _ := Load(db); got.PrintedAddress() != "Rzezawa 1" {
		t.Fatalf("default PrintedAddress = %q, want the address", got.PrintedAddress())
	}
	for _, hidden := range []bool{true, false} {
		if err := SavePrintAddressHidden(db, hidden); err != nil {
			t.Fatal(err)
		}
		got, err := Load(db)
		if err != nil {
			t.Fatal(err)
		}
		if got.PrintAddressHidden != hidden || got.Address != "Rzezawa 1" || (got.PrintedAddress() == "") != hidden {
			t.Errorf("hidden %v: saved %v, Address %q, PrintedAddress %q", hidden, got.PrintAddressHidden, got.Address, got.PrintedAddress())
		}
	}
}
