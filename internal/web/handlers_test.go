package web

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/go-chi/chi/v5"
	"gorm.io/gorm"

	"go-parafia/internal/backup"
	"go-parafia/internal/calendar"
	"go-parafia/internal/draft"
	"go-parafia/internal/funeral"
	"go-parafia/internal/gcatholic"
	"go-parafia/internal/gregorian"
	"go-parafia/internal/intentions"
	"go-parafia/internal/masses"
	"go-parafia/internal/settings"
	"go-parafia/internal/trash"
	"go-parafia/internal/update"
	"go-parafia/internal/website"
)

var testSchedules = []masses.Schedule{
	{Name: "Porządek zwykły", Masses: [7][]string{time.Monday: {"06:30", "18:00"}, time.Sunday: {"07:00", "10:00"}}},
	{Name: "Wakacje", Masses: [7][]string{time.Sunday: {"09:00"}}},
}

func newTestHandler(t *testing.T, now time.Time) *handler {
	t.Helper()

	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "test.db")), &gorm.Config{})
	if err != nil {
		t.Fatalf("opening test database: %v", err)
	}

	err = db.AutoMigrate(&intentions.Intention{}, &settings.Setting{}, &calendar.Day{}, &calendar.FeastImport{}, &gregorian.Series{}, &trash.Entry{}, &funeral.Deceased{}, &funeral.Order{}, &website.Sent{})
	if err != nil {
		t.Fatalf("migrating test database: %v", err)
	}
	err = masses.Migrate(db)
	if err != nil {
		t.Fatalf("migrating schedules: %v", err)
	}
	for _, s := range testSchedules {
		_, err = masses.Save(db, s)
		if err != nil {
			t.Fatalf("saving schedule %q: %v", s.Name, err)
		}
	}

	backups, err := backup.Load(db, filepath.Join(t.TempDir(), "kopia.json"))
	if err != nil {
		t.Fatalf("loading backups: %v", err)
	}

	dataDir := t.TempDir()

	return &handler{
		db:       db,
		now:      func() time.Time { return now },
		validate: intentions.NewValidator(),
		fetchCelebrations: func(context.Context, int) ([]gcatholic.Celebration, error) {
			return nil, errors.New("no network in tests")
		},
		dataDir: dataDir,
		backups: backups,
		drafts:  draft.NewStore(filepath.Join(dataDir, draft.FileName)),
		updater: update.New("1.0.0", "", nil),
	}
}

func getWeek(t *testing.T, h *handler, target string) *httptest.ResponseRecorder {
	t.Helper()

	req := httptest.NewRequest(http.MethodGet, target, nil)
	rec := httptest.NewRecorder()
	h.week(rec, req)

	return rec
}

func TestWeekDefaultsToUpcomingWeek(t *testing.T) {
	tests := []struct {
		name        string
		now         time.Time
		wantHeading string
	}{
		{
			name:        "thursday shows the week from next monday",
			now:         time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone),
			wantHeading: `<span class="visually-hidden">Tydzień 2 – 8 listopada 2026</span>`,
		},
		{
			name:        "monday shows the week from next monday",
			now:         time.Date(2026, 11, 2, 7, 0, 0, 0, intentions.TimeZone),
			wantHeading: `<span class="visually-hidden">Tydzień 9 – 15 listopada 2026</span>`,
		},
		{
			name:        "sunday shows the week from the next day",
			now:         time.Date(2026, 11, 8, 20, 0, 0, 0, intentions.TimeZone),
			wantHeading: `<span class="visually-hidden">Tydzień 9 – 15 listopada 2026</span>`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := getWeek(t, newTestHandler(t, tt.now), "/")

			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
			}

			body := rec.Body.String()
			if !strings.Contains(body, tt.wantHeading) {
				t.Errorf("body does not contain %q", tt.wantHeading)
			}
			if !strings.Contains(body, `aria-current="true"`) {
				t.Error(`upcoming week link is not marked with aria-current="true"`)
			}
		})
	}
}

func TestWeekSelectedByQuery(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))

	rec := getWeek(t, h, "/?week=2026-11-11")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if got, want := rec.Header().Get("Content-Type"), "text/html; charset=utf-8"; got != want {
		t.Errorf("Content-Type = %q, want %q", got, want)
	}

	body := rec.Body.String()
	for _, want := range []string{
		`<link rel="stylesheet" href="/static/app.css">`,
		`<script src="/static/app.js" defer></script>`,
		`<span class="visually-hidden">Tydzień 9 – 15 listopada 2026</span>`,
		`href="/?week=2026-11-02"`,
		`href="/?week=2026-11-16"`,
		`id="d-2026-11-09"`,
		`id="d-2026-11-15"`,
		"Poniedziałek 9.11.",
		"Niedziela 15.11.",
		"W tym tygodniu nie ma jeszcze żadnych intencji.",
		`<a class="button button-primary button-large" href="/?new=1&amp;week=2026-11-09">+ Dodaj intencję</a>`,
		`<a class="button toolbar-print" href="/print?week=2026-11-09" title="Wydruk tego tygodnia">`,
		`<span class="toolbar-print-label">Drukuj</span>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body does not contain %q", want)
		}
	}

	if got := strings.Count(body, "brak intencji"); got != 7 {
		t.Errorf(`"brak intencji" appears %d times, want 7`, got)
	}
	if strings.Contains(body, "aria-current") {
		t.Error("a week other than the upcoming one must not be marked with aria-current")
	}
	if strings.Contains(body, `id="panel-title"`) {
		t.Error("panel is open without new=1")
	}
	if strings.Contains(body, `class="pill"`) {
		t.Error("day pills are rendered without an open form")
	}
}

func TestWeekWithNewIntentionPanel(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))
	seedIntention(t, h.db, "2026-11-03 18:00", false, "+ Wiesław Więckiewicz")

	rec := getWeek(t, h, "/?week=2026-11-02&new=1&day=2026-11-03&time=18:00")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}

	body := rec.Body.String()
	for _, want := range []string{
		`<body class="has-panel">`,
		`<h2 class="panel-title" id="panel-title">Nowa intencja</h2>`,
		`<form class="panel-form" method="post" action="/intentions" data-new>`,
		`<input type="hidden" name="week" value="2026-11-02">`,
		`<legend class="label">Dzień · 2.11 – 8.11.2026</legend>`,
		`value="2026-11-03" checked required>`,
		`<option value="18:00" selected>18:00</option>`,
		`<a class="panel-close" href="/?week=2026-11-02" aria-label="Zamknij" data-close data-discard><svg class="close-icon"`,
		`<section class="day is-selected" id="d-2026-11-03">`,
		`<span class="pill">wybrany w formularzu</span>`,
		`<div class="mass is-selected" data-time="18:00" data-count="1" data-gregorian="0">`,
		// html/template writes & in attributes as &amp;.
		`href="/?day=2026-10-27&amp;new=1&amp;time=18%3A00&amp;week=2026-10-26"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body does not contain %q", want)
		}
	}

	if got := strings.Count(body, " checked "); got != 1 {
		t.Errorf("%d days are checked, want 1", got)
	}
	if got := strings.Count(body, `<span class="pill">wybrany w formularzu</span>`); got != 7 {
		t.Errorf("day pills = %d, want 7 (CSS shows only the selected one, JS moves the selection)", got)
	}
}

func TestWeekShowsIntentions(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))
	seedIntention(t, h.db, "2026-11-02 06:30", false, "++ Jan i Rozalia Leżanka")
	seedIntention(t, h.db, "2026-11-02 06:30", true, "+ Anna Kutyba (greg.)")
	seedIntention(t, h.db, "2026-11-04 18:00", false, "<script>alert(1)</script>")

	rec := getWeek(t, h, "/")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}

	body := rec.Body.String()
	for _, want := range []string{
		`<h3 class="mass-time">6:30</h3>`,
		// html/template escapes "+" as "&#43;"; the browser still shows "+".
		`<span class="intention-text">&#43;&#43; Jan i Rozalia Leżanka</span>`,
		`<a class="action" href="/?edit=1&amp;week=2026-11-02" aria-label="Edytuj intencję 1. z godz. 6:30"><svg`,
		`<a class="action action-delete" href="/?delete=1&amp;week=2026-11-02" aria-label="Usuń intencję 1. z godz. 6:30"><svg`,
		`<span class="outside-title">Poza parafią</span> <span class="outside-note">odprawiane gdzie indziej · nie zajmują tej Mszy · na wydruku pod napisem „poza parafią”</span>`,
		`<span class="intention-text">(&#43; Anna Kutyba (greg.))</span>`,
		`<span class="print-state" title="Na wydruku w nawiasie, pod Mszą o tej godzinie">w nawiasie</span>`,
		`<div class="mass-columns" aria-hidden="true"><span>Godz.</span>`,
		`<a class="action" href="/?edit=2&amp;week=2026-11-02" aria-label="Edytuj intencję poza parafią 1. z godz. 6:30"><svg`,
		`<h3 class="mass-time">18:00</h3>`,
		"&lt;script&gt;alert(1)&lt;/script&gt;",
		`<a class="button-small" href="/?day=2026-11-02&amp;new=1&amp;week=2026-11-02" aria-label="Dodaj intencję – Poniedziałek 2.11.">+ Dodaj</a>`,
		`<a class="add-mass" href="/?day=2026-11-02&amp;new=1&amp;time=06%3A30&amp;week=2026-11-02" aria-label="Dodaj intencję na godz. 6:30"><svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="3.2" stroke-linecap="round" aria-hidden="true" focusable="false"><path d="M12 4.5v15M4.5 12h15"/></svg></a>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body does not contain %q", want)
		}
	}

	if strings.Contains(body, "<script>alert(1)") {
		t.Error("intention content is not escaped")
	}
	if got := strings.Count(body, "brak intencji"); got != 5 {
		t.Errorf(`"brak intencji" appears %d times, want 5`, got)
	}
	if strings.Contains(body, "W tym tygodniu nie ma jeszcze żadnych intencji.") {
		t.Error("week with intentions must not show the empty week message")
	}
}

func seedIntention(t *testing.T, db *gorm.DB, massAt string, outside bool, content string) {
	t.Helper()

	intention := newIntention(t, 0, massAt, outside, content)
	err := db.Create(&intention).Error
	if err != nil {
		t.Fatalf("creating intention: %v", err)
	}
}

func TestWeekRejectsInvalidDate(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))

	for _, target := range []string{
		"/?week=bzdura",
		"/?week=2026-02-30",
		"/?week=02.11.2026",
	} {
		t.Run(target, func(t *testing.T) {
			rec := getWeek(t, h, target)

			if rec.Code != http.StatusBadRequest {
				t.Errorf("status = %d, want %d", rec.Code, http.StatusBadRequest)
			}
		})
	}
}

func TestWeekDatabaseError(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))

	err := h.db.Migrator().DropTable(&intentions.Intention{})
	if err != nil {
		t.Fatalf("dropping intentions table: %v", err)
	}

	rec := getWeek(t, h, "/")

	if rec.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusInternalServerError)
	}
}

func TestStaticFiles(t *testing.T) {
	router := chi.NewRouter()
	RegisterRoutes(router, nil, Options{})

	req := httptest.NewRequest(http.MethodGet, "/static/app.css", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if got, want := rec.Header().Get("Content-Type"), "text/css; charset=utf-8"; got != want {
		t.Errorf("Content-Type = %q, want %q", got, want)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-cache" {
		t.Errorf("Cache-Control = %q, want no-cache so an update never shows old styles", got)
	}
	if !strings.Contains(rec.Body.String(), "--accent: #1E5FD0;") {
		t.Error("app.css does not contain the --accent token")
	}
	if !strings.Contains(rec.Body.String(), ".segmented input,\n.segmented input:disabled {\n\tposition: absolute;\n\topacity: 0;") {
		t.Error("a disabled radio of a segmented control shows through (the global :disabled opacity wins)")
	}
	if !strings.Contains(rec.Body.String(), "flex: none;\n\twhite-space: nowrap;") {
		t.Error("app.css does not keep buttons on one line (flex: none, white-space: nowrap)")
	}
}

func TestFontFilesAreEmbedded(t *testing.T) {
	router := chi.NewRouter()
	RegisterRoutes(router, nil, Options{})

	for _, name := range []string{"plus-jakarta-sans-latin.woff2", "plus-jakarta-sans-latin-ext.woff2", "OFL.txt"} {
		req := httptest.NewRequest(http.MethodGet, "/static/fonts/"+name, nil)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Errorf("%s: status = %d, want %d", name, rec.Code, http.StatusOK)
		}
		if strings.HasSuffix(name, ".woff2") && !strings.HasPrefix(rec.Body.String(), "wOF2") {
			t.Errorf("%s is not a WOFF2 file", name)
		}
	}
}

func postIntention(t *testing.T, h *handler, form url.Values) *httptest.ResponseRecorder {
	t.Helper()

	req := httptest.NewRequest(http.MethodPost, "/intentions", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	h.create(rec, req)

	return rec
}

func validForm() url.Values {
	return url.Values{
		"week":    {"2026-11-02"},
		"day":     {"2026-11-03"},
		"time":    {"18:00"},
		"content": {"  + Jan Kowalski  "},
		"outside": {"on"},
	}
}

func countIntentions(t *testing.T, db *gorm.DB) int64 {
	t.Helper()

	var count int64
	err := db.Model(&intentions.Intention{}).Count(&count).Error
	if err != nil {
		t.Fatalf("counting intentions: %v", err)
	}

	return count
}

func TestCreateIntention(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))

	rec := postIntention(t, h, validForm())

	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusSeeOther)
	}
	if got, want := rec.Header().Get("Location"), "/?week=2026-11-02&saved=1#i-1"; got != want {
		t.Errorf("Location = %q, want %q", got, want)
	}

	var saved []intentions.Intention
	err := h.db.Find(&saved).Error
	if err != nil {
		t.Fatalf("finding intentions: %v", err)
	}
	if len(saved) != 1 {
		t.Fatalf("intentions in db = %d, want 1", len(saved))
	}

	got := saved[0]
	if want := time.Date(2026, 11, 3, 18, 0, 0, 0, intentions.TimeZone); !got.MassAt.Equal(want) {
		t.Errorf("MassAt = %v, want %v", got.MassAt, want)
	}
	if want := "+ Jan Kowalski"; got.Content != want {
		t.Errorf("Content = %q, want %q", got.Content, want)
	}
	if !got.IsOutsideParish {
		t.Error("IsOutsideParish = false, want true")
	}
}

func TestCreateIntentionRedirectsToWeekOfTheDay(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))
	form := validForm()
	form.Set("day", "2026-11-15")

	rec := postIntention(t, h, form)

	if got, want := rec.Header().Get("Location"), "/?week=2026-11-09&saved=1#i-1"; got != want {
		t.Errorf("Location = %q, want %q", got, want)
	}
}

func TestCreateIntentionInvalid(t *testing.T) {
	tests := []struct {
		name   string
		change func(form url.Values)
		want   []string
	}{
		{
			name: "nothing filled in",
			change: func(form url.Values) {
				form.Del("day")
				form.Del("time")
				form.Set("content", "")
			},
			want: []string{
				`<p class="field-error" id="day-error">Pole jest wymagane.</p>`,
				`<p class="field-error" id="time-error">Pole jest wymagane.</p>`,
				`<p class="field-error" id="content-error">Pole jest wymagane.</p>`,
			},
		},
		{
			name:   "time not on a quarter hour keeps the other values",
			change: func(form url.Values) { form.Set("time", "18:10") },
			want: []string{
				`<p class="field-error" id="time-error">Godzina musi być pełnym kwadransem (:00, :15, :30, :45).</p>`,
				`aria-invalid="true" aria-describedby="time-error"`,
				`<option value="18:10" selected>18:10</option>`,
				`value="2026-11-03" checked`,
				`&#43; Jan Kowalski`,
				`name="outside" checked`,
			},
		},
		{
			name:   "whitespace only content",
			change: func(form url.Values) { form.Set("content", "   ") },
			want: []string{
				`<p class="field-error" id="content-error">Pole jest wymagane.</p>`,
				`aria-invalid="true" aria-describedby="content-error"`,
			},
		},
		{
			name:   "content too long",
			change: func(form url.Values) { form.Set("content", strings.Repeat("a", 501)) },
			want: []string{
				`<p class="field-error" id="content-error">Maksymalnie 500 znaków.</p>`,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))
			form := validForm()
			tt.change(form)

			rec := postIntention(t, h, form)

			if rec.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnprocessableEntity)
			}

			body := rec.Body.String()
			want := append([]string{
				`<div class="form-alert" role="alert">`,
				`<span class="visually-hidden">Tydzień 2 – 8 listopada 2026</span>`,
			}, tt.want...)
			for _, w := range want {
				if !strings.Contains(body, w) {
					t.Errorf("body does not contain %q", w)
				}
			}

			if count := countIntentions(t, h.db); count != 0 {
				t.Errorf("intentions in db = %d, want 0", count)
			}
		})
	}
}

