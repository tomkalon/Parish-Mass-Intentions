package funeral

import (
	"testing"

	"go-parafia/internal/intentions"
)

func TestBoldFirstName(t *testing.T) {
	tests := []struct {
		content, name, want string
	}{
		{"+ Jan Kowalski", "Jan Kowalski", "2-5"},
		{"+ Łucja Żak w 30. dzień, od córki Łucji", "Łucja Żak", "2-7"},
		{"Od Jana za + Jan Kowalski", "Jan Kowalski", "13-16"},
		{"+ śp. Jan Kowalski", "śp. Jan Kowalski", "6-9"},
		{"+ Ks. Jan Kowalski", "Ks. Jan Kowalski", "6-9"},
		{"+ Jan i Maria Kowalscy", "Jan i Maria Kowalscy", "2-5,8-13"},
		{"+ Jan i Maria", "Jan i Maria", "2-5,8-13"},
		{"+ Jan Maria Kowalski", "Jan Maria Kowalski", "2-5"},
		{"+ Jan, mąż Anny", "Jan Kowalski", ""},
		{"+ Jan Kowalskiego", "Jan Kowalski", ""},
		{"Za parafian", "", ""},
	}
	for _, tt := range tests {
		if got := intentions.FormatBold(tt.content, BoldFirstName(tt.content, tt.name)); got != tt.want {
			t.Errorf("%q for %q = %q, want %q", tt.content, tt.name, got, tt.want)
		}
	}
}

func TestRenameKeepsBold(t *testing.T) {
	tests := []struct {
		content, bold, name, wantContent, want string
	}{
		{"+ Jan Kowlaski, od Anny", "2-5", "Jan Kowalski", "+ Jan Kowalski, od Anny", "2-5"},
		{"+ Jan Kowlaski, od Anny", "2-5", "Janusz Kowalski", "+ Janusz Kowalski, od Anny", "2-8"},
		{"+ Jan Kowlaski, od Anny", "2-14", "Janusz Kowalski", "+ Janusz Kowalski, od Anny", "2-17"},
		{"+ Jan Kowlaski, od Anny", "2-5", "Jan Maria Kowalski", "+ Jan Maria Kowalski, od Anny", "2-11"},
		{"+ Jan Kowlaski, od Anny", "19-23", "Janusz Kowalski", "+ Janusz Kowalski, od Anny", "22-26"},
	}
	for _, tt := range tests {
		db := newTestDB(t)
		if err := db.AutoMigrate(&seriesRow{}); err != nil {
			t.Fatal(err)
		}
		now := at(t, "2026-12-03 12:00")
		jan := newDeceased(t, db, "Jan Kowlaski", "2026-11-28", "", now)
		mass := intentions.Intention{MassAt: now, Content: tt.content, DeceasedID: jan.ID}
		mass.SetBold(intentions.ParseBold(mass.Content, tt.bold))
		if err := db.Create(&mass).Error; err != nil {
			t.Fatal(err)
		}

		if _, err := RenameInMasses(db, jan.ID, "Jan Kowlaski", tt.name); err != nil {
			t.Fatal(err)
		}
		var saved intentions.Intention
		db.First(&saved, mass.ID)
		if saved.Content != tt.wantContent || saved.BoldRanges() != tt.want {
			t.Errorf("%q bold %q renamed to %q = %q bold %q, want bold %q", tt.content, tt.bold, tt.name, saved.Content, saved.BoldRanges(), tt.want)
		}
	}
}
