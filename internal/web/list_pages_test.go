package web

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"go-parafia/internal/funeral"
	"go-parafia/internal/intentions"
)

func TestOldWindowAddressesMoveToPages(t *testing.T) {
	h := newTestHandler(t, seriesNow)

	tests := map[string]string{
		"/?week=2026-11-09&gregorian=active":                      "/series?week=2026-11-09",
		"/?week=2026-11-09&gregorian=done&series=3":               "/series?series=3&tab=done&week=2026-11-09",
		"/?week=2026-11-09&gregorian=active&series=1&stop=1":      "/series?series=1&stop=1&week=2026-11-09",
		"/?week=2026-12-07&funeral=open&deceased=5":               "/funerals?deceased=5&week=2026-12-07",
		"/?week=2026-12-07&funeral=archive&q=nowak":               "/funerals?q=nowak&tab=archive&week=2026-12-07",
		"/?week=2026-12-07&funeral=open&deceased=5&placed=9":      "/funerals?deceased=5&placed=9&week=2026-12-07",
		"/?week=2026-12-07&funeral=open&deceased=5&form=edit":     "/funerals?deceased=5&form=edit&week=2026-12-07",
		"/?week=2026-12-07&funeral=done&deceased=5&deldeceased=1": "/funerals?deceased=5&deldeceased=1&tab=done&week=2026-12-07",
		"/?week=2026-11-09&payments=week":                         "/payments?week=2026-11-09",
		"/?week=2026-11-09&payments=month&month=2026-10&greg=1":   "/payments?greg=1&month=2026-10&tab=month&week=2026-11-09",
		"/?week=2026-11-09&payments=year&year=2025":               "/payments?tab=year&week=2026-11-09&year=2025",
	}
	for old, want := range tests {
		rec := getWeek(t, h, old)
		if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != want {
			t.Errorf("GET %s: %d %q, want 303 %q", old, rec.Code, rec.Header().Get("Location"), want)
		}
	}

	compose := getWeek(t, h, "/?new=1&week=2026-12-07&gregorian=1")
	if compose.Code != http.StatusOK {
		t.Errorf("a new gregorian intention (gregorian=1 with new=1) answered %d, want the panel", compose.Code)
	}
}

func TestListPagesAreReachableFromTheRail(t *testing.T) {
	h := newTestHandler(t, seriesNow)
	seedSeries(t, h.db, "+ Jan Kowalski", "2026-10-27 18:00", 17, 150000)

	week := getWeek(t, h, "/?week=2026-11-09").Body.String()
	checkBody(t, week,
		`<a class="rail-link toolbar-gregorian" href="/series?week=2026-11-09"`,
		`<a class="rail-link toolbar-funeral" href="/funerals?week=2026-11-09"`,
		`<a class="rail-link toolbar-payments" href="/payments?week=2026-11-09" title="Wpłaty">`,
		`<header class="topbar">`,
	)

	for name, body := range map[string]string{
		"gregorianki":  getSeries(t, h, "/series?week=2026-11-09").Body.String(),
		"po pogrzebie": getFunerals(t, h, "/funerals?week=2026-11-09").Body.String(),
		"wpłaty":       getPayments(t, h, "/payments?week=2026-11-09").Body.String(),
	} {
		checkBody(t, body,
			`<header class="topbar">`,
			`<a class="button" href="/?week=2026-11-09" data-close>← Wróć do tygodnia</a>`,
			`<main class="list-page`,
		)
		if strings.Contains(body, `dialog-backdrop`) || strings.Contains(body, `class="panel-close"`) {
			t.Errorf("%s: the page still draws a dialog over the week", name)
		}
	}
	checkBody(t, getSeries(t, h, "/series?week=2026-11-09").Body.String(), `<a class="rail-link toolbar-gregorian is-active" href="/series?week=2026-11-09"`)
	checkBody(t, getFunerals(t, h, "/funerals?week=2026-11-09").Body.String(), `<a class="rail-link toolbar-funeral is-active" href="/funerals?week=2026-11-09"`)

	if rec := getPayments(t, h, "/payments?week=2026-11-9x"); rec.Code != http.StatusBadRequest {
		t.Errorf("invalid week: %d, want 400", rec.Code)
	}
	if rec := getSeries(t, h, "/series?week=2026-13-01"); rec.Code != http.StatusBadRequest {
		t.Errorf("invalid week: %d, want 400", rec.Code)
	}
	if rec := getFunerals(t, h, "/funerals?week=jutro"); rec.Code != http.StatusBadRequest {
		t.Errorf("invalid week: %d, want 400", rec.Code)
	}
}