func TestCreateIntentionDatabaseError(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))

	err := h.db.Migrator().DropTable(&intentions.Intention{})
	if err != nil {
		t.Fatalf("dropping intentions table: %v", err)
	}

	rec := postIntention(t, h, validForm())

	if rec.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusInternalServerError)
	}
}

func TestCreateIntentionRoute(t *testing.T) {
	db := newTestHandler(t, time.Now()).db

	rec := postToRouter(t, db, "/intentions", validForm())

	if rec.Code != http.StatusSeeOther {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusSeeOther)
	}
}

func postToRouter(t *testing.T, db *gorm.DB, path string, form url.Values) *httptest.ResponseRecorder {
	t.Helper()

	router := chi.NewRouter()
	RegisterRoutes(router, db, Options{DataDir: t.TempDir()})

	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	return rec
}

func TestWeekHighlightsSavedIntention(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))
	seedIntention(t, h.db, "2026-11-02 06:30", false, "+ Jan Kowalski")

	tests := []struct {
		target    string
		wantSaved bool
	}{
		{target: "/?week=2026-11-02&saved=1", wantSaved: true},
		{target: "/?week=2026-11-02&saved=2", wantSaved: false},
		{target: "/?week=2026-11-02&saved=abc", wantSaved: false},
	}

	for _, tt := range tests {
		t.Run(tt.target, func(t *testing.T) {
			rec := getWeek(t, h, tt.target)

			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
			}

			gotSaved := strings.Contains(rec.Body.String(), `<li class="intention is-saved" id="i-1">`)
			if gotSaved != tt.wantSaved {
				t.Errorf("intention highlighted = %v, want %v", gotSaved, tt.wantSaved)
			}
		})
	}
}

func TestWeekWithEditPanel(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))
	seedIntention(t, h.db, "2026-11-03 18:00", true, "+ Anna Kutyba (greg.)")

	rec := getWeek(t, h, "/?week=2026-11-02&edit=1")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}

	body := rec.Body.String()
	for _, want := range []string{
		`<h2 class="panel-title" id="panel-title">Edycja intencji</h2>`,
		`<form class="panel-form" method="post" action="/intentions/1" data-edit="1">`,
		`value="2026-11-03" checked`,
		`<option value="18:00" selected>18:00</option>`,
		`>&#43; Anna Kutyba (greg.)</textarea>`,
		`name="outside" checked`,
		`<a class="delete-link" href="/?delete=1&amp;week=2026-11-02" aria-label="Usuń intencję">Usuń</a>`,
		`<li class="intention is-editing" id="i-1" data-kinds="outside">`,
		`href="/?day=2026-10-27&amp;edit=1&amp;time=18%3A00&amp;week=2026-10-26"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body does not contain %q", want)
		}
	}
}

func TestWeekEditPanelInAnotherWeek(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))
	seedIntention(t, h.db, "2026-11-03 18:00", false, "+ Jan Kowalski")

	rec := getWeek(t, h, "/?week=2026-11-09&edit=1&day=2026-11-10&time=18:00")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}

	body := rec.Body.String()
	for _, want := range []string{
		`<h2 class="panel-title" id="panel-title">Edycja intencji</h2>`,
		`value="2026-11-10" checked`,
		`>&#43; Jan Kowalski</textarea>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body does not contain %q", want)
		}
	}
}

func TestWeekEditPanelForMissingIntention(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))

	tests := []struct {
		target string
		want   int
	}{
		{target: "/?week=2026-11-02&edit=999", want: http.StatusNotFound},
		{target: "/?week=2026-11-02&edit=abc", want: http.StatusBadRequest},
	}

	for _, tt := range tests {
		t.Run(tt.target, func(t *testing.T) {
			rec := getWeek(t, h, tt.target)

			if rec.Code != tt.want {
				t.Errorf("status = %d, want %d", rec.Code, tt.want)
			}
		})
	}
}

func TestUpdateIntention(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))
	seedIntention(t, h.db, "2026-11-03 18:00", true, "+ Jan Kowalski")

	form := url.Values{
		"week":    {"2026-11-02"},
		"day":     {"2026-11-10"},
		"time":    {"06:30"},
		"content": {" + Jan Kowalski (greg.) "},
	}
	rec := postToRouter(t, h.db, "/intentions/1", form)

	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusSeeOther)
	}
	if got, want := rec.Header().Get("Location"), "/?week=2026-11-09&saved=1#i-1"; got != want {
		t.Errorf("Location = %q, want %q", got, want)
	}

	var saved []intentions.Intention
	err := h.db.Find(&saved).Error
	if err != nil {
		t.Fatalf("finding intentions: %v", err)
	}
	if len(saved) != 1 {
		t.Fatalf("intentions in db = %d, want 1 (update must not create a new one)", len(saved))
	}

	got := saved[0]
	if want := time.Date(2026, 11, 10, 6, 30, 0, 0, intentions.TimeZone); !got.MassAt.Equal(want) {
		t.Errorf("MassAt = %v, want %v", got.MassAt, want)
	}
	if want := "+ Jan Kowalski (greg.)"; got.Content != want {
		t.Errorf("Content = %q, want %q", got.Content, want)
	}
	if got.IsOutsideParish {
		t.Error("IsOutsideParish = true, want false (unchecked box is not sent)")
	}
}

func TestUpdateIntentionInvalid(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))
	seedIntention(t, h.db, "2026-11-03 18:00", false, "+ Jan Kowalski")

	form := validForm()
	form.Set("content", "")
	rec := postToRouter(t, h.db, "/intentions/1", form)

	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnprocessableEntity)
	}

	body := rec.Body.String()
	for _, want := range []string{
		`<h2 class="panel-title" id="panel-title">Edycja intencji</h2>`,
		`<form class="panel-form" method="post" action="/intentions/1" data-edit="1">`,
		`<p class="field-error" id="content-error">Pole jest wymagane.</p>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body does not contain %q", want)
		}
	}

	var intention intentions.Intention
	err := h.db.First(&intention, 1).Error
	if err != nil {
		t.Fatalf("finding intention: %v", err)
	}
	if want := "+ Jan Kowalski"; intention.Content != want {
		t.Errorf("Content = %q, want %q (invalid form must not change the intention)", intention.Content, want)
	}
}

func TestUpdateIntentionNotFound(t *testing.T) {
	db := newTestHandler(t, time.Now()).db

	tests := []struct {
		path string
		want int
	}{
		{path: "/intentions/999", want: http.StatusNotFound},
		{path: "/intentions/abc", want: http.StatusBadRequest},
	}

	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			rec := postToRouter(t, db, tt.path, validForm())

			if rec.Code != tt.want {
				t.Errorf("status = %d, want %d", rec.Code, tt.want)
			}
			if count := countIntentions(t, db); count != 0 {
				t.Errorf("intentions in db = %d, want 0", count)
			}
		})
	}
}

func TestWeekWithDeleteDialog(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))
	seedIntention(t, h.db, "2026-11-03 06:30", true, "+ Anna Kutyba (greg.)")

	rec := getWeek(t, h, "/?week=2026-11-02&delete=1")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}

	body := rec.Body.String()
	for _, want := range []string{
		`<div class="dialog" role="dialog" aria-modal="true" aria-labelledby="dialog-title" aria-describedby="dialog-when">`,
		`<h2 class="dialog-title" id="dialog-title">Usunąć intencję?</h2>`,
		`<p class="dialog-when" id="dialog-when">Wtorek 3.11., godz. 6:30 · poza parafią</p>`,
		`<p class="dialog-content">&#43; Anna Kutyba (greg.)</p>`,
		`<form class="dialog-actions" method="post" action="/intentions/1/delete">`,
		`<button class="button button-danger" type="submit" autofocus>Usuń</button>`,
		`<a class="button" href="/?week=2026-11-02" data-close>Anuluj</a>`,
		`<main inert>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body does not contain %q", want)
		}
	}

	if strings.Contains(body, `id="panel-title"`) {
		t.Error("side panel is open together with the delete dialog")
	}
}

func TestWeekDeleteDialogForMissingIntention(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))

	rec := getWeek(t, h, "/?week=2026-11-02&delete=999")

	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusNotFound)
	}
}

func TestDeleteIntention(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))
	seedIntention(t, h.db, "2026-11-10 18:00", false, "+ Jan Kowalski")
	seedIntention(t, h.db, "2026-11-10 18:00", false, "+ Anna Nowak")

	rec := postToRouter(t, h.db, "/intentions/1/delete", url.Values{})

	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusSeeOther)
	}
	if got, want := rec.Header().Get("Location"), "/?week=2026-11-09&deleted="; !strings.HasPrefix(got, want) {
		t.Errorf("Location = %q, want it to start with %q", got, want)
	}

	var left []intentions.Intention
	err := h.db.Find(&left).Error
	if err != nil {
		t.Fatalf("finding intentions: %v", err)
	}
	if len(left) != 1 || left[0].ID != 2 {
		t.Errorf("intentions left = %+v, want only intention 2", left)
	}
}

func TestDeleteIntentionNotFound(t *testing.T) {
	h := newTestHandler(t, time.Now())
	seedIntention(t, h.db, "2026-11-10 18:00", false, "+ Jan Kowalski")

	tests := []struct {
		path string
		want int
	}{
		{path: "/intentions/999/delete", want: http.StatusNotFound},
		{path: "/intentions/abc/delete", want: http.StatusBadRequest},
	}

	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			rec := postToRouter(t, h.db, tt.path, url.Values{})

			if rec.Code != tt.want {
				t.Errorf("status = %d, want %d", rec.Code, tt.want)
			}
			if count := countIntentions(t, h.db); count != 1 {
				t.Errorf("intentions in db = %d, want 1", count)
			}
		})
	}
}

func getPDF(t *testing.T, h *handler, target string) *httptest.ResponseRecorder {
	t.Helper()

	req := httptest.NewRequest(http.MethodGet, target, nil)
	rec := httptest.NewRecorder()
	h.pdf(rec, req)

	return rec
}

func TestWeekPDF(t *testing.T) {
	tests := []struct {
		name         string
		target       string
		wantFilename string
	}{
		{name: "week from the address", target: "/pdf?week=2026-11-11", wantFilename: "intencje-2026-11-09.pdf"},
		{name: "upcoming week by default", target: "/pdf", wantFilename: "intencje-2026-11-02.pdf"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))
			seedIntention(t, h.db, "2026-11-10 18:00", true, "+ Anna Kutyba (greg.)")

			rec := getPDF(t, h, tt.target)

			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
			}
			if got, want := rec.Header().Get("Content-Type"), "application/pdf"; got != want {
				t.Errorf("Content-Type = %q, want %q", got, want)
			}
			if got, want := rec.Header().Get("Content-Disposition"), `inline; filename="`+tt.wantFilename+`"`; got != want {
				t.Errorf("Content-Disposition = %q, want %q", got, want)
			}
			if !strings.HasPrefix(rec.Body.String(), "%PDF-") {
				t.Errorf("body does not start with %%PDF-")
			}
		})
	}
}

func TestWeekPDFRejectsInvalidDate(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))

	rec := getPDF(t, h, "/pdf?week=bzdura")

	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusBadRequest)
	}
}

func TestWeekPDFDatabaseError(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))

	err := h.db.Migrator().DropTable(&intentions.Intention{})
	if err != nil {
		t.Fatalf("dropping intentions table: %v", err)
	}

	rec := getPDF(t, h, "/pdf?week=2026-11-02")

	if rec.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusInternalServerError)
	}
	if strings.HasPrefix(rec.Body.String(), "%PDF-") {
		t.Error("a PDF was sent despite the error")
	}
}

func TestPrintPreview(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))

	req := httptest.NewRequest(http.MethodGet, "/print?week=2026-11-04", nil)
	rec := httptest.NewRecorder()
	h.printPreview(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}

	body := rec.Body.String()
	for _, want := range []string{
		`<a class="button" href="/?week=2026-11-02" data-close>← Wróć do tygodnia</a>`,
		`<iframe class="print-preview" src="/pdf?week=2026-11-02" title="Podgląd PDF: intencje 2.11.2026 r. – 8.11.2026 r."></iframe>`,
		`<fieldset class="print-hidden" disabled title="W tym tygodniu nie ma ukrytych intencji">`,
		`<legend class="print-hidden-label">Ukryte intencje (0)</legend>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body does not contain %q", want)
		}
	}

	req = httptest.NewRequest(http.MethodGet, "/print?week=bzdura", nil)
	rec = httptest.NewRecorder()
	h.printPreview(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Errorf("invalid week: status = %d, want %d", rec.Code, http.StatusBadRequest)
	}
}

