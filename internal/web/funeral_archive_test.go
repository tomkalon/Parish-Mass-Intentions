package web

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"go-parafia/internal/funeral"
)

func TestArchiveDeceasedByHand(t *testing.T) {
	h := newTestHandler(t, funeralNow)
	jan := seedDeceased(t, h, "Jan Kowalski", "2026-11-28", "", funeralNow)
	seedFuneralMass(t, h, jan, "2026-12-01 18:00", "od rodziny", 0)
	seedFuneralMass(t, h, jan, "2026-12-20 18:00", "od wnuków", 0)
	if err := funeral.AddOrders(h.db, jan.ID, []funeral.Order{{OrderedBy: "od sąsiadów"}, {OrderedBy: "od chóru"}}, funeralNow); err != nil {
		t.Fatal(err)
	}
	id := strconv.Itoa(jan.ID)

	list := getFunerals(t, h, "/funerals?week=2026-12-07").Body.String()
	checkBody(t, list, `<a class="more-menu-item" href="/funerals?week=2026-12-07&amp;deceased=`+id+`&amp;archdeceased=1#z-`+id+`">`, `Do archiwum…</a>`)
	if strings.Contains(list, `action="/funerals/`+id+`/archive`) {
		t.Error("the list can be archived with one click")
	}

	ask := getFunerals(t, h, "/funerals?week=2026-12-07&deceased="+id+"&archdeceased=1").Body.String()
	checkBody(t, ask,
		`<form class="confirm-box is-plain" method="post" action="/funerals/`+id+`/archive?tab=open"`,
		`<p class="confirm-title">Przenieść „Jan Kowalski” do archiwum?</p>`,
		`<p class="confirm-warning">Uwaga: 2 zamówienia bez terminu nie są zaplanowane, a 1 Msza jeszcze się nie odbyła.</p>`,
		`<button class="button button-primary" type="submit">Tak, przenieś do archiwum</button>`,
	)
	if d, _ := funeral.Find(h.db, jan.ID); d.ArchivedAt != nil {
		t.Fatal("showing the question archived the list")
	}

	rec := postRoute(t, "/funerals/{id}/archive", "/funerals/"+id+"/archive?tab=open", h.archiveDeceased, url.Values{"week": {"2026-12-07"}})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/funerals?week=2026-12-07&archived="+id {
		t.Fatalf("archive: status %d, Location %q", rec.Code, rec.Header().Get("Location"))
	}

	after := getFunerals(t, h, rec.Header().Get("Location")).Body.String()
	checkBody(t, after,
		`<form class="series-undo" method="post" action="/funerals/`+id+`/unarchive" role="status">`,
		`<span>Przeniesiono „Jan Kowalski” do archiwum.</span>`,
		`Otwarte · 0`,
		`Archiwum · 1`,
	)
	if strings.Contains(after, `id="z-`+id+`"`) {
		t.Error("the archived list is still on the open tab")
	}

	archive := getFunerals(t, h, "/funerals?week=2026-12-07&tab=archive").Body.String()
	checkBody(t, archive,
		`<span class="series-status">w archiwum od 3.12.2026</span>`,
		`<form method="post" action="/funerals/`+id+`/unarchive"><input type="hidden" name="week" value="2026-12-07"><button class="more-menu-item" type="submit">`,
		`Przywróć z archiwum</button></form>`,
	)
	if strings.Contains(archive, "archdeceased=1") || strings.Contains(archive, `/funerals/`+id+`/reopen`) {
		t.Error("an archived list offers „Do archiwum…” or „Otwórz ponownie”")
	}
	if pdf := serveRouter(t, h.db, http.MethodGet, "/funerals/"+id+"/list.pdf", nil); pdf.Code != http.StatusOK {
		t.Errorf("printing the archived list: %d", pdf.Code)
	}

	rec = postRoute(t, "/funerals/{id}/unarchive", "/funerals/"+id+"/unarchive", h.unarchiveDeceased, url.Values{"week": {"2026-12-07"}})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/funerals?week=2026-12-07&deceased="+id+"#z-"+id {
		t.Fatalf("unarchive: status %d, Location %q", rec.Code, rec.Header().Get("Location"))
	}
	s, err := funeral.Load(h.db, jan.ID, funeralNow)
	if err != nil {
		t.Fatal(err)
	}
	if s.Status != funeral.StatusOpen || s.Manual || s.Masses != 2 || s.Pool != 2 {
		t.Errorf("after undo: status %v, manual %v, %d Masses, %d in the pool", s.Status, s.Manual, s.Masses, s.Pool)
	}

	stale := getFunerals(t, h, "/funerals?week=2026-12-07&archived="+id).Body.String()
	if strings.Contains(stale, "do archiwum.</span>") {
		t.Error("an old link still offers to undo the archiving")
	}
}