func TestEscapeClosesTheInnerFormFirst(t *testing.T) {
	h := newTestHandler(t, funeralNow)
	jan := seedDeceased(t, h, "Jan Kowalski", "2026-11-28", "", funeralNow)
	id := strconv.Itoa(jan.ID)
	back := `<a class="button" href="/?week=2026-12-07" data-close>← Wróć do tygodnia</a>`

	checkBody(t, getFunerals(t, h, "/funerals?week=2026-12-07&deceased="+id).Body.String(), back)

	for _, target := range []string{"&form=new", "&deceased=" + id + "&form=edit", "&deceased=" + id + "&add=1", "&deceased=" + id + "&deldeceased=1"} {
		body := getFunerals(t, h, "/funerals?week=2026-12-07"+target).Body.String()
		if strings.Contains(body, back) {
			t.Errorf("%s: Esc would leave the page instead of closing the open form", target)
		}
		if strings.Count(body, "data-close") != 1 {
			t.Errorf("%s: %d elements with data-close, want just the form's „Anuluj”", target, strings.Count(body, "data-close"))
		}
	}
	dialog := getFunerals(t, h, "/funerals?week=2026-12-07&form=new").Body.String()
	checkBody(t, dialog, `<header class="topbar" inert>`, `<main class="list-page" inert>`, `<div class="dialog-backdrop">`)

	seedSeries(t, h.db, "+ Anna", "2026-12-01 18:00", 3, 0)
	stop := getSeries(t, h, "/series?week=2026-12-07&series=1&stop=1").Body.String()
	checkBody(t, stop, `<main class="list-page" inert>`, `<a class="button" href="/?week=2026-12-07">← Wróć do tygodnia</a>`)
	if strings.Count(stop, "data-close") != 1 {
		t.Errorf("stop dialog: %d elements with data-close, want just „Anuluj”", strings.Count(stop, "data-close"))
	}
}