func postSlots(t *testing.T, h *handler, form url.Values) *httptest.ResponseRecorder {
	t.Helper()

	req := httptest.NewRequest(http.MethodPost, "/slots", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	h.createSlots(rec, req)

	return rec
}

func placeholderTimes(t *testing.T, db *gorm.DB) []string {
	t.Helper()

	var slots []intentions.Intention
	err := db.Where("is_placeholder = ?", true).Order("mass_at").Find(&slots).Error
	if err != nil {
		t.Fatalf("loading slots: %v", err)
	}

	times := make([]string, 0, len(slots))
	for _, slot := range slots {
		times = append(times, slot.MassAt.In(intentions.TimeZone).Format(intentions.MassAtLayout))
	}

	return times
}

func TestCreateSlots(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))
	seedIntention(t, h.db, "2026-11-02 18:00", false, "+ Jan Kowalski")

	rec := postSlots(t, h, url.Values{"week": {"2026-11-04"}, "schedule": {"1"}})

	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusSeeOther)
	}
	if got, want := rec.Header().Get("Location"), "/?week=2026-11-02"; got != want {
		t.Errorf("Location = %q, want %q", got, want)
	}

	want := []string{"2026-11-02 06:30", "2026-11-08 07:00", "2026-11-08 10:00"}
	if got := placeholderTimes(t, h.db); !slices.Equal(got, want) {
		t.Errorf("slots = %q, want %q", got, want)
	}
}

func TestCreateSlotsUsesChosenSchedule(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))

	postSlots(t, h, url.Values{"week": {"2026-11-02"}, "schedule": {"2"}})

	want := []string{"2026-11-08 09:00"}
	if got := placeholderTimes(t, h.db); !slices.Equal(got, want) {
		t.Errorf("slots = %q, want %q", got, want)
	}
}

func TestCreateSlotsTwiceDoesNotDuplicate(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))
	form := url.Values{"week": {"2026-11-02"}, "schedule": {"1"}}

	postSlots(t, h, form)
	postSlots(t, h, form)

	if got := countIntentions(t, h.db); got != 4 {
		t.Errorf("intentions = %d, want 4", got)
	}
}

func TestCreateSlotsConcurrently(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))
	form := url.Values{"week": {"2026-11-02"}, "schedule": {"1"}}

	var wg sync.WaitGroup
	for range 5 {
		wg.Go(func() {
			rec := postSlots(t, h, form)
			if rec.Code != http.StatusSeeOther {
				t.Errorf("status = %d, want %d", rec.Code, http.StatusSeeOther)
			}
		})
	}
	wg.Wait()

	if got := countIntentions(t, h.db); got != 4 {
		t.Errorf("intentions = %d, want 4", got)
	}
}

func TestCreateSlotsInvalid(t *testing.T) {
	tests := []struct {
		name string
		form url.Values
	}{
		{name: "invalid week", form: url.Values{"week": {"jutro"}, "schedule": {"1"}}},
		{name: "unknown schedule", form: url.Values{"week": {"2026-11-02"}, "schedule": {"99"}}},
		{name: "schedule is not a number", form: url.Values{"week": {"2026-11-02"}, "schedule": {"Porządek zwykły"}}},
		{name: "missing schedule", form: url.Values{"week": {"2026-11-02"}}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))

			rec := postSlots(t, h, tt.form)

			if rec.Code != http.StatusBadRequest {
				t.Errorf("status = %d, want %d", rec.Code, http.StatusBadRequest)
			}
			if got := countIntentions(t, h.db); got != 0 {
				t.Errorf("intentions = %d, want 0", got)
			}
		})
	}
}

func TestCreateSlotsDatabaseError(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))

	err := h.db.Migrator().DropTable(&intentions.Intention{})
	if err != nil {
		t.Fatalf("dropping intentions table: %v", err)
	}

	rec := postSlots(t, h, url.Values{"week": {"2026-11-02"}, "schedule": {"1"}})

	if rec.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusInternalServerError)
	}
}

func TestCreateSlotsRoute(t *testing.T) {
	db := newTestHandler(t, time.Now()).db

	rec := postToRouter(t, db, "/slots", url.Values{"week": {"2026-11-02"}, "schedule": {"1"}})

	if rec.Code != http.StatusSeeOther {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusSeeOther)
	}
}

func TestWeekShowsScheduleForm(t *testing.T) {
	rec := getWeek(t, newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone)), "/")

	body := rec.Body.String()
	for _, want := range []string{
		`<form class="schedule-load" method="post" action="/slots">`,
		`<input type="hidden" name="week" value="2026-11-02">`,
		`<option value="1">Porządek zwykły</option>`,
		`<option value="2">Wakacje</option>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body does not contain %q", want)
		}
	}
}

func TestWeekWithoutSchedulesHidesScheduleForm(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))
	err := masses.Delete(h.db, 1)
	if err == nil {
		err = masses.Delete(h.db, 2)
	}
	if err != nil {
		t.Fatalf("deleting schedules: %v", err)
	}

	body := getWeek(t, h, "/").Body.String()

	if strings.Contains(body, "schedule-load") {
		t.Error("body contains the schedule form, want none without schedules")
	}
}

func seedPlaceholder(t *testing.T, db *gorm.DB, massAt string) int {
	t.Helper()

	slot := newIntention(t, 0, massAt, false, "")
	slot.IsPlaceholder = true
	err := db.Create(&slot).Error
	if err != nil {
		t.Fatalf("creating slot: %v", err)
	}

	return slot.ID
}

func TestWeekShowsPlaceholder(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))
	id := seedPlaceholder(t, h.db, "2026-11-02 06:30")

	body := getWeek(t, h, "/").Body.String()

	for _, want := range []string{
		`<span class="number"></span>`,
		`<span class="placeholder">do uzupełnienia</span>`,
		`<a class="action" href="/?day=2026-11-02&amp;new=1&amp;time=06%3A30&amp;week=2026-11-02" aria-label="Uzupełnij intencję z godz. 6:30"><svg`,
		fmt.Sprintf(`<a class="action action-delete" href="/?delete=%d&amp;week=2026-11-02" aria-label="Usuń nieuzupełnioną intencję z godz. 6:30"><svg`, id),
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body does not contain %q", want)
		}
	}
	if strings.Contains(body, "Edytuj intencję") {
		t.Error("placeholder has the regular edit link, want Uzupełnij")
	}
}

func TestWeekNumbersIntentionsWithoutPlaceholders(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))
	seedPlaceholder(t, h.db, "2026-11-02 18:00")
	seedIntention(t, h.db, "2026-11-02 18:00", false, "+ Jan Kowalski")

	body := getWeek(t, h, "/").Body.String()

	if !strings.Contains(body, `aria-label="Edytuj intencję 1. z godz. 18:00"><svg`) {
		t.Error("the only real intention is not number 1")
	}
	if strings.Contains(body, "intencję 2.") {
		t.Error("the placeholder is counted in the numbering")
	}
}

func TestPlaceholderEditPanelHasEmptyContent(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))
	id := seedPlaceholder(t, h.db, "2026-11-02 06:30")

	body := getWeek(t, h, fmt.Sprintf("/?week=2026-11-02&edit=%d", id)).Body.String()

	if !strings.Contains(body, `autofocus></textarea>`) {
		t.Error("edit panel for a placeholder does not have an empty content field")
	}
}

func TestPlaceholderDeleteDialog(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))
	id := seedPlaceholder(t, h.db, "2026-11-02 06:30")

	body := getWeek(t, h, fmt.Sprintf("/?week=2026-11-02&delete=%d", id)).Body.String()

	if !strings.Contains(body, `<p class="dialog-content placeholder">do uzupełnienia</p>`) {
		t.Error("delete dialog for a placeholder does not say it is empty")
	}
}

func TestCreateSlotsRemembersSchedule(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))

	postSlots(t, h, url.Values{"week": {"2026-11-02"}, "schedule": {"2"}})

	setting, err := settings.Load(h.db)
	if err != nil {
		t.Fatalf("loading settings: %v", err)
	}
	if setting.SelectedScheduleID != 2 {
		t.Errorf("SelectedScheduleID = %d, want 2 (Wakacje)", setting.SelectedScheduleID)
	}
}

func TestCreateSlotsRemembersScheduleWhenNothingToCreate(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))
	seedIntention(t, h.db, "2026-11-08 09:00", false, "+ Jan Kowalski")

	postSlots(t, h, url.Values{"week": {"2026-11-02"}, "schedule": {"2"}})

	if got := countIntentions(t, h.db); got != 1 {
		t.Fatalf("intentions = %d, want 1 (the only mass of Wakacje is taken)", got)
	}
	setting, err := settings.Load(h.db)
	if err != nil {
		t.Fatalf("loading settings: %v", err)
	}
	if setting.SelectedScheduleID != 2 {
		t.Errorf("SelectedScheduleID = %d, want 2 (Wakacje)", setting.SelectedScheduleID)
	}
}

func TestCreateSlotsWithoutSettingsTable(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))

	err := h.db.Migrator().DropTable(&settings.Setting{})
	if err != nil {
		t.Fatalf("dropping settings table: %v", err)
	}

	rec := postSlots(t, h, url.Values{"week": {"2026-11-02"}, "schedule": {"1"}})

	if rec.Code != http.StatusSeeOther {
		t.Errorf("status = %d, want %d (slots are saved, settings are only a convenience)", rec.Code, http.StatusSeeOther)
	}
	if got := countIntentions(t, h.db); got != 4 {
		t.Errorf("intentions = %d, want 4", got)
	}
}

func TestWeekPreselectsRememberedSchedule(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))

	err := settings.SaveSchedule(h.db, 2)
	if err != nil {
		t.Fatalf("saving schedule: %v", err)
	}

	body := getWeek(t, h, "/").Body.String()

	for _, want := range []string{
		`<option value="1">Porządek zwykły</option>`,
		`<option value="2" selected>Wakacje</option>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body does not contain %q", want)
		}
	}
}

func TestWeekWithUnknownRememberedSchedule(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))

	err := settings.SaveSchedule(h.db, 99)
	if err != nil {
		t.Fatalf("saving schedule: %v", err)
	}

	body := getWeek(t, h, "/").Body.String()

	if strings.Contains(body, " selected>") {
		t.Error("an option is selected, want none for a deleted schedule")
	}
}

func TestWeekWithoutSettingsTable(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))

	err := h.db.Migrator().DropTable(&settings.Setting{})
	if err != nil {
		t.Fatalf("dropping settings table: %v", err)
	}

	rec := getWeek(t, h, "/")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d (settings are only a convenience)", rec.Code, http.StatusOK)
	}
	if !strings.Contains(rec.Body.String(), `<option value="2">Wakacje</option>`) {
		t.Error("schedule form is missing")
	}
}

func TestWeekShowsClearLink(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))
	link := `<a class="button button-soft-danger week-clear" href="/?clear=1&amp;week=2026-11-02">`

	if body := getWeek(t, h, "/").Body.String(); strings.Contains(body, link) {
		t.Error("empty week has the clear link")
	}

	seedPlaceholder(t, h.db, "2026-11-02 06:30")

	if body := getWeek(t, h, "/").Body.String(); !strings.Contains(body, link) {
		t.Errorf("body does not contain %q", link)
	}
}

