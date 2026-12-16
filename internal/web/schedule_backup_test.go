package web

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"go-parafia/internal/masses"
)

func TestScheduleChangesKeepABackup(t *testing.T) {
	h := newTestHandler(t, funeralNow)
	count := func() int {
		t.Helper()
		files, _ := filepath.Glob(filepath.Join(h.dataDir, "*.db.bak"))
		return len(files)
	}

	dialog := settingsBody(t, h, "/settings?week=2026-12-07&delete_schedule=2")
	checkBody(t, dialog, `<p class="hint">Przed usunięciem program zapisze kopię danych (plik .bak w folderze danych).</p>`)

	rec := postRoute(t, "/settings/schedules/{id}/delete", "/settings/schedules/2/delete", h.deleteSchedule, url.Values{"week": {"2026-12-07"}})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("delete schedule: %d", rec.Code)
	}
	location := rec.Header().Get("Location")
	if !strings.Contains(location, "bak=data-2026-12-03-120000-przed-usunieciem-porzadku.db.bak") {
		t.Errorf("Location = %q", location)
	}
	if _, err := os.Stat(filepath.Join(h.dataDir, "data-2026-12-03-120000-przed-usunieciem-porzadku.db.bak")); err != nil {
		t.Fatalf("no backup before deleting a schedule: %v", err)
	}
	checkBody(t, settingsBody(t, h, strings.Split(location, "#")[0]), `Przed tą zmianą zapisano kopię danych: data-2026-12-03-120000-przed-usunieciem-porzadku.db.bak w folderze danych.`)

	if rec := postRoute(t, "/settings/schedules/{id}/delete", "/settings/schedules/99/delete", h.deleteSchedule, url.Values{"week": {"2026-12-07"}}); rec.Code != http.StatusNotFound {
		t.Errorf("deleting a missing schedule: %d", rec.Code)
	}
	if count() != 1 {
		t.Errorf("a refused delete wrote a backup: %d files", count())
	}

	h.now = func() time.Time { return funeralNow.Add(time.Minute) }
	rec = postRoute(t, "/settings/schedules/restore", "/settings/schedules/restore", h.restoreSchedules, url.Values{"week": {"2026-12-07"}})
	if rec.Code != http.StatusSeeOther || !strings.Contains(rec.Header().Get("Location"), "przed-przywroceniem-porzadkow.db.bak") {
		t.Fatalf("restore: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	if count() != 2 {
		t.Errorf("backups after restoring defaults = %d, want 2", count())
	}

	h.dataDir = filepath.Join(h.dataDir, "brak-folderu")
	schedules, _ := masses.Load(h.db)
	before := len(schedules)
	rec = postRoute(t, "/settings/schedules/{id}/delete", "/settings/schedules/"+strconv.Itoa(schedules[0].ID)+"/delete", h.deleteSchedule, url.Values{"week": {"2026-12-07"}})
	if rec.Code != http.StatusInternalServerError {
		t.Errorf("delete without a possible backup: %d, want 500", rec.Code)
	}
	if after, _ := masses.Load(h.db); len(after) != before {
		t.Error("the schedule was deleted although the backup failed")
	}
}