func TestSeriesPanelReturnsToTheList(t *testing.T) {
	h := newTestHandler(t, seriesNow)
	seedSeries(t, h.db, "+ Jan Kowalski", "2026-11-07 18:00", 2, 150000)

	panel := getWeek(t, h, "/?day=2026-11-09&new=1&time=18%3A00&week=2026-11-09&series=1&from=series&back=1").Body.String()
	checkBody(t, panel,
		`<input type="hidden" name="from" value="series">`,
		`<input type="hidden" name="back" value="1">`,
		`<p>Z mszy gregoriańskich – po zapisaniu wrócisz do listy serii.</p>`,
		`<a class="button button-primary button-return" href="/series?week=2026-11-09&amp;series=1#s-1" title="Wróć do mszy gregoriańskich bez zapisywania" data-discard>`,
		`<a class="panel-close" href="/series?week=2026-11-09&amp;series=1#s-1"`,
	)

	form := url.Values{"week": {"2026-11-09"}, "day": {"2026-11-09"}, "time": {"18:00"}, "content": {"+ Jan Kowalski"}, "series": {"1"}, "from": {"series"}, "back": {"1"}}
	rec := postIntention(t, h, form)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if got, want := rec.Header().Get("Location"), "/series?week=2026-11-09&series=1&saved=3#s-1"; got != want {
		t.Fatalf("Location = %q, want %q", got, want)
	}

	list := getPage(t, h, "/series?week=2026-11-09&series=1&saved=3").Body.String()
	checkBody(t, list,
		`<p class="funeral-placed" role="status">Zapisano „&#43; Jan Kowalski” – pn 9.11.2026, godz. 18:00. <a href="/?week=2026-11-09&amp;saved=3&amp;from=series&amp;back=1#i-3">Pokaż w tygodniu</a></p>`,
		`<li class="series-row is-open" id="s-1">`,
	)

	week := getWeek(t, h, "/?week=2026-11-09&saved=3&from=series&back=1").Body.String()
	checkBody(t, week, `<a class="button button-primary button-return" href="/series?week=2026-11-09&amp;series=1#s-1" title="Wróć do mszy gregoriańskich">`)
	if strings.Contains(getWeek(t, h, "/?week=2026-11-09").Body.String(), "button-return") {
		t.Error("the plain week shows a way back to a list it was not opened from")
	}

	copied := postRoute(t, "/intentions/{id}", "/intentions/3", h.update, url.Values{"week": {"2026-11-09"}, "day": {"2026-11-10"}, "time": {"18:00"}, "content": {"+ Jan Kowalski"}, "series": {"1"}, "copy": {"1"}, "from": {"series"}, "back": {"1"}})
	if copied.Code != http.StatusSeeOther || !strings.Contains(copied.Header().Get("Location"), "back=1&edit=") || !strings.Contains(copied.Header().Get("Location"), "from=series") {
		t.Errorf("copy: %d %q, want the copy's panel still on the way back to the list", copied.Code, copied.Header().Get("Location"))
	}

	empty := postForm(t, h.createEmptyMass, "/masses", url.Values{"week": {"2026-11-09"}, "day": {"2026-11-12"}, "time": {"07:00"}, "from": {"series"}, "back": {"1"}})
	if empty.Code != http.StatusSeeOther || !strings.HasPrefix(empty.Header().Get("Location"), "/?week=2026-11-09&saved=") || !strings.Contains(empty.Header().Get("Location"), "&from=series&back=1#i-") {
		t.Errorf("empty Mass: %d %q, want the week with the way back to the list", empty.Code, empty.Header().Get("Location"))
	}

	bad := postIntention(t, h, url.Values{"week": {"2026-11-09"}, "day": {"2026-11-09"}, "time": {""}, "content": {"x"}, "from": {"series"}, "back": {"1"}})
	if bad.Code != http.StatusUnprocessableEntity {
		t.Fatalf("invalid form: %d", bad.Code)
	}
	checkBody(t, bad.Body.String(), `<input type="hidden" name="from" value="series">`, `<input type="hidden" name="back" value="1">`)
}