func TestWeekWithClearDialog(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))
	seedPlaceholder(t, h.db, "2026-11-02 06:30")
	seedIntention(t, h.db, "2026-11-02 18:00", false, "+ Jan Kowalski")
	seedIntention(t, h.db, "2026-11-08 10:00", true, "+ Anna Nowak")
	seedIntention(t, h.db, "2026-11-09 10:00", false, "next week")

	body := getWeek(t, h, "/?week=2026-11-02&clear=1").Body.String()

	for _, want := range []string{
		`<main inert>`,
		`<h2 class="dialog-title" id="dialog-title">Wyczyścić tydzień?</h2>`,
		`<p class="dialog-when">2.11.2026 r. – 8.11.2026 r.</p>`,
		`Do usunięcia: 3 intencje (w tym 1 do uzupełnienia). Intencje trafią do kosza – przez 30 dni można je przywrócić.`,
		`<form class="dialog-actions" method="post" action="/clear">`,
		`<input type="hidden" name="week" value="2026-11-02">`,
		`<a class="button" href="/?week=2026-11-02" data-close autofocus>Anuluj</a>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body does not contain %q", want)
		}
	}
	if strings.Contains(body, `type="submit" autofocus`) {
		t.Error("the destructive button has autofocus, want it on Anuluj")
	}
}

func TestWeekClearDialogForEmptyWeek(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))

	body := getWeek(t, h, "/?week=2026-11-02&clear=1").Body.String()

	if strings.Contains(body, "Wyczyścić tydzień?") || strings.Contains(body, "inert") {
		t.Error("empty week shows the clear dialog")
	}
}

func TestWeekWithCalendarDialog(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 11, 2, 10, 0, 0, 0, intentions.TimeZone))
	for range 6 {
		seedIntention(t, h.db, "2026-11-09 18:00", false, "+ Jan Kowalski")
	}
	seedIntention(t, h.db, "2026-11-11 07:00", true, "+ Anna Nowak")
	seedPlaceholder(t, h.db, "2026-11-10 06:30")
	seedIntention(t, h.db, "2027-01-04 07:00", false, "next year")

	rec := getWeek(t, h, "/?week=2026-11-09&calendar=2026")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}

	body := rec.Body.String()
	for _, want := range []string{
		`<main inert>`,
		`<a class="rail-link toolbar-calendar is-active" href="/?week=2026-11-09&amp;calendar=2026" title="Kalendarz">`,
		`<h2 class="calendar-year" id="calendar-title">2026</h2>`,
		`<a class="button button-icon" href="/?week=2026-11-09&amp;calendar=2025" aria-label="Poprzedni rok">`,
		`<a class="button button-icon" href="/?week=2026-11-09&amp;calendar=2027" aria-label="Następny rok">`,
		`<a class="panel-close" href="/?week=2026-11-09" aria-label="Zamknij kalendarz" data-close><svg class="close-icon"`,
		`<h3 class="calendar-month-name">Listopad</h3>`,
		`<a class="calendar-week" href="/?week=2026-11-09" aria-label="Tydzień 9.11 – 15.11.2026: 7 intencji, są msze do uzupełnienia" aria-current="true" autofocus>`,
		`<span class="calendar-cell has-tip"><span class="calendar-day level-5">9</span><span class="day-tip" aria-hidden="true">
	<span class="day-tip-title">Poniedziałek 9.11.</span>
	<span class="day-tip-summary">1 Msza · 6 intencji · wszystkie zajęte</span>
	<span class="day-tip-row"><b>18:00</b><span class="day-tip-status is-many">6 intencji</span></span>
</span></span>`,
		`<span class="calendar-cell has-tip"><span class="calendar-day level-0 has-empty">10</span>`,
		`<span class="day-tip-summary">1 Msza · 0 intencji · 1 wolna</span>`,
		`<span class="calendar-cell has-tip"><span class="calendar-day level-1 has-empty">11</span>`,
		`<span class="day-tip-summary">1 Msza · 0 intencji · 1 wolna <i>(&#43;1 poza parafią)</i></span>
	<span class="day-tip-row"><b>7:00</b><span class="day-tip-status is-free">wolna <i>(1 poza parafią)</i></span></span>`,
		`<span class="calendar-day level-0" title="0 intencji">12</span>`,
		`<span class="calendar-day level-0 is-today" title="0 intencji">2</span>`,
		`<a class="calendar-week" href="/?week=2025-12-29" aria-label="Tydzień 29.12 – 4.1.2026: 0 intencji">`,
		`<span class="calendar-day is-out"></span>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body does not contain %q", want)
		}
	}
}

func TestWeekCalendarForOtherYear(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 11, 2, 10, 0, 0, 0, intentions.TimeZone))
	seedIntention(t, h.db, "2027-01-04 07:00", false, "+ Jan Kowalski")

	body := getWeek(t, h, "/?week=2026-11-09&calendar=2027").Body.String()

	for _, want := range []string{
		`<a class="panel-close" href="/?week=2026-11-09" aria-label="Zamknij kalendarz" data-close autofocus><svg class="close-icon"`,
		`<span class="calendar-cell has-tip"><span class="calendar-day level-1">4</span>`,
		`<span class="day-tip-title">Poniedziałek 4.1.</span>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body does not contain %q", want)
		}
	}
	if strings.Contains(body, `class="calendar-week" href="/?week=2026-11-09"`) {
		t.Error("2027 calendar shows the week 9.11.2026")
	}
}

func TestWeekCalendarRejectsInvalidYear(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 11, 2, 10, 0, 0, 0, intentions.TimeZone))

	for _, target := range []string{
		"/?week=2026-11-09&calendar=bzdura",
		"/?week=2026-11-09&calendar=2026-11",
		"/?week=2026-11-09&calendar=999",
		"/?week=2026-11-09&calendar=10000",
	} {
		if rec := getWeek(t, h, target); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want %d", target, rec.Code, http.StatusBadRequest)
		}
	}
}

func TestWeekToolbarLinksToCalendar(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 11, 2, 10, 0, 0, 0, intentions.TimeZone))

	body := getWeek(t, h, "/?week=2026-12-28").Body.String()

	if want := `<a class="rail-link toolbar-calendar" href="/?week=2026-12-28&amp;calendar=2026" title="Kalendarz">`; !strings.Contains(body, want) {
		t.Errorf("body does not contain %q", want)
	}
	if strings.Contains(body, "inert") || strings.Contains(body, "calendar-months") {
		t.Error("week page shows the calendar without ?calendar=")
	}
}

func postClear(t *testing.T, h *handler, form url.Values) *httptest.ResponseRecorder {
	t.Helper()

	req := httptest.NewRequest(http.MethodPost, "/clear", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	h.clearWeek(rec, req)

	return rec
}

func TestClearWeek(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))
	seedIntention(t, h.db, "2026-11-01 18:00", false, "previous week")
	seedPlaceholder(t, h.db, "2026-11-02 06:30")
	seedIntention(t, h.db, "2026-11-08 18:00", true, "+ Anna Nowak")
	seedIntention(t, h.db, "2026-11-09 06:30", false, "next week")

	rec := postClear(t, h, url.Values{"week": {"2026-11-05"}})

	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusSeeOther)
	}
	if got, want := rec.Header().Get("Location"), "/?week=2026-11-02&deleted=1793264400000"; got != want {
		t.Errorf("Location = %q, want %q", got, want)
	}

	var left []intentions.Intention
	err := h.db.Order("mass_at").Find(&left).Error
	if err != nil {
		t.Fatalf("loading intentions: %v", err)
	}
	var got []string
	for _, intention := range left {
		got = append(got, intention.Content)
	}
	if want := []string{"previous week", "next week"}; !slices.Equal(got, want) {
		t.Errorf("left = %q, want %q", got, want)
	}
}

func TestClearWeekInvalid(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))
	seedIntention(t, h.db, "2026-11-02 18:00", false, "+ Jan Kowalski")

	rec := postClear(t, h, url.Values{"week": {"jutro"}})

	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusBadRequest)
	}
	if got := countIntentions(t, h.db); got != 1 {
		t.Errorf("intentions = %d, want 1", got)
	}
}

func TestClearWeekDatabaseError(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))

	err := h.db.Migrator().DropTable(&intentions.Intention{})
	if err != nil {
		t.Fatalf("dropping intentions table: %v", err)
	}

	rec := postClear(t, h, url.Values{"week": {"2026-11-02"}})

	if rec.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusInternalServerError)
	}
}

func TestClearWeekRoute(t *testing.T) {
	db := newTestHandler(t, time.Now()).db

	rec := postToRouter(t, db, "/clear", url.Values{"week": {"2026-11-02"}})

	if rec.Code != http.StatusSeeOther {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusSeeOther)
	}
}

func TestWeekShowsFeast(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))
	err := calendar.SaveFeast(h.db, "2026-11-04", "wspomnienie św. Karola Boromeusza")
	if err != nil {
		t.Fatalf("saving feast: %v", err)
	}

	body := getWeek(t, h, "/").Body.String()

	want := `<h2 class="day-name">Środa<span class="visually-hidden"> 4.11.</span></h2>
						<span class="feast">wspomnienie św. Karola Boromeusza</span>`
	if !strings.Contains(body, want) {
		t.Errorf("body does not contain %q", want)
	}
	if got := strings.Count(body, `class="feast"`); got != 1 {
		t.Errorf("feast appears %d times, want 1", got)
	}
}

func TestWeekFeastsDatabaseError(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))

	err := h.db.Migrator().DropTable(&calendar.Day{})
	if err != nil {
		t.Fatalf("dropping days table: %v", err)
	}

	if rec := getWeek(t, h, "/"); rec.Code != http.StatusInternalServerError {
		t.Errorf("week: status = %d, want %d", rec.Code, http.StatusInternalServerError)
	}
	if rec := getPDF(t, h, "/pdf"); rec.Code != http.StatusInternalServerError {
		t.Errorf("pdf: status = %d, want %d", rec.Code, http.StatusInternalServerError)
	}
}

func TestWeekShowsFeastLinks(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))
	err := calendar.SaveFeast(h.db, "2026-11-04", "wspomnienie św. Karola Boromeusza")
	if err != nil {
		t.Fatalf("saving feast: %v", err)
	}

	body := getWeek(t, h, "/").Body.String()

	for _, want := range []string{
		`<a class="feast-link" href="/?feast=2026-11-03&amp;week=2026-11-02" aria-label="Dodaj wspomnienie lub święto – Wtorek 3.11.">+ święto</a>`,
		`<a class="feast-link" href="/?feast=2026-11-04&amp;week=2026-11-02" aria-label="Zmień wspomnienie lub święto – Środa 4.11.">Zmień</a>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body does not contain %q", want)
		}
	}
	if got := strings.Count(body, "+ święto</a>"); got != 6 {
		t.Errorf(`"+ święto" links = %d, want 6`, got)
	}
}

func TestWeekWithFeastDialog(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))
	err := calendar.SaveFeast(h.db, "2026-11-04", "wspomnienie św. Karola Boromeusza")
	if err != nil {
		t.Fatalf("saving feast: %v", err)
	}

	body := getWeek(t, h, "/?week=2026-11-02&feast=2026-11-04").Body.String()

	for _, want := range []string{
		`<main inert>`,
		`<form method="post" action="/days/2026-11-04">`,
		`<h2 class="dialog-title" id="dialog-title">Wspomnienie / święto</h2>`,
		`<p class="dialog-when">Środa 4.11.</p>`,
		`value="wspomnienie św. Karola Boromeusza" maxlength="300" autofocus`,
		`<a class="button" href="/?week=2026-11-02" data-close>Anuluj</a>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body does not contain %q", want)
		}
	}
}

func TestWeekFeastDialogForDayWithoutFeast(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))

	body := getWeek(t, h, "/?week=2026-11-02&feast=2026-11-03").Body.String()

	if !strings.Contains(body, `name="feast" value="" maxlength="300"`) {
		t.Error("dialog for a day without a feast does not have an empty field")
	}
}

func TestWeekFeastDialogInvalidDate(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))

	rec := getWeek(t, h, "/?week=2026-11-02&feast=jutro")

	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusBadRequest)
	}
}

func loadFeast(t *testing.T, db *gorm.DB, date string) string {
	t.Helper()

	feast, err := calendar.Feast(db, date)
	if err != nil {
		t.Fatalf("loading feast: %v", err)
	}

	return feast
}

func TestSaveFeast(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))

	rec := postToRouter(t, h.db, "/days/2026-11-04", url.Values{"feast": {"  wspomnienie św. Karola Boromeusza  "}})

	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusSeeOther)
	}
	if got, want := rec.Header().Get("Location"), "/?week=2026-11-02#d-2026-11-04"; got != want {
		t.Errorf("Location = %q, want %q", got, want)
	}
	if got, want := loadFeast(t, h.db, "2026-11-04"), "wspomnienie św. Karola Boromeusza"; got != want {
		t.Errorf("feast = %q, want %q", got, want)
	}
}

func TestSaveEmptyFeastRemovesIt(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))
	err := calendar.SaveFeast(h.db, "2026-11-04", "wspomnienie św. Karola Boromeusza")
	if err != nil {
		t.Fatalf("saving feast: %v", err)
	}

	rec := postToRouter(t, h.db, "/days/2026-11-04", url.Values{"feast": {"   "}})

	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusSeeOther)
	}
	if got := loadFeast(t, h.db, "2026-11-04"); got != "" {
		t.Errorf("feast = %q, want it removed", got)
	}
}

func TestSaveFeastTooLong(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))
	long := strings.Repeat("ś", maxFeastLength+1)

	rec := postToRouter(t, h.db, "/days/2026-11-04", url.Values{"feast": {long}})

	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnprocessableEntity)
	}
	body := rec.Body.String()
	for _, want := range []string{
		`<p class="field-error" id="feast-error">Maksymalnie 300 znaków.</p>`,
		`value="` + long + `"`,
		`aria-invalid="true"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body does not contain %q", want)
		}
	}
	if got := loadFeast(t, h.db, "2026-11-04"); got != "" {
		t.Errorf("feast = %q, want nothing saved", got)
	}
}

