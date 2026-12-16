package web

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go-parafia/internal/backup"
	"go-parafia/internal/database"
	"go-parafia/internal/funeral"
	"go-parafia/internal/intentions"
	"go-parafia/internal/settings"
)

func settingsBody(t *testing.T, h *handler, target string) string {
	t.Helper()

	rec := getSettings(t, h, target)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s: %d", target, rec.Code)
	}

	return rec.Body.String()
}

func TestSettingsOfferWipeAndTestData(t *testing.T) {
	h := newTestHandler(t, funeralNow)

	page := settingsBody(t, h, "/settings?week=2026-12-07")
	checkBody(t, page,
		`<li><a href="#baza">Baza danych</a></li>`,
		`<a class="button button-soft-danger" href="/settings?week=2026-12-07&amp;wipe=1#baza">Wyczyść bazę danych…</a>`,
		`<a class="button" href="/settings?demo=1&amp;week=2026-12-07#baza">Dodaj dane testowe…</a>`,
	)
	if strings.Contains(page, `name="confirm"`) {
		t.Error("the confirmation is shown before clicking the button")
	}

	wipe := settingsBody(t, h, "/settings?week=2026-12-07&wipe=1")
	checkBody(t, wipe,
		`<h2 class="dialog-title" id="dialog-title">Wyczyścić bazę danych?</h2>`,
		`<form class="dialog-phrase" method="post" action="/settings/wipe">`,
		`Aby potwierdzić, wpisz: <code class="phrase">PotwierdzamUsuwanieBazyDanych</code>`,
		`<button class="button button-danger" type="submit">Wyczyść bazę danych</button>`,
	)

	seedIntention(t, h.db, "2026-12-08 07:00", false, "Za parafian")
	busy := settingsBody(t, h, "/settings?week=2026-12-07")
	checkBody(t, busy, `<button class="button" type="button" disabled>Dodaj dane testowe…</button>`)
	checkBody(t, settingsBody(t, h, "/settings?demo=1"), `Dane testowe można dodać tylko do pustej bazy`)
}

func TestWipeNeedsTheExactPhrase(t *testing.T) {
	h := newTestHandler(t, funeralNow)
	seedIntention(t, h.db, "2026-12-08 07:00", false, "Za parafian")

	for _, phrase := range []string{"", "potwierdzamusuwaniebazydanych", "Potwierdzam", "PotwierdzamDaneTestowe"} {
		rec := postForm(t, h.wipeData, "/settings/wipe", url.Values{"week": {"2026-12-07"}, "confirm": {phrase}})
		if rec.Code != http.StatusUnprocessableEntity {
			t.Errorf("%q: %d, want 422", phrase, rec.Code)
		}
		checkBody(t, rec.Body.String(), `Wpisz dokładnie: PotwierdzamUsuwanieBazyDanych – baza nie została wyczyszczona.`, `<form class="dialog-phrase"`)
	}
	if has, _ := database.HasRecords(h.db); !has {
		t.Fatal("a wrong phrase cleared the database")
	}
}

func TestWipeBacksUpAndKeepsSettings(t *testing.T) {
	h := newTestHandler(t, funeralNow)
	if err := settings.SaveParish(h.db, settings.Setting{ParishName: "Parafia w Rzezawie", Address: "Rzezawa 1"}); err != nil {
		t.Fatal(err)
	}
	seedIntention(t, h.db, "2026-12-08 07:00", false, "Za parafian")
	seedDeceased(t, h, "Jan Kowalski", "2026-11-28", "", funeralNow)

	rec := postForm(t, h.wipeData, "/settings/wipe", url.Values{"week": {"2026-12-07"}, "confirm": {"  PotwierdzamUsuwanieBazyDanych "}})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("wipe: %d %s", rec.Code, rec.Body.String())
	}
	location := rec.Header().Get("Location")
	backup := "data-2026-12-03-120000-przed-czyszczeniem.db.bak"
	if !strings.Contains(location, "wiped="+backup) {
		t.Fatalf("Location = %q", location)
	}
	if info, err := os.Stat(filepath.Join(h.dataDir, backup)); err != nil || info.Size() == 0 {
		t.Fatalf("backup before clearing: %v", err)
	}

	if has, _ := database.HasRecords(h.db); has {
		t.Error("records left after clearing")
	}
	kept, _ := settings.Load(h.db)
	if kept.ParishName != "Parafia w Rzezawie" || kept.Address != "Rzezawa 1" {
		t.Errorf("settings after clearing = %+v", kept)
	}

	page := settingsBody(t, h, strings.Split(location, "#")[0])
	checkBody(t, page, `Wyczyszczono bazę danych: usunięto 1 wpis (z pustymi godzinami Mszy), 0 gregorianek, 1 listę „Po pogrzebie” i 0 świąt. Kopia sprzed czyszczenia: `+backup+` w folderze danych.`)
}

