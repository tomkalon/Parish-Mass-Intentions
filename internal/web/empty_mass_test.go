package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"go-parafia/internal/intentions"
)

func postEmptyMass(t *testing.T, h *handler, form url.Values) *httptest.ResponseRecorder {
	t.Helper()

	req := httptest.NewRequest(http.MethodPost, "/masses", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	h.createEmptyMass(rec, req)

	return rec
}

func TestPanelOffersEmptyMassOnlyForNewIntention(t *testing.T) {
	h := newTestHandler(t, searchNow)
	seedIntention(t, h.db, "2026-12-01 18:00", false, "+ Jan Kowalski")

	button := `<button class="button-small time-empty" type="submit" formaction="/masses" formnovalidate`
	checkBody(t, getWeek(t, h, "/?week=2026-11-30&new=1&day=2026-12-02").Body.String(), button)
	if body := getWeek(t, h, "/?week=2026-11-30&edit=1").Body.String(); strings.Contains(body, button) {
		t.Error("the edit panel offers an empty Mass")
	}
}

func TestCreateEmptyMass(t *testing.T) {
	h := newTestHandler(t, searchNow)

	rec := postEmptyMass(t, h, url.Values{
		"week":    {"2026-11-30"},
		"day":     {"2026-12-02"},
		"time":    {"07:00"},
		"content": {"nie zapisze się"},
	})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusSeeOther)
	}
	if got, want := rec.Header().Get("Location"), "/?week=2026-11-30&saved=1#i-1"; got != want {
		t.Errorf("Location = %q, want %q", got, want)
	}

	var list []intentions.Intention
	if err := h.db.Find(&list).Error; err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || !list[0].IsPlaceholder || list[0].Content != "" || list[0].MassAt.In(intentions.TimeZone).Format(intentions.MassAtLayout) != "2026-12-02 07:00" {
		t.Fatalf("saved = %+v, want one empty Mass on 2.12 at 7:00", list)
	}

	body := getWeek(t, h, "/?week=2026-11-30&saved=1").Body.String()
	checkBody(t, body, `<span class="placeholder">do uzupełnienia</span>`)
}

func TestCreateEmptyMassNextToOutsideIntention(t *testing.T) {
	h := newTestHandler(t, searchNow)
	seedIntention(t, h.db, "2026-12-02 07:00", true, "+ Anna (Kraków)")

	rec := postEmptyMass(t, h, url.Values{"week": {"2026-11-30"}, "day": {"2026-12-02"}, "time": {"07:00"}})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want %d: an outside intention does not take the parish Mass", rec.Code, http.StatusSeeOther)
	}
}

func TestCreateEmptyMassRejectsTakenOrMissingTime(t *testing.T) {
	h := newTestHandler(t, searchNow)
	seedIntention(t, h.db, "2026-12-02 18:00", false, "+ Jan Kowalski")

	cases := []struct {
		name string
		form url.Values
		want string
	}{
		{"taken", url.Values{"week": {"2026-11-30"}, "day": {"2026-12-02"}, "time": {"18:00"}, "content": {"+ Maria"}}, "O tej godzinie jest już Msza – dodaj do niej intencję."},
		{"no time", url.Values{"week": {"2026-11-30"}, "day": {"2026-12-02"}}, intentions.RequiredMessage},
		{"no day", url.Values{"week": {"2026-11-30"}, "time": {"07:00"}}, intentions.RequiredMessage},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := postEmptyMass(t, h, tc.form)
			if rec.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnprocessableEntity)
			}
			checkBody(t, rec.Body.String(), `<p class="field-error"`, tc.want)
			if tc.name == "taken" {
				checkBody(t, rec.Body.String(), `>&#43; Maria</textarea>`)
			}
		})
	}

	var count int64
	h.db.Model(&intentions.Intention{}).Count(&count)
	if count != 1 {
		t.Errorf("intentions = %d, want only the seeded one", count)
	}
}

func TestCreateEmptyMassFromSearchReturnsToSearch(t *testing.T) {
	h := newTestHandler(t, searchNow)
	getSearch(t, h, "/search?week=2026-11-30&period=m1")

	rec := postEmptyMass(t, h, url.Values{"week": {"2026-11-30"}, "day": {"2026-12-02"}, "time": {"07:00"}, "from": {"search"}})
	location, err := url.Parse(rec.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	if location.Path != "/search" || location.Query().Get("saved") != "1" {
		t.Fatalf("Location = %q, want the remembered search with saved=1", location)
	}

	checkBody(t, getSearch(t, h, location.String()), `<span>Dodano pustą Mszę: środa 2.12.2026, godz. 7:00.</span>`)
}