func TestSaveFeastAtMaxLength(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))

	rec := postToRouter(t, h.db, "/days/2026-11-04", url.Values{"feast": {strings.Repeat("ś", maxFeastLength)}})

	if rec.Code != http.StatusSeeOther {
		t.Errorf("status = %d, want %d (limit counts letters, not bytes)", rec.Code, http.StatusSeeOther)
	}
}

func TestSaveFeastInvalidDate(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))

	rec := postToRouter(t, h.db, "/days/jutro", url.Values{"feast": {"święto"}})

	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusBadRequest)
	}
}

func TestSaveFeastDatabaseError(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))

	err := h.db.Migrator().DropTable(&calendar.Day{})
	if err != nil {
		t.Fatalf("dropping days table: %v", err)
	}

	rec := postToRouter(t, h.db, "/days/2026-11-04", url.Values{"feast": {"święto"}})

	if rec.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusInternalServerError)
	}
}

func fakeCelebrations(byYear map[int][]gcatholic.Celebration, requested *[]int) func(context.Context, int) ([]gcatholic.Celebration, error) {
	return func(_ context.Context, year int) ([]gcatholic.Celebration, error) {
		if requested != nil {
			*requested = append(*requested, year)
		}
		return byYear[year], nil
	}
}

func postImport(t *testing.T, h *handler, week string) *httptest.ResponseRecorder {
	t.Helper()

	form := url.Values{"week": {week}}
	req := httptest.NewRequest(http.MethodPost, "/feasts/import", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	h.importFeasts(rec, req)

	return rec
}

func TestImportFeasts(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))
	err := calendar.SaveFeast(h.db, "2026-11-04", "odpust parafialny")
	if err != nil {
		t.Fatalf("saving feast: %v", err)
	}

	var requested []int
	h.fetchCelebrations = fakeCelebrations(map[int][]gcatholic.Celebration{2026: {
		{Date: "2026-11-01", Rank: "U", Name: "Wszystkich Świętych"},
		{Date: "2026-11-03", Name: "Wtorek XXXI tygodnia zwykłego"},
		{Date: "2026-11-03", Rank: "w", Name: "Św. Marcina de Porres, zakonnika"},
		{Date: "2026-11-04", Rank: "W", Name: "Św. Karola Boromeusza, biskupa"},
		{Date: "2026-11-08", Name: "XXXII Niedziela Zwykła"},
		{Date: "2026-11-09", Rank: "Ś", Name: "Rocznica poświęcenia Bazyliki Laterańskiej"},
	}}, &requested)

	rec := postImport(t, h, "2026-11-05")

	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusSeeOther)
	}
	if got, want := rec.Header().Get("Location"), "/?week=2026-11-02"; got != want {
		t.Errorf("Location = %q, want %q", got, want)
	}
	if !slices.Equal(requested, []int{2026}) {
		t.Errorf("requested years = %v, want [2026]", requested)
	}

	got, err := calendar.FeastsForWeek(h.db, time.Date(2026, 11, 2, 0, 0, 0, 0, intentions.TimeZone))
	if err != nil {
		t.Fatalf("loading feasts: %v", err)
	}
	want := map[string]string{
		"2026-11-03": "wspomnienie dowolne św. Marcina de Porres, zakonnika",
		"2026-11-04": "odpust parafialny",
		"2026-11-08": "XXXII Niedziela Zwykła",
	}
	if !maps.Equal(got, want) {
		t.Errorf("feasts = %q, want %q", got, want)
	}
	if feast := loadFeast(t, h.db, "2026-11-01"); feast != "" {
		t.Errorf("feast outside the week saved: %q", feast)
	}
}

func TestImportFeastsAcrossNewYear(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))

	var requested []int
	h.fetchCelebrations = fakeCelebrations(map[int][]gcatholic.Celebration{
		2026: {{Date: "2026-12-28", Rank: "Ś", Name: "Świętych Młodzianków, męczenników"}},
		2027: {{Date: "2027-01-01", Rank: "U", Name: "Świętej Bożej Rodzicielki Maryi"}},
	}, &requested)

	postImport(t, h, "2026-12-30")

	if !slices.Equal(requested, []int{2026, 2027}) {
		t.Errorf("requested years = %v, want [2026 2027]", requested)
	}
	if got := loadFeast(t, h.db, "2026-12-28"); got != "święto Świętych Młodzianków, męczenników" {
		t.Errorf("2026-12-28 = %q", got)
	}
	if got := loadFeast(t, h.db, "2027-01-01"); got != "uroczystość Świętej Bożej Rodzicielki Maryi" {
		t.Errorf("2027-01-01 = %q", got)
	}
}

func TestImportFeastsFetchError(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))
	h.fetchCelebrations = func(context.Context, int) ([]gcatholic.Celebration, error) {
		return nil, errors.New("no network")
	}

	rec := postImport(t, h, "2026-11-02")

	if rec.Code != http.StatusBadGateway {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusBadGateway)
	}
	body := rec.Body.String()
	for _, want := range []string{
		`<div class="form-alert week-alert" role="alert">`,
		"<p>Nie udało się pobrać kalendarza z GCatholic. Sprawdź połączenie z internetem i spróbuj ponownie.</p>",
		`<span class="visually-hidden">Tydzień 2 – 8 listopada 2026</span>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body does not contain %q", want)
		}
	}
}

func TestImportFeastsInvalidWeek(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))
	called := false
	h.fetchCelebrations = func(context.Context, int) ([]gcatholic.Celebration, error) {
		called = true
		return nil, nil
	}

	rec := postImport(t, h, "jutro")

	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusBadRequest)
	}
	if called {
		t.Error("GCatholic was asked despite the invalid week")
	}
}

func TestImportFeastsDatabaseError(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))
	h.fetchCelebrations = fakeCelebrations(map[int][]gcatholic.Celebration{2026: {
		{Date: "2026-11-04", Rank: "W", Name: "Św. Karola Boromeusza, biskupa"},
	}}, nil)

	err := h.db.Migrator().DropTable(&calendar.Day{})
	if err != nil {
		t.Fatalf("dropping days table: %v", err)
	}

	rec := postImport(t, h, "2026-11-02")

	if rec.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusInternalServerError)
	}
}

func TestImportFeastsRoute(t *testing.T) {
	db := newTestHandler(t, time.Now()).db

	rec := postToRouter(t, db, "/feasts/import", url.Values{"week": {"jutro"}})

	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want %d (route registered, no request to GCatholic)", rec.Code, http.StatusBadRequest)
	}
}

func TestWeekShowsImportButton(t *testing.T) {
	body := getWeek(t, newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone)), "/").Body.String()

	checkBody(t, body,
		`<form method="post" action="/feasts/import" data-busy="Pobieram święta…">
							<input type="hidden" name="week" value="2026-11-02">
							<button class="bar-action is-todo" type="submit" title="Pobierz wspomnienia i święta z GCatholic.org (wymaga internetu)">`,
		`<span class="bar-action-text">Pobierz święta i wspomnienia <span class="bar-action-note">jeszcze nie pobrano w tym tygodniu</span></span>`,
		`<button class="bar-action is-todo" type="submit" title="Wczytaj godziny Mszy i stałe intencje z wybranego porządku na ten tydzień">`,
		`<span class="bar-action-text">Wczytaj godziny Mszy <span class="bar-action-note">jeszcze nie wczytano w tym tygodniu</span></span>`,
	)
	if strings.Contains(body, "week-alert") {
		t.Error("week view shows the import error without an import")
	}
}

func getSettings(t *testing.T, h *handler, target string) *httptest.ResponseRecorder {
	t.Helper()

	req := httptest.NewRequest(http.MethodGet, target, nil)
	rec := httptest.NewRecorder()
	h.settingsPage(rec, req)

	return rec
}

func postSettings(t *testing.T, h *handler, form url.Values) *httptest.ResponseRecorder {
	t.Helper()

	req := httptest.NewRequest(http.MethodPost, "/settings", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	h.saveSettings(rec, req)

	return rec
}

func TestWeekShowsSettingsLink(t *testing.T) {
	body := getWeek(t, newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone)), "/").Body.String()

	want := `<a class="rail-link toolbar-settings" href="/settings?week=2026-11-02" aria-label="Ustawienia" title="Ustawienia">`
	if !strings.Contains(body, want) {
		t.Errorf("body does not contain %q", want)
	}
}

func TestSettingsPageDefaults(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))

	rec := getSettings(t, h, "/settings?week=2026-11-04")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	body := rec.Body.String()
	for _, want := range []string{
		`<a class="button" href="/?week=2026-11-02" data-close>← Wróć do tygodnia</a>`,
		`<input type="hidden" name="week" value="2026-11-02">`,
		`name="parish_name" value="Parafia pw. Trójcy Przenajświętszej i św. Leopolda w Rzezawie" maxlength="200" required`,
		`name="address" value="" maxlength="200"`,
		`<input type="checkbox" name="import" value="solemnities" checked> <span>Uroczystości</span>`,
		`<input type="checkbox" name="import" value="other-days" checked> <span>Niedziele i dni szczególne<span class="checkbox-hint">`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body does not contain %q", want)
		}
	}
	if got := strings.Count(body, `name="import"`); got != 5 {
		t.Errorf("checkboxes = %d, want 5", got)
	}
	if strings.Contains(body, "Zapisano.") {
		t.Error("page says Zapisano. before saving")
	}
}

func TestSettingsPageWithoutWeek(t *testing.T) {
	body := getSettings(t, newTestHandler(t, time.Now()), "/settings").Body.String()

	if !strings.Contains(body, `<a class="button" href="/" data-close>← Wróć</a>`) {
		t.Error("back link without a week does not go to the start page")
	}
}

func TestSaveSettings(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))
	err := settings.SaveSchedule(h.db, 2)
	if err != nil {
		t.Fatalf("saving schedule: %v", err)
	}

	rec := postSettings(t, h, url.Values{
		"week":        {"2026-11-02"},
		"parish_name": {"  Parafia św. Jana  "},
		"address":     {"ul. Kościelna 1, 32-765 Rzezawa"},
		"import":      {"solemnities", "feasts", "memorials"},
	})

	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusSeeOther)
	}
	if got, want := rec.Header().Get("Location"), "/settings?saved=1&week=2026-11-02"; got != want {
		t.Errorf("Location = %q, want %q", got, want)
	}

	got, err := settings.Load(h.db)
	if err != nil {
		t.Fatalf("loading settings: %v", err)
	}
	want := settings.Setting{
		ID:                 1,
		ParishName:         "Parafia św. Jana",
		Address:            "ul. Kościelna 1, 32-765 Rzezawa",
		SelectedScheduleID: 2,
		FeastImport:        settings.FeastImport{SkipOptionalMemorials: true, SkipOtherDays: true},
		QuickAmounts:       settings.DefaultQuickAmounts,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("settings = %+v, want %+v", got, want)
	}

	body := getSettings(t, h, "/settings?saved=1&week=2026-11-02").Body.String()
	for _, want := range []string{
		`<p class="notice" role="status">Zapisano.</p>`,
		`<input type="checkbox" name="import" value="memorials" checked>`,
		`<input type="checkbox" name="import" value="optional-memorials"> <span>Wspomnienia dowolne</span>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("page after saving does not contain %q", want)
		}
	}
}

func TestSaveSettingsInvalid(t *testing.T) {
	tests := []struct {
		name string
		form url.Values
		want string
	}{
		{
			name: "empty parish name",
			form: url.Values{"parish_name": {"   "}, "address": {"ul. Kościelna 1"}, "import": {"feasts"}},
			want: `<p class="field-error" id="parish_name-error">Pole jest wymagane.</p>`,
		},
		{
			name: "address too long",
			form: url.Values{"parish_name": {"Parafia"}, "address": {strings.Repeat("ś", maxSettingLength+1)}},
			want: `<p class="field-error" id="address-error">Maksymalnie 200 znaków.</p>`,
		},
		{
			name: "parish name too long",
			form: url.Values{"parish_name": {strings.Repeat("ś", maxSettingLength+1)}},
			want: `<p class="field-error" id="parish_name-error">Maksymalnie 200 znaków.</p>`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newTestHandler(t, time.Now())

			rec := postSettings(t, h, tt.form)

			if rec.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnprocessableEntity)
			}
			body := rec.Body.String()
			if !strings.Contains(body, tt.want) {
				t.Errorf("body does not contain %q", tt.want)
			}
			if !strings.Contains(body, `aria-invalid="true"`) {
				t.Error("invalid field is not marked aria-invalid")
			}

			got, err := settings.Load(h.db)
			if err != nil {
				t.Fatalf("loading settings: %v", err)
			}
			if got.ParishName != settings.DefaultParishName || got.Address != "" {
				t.Errorf("settings changed despite errors: %+v", got)
			}
		})
	}
}

