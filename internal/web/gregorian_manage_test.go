package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"go-parafia/internal/gregorian"
	"go-parafia/internal/intentions"
	"go-parafia/internal/trash"
)

func postRoute(t *testing.T, pattern, target string, fn http.HandlerFunc, form url.Values) *httptest.ResponseRecorder {
	t.Helper()

	router := chi.NewRouter()
	router.Post(pattern, fn)
	req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	return rec
}

func deletedBatch(t *testing.T, location string) int64 {
	t.Helper()

	parsed, err := url.Parse(location)
	if err != nil {
		t.Fatal(err)
	}
	batch, err := strconv.ParseInt(parsed.Query().Get("deleted"), 10, 64)
	if err != nil {
		t.Fatalf("Location %q has no deleted batch", location)
	}

	return batch
}

func TestDeleteDialogForFirstMassOffersWholeSeries(t *testing.T) {
	h := newTestHandler(t, seriesNow)
	seedSeries(t, h.db, "+ Jan Kowalski", "2026-11-02 18:00", 12, 150000)

	body := getWeek(t, h, "/?week=2026-11-02&delete=1").Body.String()
	checkBody(t, body,
		`<h2 class="dialog-title" id="dialog-title">Usunąć Mszę gregoriańską 1/30?</h2>`,
		`<button class="button button-danger" type="submit" autofocus>Usuń tylko tę Mszę</button>`,
		`<p class="hint">Seria zacznie się od 3.11 – obecna 2/30 stanie się 1/30, a numery kolejnych Mszy przesuną się o jeden. Ofiara 1`+nbsp+`500`+nbsp+`zł przejdzie na Mszę 3.11. Koniec serii ok. 2.12.</p>`,
		`<a class="button button-soft-danger" href="/?delete=1&amp;week=2026-11-02&amp;all=1">Usuń całą serię (12 Mszy)…</a>`,
	)

	all := getWeek(t, h, "/?delete=1&week=2026-11-02&all=1").Body.String()
	checkBody(t, all,
		`<h2 class="dialog-title" id="dialog-title">Usunąć całą serię gregoriańską?</h2>`,
		`<p class="dialog-when" id="dialog-when">12 Mszy: 2.11 – 13.11.2026, w tym 1 już odprawiona.</p>`,
		`<p class="hint">Ofiara 1`+nbsp+`500`+nbsp+`zł zniknie z wpłat i z księgi intencji.</p>`,
		`<form class="dialog-actions" method="post" action="/series/1/delete">`,
		`<input type="hidden" name="week" value="2026-11-02">`,
		`<a class="button" href="/?delete=1&amp;week=2026-11-02" data-close autofocus>Wróć</a>`,
	)

	if rec := getWeek(t, h, "/?delete=5&week=2026-11-02&all=1"); rec.Code != http.StatusBadRequest {
		t.Errorf("all=1 on 5/30: status = %d, want %d", rec.Code, http.StatusBadRequest)
	}
}

func TestDeleteDialogDescribesOtherSeriesMasses(t *testing.T) {
	h := newTestHandler(t, seriesNow)
	seedSeries(t, h.db, "+ Jan", "2026-11-02 18:00", 12, 0)
	seedSeries(t, h.db, "+ Anna", "2026-11-04 07:00", 1, 0)

	middle := getWeek(t, h, "/?week=2026-11-02&delete=5").Body.String()
	checkBody(t, middle,
		`Usunąć Mszę gregoriańską 5/30?`,
		`<p class="hint dialog-effect">Powstanie przerwa 6.11 – seria wydłuży się o jedną Mszę (koniec ok. 2.12).</p>`,
	)
	if strings.Contains(middle, "Usuń całą serię") {
		t.Error("5/30 offers to delete the whole series")
	}

	last := getWeek(t, h, "/?week=2026-11-09&delete=12").Body.String()
	checkBody(t, last, `<p class="hint dialog-effect">Seria będzie miała 11 Mszy – kolejną dodasz od 13.11.</p>`)

	only := getWeek(t, h, "/?week=2026-11-02&delete=13").Body.String()
	checkBody(t, only, `<p class="hint dialog-effect">To jedyna Msza tej serii – seria zniknie z listy gregorianek.</p>`)
	if strings.Contains(only, "Usuń całą serię") {
		t.Error("a one-mass series offers to delete the whole series")
	}
}