func TestFuneralPanelReturnsToTheList(t *testing.T) {
	h := newTestHandler(t, funeralNow)
	jan := seedDeceased(t, h, "Jan Kowalski", "2026-11-28", "", funeralNow)
	mass := seedFuneralMass(t, h, jan, "2026-12-09 18:00", "od sąsiadów", 5000)
	id := strconv.Itoa(jan.ID)

	page := getFunerals(t, h, "/funerals?week=2026-12-07&deceased="+id).Body.String()
	checkBody(t, page,
		`<a class="button-small" href="/?new=1&amp;week=2026-12-07&amp;deceased_id=`+id+`&amp;from=funerals&amp;back=`+id+`">+ Dodaj Mszę</a>`,
		`<a class="link-action" href="/?edit=`+strconv.Itoa(mass.ID)+`&amp;week=2026-12-07&amp;from=funerals&amp;back=`+id+`">Edytuj</a>`,
	)

	edit := getWeek(t, h, "/?edit="+strconv.Itoa(mass.ID)+"&week=2026-12-07&from=funerals&back="+id).Body.String()
	checkBody(t, edit,
		`<p>Z listy „Po pogrzebie” – po zapisaniu wrócisz do listy.</p>`,
		`<input type="hidden" name="from" value="funerals">`,
		`Wróć do listy „Po pogrzebie”`,
	)

	form := funeralForm(map[string]string{"deceased_id": id, "day": "2026-12-10", "ordered_by": "od sąsiadów", "from": "funerals", "back": id})
	rec := postRoute(t, "/intentions/{id}", "/intentions/"+strconv.Itoa(mass.ID), h.update, form)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	want := "/funerals?week=2026-12-07&deceased=" + id + "&saved=" + strconv.Itoa(mass.ID) + "#z-" + id
	if got := rec.Header().Get("Location"); got != want {
		t.Fatalf("Location = %q, want %q", got, want)
	}
	checkBody(t, getPage(t, h, strings.Split(want, "#")[0]).Body.String(),
		`<p class="funeral-placed" role="status">Zapisano „&#43; Jan Kowalski” – cz 10.12.2026, godz. 18:00. <a href="/?week=2026-12-07&amp;saved=`+strconv.Itoa(mass.ID)+`&amp;from=funerals&amp;back=`+id+`#i-`+strconv.Itoa(mass.ID)+`">Pokaż w tygodniu</a></p>`,
	)

	orders := seedPool(t, h, jan, funeral.Order{OrderedBy: "od rodziny", Amount: 10000, AcceptedOn: "2026-12-01"}, funeral.Order{OrderedBy: "od wnuków", AcceptedOn: "2026-12-01"})
	checkBody(t, getFunerals(t, h, "/funerals?week=2026-12-07&deceased="+id).Body.String(), `<form class="pool-form" method="get" action="/funerals" data-pool>`)
	compose := getFunerals(t, h, "/funerals?week=2026-12-07&deceased="+id+"&order="+strconv.Itoa(orders[0].ID)+"&order="+strconv.Itoa(orders[1].ID)+"&compose=1")
	if compose.Code != http.StatusSeeOther || !strings.HasSuffix(compose.Header().Get("Location"), "&from=funerals&back="+id) {
		t.Errorf("compose: %d %q, want the panel with the way back", compose.Code, compose.Header().Get("Location"))
	}
}

func TestPaymentsWeekLinksReturnToPayments(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 11, 10, 10, 0, 0, 0, intentions.TimeZone))
	seedPaymentsWeek(t, h.db)

	page := getPayments(t, h, "/payments?week=2026-11-09").Body.String()
	checkBody(t, page,
		`<a class="payments-period-link" href="/?week=2026-11-09&amp;from=payments">Otwórz ten tydzień →</a>`,
		`<a class="stat-link" href="/?week=2026-11-09&amp;unpaid=1&amp;from=payments#i-2"`,
	)

	week := getWeek(t, h, "/?week=2026-11-09&unpaid=1&from=payments").Body.String()
	checkBody(t, week,
		`<a class="button button-primary button-return" href="/payments?week=2026-11-09" title="Wróć do wpłat">`,
		`class="intention is-unpaid`,
	)
	if strings.Contains(getWeek(t, h, "/?week=2026-11-09&unpaid=1").Body.String(), "Wróć do wpłat") {
		t.Error("the „bez kwoty” pill of the week shows a way back to payments it did not come from")
	}
}