func TestSaveSettingsKeepsTypedValuesOnError(t *testing.T) {
	rec := postSettings(t, newTestHandler(t, time.Now()), url.Values{
		"parish_name": {""},
		"address":     {"ul. Kościelna 1"},
		"import":      {"feasts"},
	})

	body := rec.Body.String()
	for _, want := range []string{
		`name="address" value="ul. Kościelna 1"`,
		`<input type="checkbox" name="import" value="feasts" checked>`,
		`<input type="checkbox" name="import" value="solemnities"> <span>Uroczystości</span>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body does not contain %q", want)
		}
	}
}

func TestSettingsRoutes(t *testing.T) {
	db := newTestHandler(t, time.Now()).db

	rec := postToRouter(t, db, "/settings", url.Values{"parish_name": {"Parafia św. Jana"}})

	if rec.Code != http.StatusSeeOther {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusSeeOther)
	}
}

func TestImportFeastsSkipsUncheckedKinds(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))
	err := settings.SaveParish(h.db, settings.Setting{
		ParishName:  settings.DefaultParishName,
		FeastImport: settings.FeastImport{SkipOptionalMemorials: true, SkipOtherDays: true},
	})
	if err != nil {
		t.Fatalf("saving settings: %v", err)
	}
	h.fetchCelebrations = fakeCelebrations(map[int][]gcatholic.Celebration{2026: {
		{Date: "2026-11-03", Name: "Wtorek XXXI tygodnia zwykłego"},
		{Date: "2026-11-03", Rank: "w", Name: "Św. Marcina de Porres, zakonnika"},
		{Date: "2026-11-04", Rank: "W", Name: "Św. Karola Boromeusza, biskupa"},
		{Date: "2026-11-07", Name: "Sobota XXXI tygodnia zwykłego"},
		{Date: "2026-11-07", Rank: "w", Name: "Najświętszej Maryi Panny"},
	}}, nil)

	postImport(t, h, "2026-11-02")

	got, err := calendar.FeastsForWeek(h.db, time.Date(2026, 11, 2, 0, 0, 0, 0, intentions.TimeZone))
	if err != nil {
		t.Fatalf("loading feasts: %v", err)
	}
	want := map[string]string{"2026-11-04": "wspomnienie św. Karola Boromeusza, biskupa"}
	if !maps.Equal(got, want) {
		t.Errorf("feasts = %q, want %q", got, want)
	}
}

func TestWeekPDFUsesParishSettings(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))

	err := h.db.Migrator().DropTable(&settings.Setting{})
	if err != nil {
		t.Fatalf("dropping settings table: %v", err)
	}

	if rec := getPDF(t, h, "/pdf"); rec.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want %d (the parish name is part of the sheet)", rec.Code, http.StatusInternalServerError)
	}
}

func TestImportFeastsNeverAddsOrdinaryWeekdays(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))
	h.fetchCelebrations = fakeCelebrations(map[int][]gcatholic.Celebration{2026: {
		{Date: "2026-11-02", Name: "Wspomnienie wszystkich wiernych zmarłych"},
		{Date: "2026-11-05", Name: "Czwartek XXXI tygodnia zwykłego"},
		{Date: "2026-11-06", Name: "Piątek XXXI tygodnia zwykłego"},
		{Date: "2026-11-08", Name: "XXXII Niedziela Zwykła"},
	}}, nil)

	postImport(t, h, "2026-11-02")

	got, err := calendar.FeastsForWeek(h.db, time.Date(2026, 11, 2, 0, 0, 0, 0, intentions.TimeZone))
	if err != nil {
		t.Fatalf("loading feasts: %v", err)
	}
	want := map[string]string{
		"2026-11-02": "Wspomnienie wszystkich wiernych zmarłych",
		"2026-11-08": "XXXII Niedziela Zwykła",
	}
	if !maps.Equal(got, want) {
		t.Errorf("feasts = %q, want %q (ordinary weekdays are never imported)", got, want)
	}
}

func serveRouter(t *testing.T, db *gorm.DB, method, target string, form url.Values) *httptest.ResponseRecorder {
	t.Helper()

	router := chi.NewRouter()
	RegisterRoutes(router, db, Options{DataDir: t.TempDir()})

	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req := httptest.NewRequest(method, target, body)
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	return rec
}

func TestSettingsListsSchedules(t *testing.T) {
	h := newTestHandler(t, time.Now())

	body := serveRouter(t, h.db, http.MethodGet, "/settings?week=2026-11-04", nil).Body.String()

	for _, want := range []string{
		`<section class="settings-section schedules" id="porzadki" aria-labelledby="schedules-title">`,
		`<p class="schedule-name">Porządek zwykły</p>`,
		`<p class="schedule-summary">Pn: 6:30, 18:00 · Nd: 7:00, 10:00</p>`,
		`<a class="button-small" href="/settings/schedules/1?week=2026-11-02" aria-label="Zmień porządek Porządek zwykły">`,
		`<a class="button-small is-danger" href="/settings?delete_schedule=2&amp;week=2026-11-02" aria-label="Usuń porządek Wakacje">`,
		`<a class="button" href="/settings/schedules/new?week=2026-11-02">+ Dodaj porządek</a>`,
		`<a class="link-action is-danger settings-actions-end" href="/settings?restore=1&amp;week=2026-11-02">Przywróć domyślne</a>`,
		`<p class="app-credit">Go Parafia · autor: Tomasz Kaliński, Rzezawa</p>`,
		`<p class="app-prayer">Jeśli korzystasz z tego programu, w ramach wdzięczności pomódl się, proszę, za autora.</p>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body does not contain %q", want)
		}
	}
	if strings.Contains(body, "inert") {
		t.Error("settings page is inert without a dialog")
	}
}

func TestScheduleFormNewAndEdit(t *testing.T) {
	db := newTestHandler(t, time.Now()).db

	body := serveRouter(t, db, http.MethodGet, "/settings/schedules/new?week=2026-11-02", nil).Body.String()
	for _, want := range []string{
		`<h1>Nowy porządek mszy</h1>`,
		`<form class="settings-form" method="post" action="/settings/schedules">`,
		`<a class="button" href="/settings?week=2026-11-02#porzadki" data-close>← Wróć do ustawień</a>`,
		`<label class="label" for="day-1">Poniedziałek</label>`,
		`id="day-0" name="day-0" value=""`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("new form does not contain %q", want)
		}
	}

	body = serveRouter(t, db, http.MethodGet, "/settings/schedules/1", nil).Body.String()
	for _, want := range []string{
		`<h1>Zmień porządek mszy</h1>`,
		`<form class="settings-form" method="post" action="/settings/schedules/1">`,
		`name="name" value="Porządek zwykły"`,
		`id="day-1" name="day-1" value="6:30, 18:00"`,
		`id="day-0" name="day-0" value="7:00, 10:00"`,
		`id="day-2" name="day-2" value=""`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("edit form does not contain %q", want)
		}
	}

	if rec := serveRouter(t, db, http.MethodGet, "/settings/schedules/99", nil); rec.Code != http.StatusNotFound {
		t.Errorf("missing schedule: status = %d, want %d", rec.Code, http.StatusNotFound)
	}
}

func TestCreateAndUpdateSchedule(t *testing.T) {
	db := newTestHandler(t, time.Now()).db

	rec := serveRouter(t, db, http.MethodPost, "/settings/schedules", url.Values{
		"week": {"2026-11-02"}, "name": {"Zimowy"}, "day-1": {"7:00"}, "day-0": {"8:00, 11:00"},
	})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("create: status = %d, want %d", rec.Code, http.StatusSeeOther)
	}
	if got, want := rec.Header().Get("Location"), "/settings?saved=1&week=2026-11-02#porzadki"; got != want {
		t.Errorf("Location = %q, want %q", got, want)
	}

	rec = serveRouter(t, db, http.MethodPost, "/settings/schedules/2", url.Values{"name": {"Wakacje 2027"}, "day-0": {"9:30"}})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("update: status = %d, want %d", rec.Code, http.StatusSeeOther)
	}

	schedules, err := masses.Load(db)
	if err != nil {
		t.Fatalf("loading schedules: %v", err)
	}
	var got []string
	for _, s := range schedules {
		got = append(got, s.Name+" → "+scheduleSummary(s))
	}
	want := []string{
		"Porządek zwykły → Pn: 6:30, 18:00 · Nd: 7:00, 10:00",
		"Wakacje 2027 → Nd: 9:30",
		"Zimowy → Pn: 7:00 · Nd: 8:00, 11:00",
	}
	if !slices.Equal(got, want) {
		t.Errorf("schedules = %q, want %q", got, want)
	}
}

func TestSaveScheduleInvalid(t *testing.T) {
	db := newTestHandler(t, time.Now()).db

	rec := serveRouter(t, db, http.MethodPost, "/settings/schedules/1", url.Values{
		"name": {"Wakacje"}, "day-1": {"6:30, 18:00"}, "day-3": {"6:10, 18:00"},
	})

	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnprocessableEntity)
	}
	body := rec.Body.String()
	for _, want := range []string{
		`<p class="field-error" id="name-error">Porządek o tej nazwie już istnieje.</p>`,
		`<p class="field-error" id="day-3-error">Godzina „6:10” nie jest pełnym kwadransem (:00, :15, :30, :45).</p>`,
		`id="day-3" name="day-3" value="6:10, 18:00"`,
		`id="day-1" name="day-1" value="6:30, 18:00"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body does not contain %q", want)
		}
	}

	s, err := masses.Find(db, 1)
	if err != nil {
		t.Fatalf("loading schedule: %v", err)
	}
	if s.Name != "Porządek zwykły" {
		t.Errorf("schedule changed despite errors: %q", s.Name)
	}
}

func TestDeleteScheduleWithConfirmation(t *testing.T) {
	db := newTestHandler(t, time.Now()).db

	body := serveRouter(t, db, http.MethodGet, "/settings?delete_schedule=2&week=2026-11-02", nil).Body.String()
	for _, want := range []string{
		`<main class="settings settings-page" inert>`,
		`<h2 class="dialog-title" id="dialog-title">Usunąć porządek mszy?</h2>`,
		`„Wakacje” (Nd: 9:00).`,
		`<form class="dialog-actions" method="post" action="/settings/schedules/2/delete">`,
		`<a class="button" href="/settings?week=2026-11-02#porzadki" data-close autofocus>Anuluj</a>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("dialog does not contain %q", want)
		}
	}

	rec := serveRouter(t, db, http.MethodPost, "/settings/schedules/2/delete", url.Values{"week": {"2026-11-02"}})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusSeeOther)
	}

	schedules, err := masses.Load(db)
	if err != nil {
		t.Fatalf("loading schedules: %v", err)
	}
	if len(schedules) != 1 || schedules[0].Name != "Porządek zwykły" {
		t.Errorf("schedules after delete = %+v", schedules)
	}

	if rec := serveRouter(t, db, http.MethodPost, "/settings/schedules/2/delete", url.Values{}); rec.Code != http.StatusNotFound {
		t.Errorf("deleting again: status = %d, want %d", rec.Code, http.StatusNotFound)
	}
}

func TestRestoreSchedulesWithConfirmation(t *testing.T) {
	db := newTestHandler(t, time.Now()).db

	body := serveRouter(t, db, http.MethodGet, "/settings?restore=1", nil).Body.String()
	if !strings.Contains(body, `<form class="dialog-actions" method="post" action="/settings/schedules/restore">`) {
		t.Error("restore dialog is missing")
	}

	rec := serveRouter(t, db, http.MethodPost, "/settings/schedules/restore", url.Values{})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusSeeOther)
	}

	schedules, err := masses.Load(db)
	if err != nil {
		t.Fatalf("loading schedules: %v", err)
	}
	defaults, err := masses.Default()
	if err != nil {
		t.Fatalf("loading defaults: %v", err)
	}
	if len(schedules) != len(defaults) || schedules[0].Name != defaults[0].Name {
		t.Errorf("schedules after restore = %d (first %q), want the %d defaults", len(schedules), schedules[0].Name, len(defaults))
	}
}

func TestWeekShowsEmptyMassesNotice(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))
	seedPlaceholder(t, h.db, "2026-11-03 06:30")

	body := getWeek(t, h, "/").Body.String()

	checkBody(t, body,
		`<div class="week-tile is-alert">
				<dt>Msze bez intencji</dt>
				<dd class="week-tile-value">1</dd>
				<dd class="week-tile-note"><a href="#d-2026-11-03">Pokaż w tygodniu</a></dd>`,
	)
}

func TestWeekShowsOutsideOnlyMassAsEmpty(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))
	seedIntention(t, h.db, "2026-11-03 18:00", true, "+ Anna Nowak")

	body := getWeek(t, h, "/?week=2026-11-02").Body.String()

	checkBody(t, body,
		`<dd class="week-tile-note"><a href="#d-2026-11-03">Pokaż w tygodniu</a></dd>`,
		`<li class="intention">`,
		`<span class="placeholder">do uzupełnienia</span>`,
		`<a class="action" href="/?day=2026-11-03&amp;new=1&amp;time=18%3A00&amp;week=2026-11-02" aria-label="Uzupełnij intencję z godz. 18:00"><svg`,
		`<span class="day-free">1 wolna</span>`,
	)
	if strings.Contains(body, `aria-label="Usuń nieuzupełnioną intencję z godz. 18:00"`) {
		t.Error("a slot that is not stored offers Usuń")
	}
}

func TestCreateIntentionWithFlags(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))
	form := validForm()
	form.Set("deceased", "on")
	form.Set("gregorian", "on")
	form.Set("hidden", "on")

	rec := postIntention(t, h, form)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusSeeOther)
	}

	var saved intentions.Intention
	err := h.db.First(&saved).Error
	if err != nil {
		t.Fatalf("loading intention: %v", err)
	}
	if !saved.IsDeceased || !saved.IsGregorian || !saved.IsHidden {
		t.Errorf("flags = deceased %v, gregorian %v, hidden %v; want all true", saved.IsDeceased, saved.IsGregorian, saved.IsHidden)
	}
}