func TestDeleteWholeSeriesAndUndo(t *testing.T) {
	h := newTestHandler(t, seriesNow)
	seedSeries(t, h.db, "+ Jan", "2026-11-02 18:00", 5, 150000)
	seedIntention(t, h.db, "2026-11-02 07:00", false, "+ Anna")

	rec := postRoute(t, "/series/{id}/delete", "/series/1/delete", h.deleteSeries, url.Values{"week": {"2026-11-02"}})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusSeeOther)
	}
	batch := deletedBatch(t, rec.Header().Get("Location"))

	if _, err := gregorian.Find(h.db, 1); err == nil {
		t.Error("the series still exists")
	}
	var left int64
	h.db.Model(&intentions.Intention{}).Count(&left)
	if left != 1 {
		t.Errorf("intentions left = %d, want only the other one", left)
	}
	checkBody(t, getWeek(t, h, "/?week=2026-11-02&deleted="+strconv.FormatInt(batch, 10)).Body.String(),
		`Usunięto serię gregoriańską „&#43; Jan” (5 Mszy).`)

	checkBody(t, getSettings(t, h, "/settings?trash=1").Body.String(), `Seria gregoriańska „&#43; Jan” – 5 Mszy, 2.11–6.11.2026`)

	if _, err := trash.Restore(h.db, batch); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := seriesAmounts(t, h.db, 1); !slices.Equal(got, []intentions.Grosze{150000, 0, 0, 0, 0}) {
		t.Errorf("amounts after undo = %v, want the offering back on 1/30", got)
	}

	for target, want := range map[string]int{
		"/series/9/delete": http.StatusNotFound,
		"/series/x/delete": http.StatusBadRequest,
	} {
		if rec := postRoute(t, "/series/{id}/delete", target, h.deleteSeries, url.Values{"week": {"2026-11-02"}}); rec.Code != want {
			t.Errorf("%s: status = %d, want %d", target, rec.Code, want)
		}
	}
}

func TestStopSeriesDeletingPlannedMasses(t *testing.T) {
	h := newTestHandler(t, seriesNow)
	seedSeries(t, h.db, "+ Jan", "2026-11-01 18:00", 8, 150000)

	rec := postRoute(t, "/series/{id}/stop", "/series/1/stop", h.stopSeries, url.Values{"week": {"2026-11-02"}, "future": {"delete"}})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusSeeOther)
	}
	location := rec.Header().Get("Location")
	if !strings.HasPrefix(location, "/?week=2026-11-02&gregorian=done&series=1&deleted=") {
		t.Errorf("Location = %q, want the closed tab with the undo bar", location)
	}
	batch := deletedBatch(t, location)

	series, err := gregorian.Find(h.db, 1)
	if err != nil || series.StoppedAt == nil {
		t.Fatalf("series = %+v, %v; want it stopped", series, err)
	}
	if got := seriesAmounts(t, h.db, 1); !slices.Equal(got, []intentions.Grosze{150000, 0}) {
		t.Errorf("amounts = %v, want the two celebrated masses (1.11, 2.11) with the offering on 1/30", got)
	}
	id := strconv.FormatInt(batch, 10)
	checkBody(t, getWeek(t, h, location).Body.String(),
		`<form class="series-undo" method="post" action="/trash/`+id+`/restore" role="status">
				<span>Przerwano serię „&#43; Jan” i usunięto 6 zaplanowanych Mszy.</span>`,
		`<a class="panel-close" href="/?week=2026-11-02&amp;deleted=`+id+`" aria-label="Zamknij msze gregoriańskie" data-close><svg class="close-icon"`,
	)

	if _, err := trash.Restore(h.db, batch); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	series, err = gregorian.Find(h.db, 1)
	if err != nil || series.StoppedAt != nil || len(seriesAmounts(t, h.db, 1)) != 8 {
		t.Errorf("after undo: series %+v, %v, %d masses; want it running with 8 masses", series, err, len(seriesAmounts(t, h.db, 1)))
	}

	if rec := postRoute(t, "/series/{id}/stop", "/series/1/stop", h.stopSeries, url.Values{"week": {"2026-11-02"}, "future": {"all"}}); rec.Code != http.StatusBadRequest {
		t.Errorf("future=all: status = %d, want %d", rec.Code, http.StatusBadRequest)
	}
}

func TestStopSeriesWithoutCelebratedMassesRemovesIt(t *testing.T) {
	h := newTestHandler(t, seriesNow)
	seedSeries(t, h.db, "+ Jan", "2026-11-05 18:00", 3, 150000)

	body := getWeek(t, h, "/?week=2026-11-02&gregorian=active&series=1&stop=1").Body.String()
	checkBody(t, body, `value="delete">Przerwij i usuń wszystkie Msze (3)</button>`, `Żadna Msza nie jest jeszcze odprawiona`)

	rec := postRoute(t, "/series/{id}/stop", "/series/1/stop", h.stopSeries, url.Values{"week": {"2026-11-02"}, "future": {"delete"}})
	location := rec.Header().Get("Location")
	if !strings.HasPrefix(location, "/?week=2026-11-02&gregorian=active&deleted=") {
		t.Errorf("Location = %q, want the active tab with the undo bar", location)
	}
	if _, err := gregorian.Find(h.db, 1); err == nil {
		t.Error("the series without masses still exists")
	}

	if _, err := trash.Restore(h.db, deletedBatch(t, location)); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if series, err := gregorian.Find(h.db, 1); err != nil || series.StoppedAt != nil {
		t.Errorf("after undo: %+v, %v; want the running series back", series, err)
	}
}

