package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestPlainErrorsBecomeAPageWithAWayBack(t *testing.T) {
	h := newTestHandler(t, funeralNow)

	tests := []struct {
		name    string
		method  string
		target  string
		form    url.Values
		status  int
		message string
	}{
		{"stale undo", http.MethodPost, "/trash/999/restore", url.Values{}, http.StatusNotFound, "Tej pozycji nie ma już w koszu."},
		{"bad week", http.MethodGet, "/pdf?week=15.12.2026", nil, http.StatusBadRequest, "Nieprawidłowa data tygodnia, oczekiwano RRRR-MM-DD."},
		{"missing deceased", http.MethodPost, "/funerals/99/delete", url.Values{"week": {"2026-12-07"}}, http.StatusNotFound, "Nie znaleziono zmarłego."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := serveRouter(t, h.db, tt.method, tt.target, tt.form)
			if rec.Code != tt.status {
				t.Fatalf("status = %d, want %d", rec.Code, tt.status)
			}
			if got := rec.Header().Get("Content-Type"); got != "text/html; charset=utf-8" {
				t.Errorf("Content-Type = %q, want a page", got)
			}
			checkBody(t, rec.Body.String(),
				`<p class="start-parish problem-message" role="alert">`+tt.message+`</p>`,
				`<a class="button button-primary" href="/start" autofocus>← Wróć</a>`,
				`<a class="button" href="/start">Strona główna</a>`,
			)
		})
	}
}

func TestProblemPageGoesBackToThePreviousPage(t *testing.T) {
	handler := friendlyErrors(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "tego zamówienia nie ma już w puli", http.StatusConflict)
	}))

	tests := map[string]string{
		"http://wails.localhost/funerals?week=2026-12-07&deceased=3": "/funerals?week=2026-12-07&amp;deceased=3",
		"http://example.com/evil":                                    "/start",
		"":                                                           "/start",
	}
	for referer, want := range tests {
		req := httptest.NewRequest(http.MethodPost, "http://wails.localhost/funerals/3/gregorian", nil)
		if referer != "" {
			req.Header.Set("Referer", referer)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusConflict {
			t.Fatalf("%q: status %d", referer, rec.Code)
		}
		checkBody(t, rec.Body.String(), `Tego zamówienia nie ma już w puli.`, `href="`+want+`" autofocus>← Wróć</a>`)
	}
}

func TestFriendlyErrorsLeavePagesAndServerErrorsAlone(t *testing.T) {
	page := friendlyErrors(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = w.Write([]byte("<form>…</form>"))
	}))
	rec := httptest.NewRecorder()
	page.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/intentions", nil))
	if rec.Code != http.StatusUnprocessableEntity || rec.Body.String() != "<form>…</form>" {
		t.Errorf("a form shown again with errors was changed: %d %q", rec.Code, rec.Body.String())
	}

	failed := friendlyErrors(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { serverError(w) }))
	rec = httptest.NewRecorder()
	failed.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), "Coś poszło nie tak") {
		t.Errorf("server error page changed: %d", rec.Code)
	}
}

func TestSentence(t *testing.T) {
	tests := map[string]string{
		"nieprawidłowe dane formularza\n": "Nieprawidłowe dane formularza.",
		"ćwiczenie już jest.":             "Ćwiczenie już jest.",
		"czy na pewno?":                   "Czy na pewno?",
		"":                                "Tej czynności nie udało się wykonać.",
	}
	for in, want := range tests {
		if got := sentence(in, http.StatusBadRequest); got != want {
			t.Errorf("sentence(%q) = %q, want %q", in, got, want)
		}
	}
	if got := sentence("404 page not found\n", http.StatusNotFound); got != "Nie ma takiej strony." {
		t.Errorf("404 = %q", got)
	}
}
