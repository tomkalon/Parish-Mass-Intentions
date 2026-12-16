package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"go-parafia/internal/funeral"
	"go-parafia/internal/intentions"
)

func TestDoubleClickOnSaveKeepsOneIntention(t *testing.T) {
	h := newTestHandler(t, funeralNow)
	form := url.Values{"week": {"2026-12-07"}, "day": {"2026-12-08"}, "time": {"18:00"}, "content": {"+ Jan Kowalski"}, "draft_token": {"panel-1"}}

	first := postIntention(t, h, form)
	second := postIntention(t, h, form)
	if first.Code != http.StatusSeeOther || second.Code != http.StatusSeeOther {
		t.Fatalf("statuses %d, %d", first.Code, second.Code)
	}
	if first.Header().Get("Location") != second.Header().Get("Location") {
		t.Errorf("second click went to %q, first to %q", second.Header().Get("Location"), first.Header().Get("Location"))
	}
	var count int64
	h.db.Model(&intentions.Intention{}).Count(&count)
	if count != 1 {
		t.Errorf("intentions after a double click = %d, want 1", count)
	}

	form.Set("draft_token", "panel-2")
	if rec := postIntention(t, h, form); rec.Code != http.StatusSeeOther {
		t.Fatalf("a new panel: %d", rec.Code)
	}
	h.db.Model(&intentions.Intention{}).Count(&count)
	if count != 2 {
		t.Errorf("a second, separate panel was not saved: %d intentions", count)
	}

	h.db.Delete(&intentions.Intention{}, 1)
	form.Set("draft_token", "panel-1")
	if rec := postIntention(t, h, form); rec.Code != http.StatusSeeOther {
		t.Fatalf("resending after the first was deleted: %d", rec.Code)
	}
	h.db.Model(&intentions.Intention{}).Count(&count)
	if count != 2 {
		t.Errorf("resending a form whose intention was deleted meanwhile: %d intentions, want it saved again", count)
	}
}

func TestDoubleClickOnAddOrdersKeepsOneSet(t *testing.T) {
	h := newTestHandler(t, funeralNow)
	jan := seedDeceased(t, h, "Jan Kowalski", "2026-11-28", "", funeralNow)
	id := strconv.Itoa(jan.ID)

	page := getFunerals(t, h, "/funerals?week=2026-12-07&deceased="+id+"&add=1").Body.String()
	match := regexp.MustCompile(`<input type="hidden" name="form_token" value="([0-9a-f]{32})">`).FindStringSubmatch(page)
	if match == nil {
		t.Fatal("the orders form has no form token")
	}
	form := url.Values{"week": {"2026-12-07"}, "accepted": {"2026-12-02"}, "ordered_by": {"od rodziny", "od sąsiadów"}, "amount": {"50", ""}, "form_token": {match[1]}}

	for i := range 2 {
		if rec := postRoute(t, "/funerals/{id}/orders", "/funerals/"+id+"/orders", h.addOrders, form); rec.Code != http.StatusSeeOther {
			t.Fatalf("send %d: %d %s", i+1, rec.Code, rec.Body.String())
		}
	}
	if list, _ := funeral.Orders(h.db, jan.ID); len(list) != 2 {
		t.Errorf("orders after a double click = %d, want 2", len(list))
	}

	other := getFunerals(t, h, "/funerals?week=2026-12-07&deceased="+id+"&add=1").Body.String()
	if strings.Contains(other, match[1]) {
		t.Error("a new orders form reuses the old token")
	}
}

func TestPagesBlockASecondSubmit(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/static/app.js", nil)
	rec := httptest.NewRecorder()
	http.FileServerFS(staticFS).ServeHTTP(rec, req)
	checkBody(t, rec.Body.String(), `for (const form of document.querySelectorAll('form[method="post"]')) {`, `if (form.dataset.sending) {`, `event.preventDefault();`)
}