func TestOutsideParishOnlyOnFirstMassAndForWholeSeries(t *testing.T) {
	h := newTestHandler(t, seriesNow)
	seedSeries(t, h.db, "+ Jan", "2026-11-02 18:00", 3, 150000)

	first := getWeek(t, h, "/?week=2026-11-02&edit=1").Body.String()
	checkBody(t, first,
		`<label class="checkbox"><input type="checkbox" name="outside"> Poza parafią</label>`,
		`„Poza parafią” dotyczy całej serii – zmiana obejmie wszystkie jej Msze.`,
	)
	second := getWeek(t, h, "/?week=2026-11-02&edit=2").Body.String()
	checkBody(t, second, `<label class="checkbox"><input type="checkbox" name="outside" disabled> Poza parafią</label>`)

	form := url.Values{"week": {"2026-11-02"}, "day": {"2026-11-02"}, "time": {"18:00"}, "content": {"+ Jan"}, "outside": {"on"}, "amount": {"1500"}}
	rec := postRoute(t, "/intentions/{id}", "/intentions/1", h.update, form)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want %d: %s", rec.Code, http.StatusSeeOther, rec.Body.String())
	}

	series, err := gregorian.Find(h.db, 1)
	if err != nil || !series.IsOutsideParish {
		t.Errorf("series = %+v, %v; want outside the parish", series, err)
	}
	var outside int64
	h.db.Model(&intentions.Intention{}).Where("series_id = 1 AND is_outside_parish = ?", true).Count(&outside)
	if outside != 3 {
		t.Errorf("outside masses = %d, want all 3", outside)
	}

	form.Set("day", "2026-11-03")
	form.Del("outside")
	rec = postRoute(t, "/intentions/{id}", "/intentions/2", h.update, form)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("saving 2/30: status = %d", rec.Code)
	}
	if got := loadIntentionByID(t, h.db, 2); !got.IsOutsideParish {
		t.Error("saving 2/30 without the (disabled) checkbox moved it back to the parish")
	}
}

func TestClosedSeriesPagesAndArchive(t *testing.T) {
	h := newTestHandler(t, seriesNow)
	for i := range 23 {
		s := seedSeries(t, h.db, "+ Seria "+strconv.Itoa(i+1), "2026-01-05 18:00", 1, 0)
		if err := gregorian.Stop(h.db, s.ID, seriesNow.Add(-time.Duration(i+1)*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	old := seedSeries(t, h.db, "+ Stara", "2024-03-01 18:00", 30, 150000)

	page1 := getWeek(t, h, "/?week=2026-11-02&gregorian=done").Body.String()
	checkBody(t, page1,
		`aria-current="page" autofocus>Zakończone · 23</a>`,
		`>Archiwum · 1</a>`,
		`<span>strona 1 z 2</span>`,
		`<a class="button-small" href="/?week=2026-11-02&amp;gregorian=done&amp;page=2">Starsze ›</a>`,
		`<li class="series-row" id="s-1">`,
	)
	if got := strings.Count(page1, `<li class="series-row`); got != 20 {
		t.Errorf("rows on page 1 = %d, want 20", got)
	}

	jump := getWeek(t, h, "/?week=2026-11-02&gregorian=active&series=23").Body.String()
	checkBody(t, jump,
		`<li class="series-row is-open" id="s-23">`,
		`<span>strona 2 z 2</span>`,
		`<a class="series-summary" href="/?week=2026-11-02&amp;gregorian=done&amp;page=2" aria-expanded="true">`,
	)

	archive := getWeek(t, h, "/?week=2026-11-02&gregorian=archive").Body.String()
	checkBody(t, archive,
		`<tr><th scope="row">2024</th><td class="num">1</td><td class="num">1</td><td class="num">0</td><td class="num">30</td><td class="num">1`+nbsp+`500`+nbsp+`zł</td></tr>`,
		`Serie zakończone ponad rok temu.`,
	)
	if strings.Contains(archive, `<li class="series-row`) {
		t.Error("the archive lists series without being asked")
	}

	pinned := getWeek(t, h, "/?week=2026-11-02&gregorian=active&series="+strconv.Itoa(old.ID)).Body.String()
	checkBody(t, pinned,
		`aria-current="page" autofocus>Archiwum · 1</a>`,
		`<p class="series-pinned">Seria z archiwum</p>`,
		`<li class="series-row is-open" id="s-`+strconv.Itoa(old.ID)+`">`,
	)

	if rec := getWeek(t, h, "/?week=2026-11-02&gregorian=done&page=0"); rec.Code != http.StatusBadRequest {
		t.Errorf("page=0: status = %d, want %d", rec.Code, http.StatusBadRequest)
	}
	checkBody(t, getWeek(t, h, "/?week=2026-11-02&gregorian=done&page=9").Body.String(), `<span>strona 2 z 2</span>`)
}
