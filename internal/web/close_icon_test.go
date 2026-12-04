package web

import (
	"strings"
	"testing"
)

func TestEveryCloseButtonDrawsItsCross(t *testing.T) {
	h := newTestHandler(t, fixedNow)
	seedIntention(t, h.db, "2026-11-02 18:00", false, "O zdrowie dla Anny")

	pages := map[string]string{
		"panel":         getWeek(t, h, "/?week=2026-11-02&new=1").Body.String(),
		"kalendarz":     getWeek(t, h, "/?week=2026-11-02&calendar=2026").Body.String(),
		"powiadomienia": getWeek(t, h, "/?week=2026-11-02&notices=1").Body.String(),
		"wpłaty":        getWeek(t, h, "/?week=2026-11-02&payments=week").Body.String(),
		"gregorianki":   getWeek(t, h, "/?week=2026-11-02&gregorian=active").Body.String(),
		"po pogrzebie":  getWeek(t, h, "/?week=2026-11-02&funeral=open").Body.String(),
		"kosz":          getSettings(t, h, "/settings?trash=1").Body.String(),
	}
	for name, body := range pages {
		if strings.Contains(body, "×") {
			t.Errorf("%s: a close button still uses the × character", name)
		}
		if !strings.Contains(body, `<a class="panel-close"`) {
			t.Errorf("%s: no close button rendered", name)
			continue
		}
		button := body[strings.Index(body, `<a class="panel-close"`):]
		button = button[:strings.Index(button, "</a>")]
		if !strings.Contains(button, `<svg class="close-icon"`) || !strings.Contains(button, `aria-label="Zamknij`) {
			t.Errorf("%s: close button = %s, want an icon with a label", name, button)
		}
	}
}