func TestArchiveClosedListReturnsToItsTab(t *testing.T) {
	h := newTestHandler(t, funeralNow)
	jozef := seedDeceased(t, h, "Józef Biel", "2026-06-01", "", funeralNow.AddDate(0, -6, 0))
	seedFuneralMass(t, h, jozef, "2026-09-10 18:00", "od rodziny", 0)
	id := strconv.Itoa(jozef.ID)

	ask := getFunerals(t, h, "/funerals?week=2026-12-07&tab=done&deceased="+id+"&archdeceased=1").Body.String()
	checkBody(t, ask, `action="/funerals/`+id+`/archive?tab=done"`)
	if strings.Contains(ask, "confirm-warning") {
		t.Error("a finished list with nothing pending shows a warning")
	}

	rec := postRoute(t, "/funerals/{id}/archive", "/funerals/"+id+"/archive?tab=done", h.archiveDeceased, url.Values{"week": {"2026-12-07"}})
	if rec.Header().Get("Location") != "/funerals?week=2026-12-07&tab=done&archived="+id {
		t.Fatalf("archive: Location %q", rec.Header().Get("Location"))
	}

	rec = postRoute(t, "/funerals/{id}/unarchive", "/funerals/"+id+"/unarchive", h.unarchiveDeceased, url.Values{"week": {"2026-12-07"}})
	if rec.Header().Get("Location") != "/funerals?week=2026-12-07&tab=done&deceased="+id+"#z-"+id {
		t.Errorf("unarchive: Location %q, want back on „Zakończone”", rec.Header().Get("Location"))
	}
}

func TestNewMassReopensArchivedList(t *testing.T) {
	h := newTestHandler(t, funeralNow)
	jan := seedDeceased(t, h, "Jan Kowalski", "2026-11-28", "", funeralNow)
	if err := funeral.Archive(h.db, jan.ID, funeralNow); err != nil {
		t.Fatal(err)
	}

	rec := postForm(t, h.create, "/intentions", url.Values{
		"day":         {"2026-12-10"},
		"time":        {"18:00"},
		"content":     {"+ Jan Kowalski"},
		"funeral":     {"on"},
		"deceased_id": {strconv.Itoa(jan.ID)},
		"ordered_by":  {"od rodziny"},
	})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("saving a Mass for the archived list: %d %s", rec.Code, rec.Body.String())
	}

	s, err := funeral.Load(h.db, jan.ID, funeralNow)
	if err != nil {
		t.Fatal(err)
	}
	if s.Status != funeral.StatusOpen || s.Manual || s.Masses != 1 {
		t.Errorf("after a new Mass: status %v, manual %v, %d Masses; want the list open again", s.Status, s.Manual, s.Masses)
	}
}

func TestArchiveMissingDeceased(t *testing.T) {
	h := newTestHandler(t, funeralNow)

	for pattern, fn := range map[string]http.HandlerFunc{"/funerals/{id}/archive": h.archiveDeceased, "/funerals/{id}/unarchive": h.unarchiveDeceased} {
		target := strings.Replace(pattern, "{id}", "9", 1)
		if rec := postRoute(t, pattern, target, fn, url.Values{"week": {"2026-12-07"}}); rec.Code != http.StatusNotFound {
			t.Errorf("%s: %d, want 404", target, rec.Code)
		}
		if rec := postRoute(t, pattern, target, fn, url.Values{}); rec.Code != http.StatusBadRequest {
			t.Errorf("%s without a week: %d, want 400", target, rec.Code)
		}
	}
	if rec := getFunerals(t, h, "/funerals?week=2026-12-07&archdeceased=1"); rec.Code != http.StatusBadRequest {
		t.Errorf("archive question without a deceased: %d, want 400", rec.Code)
	}
}
