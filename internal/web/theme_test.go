package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"go-parafia/internal/intentions"
	"go-parafia/internal/settings"
)

// desktopWriter remembers whether the handler set a status itself. The desktop window
// (WebView2 in Wails) turns a response that writes nothing into 501 Not Implemented.
type desktopWriter struct {
	*httptest.ResponseRecorder
	wrote bool
}

func (w *desktopWriter) WriteHeader(code int) {
	w.wrote = true
	w.ResponseRecorder.WriteHeader(code)
}

func (w *desktopWriter) Write(b []byte) (int, error) {
	w.wrote = true
	return w.ResponseRecorder.Write(b)
}

func getThemeCSS(t *testing.T, h *handler) string {
	t.Helper()

	w := &desktopWriter{ResponseRecorder: httptest.NewRecorder()}
	h.themeCSS(w, httptest.NewRequest(http.MethodGet, "/theme.css", nil))
	if !w.wrote {
		t.Fatal("theme.css wrote nothing; the desktop window would get 501")
	}
	rec := w.ResponseRecorder
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "text/css; charset=utf-8" {
		t.Fatalf("theme.css: status %d, type %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", rec.Header().Get("Cache-Control"))
	}

	return rec.Body.String()
}

func TestBlueThemeNeedsNoExtraColours(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 12, 4, 10, 0, 0, 0, intentions.TimeZone))

	checkBlue(t, getThemeCSS(t, h))
}

func checkBlue(t *testing.T, css string) {
	t.Helper()

	if strings.Contains(css, ":root") || !strings.Contains(css, "Niebieski") {
		t.Errorf("theme.css = %q, want only the blue comment", css)
	}
}

func TestSaveThemeServesItsColours(t *testing.T) {
	tests := []struct {
		theme string
		want  string
	}{
		{"classic", "--accent: #7A1F2B;"},
		{"night", "color-scheme: dark;"},
	}
	for _, tt := range tests {
		h := newTestHandler(t, time.Date(2026, 12, 4, 10, 0, 0, 0, intentions.TimeZone))

		rec := postForm(t, h.saveTheme, "/theme", url.Values{"theme": {tt.theme}, "week": {"2026-12-09"}})
		if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/?week=2026-12-07" {
			t.Fatalf("%s: status %d, Location %q", tt.theme, rec.Code, rec.Header().Get("Location"))
		}
		if css := getThemeCSS(t, h); !strings.Contains(css, tt.want) {
			t.Errorf("%s: theme.css has no %q", tt.theme, tt.want)
		}
	}
}

func TestSaveThemeBackToBlue(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 12, 4, 10, 0, 0, 0, intentions.TimeZone))
	if err := settings.SaveTheme(h.db, "night"); err != nil {
		t.Fatal(err)
	}

	rec := postForm(t, h.saveTheme, "/theme", url.Values{"theme": {""}})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/" {
		t.Fatalf("status %d, Location %q", rec.Code, rec.Header().Get("Location"))
	}
	checkBlue(t, getThemeCSS(t, h))
}

func TestSaveThemeRejectsUnknown(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 12, 4, 10, 0, 0, 0, intentions.TimeZone))

	rec := postForm(t, h.saveTheme, "/theme", url.Values{"theme": {"../app"}})
	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", rec.Code)
	}
	checkBlue(t, getThemeCSS(t, h))
}

func TestWeekShowsThemeSwitch(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 12, 4, 10, 0, 0, 0, intentions.TimeZone))
	if err := settings.SaveTheme(h.db, "classic"); err != nil {
		t.Fatal(err)
	}

	checkBody(t, getWeek(t, h, "/?week=2026-12-07").Body.String(),
		`<link rel="stylesheet" href="/theme.css" id="theme-css">`,
		`<form class="theme-switch rail-themes" method="post" action="/theme" aria-label="Kolory programu" data-theme-switch>`,
		`<input type="hidden" name="week" value="2026-12-07">`,
		`<span class="rail-text rail-themes-label">Kolory</span>`,
		`<button class="theme-swatch theme-classic" type="submit" name="theme" value="classic" title="Kolory: Klasyczny – kliknij, aby zmienić" aria-label="Kolory: Klasyczny" aria-pressed="true" aria-expanded="false"></button>`,
		`<button class="theme-swatch theme-blue" type="submit" name="theme" value="" title="Kolory: Niebieski" aria-label="Kolory: Niebieski" aria-pressed="false"></button>`,
		`<button class="theme-swatch theme-night" type="submit" name="theme" value="night" title="Kolory: Nocny" aria-label="Kolory: Nocny" aria-pressed="false"></button>`,
	)

	body := getWeek(t, h, "/?week=2026-12-07").Body.String()
	current, blue, night := strings.Index(body, `theme-swatch theme-classic`), strings.Index(body, `theme-swatch theme-blue`), strings.Index(body, `theme-swatch theme-night`)
	if current > blue || blue > night {
		t.Error("the current colours are not the first, always visible swatch")
	}
	if got := strings.Count(body, `aria-expanded="false"></button>`); got != 1 {
		t.Errorf("swatches that open the others = %d, want only the current one", got)
	}
}

func TestThemeSwitchSitsInTheMenuAboveSettings(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 12, 4, 10, 0, 0, 0, intentions.TimeZone))

	pages := map[string]string{
		"tydzień":      getWeek(t, h, "/?week=2026-12-07").Body.String(),
		"z panelem":    getWeek(t, h, "/?week=2026-12-07&new=1").Body.String(),
		"wyszukiwanie": getSearch(t, h, "/search"),
		"ustawienia":   getSettings(t, h, "/settings").Body.String(),
	}
	for name, body := range pages {
		if got := strings.Count(body, `class="theme-switch`); got != 1 {
			t.Errorf("%s: %d colour switches, want exactly one", name, got)
			continue
		}
		switchAt := strings.Index(body, `class="theme-switch rail-themes"`)
		settingsAt := strings.Index(body, `class="rail-link toolbar-settings`)
		noticesAt := strings.Index(body, `class="rail-link rail-notices`)
		if switchAt < 0 || settingsAt < 0 || switchAt <= noticesAt || settingsAt <= switchAt {
			t.Errorf("%s: the colour switch is not in the menu between the notices and the settings", name)
		}
		if toolbar := strings.Index(body, `class="toolbar-actions"`); toolbar >= 0 && strings.Contains(body[toolbar:], `class="theme-swatch`) {
			t.Errorf("%s: a colour swatch is still in the week toolbar", name)
		}
	}
}

func TestEveryThemeFileExists(t *testing.T) {
	for _, theme := range themeNames {
		if theme.Value == themeBlue {
			continue
		}
		if _, err := staticFS.ReadFile("static/themes/" + theme.Value + ".css"); err != nil {
			t.Errorf("theme %s: %v", theme.Value, err)
		}
	}
}