func TestNoticesActionsReturnToNotices(t *testing.T) {
	h := newTestHandler(t, noticesNow)
	seedSeries(t, h.db, "+ Stefan Nowicki", "2026-11-26 07:00", 13, 150000)

	dialog := getWeek(t, h, "/?week=2026-12-07&notices=1").Body.String()
	checkBody(t, dialog,
		`<a class="button button-primary" href="/?day=2026-12-09&amp;new=1&amp;time=07%3A00&amp;week=2026-12-07&amp;series=1&amp;from=notices">Dodaj 14/30</a>`,
		`<a class="button" href="/series?week=2026-12-07&amp;series=1&amp;from=notices">Pokaż serię</a>`,
	)

	panel := getWeek(t, h, "/?day=2026-12-09&new=1&time=07%3A00&week=2026-12-07&series=1&from=notices").Body.String()
	checkBody(t, panel,
		`<p>Z powiadomień – po zapisaniu wrócisz do powiadomień.</p>`,
		`<input type="hidden" name="from" value="notices">`,
		`<a class="panel-close" href="/?week=2026-12-07&amp;notices=1"`,
	)

	rec := postIntention(t, h, url.Values{"week": {"2026-12-07"}, "day": {"2026-12-09"}, "time": {"07:00"}, "content": {"+ Stefan Nowicki"}, "series": {"1"}, "from": {"notices"}})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if got, want := rec.Header().Get("Location"), "/?week=2026-12-07&notices=1&saved=14"; got != want {
		t.Fatalf("Location = %q, want %q", got, want)
	}
	back := getWeek(t, h, "/?week=2026-12-07&notices=1&saved=14").Body.String()
	checkBody(t, back,
		`<div class="dialog dialog-notices"`,
		`<p class="funeral-placed" role="status">Zapisano „&#43; Stefan Nowicki” – śr 9.12.2026, godz. 7:00. <a href="/?week=2026-12-07&amp;saved=14&amp;from=notices#i-14">Pokaż w tygodniu</a></p>`,
	)
	checkBody(t, getWeek(t, h, "/?week=2026-12-07&saved=14&from=notices").Body.String(),
		`<a class="button button-primary button-return" href="/?week=2026-12-07&amp;notices=1" title="Wróć do powiadomień">`,
	)

	series := getSeries(t, h, "/series?week=2026-12-07&series=1&from=notices").Body.String()
	checkBody(t, series,
		`<a class="button" href="/?week=2026-12-07">← Wróć do tygodnia</a>`,
		`<a class="button button-primary button-return" href="/?week=2026-12-07&amp;notices=1" title="Wróć do powiadomień" data-close>`,
		`<a class="segmented-item" href="/series?week=2026-12-07&amp;tab=done&amp;from=notices">`,
		`<a class="series-summary" href="/series?week=2026-12-07&amp;from=notices" aria-expanded="true">`,
	)
	if strings.Count(series, "data-close") != 1 {
		t.Errorf("%d elements with data-close, want only the way back to the notices", strings.Count(series, "data-close"))
	}
}

func TestFuneralSeriesLinkReturnsToTheList(t *testing.T) {
	h := newTestHandler(t, funeralNow)
	jan := seedDeceased(t, h, "Jan Kowalski", "2026-11-28", "", funeralNow)
	id := strconv.Itoa(jan.ID)
	seedSeries(t, h.db, "+ Jan Kowalski", "2026-12-01 18:00", 3, 150000)
	if err := h.db.Model(&intentions.Intention{}).Where("series_id = ?", 1).Update("deceased_id", jan.ID).Error; err != nil {
		t.Fatal(err)
	}

	list := getFunerals(t, h, "/funerals?week=2026-12-07&deceased="+id).Body.String()
	checkBody(t, list, `<a class="link-action" href="/series?week=2026-12-07&amp;series=1&amp;from=funerals&amp;back=`+id+`#s-1">Pokaż serię</a>`)

	series := getSeries(t, h, "/series?week=2026-12-07&series=1&from=funerals&back="+id).Body.String()
	checkBody(t, series,
		`<a class="button button-primary button-return" href="/funerals?week=2026-12-07&amp;deceased=`+id+`#z-`+id+`" title="Wróć do listy „Po pogrzebie”" data-close>`,
		`<li class="series-row is-open" id="s-1">`,
	)

	stop := getSeries(t, h, "/series?week=2026-12-07&series=1&stop=1&from=funerals&back="+id).Body.String()
	checkBody(t, stop, `<a class="button" href="/series?week=2026-12-07&amp;series=1&amp;from=funerals&amp;back=`+id+`" data-close autofocus>Anuluj</a>`)
	if strings.Count(stop, "data-close") != 1 {
		t.Errorf("stop dialog: %d elements with data-close, want just „Anuluj”", strings.Count(stop, "data-close"))
	}

	if strings.Contains(getSeries(t, h, "/series?week=2026-12-07&series=1").Body.String(), "button-return") {
		t.Error("the series page shows a way back to a list it was not opened from")
	}
}