func TestTestDataOnlyIntoAnEmptyDatabase(t *testing.T) {
	h := newTestHandler(t, funeralNow)

	wrong := postForm(t, h.seedDemo, "/settings/demo", url.Values{"confirm": {"PotwierdzamUsuwanieBazyDanych"}})
	if wrong.Code != http.StatusUnprocessableEntity {
		t.Fatalf("wrong phrase: %d", wrong.Code)
	}
	checkBody(t, wrong.Body.String(), `Wpisz dokładnie: PotwierdzamDaneTestowe – nic nie dodano.`)

	rec := postForm(t, h.seedDemo, "/settings/demo", url.Values{"week": {"2026-12-07"}, "confirm": {"PotwierdzamDaneTestowe"}})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("demo: %d %s", rec.Code, rec.Body.String())
	}
	var count int64
	h.db.Model(&intentions.Intention{}).Where("is_placeholder = ?", false).Count(&count)
	if count < 50 {
		t.Errorf("only %d intentions after adding test data", count)
	}
	lists, _ := funeral.Lists(h.db, funeralNow)
	if len(lists) != 5 {
		t.Errorf("funeral lists = %d, want 5", len(lists))
	}
	page := settingsBody(t, h, strings.Split(rec.Header().Get("Location"), "#")[0])
	checkBody(t, page, `Dodano dane testowe: `, `3 gregorianki, 5 list „Po pogrzebie”`)

	again := postForm(t, h.seedDemo, "/settings/demo", url.Values{"confirm": {"PotwierdzamDaneTestowe"}})
	if again.Code != http.StatusConflict {
		t.Errorf("adding test data twice: %d, want 409", again.Code)
	}
	checkBody(t, again.Body.String(), `najpierw ją wyczyść`)

	week := getWeek(t, h, "/?week=2026-12-07").Body.String()
	checkBody(t, week, "Józef Mazur")
}

func TestWipeAndDemoRoutesTrackChanges(t *testing.T) {
	h := newTestHandler(t, funeralNow)

	rec := serveRouter(t, h.db, http.MethodPost, "/settings/demo", url.Values{"confirm": {"PotwierdzamDaneTestowe"}})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("demo through the router: %d", rec.Code)
	}
	rec = serveRouter(t, h.db, http.MethodPost, "/settings/wipe", url.Values{"confirm": {"PotwierdzamUsuwanieBazyDanych"}})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("wipe through the router: %d", rec.Code)
	}
	if has, _ := database.HasRecords(h.db); has {
		t.Error("records left after wiping through the router")
	}
}

func TestWipeAlsoLeavesACopyInTheBackupFolder(t *testing.T) {
	h := newTestHandler(t, funeralNow)
	folder := t.TempDir()
	if err := h.backups.SetDir(folder); err != nil {
		t.Fatal(err)
	}
	seedIntention(t, h.db, "2026-12-08 07:00", false, "Za parafian")

	checkBody(t, settingsBody(t, h, "/settings?wipe=1"), `także w folderze kopii`)

	rec := postForm(t, h.wipeData, "/settings/wipe", url.Values{"confirm": {"PotwierdzamUsuwanieBazyDanych"}})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("wipe: %d", rec.Code)
	}
	copied := filepath.Join(folder, "intencje-przed-czyszczeniem-2026-12-03-120000.db")
	if info, err := os.Stat(copied); err != nil || info.Size() == 0 {
		t.Fatalf("no copy in the backup folder: %v", err)
	}
	if days, _ := backup.DailyCopies(folder); len(days) != 0 {
		t.Errorf("the copy is taken for a daily copy (%v) and could be pruned", days)
	}
	checkBody(t, settingsBody(t, h, strings.Split(rec.Header().Get("Location"), "#")[0]), `Ta sama kopia jest też w folderze kopii jako intencje-przed-czyszczeniem-2026-12-03-120000.db.`)

	seedIntention(t, h.db, "2026-12-09 07:00", false, "Za parafian")
	if err := os.RemoveAll(folder); err != nil {
		t.Fatal(err)
	}
	rec = postForm(t, h.wipeData, "/settings/wipe", url.Values{"confirm": {"PotwierdzamUsuwanieBazyDanych"}})
	if rec.Code != http.StatusSeeOther || strings.Contains(rec.Header().Get("Location"), "wc=") {
		t.Errorf("wipe with the backup folder gone: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	if has, _ := database.HasRecords(h.db); has {
		t.Error("the wipe stopped because the backup folder was gone (the copy in the data folder is enough)")
	}
}
