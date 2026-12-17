package database

import (
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"go-parafia/internal/calendar"
	"go-parafia/internal/demo"
	"go-parafia/internal/funeral"
	"go-parafia/internal/gregorian"
	"go-parafia/internal/intentions"
	"go-parafia/internal/masses"
	"go-parafia/internal/settings"
	"go-parafia/internal/trash"
	"go-parafia/internal/website"
)

func TestClearRecordsKeepsSettingsAndSchedules(t *testing.T) {
	db := openTestDB(t, filepath.Join(t.TempDir(), "data.db"))
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, intentions.TimeZone)

	setting := settings.Setting{ParishName: "Parafia św. Leopolda", Address: "Rzezawa 1", QuickAmounts: []intentions.Grosze{5000}}
	if err := settings.SaveParish(db, setting); err != nil {
		t.Fatal(err)
	}
	if err := settings.SaveTheme(db, "night"); err != nil {
		t.Fatal(err)
	}
	schedules, err := masses.Load(db)
	if err != nil || len(schedules) == 0 {
		t.Fatalf("schedules: %v", err)
	}
	if empty, err := HasRecords(db); err != nil || empty {
		t.Fatalf("HasRecords on a fresh database = %v, %v", empty, err)
	}
	if _, err := demo.Seed(db, now, schedules[0]); err != nil {
		t.Fatal(err)
	}
	var first intentions.Intention
	db.Where("is_placeholder = ?", false).First(&first)
	if _, err := trash.Move(db, []intentions.Intention{first}, time.Time{}, now); err != nil {
		t.Fatal(err)
	}
	if has, _ := HasRecords(db); !has {
		t.Fatal("HasRecords = false after seeding")
	}
	if err := website.SaveSent(db, website.Sent{Week: "2026-12-14", SiteID: 1, Version: 1, Status: website.StatusPublished, Fingerprint: "a", SentAt: now}); err != nil {
		t.Fatal(err)
	}

	cleared, err := ClearRecords(db)
	if err != nil {
		t.Fatalf("ClearRecords: %v", err)
	}
	if cleared.Intentions < 200 || cleared.Series != 3 || cleared.Deceased != 5 || cleared.Feasts == 0 {
		t.Errorf("cleared = %+v", cleared)
	}

	for name, model := range map[string]any{
		"intentions": &intentions.Intention{}, "series": &gregorian.Series{}, "deceased": &funeral.Deceased{},
		"feasts": &calendar.Day{}, "feast imports": &calendar.FeastImport{}, "trash": &trash.Entry{}, "sent to the website": &website.Sent{},
	} {
		var count int64
		if err := db.Model(model).Count(&count).Error; err != nil || count != 0 {
			t.Errorf("%s left: %d (%v)", name, count, err)
		}
	}
	var orders, loaded int64
	db.Unscoped().Model(&funeral.Order{}).Count(&orders)
	db.Table("loaded_weeks").Count(&loaded)
	if orders != 0 || loaded != 0 {
		t.Errorf("orders %d, loaded weeks %d left", orders, loaded)
	}
	if has, _ := HasRecords(db); has {
		t.Error("HasRecords = true after clearing")
	}

	kept, err := settings.Load(db)
	if err != nil || kept.ParishName != "Parafia św. Leopolda" || kept.Address != "Rzezawa 1" || kept.Theme != "night" {
		t.Errorf("settings after clearing = %+v, %v", kept, err)
	}
	after, err := masses.Load(db)
	if err != nil || len(after) != len(schedules) {
		t.Fatalf("schedules after clearing: %d of %d, %v", len(after), len(schedules), err)
	}
	for i := range after {
		if len(after[i].Fixed) != len(schedules[i].Fixed) || !reflect.DeepEqual(after[i].Masses, schedules[i].Masses) {
			t.Errorf("schedule %q changed by clearing", after[i].Name)
		}
	}
}
