package web

import (
	"fmt"
	"net/http"
	"net/url"
	"testing"
)

func TestPanelKindBoxesOpenOnlyForTheirKind(t *testing.T) {
	h := newTestHandler(t, seriesNow)
	seedSeries(t, h.db, "+ Jan Kowalski", "2026-11-01 18:00", 9, 150000)
	marked := newIntention(t, 0, "2026-11-11 18:00", false, "+ Anna Nowak")
	marked.IsDeceased = true
	if err := h.db.Create(&marked).Error; err != nil {
		t.Fatal(err)
	}

	plain := getWeek(t, h, "/?week=2026-11-09&new=1&day=2026-11-10").Body.String()
	checkBody(t, plain,
		`<div class="kind-options">`,
		`<div class="kind-sub is-funeral" id="funeral-sub" hidden>`,
		`<div class="kind-sub is-gregorian" id="gregorian-sub" hidden>`,
		`<label class="checkbox checkbox-gregorian"><input type="checkbox" name="gregorian"><span class="kind-icon">`,
	)

	deceased := getWeek(t, h, fmt.Sprintf("/?week=2026-11-09&edit=%d", marked.ID)).Body.String()
	checkBody(t, deceased,
		`<input type="checkbox" name="deceased" checked> Za zmarłych`,
		`<div class="kind-sub is-funeral" id="funeral-sub">`,
		`<fieldset class="field funeral-fields" id="funeral-fields" hidden>`,
		`<div class="kind-sub is-gregorian" id="gregorian-sub" hidden>`,
	)

	invalid := postToRouter(t, h.db, "/intentions", url.Values{"week": {"2026-11-09"}, "day": {"2026-11-10"}, "time": {""}, "content": {"+ Maria"}, "deceased": {"on"}, "gregorian": {"on"}})
	if invalid.Code != http.StatusUnprocessableEntity {
		t.Fatalf("invalid form: %d", invalid.Code)
	}
	checkBody(t, invalid.Body.String(),
		`<div class="kind-sub is-funeral" id="funeral-sub">`,
		`<div class="kind-sub is-gregorian" id="gregorian-sub">`,
		`<input type="radio" id="series-none" name="series" value="" checked>`,
	)
}