func TestWeekShowsIntentionBadges(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))
	marked := newIntention(t, 0, "2026-11-02 18:00", true, "+ Anna Kutyba")
	marked.IsDeceased = true
	marked.IsGregorian = true
	err := h.db.Create(&marked).Error
	if err != nil {
		t.Fatalf("creating intention: %v", err)
	}
	seedIntention(t, h.db, "2026-11-02 06:30", false, "W int. Parafian")
	deceased := newIntention(t, 0, "2026-11-03 18:00", false, "+ Jan Kowalski")
	deceased.IsDeceased = true
	err = h.db.Create(&deceased).Error
	if err != nil {
		t.Fatalf("creating intention: %v", err)
	}

	body := getWeek(t, h, "/").Body.String()

	for _, want := range []string{
		`<li class="intention is-gregorian is-deceased" id="i-1" data-kinds="gregorian deceased outside">`,
		`<span class="kinds"><span class="kind kind-gregorian" title="Msza gregoriańska">`,
		`</svg>Gregoriańska</span></span>`,
		`<span class="intention-text">(&#43; Anna Kutyba)</span>`,
		`<li class="intention is-deceased" id="i-3" data-kinds="deceased">`,
		`<span class="kinds"><span class="kind kind-deceased">`,
		`</svg>Za zmarłych</span></span>`,
		`<span class="intention-text">W int. Parafian</span>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body does not contain %q", want)
		}
	}
	if got := strings.Count(body, `class="kind kind-`); got != 2 {
		t.Errorf("kind labels = %d, want 2 (gregorian alone, without a repeated „Za zmarłych”, and one for Jan)", got)
	}
}

func TestEditPanelShowsFlags(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))
	marked := newIntention(t, 0, "2026-11-02 18:00", false, "+ Anna Kutyba")
	marked.IsGregorian = true
	err := h.db.Create(&marked).Error
	if err != nil {
		t.Fatalf("creating intention: %v", err)
	}

	body := getWeek(t, h, fmt.Sprintf("/?week=2026-11-02&edit=%d", marked.ID)).Body.String()

	for _, want := range []string{
		`<input type="checkbox" name="deceased"> Za zmarłych`,
		`<input type="checkbox" name="gregorian" checked><span class="kind-icon">`,
		`<input type="checkbox" name="hidden"> Ukryj na wydruku`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("edit panel does not contain %q", want)
		}
	}
}

func TestEditPanelHasCopyButton(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))
	seedIntention(t, h.db, "2026-11-03 18:00", false, "+ Jan Kowalski")
	copyButton := `<button class="button" type="submit" formaction="/intentions" name="copy" value="1"`

	edit := getWeek(t, h, "/?week=2026-11-02&edit=1").Body.String()
	if !strings.Contains(edit, copyButton) {
		t.Errorf("edit panel does not contain %q", copyButton)
	}
	if !strings.Contains(edit, "Zmień dzień lub godzinę i kliknij „Kopiuj”.") {
		t.Error("edit panel does not explain the copy button")
	}

	if body := getWeek(t, h, "/?week=2026-11-02&new=1").Body.String(); strings.Contains(body, copyButton) {
		t.Error("new intention panel has the copy button")
	}
}

func TestCopyIntention(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))
	original := newIntention(t, 0, "2026-11-03 18:00", true, "+ Anna Kutyba")
	original.IsGregorian = true
	original.IsDeceased = true
	err := h.db.Create(&original).Error
	if err != nil {
		t.Fatalf("creating intention: %v", err)
	}

	form := url.Values{
		"week":      {"2026-11-02"},
		"day":       {"2026-11-04"},
		"time":      {"18:00"},
		"content":   {"+ Anna Kutyba"},
		"outside":   {"on"},
		"deceased":  {"on"},
		"gregorian": {"on"},
		"hidden":    {"on"},
		"copy":      {"1"},
	}
	rec := postToRouter(t, h.db, "/intentions", form)

	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusSeeOther)
	}
	if got, want := rec.Header().Get("Location"), "/?edit=2&saved=2&week=2026-11-02"; got != want {
		t.Errorf("Location = %q, want %q (the panel stays open on the copy)", got, want)
	}

	var all []intentions.Intention
	err = h.db.Order("id").Find(&all).Error
	if err != nil {
		t.Fatalf("loading intentions: %v", err)
	}
	if len(all) != 2 {
		t.Fatalf("intentions = %d, want 2 (original + copy)", len(all))
	}
	if day := all[0].MassAt.In(intentions.TimeZone).Format(intentions.DateLayout); day != "2026-11-03" {
		t.Errorf("original moved to %s, want it unchanged on 2026-11-03", day)
	}
	copied := all[1]
	if day := copied.MassAt.In(intentions.TimeZone).Format(intentions.MassAtLayout); day != "2026-11-04 18:00" {
		t.Errorf("copy at %s, want 2026-11-04 18:00", day)
	}
	if copied.Content != "+ Anna Kutyba" || !copied.IsOutsideParish || !copied.IsGregorian || !copied.IsDeceased || !copied.IsHidden {
		t.Errorf("copy = %+v, want the same content and flags", copied)
	}
}

func TestCopyIntoPlaceholderSlot(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))
	seedIntention(t, h.db, "2026-11-02 18:00", false, "Jan Nowak")
	slot := newIntention(t, 0, "2026-11-08 07:00", false, "")
	slot.IsPlaceholder = true
	err := h.db.Create(&slot).Error
	if err != nil {
		t.Fatalf("creating placeholder: %v", err)
	}

	form := url.Values{
		"week":    {"2026-11-02"},
		"day":     {"2026-11-08"},
		"time":    {"07:00"},
		"content": {"Jan Nowak"},
		"copy":    {"1"},
	}
	rec := postToRouter(t, h.db, "/intentions", form)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusSeeOther)
	}

	var placeholders int64
	err = h.db.Model(&intentions.Intention{}).Where("is_placeholder = ?", true).Count(&placeholders).Error
	if err != nil {
		t.Fatalf("counting placeholders: %v", err)
	}
	if placeholders != 0 {
		t.Errorf("placeholders = %d, want 0 (the copy fills the 7:00 slot)", placeholders)
	}

	body := getWeek(t, h, "/?week=2026-11-02").Body.String()
	if strings.Contains(body, "do uzupełnienia") {
		t.Error("week view still shows an empty slot")
	}
}

func TestMoveIntentionIntoPlaceholderSlot(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))
	seedIntention(t, h.db, "2026-11-02 18:00", false, "Jan Nowak")
	slot := newIntention(t, 0, "2026-11-08 07:00", false, "")
	slot.IsPlaceholder = true
	err := h.db.Create(&slot).Error
	if err != nil {
		t.Fatalf("creating placeholder: %v", err)
	}

	form := url.Values{
		"week":    {"2026-11-02"},
		"day":     {"2026-11-08"},
		"time":    {"07:00"},
		"content": {"Jan Nowak"},
	}
	rec := postToRouter(t, h.db, "/intentions/1", form)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusSeeOther)
	}

	var all []intentions.Intention
	err = h.db.Find(&all).Error
	if err != nil {
		t.Fatalf("loading intentions: %v", err)
	}
	if len(all) != 1 || all[0].ID != 1 || all[0].IsPlaceholder {
		t.Errorf("intentions = %+v, want only the moved intention 1", all)
	}
}

func TestScheduleNotFoundOrInvalidID(t *testing.T) {
	valid := url.Values{"name": {"Rekolekcje"}, "day-0": {"7:00"}}

	tests := []struct {
		name   string
		method string
		target string
		form   url.Values
		want   int
	}{
		{name: "edit form, missing", method: http.MethodGet, target: "/settings/schedules/99", want: http.StatusNotFound},
		{name: "edit form, invalid id", method: http.MethodGet, target: "/settings/schedules/abc", want: http.StatusBadRequest},
		{name: "save, missing", method: http.MethodPost, target: "/settings/schedules/99", form: valid, want: http.StatusNotFound},
		{name: "save, invalid id", method: http.MethodPost, target: "/settings/schedules/abc", form: valid, want: http.StatusBadRequest},
		{name: "delete, missing", method: http.MethodPost, target: "/settings/schedules/99/delete", form: url.Values{}, want: http.StatusNotFound},
		{name: "delete, invalid id", method: http.MethodPost, target: "/settings/schedules/abc/delete", form: url.Values{}, want: http.StatusBadRequest},
		{name: "delete dialog, missing", method: http.MethodGet, target: "/settings?delete_schedule=99", want: http.StatusNotFound},
		{name: "delete dialog, invalid id", method: http.MethodGet, target: "/settings?delete_schedule=abc", want: http.StatusBadRequest},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := newTestHandler(t, time.Now()).db

			rec := serveRouter(t, db, tt.method, tt.target, tt.form)

			if rec.Code != tt.want {
				t.Errorf("status = %d, want %d", rec.Code, tt.want)
			}
		})
	}
}

func getHome(t *testing.T, h *handler, target string) *httptest.ResponseRecorder {
	t.Helper()

	req := httptest.NewRequest(http.MethodGet, target, nil)
	rec := httptest.NewRecorder()
	h.home(rec, req)

	return rec
}

func TestStartPage(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))
	err := settings.SaveParish(h.db, settings.Setting{ParishName: "Parafia św. Jana & Pawła", Address: "ul. Kościelna 1, 32-765 Rzezawa"})
	if err != nil {
		t.Fatalf("saving parish: %v", err)
	}

	rec := getHome(t, h, "/")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	body := rec.Body.String()
	for _, want := range []string{
		`<h1>Intencje mszalne</h1>`,
		`<p class="start-parish">Parafia św. Jana &amp; Pawła</p>`,
		`<p class="start-address">ul. Kościelna 1, 32-765 Rzezawa</p>`,
		`<a class="button button-primary" href="/open">Przejdź do intencji →</a>`,
		`<a class="button" href="/settings">Ustawienia</a>`,
		`<p class="start-credit">autor: Tomasz Kaliński, Rzezawa</p>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("start page does not contain %q", want)
		}
	}
	if strings.Contains(body, "week-title") {
		t.Error("start page shows the week")
	}
}

func TestStartPageDefaults(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 11, 1, 20, 0, 0, 0, intentions.TimeZone))

	body := getHome(t, h, "/").Body.String()

	if want := `<p class="start-parish">` + settings.DefaultParishName + `</p>`; !strings.Contains(body, want) {
		t.Errorf("start page does not contain %q", want)
	}
	if strings.Contains(body, `class="start-address"`) {
		t.Error("start page shows an empty address")
	}
	if want := `href="/open"`; !strings.Contains(body, want) {
		t.Errorf("start page does not link to the intentions (%q)", want)
	}
}

func TestStartPageWithoutSettingsTable(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))
	err := h.db.Migrator().DropTable(&settings.Setting{})
	if err != nil {
		t.Fatalf("dropping settings table: %v", err)
	}

	rec := getHome(t, h, "/")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d (settings are only a convenience)", rec.Code, http.StatusOK)
	}
	if !strings.Contains(rec.Body.String(), settings.DefaultParishName) {
		t.Error("start page without settings does not show the default parish name")
	}
}

func TestHomeWithQueryShowsWeek(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))

	for _, target := range []string{"/?week=2026-11-09", "/?week=2026-11-09&new=1"} {
		body := getHome(t, h, target).Body.String()
		if !strings.Contains(body, "9 – 15 listopada 2026") {
			t.Errorf("%s does not show the week", target)
		}
	}
}

func TestWeekUpcomingLink(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))

	body := getWeek(t, h, "/?week=2026-11-16").Body.String()

	if want := `<a class="rail-link upcoming is-active" href="/?week=2026-11-02" title="Nadchodzący tydzień">`; !strings.Contains(body, want) {
		t.Errorf("week view does not contain %q", want)
	}
}

func TestStartRoute(t *testing.T) {
	body := serveRouter(t, newTestHandler(t, time.Now()).db, http.MethodGet, "/", nil).Body.String()

	if !strings.Contains(body, `<h1>Intencje mszalne</h1>`) {
		t.Error("GET / does not show the start page")
	}

	body = serveRouter(t, newTestHandler(t, time.Now()).db, http.MethodGet, "/start", nil).Body.String()
	if !strings.Contains(body, `<h1>Intencje mszalne</h1>`) {
		t.Error("GET /start does not show the start page")
	}
}

func TestTopbar(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))
	err := settings.SaveParish(h.db, settings.Setting{ParishName: "Parafia św. Jana", Address: "ul. Kościelna 1"})
	if err != nil {
		t.Fatalf("saving parish: %v", err)
	}

	pages := map[string]string{
		"week":     getWeek(t, h, "/?week=2026-11-02").Body.String(),
		"settings": getSettings(t, h, "/settings?week=2026-11-02").Body.String(),
		"schedule": serveRouter(t, h.db, http.MethodGet, "/settings/schedules/new?week=2026-11-02", nil).Body.String(),
	}
	for _, name := range []string{"week", "settings"} {
		if want := `<a class="topbar-brand" href="/?week=2026-10-26" title="Bieżący tydzień">`; !strings.Contains(pages[name], want) {
			t.Errorf("%s page: logo does not open the current week %q", name, want)
		}
	}
	for name, body := range pages {
		for _, want := range []string{
			`<header class="topbar">`,
			`<a class="topbar-brand" href="/?week=`,
			`title="Bieżący tydzień">`,
			`<img src="/static/logo.svg" width="28" height="28" alt="">`,
			`<span class="topbar-parish">Parafia św. Jana · ul. Kościelna 1</span>`,
			`<link rel="icon" href="/static/logo.svg" type="image/svg+xml">`,
		} {
			if !strings.Contains(body, want) {
				t.Errorf("%s page does not contain %q", name, want)
			}
		}
	}
}

