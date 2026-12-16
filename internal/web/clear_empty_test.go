package web

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"go-parafia/internal/intentions"
	"go-parafia/internal/masses"
)

func TestRemoveOnlyEmptyMassesOfAWeek(t *testing.T) {
	h := newTestHandler(t, funeralNow)
	start := time.Date(2026, 12, 7, 0, 0, 0, 0, intentions.TimeZone)
	seedIntention(t, h.db, "2026-12-08 07:00", false, "Za parafian")
	seedPlaceholder(t, h.db, "2026-12-08 18:00")
	seedPlaceholder(t, h.db, "2026-12-09 06:30")
	if err := masses.MarkLoaded(h.db, start, 1); err != nil {
		t.Fatal(err)
	}

	dialog := getWeek(t, h, "/?clear=1&week=2026-12-07").Body.String()
	checkBody(t, dialog,
		`Do usunięcia: 3 intencje (w tym 2 do uzupełnienia).`,
		`<button class="button" type="submit" name="only" value="empty">Usuń tylko puste godziny (2)</button>`,
	)

	rec := postForm(t, h.clearWeek, "/clear", url.Values{"week": {"2026-12-07"}, "only": {"empty"}})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("remove empty: %d", rec.Code)
	}
	var left []intentions.Intention
	h.db.Find(&left)
	if len(left) != 1 || left[0].Content != "Za parafian" {
		t.Fatalf("left after removing empty Masses = %+v", left)
	}
	if loaded, _ := masses.LoadedSchedule(h.db, start); loaded != 0 {
		t.Errorf("the week still counts as loaded (%d), the right schedule could not be loaded", loaded)
	}

	location := rec.Header().Get("Location")
	batch := location[strings.Index(location, "deleted=")+len("deleted="):]
	if rec := postRoute(t, "/trash/{batch}/restore", "/trash/"+batch+"/restore", h.restoreTrash, url.Values{}); rec.Code != http.StatusSeeOther {
		t.Fatalf("undo: %d", rec.Code)
	}
	var count int64
	h.db.Model(&intentions.Intention{}).Count(&count)
	if count != 3 {
		t.Errorf("after „Cofnij” %d intentions, want 3", count)
	}

	h.db.Where("is_placeholder = ?", false).Delete(&intentions.Intention{})
	if strings.Contains(getWeek(t, h, "/?clear=1&week=2026-12-07").Body.String(), `name="only"`) {
		t.Error("„only empty” is offered for a week of empty Masses only")
	}
	if rec := postForm(t, h.clearWeek, "/clear", url.Values{"week": {"2026-12-14"}, "only": {"empty"}}); rec.Code != http.StatusSeeOther {
		t.Errorf("removing empty Masses of an empty week: %d", rec.Code)
	}
}