func TestTopbarWithoutAddress(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))

	body := getWeek(t, h, "/?week=2026-11-02").Body.String()

	if want := `<span class="topbar-parish">` + settings.DefaultParishName + `</span>`; !strings.Contains(body, want) {
		t.Errorf("week page does not contain %q", want)
	}
}

func TestTopbarInertBehindDialog(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))
	seedIntention(t, h.db, "2026-11-03 18:00", false, "+ Jan Kowalski")

	for _, target := range []string{
		"/?week=2026-11-02&delete=1",
		"/?week=2026-11-02&clear=1",
		"/?week=2026-11-02&feast=2026-11-03",
		"/?week=2026-11-02&calendar=2026",
	} {
		if body := getWeek(t, h, target).Body.String(); !strings.Contains(body, `<header class="topbar" inert>`) {
			t.Errorf("%s: top bar is not inert behind the dialog", target)
		}
	}

	if body := getSettings(t, h, "/settings?restore=1").Body.String(); !strings.Contains(body, `<header class="topbar" inert>`) {
		t.Error("settings: top bar is not inert behind the dialog")
	}
}

func TestTopbarShowsSavedParishOnSettingsError(t *testing.T) {
	h := newTestHandler(t, time.Now())

	body := postSettings(t, h, url.Values{
		"parish_name": {"Nowa nazwa"},
		"address":     {strings.Repeat("ś", maxSettingLength+1)},
	}).Body.String()

	if want := `<span class="topbar-parish">` + settings.DefaultParishName + `</span>`; !strings.Contains(body, want) {
		t.Errorf("top bar does not show the saved parish (%q)", want)
	}
}

func TestStartPageShowsLogo(t *testing.T) {
	body := getHome(t, newTestHandler(t, time.Now()), "/").Body.String()

	if want := `<img class="start-logo" src="/static/logo.svg" width="88" height="88" alt="">`; !strings.Contains(body, want) {
		t.Errorf("start page does not contain %q", want)
	}
}

func TestLogo(t *testing.T) {
	router := chi.NewRouter()
	RegisterRoutes(router, nil, Options{})

	req := httptest.NewRequest(http.MethodGet, "/static/logo.svg", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if got, want := rec.Header().Get("Content-Type"), "image/svg+xml"; got != want {
		t.Errorf("Content-Type = %q, want %q", got, want)
	}
	if !strings.Contains(rec.Body.String(), `fill="#8CCBFF"`) {
		t.Error("logo does not use the sky colour of the app icon")
	}
}

func seedHidden(t *testing.T, db *gorm.DB, massAt, content string) intentions.Intention {
	t.Helper()

	intention := newIntention(t, 0, massAt, false, content)
	intention.IsHidden = true
	err := db.Create(&intention).Error
	if err != nil {
		t.Fatalf("creating hidden intention: %v", err)
	}

	return intention
}

func TestWeekShowsHiddenIntention(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))
	hidden := seedHidden(t, h.db, "2026-11-02 18:00", "+ Jan Kowalski")
	seedIntention(t, h.db, "2026-11-02 18:00", false, "W int. Parafian")

	body := getWeek(t, h, "/").Body.String()

	for _, want := range []string{
		fmt.Sprintf(`<li class="intention is-hidden" id="i-%d" data-kinds="hidden">`, hidden.ID),
		`<span class="kinds"><span class="kind kind-hidden">`,
		`</svg>Nie drukuje się</span></span>`,
		`<span class="intention-text">&#43; Jan Kowalski</span>`,
		`<span class="print-state is-hidden" title="Ta intencja nie pojawi się na wydruku">`,
		`</svg>ukryta</span>`,
		`<span class="intention-text">W int. Parafian</span>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body does not contain %q", want)
		}
	}
	if got := strings.Count(body, "print-state is-hidden"); got != 1 {
		t.Errorf("hidden rows = %d, want 1", got)
	}

	edit := getWeek(t, h, fmt.Sprintf("/?week=2026-11-02&edit=%d", hidden.ID)).Body.String()
	if want := `<input type="checkbox" name="hidden" checked> Ukryj na wydruku`; !strings.Contains(edit, want) {
		t.Errorf("edit panel does not contain %q", want)
	}

	dialog := getWeek(t, h, fmt.Sprintf("/?week=2026-11-02&delete=%d", hidden.ID)).Body.String()
	if want := "Poniedziałek 2.11., godz. 18:00 · ukryta na wydruku"; !strings.Contains(dialog, want) {
		t.Errorf("delete dialog does not contain %q", want)
	}
}

func TestUpdateIntentionUnhides(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))
	hidden := seedHidden(t, h.db, "2026-11-02 18:00", "+ Jan Kowalski")

	form := url.Values{
		"week":    {"2026-11-02"},
		"day":     {"2026-11-02"},
		"time":    {"18:00"},
		"content": {"+ Jan Kowalski"},
	}
	rec := postToRouter(t, h.db, fmt.Sprintf("/intentions/%d", hidden.ID), form)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusSeeOther)
	}

	var saved intentions.Intention
	err := h.db.First(&saved, hidden.ID).Error
	if err != nil {
		t.Fatalf("loading intention: %v", err)
	}
	if saved.IsHidden {
		t.Error("IsHidden = true after saving without the checkbox, want false")
	}
}

func getPrint(t *testing.T, h *handler, target string) *httptest.ResponseRecorder {
	t.Helper()

	req := httptest.NewRequest(http.MethodGet, target, nil)
	rec := httptest.NewRecorder()
	h.printPreview(rec, req)

	return rec
}

func TestPrintPreviewWithHiddenIntentions(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))
	seedHidden(t, h.db, "2026-11-02 18:00", "+ Jan Kowalski")
	seedHidden(t, h.db, "2026-11-04 06:30", "+ Anna Nowak")
	seedHidden(t, h.db, "2026-11-09 06:30", "next week")
	seedIntention(t, h.db, "2026-11-03 18:00", false, "W int. Parafian")

	tests := []struct {
		name   string
		target string
		want   []string
	}{
		{
			name:   "hidden by default",
			target: "/print?week=2026-11-02",
			want: []string{
				`<form class="print-options" method="get" action="/print">`,
				`<input type="hidden" name="week" value="2026-11-02">`,
				`<legend class="print-hidden-label">Ukryte intencje (2)</legend>`,
				`<input type="radio" id="p-hidden-0" name="hidden" value="" checked data-autosubmit>`,
				`<label for="p-hidden-0">Bez ukrytych</label>`,
				`<input type="radio" id="p-hidden-1" name="hidden" value="1" data-autosubmit>`,
				`<label for="p-hidden-1">Z ukrytymi</label>`,
				`<input type="radio" id="p-hidden-2" name="hidden" value="only" data-autosubmit>`,
				`<label for="p-hidden-2">Tylko ukryte</label>`,
				`<iframe class="print-preview" src="/pdf?week=2026-11-02" title=`,
			},
		},
		{
			name:   "shown on request",
			target: "/print?week=2026-11-02&hidden=1",
			want: []string{
				`<input type="radio" id="p-hidden-1" name="hidden" value="1" checked data-autosubmit>`,
				`<iframe class="print-preview" src="/pdf?week=2026-11-02&amp;hidden=1" title=`,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := getPrint(t, h, tt.target)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
			}

			body := rec.Body.String()
			for _, want := range tt.want {
				if !strings.Contains(body, want) {
					t.Errorf("body does not contain %q", want)
				}
			}
		})
	}
}

func TestPrintPreviewDatabaseError(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))

	err := h.db.Migrator().DropTable(&intentions.Intention{})
	if err != nil {
		t.Fatalf("dropping intentions table: %v", err)
	}

	if rec := getPrint(t, h, "/print?week=2026-11-02"); rec.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusInternalServerError)
	}
}

func TestWeekPDFSkipsHiddenIntentions(t *testing.T) {
	now := time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone)

	plain := newTestHandler(t, now)
	seedIntention(t, plain.db, "2026-11-02 18:00", false, "W int. Parafian")

	withHidden := newTestHandler(t, now)
	seedIntention(t, withHidden.db, "2026-11-02 18:00", false, "W int. Parafian")
	seedHidden(t, withHidden.db, "2026-11-02 18:00", "+ Jan Kowalski")

	want := getPDF(t, plain, "/pdf?week=2026-11-02").Body.Bytes()

	if got := getPDF(t, withHidden, "/pdf?week=2026-11-02").Body.Bytes(); !bytes.Equal(got, want) {
		t.Error("PDF with a hidden intention differs from the PDF without it, want the hidden one skipped")
	}
	if got := getPDF(t, withHidden, "/pdf?week=2026-11-02&hidden=1").Body.Bytes(); bytes.Equal(got, want) {
		t.Error("PDF with hidden=1 is the same as without the hidden intention, want it printed")
	}
}

func TestImportFeastsMarksTheWeek(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 11, 19, 14, 32, 0, 0, intentions.TimeZone))
	err := calendar.SaveFeast(h.db, "2026-11-04", "odpust parafialny")
	if err != nil {
		t.Fatalf("saving feast: %v", err)
	}
	h.fetchCelebrations = fakeCelebrations(map[int][]gcatholic.Celebration{2026: {
		{Date: "2026-11-03", Rank: "w", Name: "Św. Marcina de Porres, zakonnika"},
		{Date: "2026-11-04", Rank: "W", Name: "Św. Karola Boromeusza, biskupa"},
		{Date: "2026-11-08", Name: "XXXII Niedziela Zwykła"},
	}}, nil)

	body := getWeek(t, h, "/?week=2026-11-02").Body.String()
	checkBody(t, body, `<form method="post" action="/feasts/import" data-busy="Pobieram święta…">`)
	if strings.Contains(body, "feast-done") {
		t.Error("week shows a feast import that never happened")
	}

	if rec := postImport(t, h, "2026-11-05"); rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusSeeOther)
	}

	body = getWeek(t, h, "/?week=2026-11-02").Body.String()
	checkBody(t, body,
		`<button class="bar-action feast-done" type="submit" title="Święta pobrane z GCatholic dziś, 14:32. Dopisano opisy do 2 dni. Kliknij, aby pobrać ponownie – uzupełni tylko puste dni.">`,
		`<span class="bar-action-text">Święta pobrane <span class="bar-action-note">dziś, 14:32</span></span>`,
	)
	if other := getWeek(t, h, "/?week=2026-11-09").Body.String(); strings.Contains(other, "feast-done") {
		t.Error("the marker leaks into another week")
	}

	h.now = func() time.Time { return time.Date(2026, 11, 20, 9, 5, 0, 0, intentions.TimeZone) }
	if rec := postImport(t, h, "2026-11-02"); rec.Code != http.StatusSeeOther {
		t.Fatalf("second import: status = %d, want %d", rec.Code, http.StatusSeeOther)
	}
	body = getWeek(t, h, "/?week=2026-11-02").Body.String()
	checkBody(t, body, `Święta pobrane z GCatholic dziś, 9:05. Nic nie dopisano`)
}

func TestFailedFeastImportLeavesNoMarker(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 11, 19, 14, 32, 0, 0, intentions.TimeZone))
	h.fetchCelebrations = func(context.Context, int) ([]gcatholic.Celebration, error) {
		return nil, errors.New("no network")
	}

	if rec := postImport(t, h, "2026-11-05"); rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadGateway)
	}
	if body := getWeek(t, h, "/?week=2026-11-02").Body.String(); strings.Contains(body, "feast-done") {
		t.Error("failed import marked the week")
	}
}

func TestOpenIntentionsFillsTheScreen(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))
	calls := 0
	h.fullScreen = func() { calls++ }

	rec := httptest.NewRecorder()
	h.openIntentions(rec, httptest.NewRequest(http.MethodGet, "/open", nil))

	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/?week=2026-11-02" {
		t.Errorf("open: %d %q, want the upcoming week", rec.Code, rec.Header().Get("Location"))
	}
	if calls != 1 {
		t.Errorf("full screen called %d times, want 1", calls)
	}

	h.fullScreen = nil
	rec = httptest.NewRecorder()
	h.openIntentions(rec, httptest.NewRequest(http.MethodGet, "/open", nil))
	if rec.Code != http.StatusSeeOther {
		t.Errorf("open in the browser: %d", rec.Code)
	}
}

func getSeries(t *testing.T, h *handler, target string) *httptest.ResponseRecorder {
	t.Helper()

	req := httptest.NewRequest(http.MethodGet, target, nil)
	rec := httptest.NewRecorder()
	h.seriesPage(rec, req)

	return rec
}

func getFunerals(t *testing.T, h *handler, target string) *httptest.ResponseRecorder {
	t.Helper()

	req := httptest.NewRequest(http.MethodGet, target, nil)
	rec := httptest.NewRecorder()
	h.funeralsPage(rec, req)

	return rec
}

func getPage(t *testing.T, h *handler, target string) *httptest.ResponseRecorder {
	t.Helper()

	switch {
	case strings.HasPrefix(target, "/series?"):
		return getSeries(t, h, target)
	case strings.HasPrefix(target, "/funerals?"):
		return getFunerals(t, h, target)
	default:
		return getWeek(t, h, target)
	}
}

func getPayments(t *testing.T, h *handler, target string) *httptest.ResponseRecorder {
	t.Helper()

	req := httptest.NewRequest(http.MethodGet, target, nil)
	rec := httptest.NewRecorder()
	h.paymentsPage(rec, req)

	return rec
}
