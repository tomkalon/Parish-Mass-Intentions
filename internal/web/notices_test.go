package web

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"go-parafia/internal/backup"
	"go-parafia/internal/gregorian"
	"go-parafia/internal/intentions"
	"go-parafia/internal/settings"
)

var noticesNow = time.Date(2026, 12, 4, 10, 0, 0, 0, intentions.TimeZone)

func activeSeries(t *testing.T, h *handler) []gregorian.Summary {
	t.Helper()

	series, err := gregorian.Active(h.db, h.now())
	if err != nil {
		t.Fatal(err)
	}

	return series
}

func TestGregorianNoticeBeforeTheLastPlannedMass(t *testing.T) {
	h := newTestHandler(t, noticesNow)
	seedSeries(t, h.db, "+ Stefan Nowicki", "2026-11-26 07:00", 13, 150000)
	series := activeSeries(t, h)

	list := gregorianNotices(series, startOfDay(noticesNow), 7, "2026-12-07")
	if len(list) != 1 {
		t.Fatalf("notices = %d, want 1 for a series ending on 8.12", len(list))
	}
	n := list[0]
	if n.Urgent || n.Kind != noticeGregorian {
		t.Errorf("notice = %+v, want a gregorian warning that is not urgent", n)
	}
	if want := "+ Stefan Nowicki – zapisane Msze kończą się we wtorek 8.12"; n.Title != want {
		t.Errorf("Title = %q, want %q", n.Title, want)
	}
	if len(n.Actions) != 2 || n.Actions[0].Label != "Dodaj 14/30" || !strings.Contains(n.Actions[0].URL, "&series=") || n.Actions[1].Label != "Pokaż serię" {
		t.Errorf("actions = %+v, want „Dodaj 14/30” with the series and „Pokaż serię”", n.Actions)
	}

	if got := gregorianNotices(series, startOfDay(noticesNow), 3, "2026-12-07"); len(got) != 0 {
		t.Errorf("notices with 3 days ahead = %+v, want none (the last Mass is in 4 days)", got)
	}
}

func TestGregorianNoticeWhenTheSeriesHasRunOut(t *testing.T) {
	h := newTestHandler(t, noticesNow)
	seedSeries(t, h.db, "+ Anna Lis", "2026-11-20 18:00", 10, 0)

	list := gregorianNotices(activeSeries(t, h), startOfDay(noticesNow), 7, "2026-12-07")
	if len(list) != 1 || !list[0].Urgent {
		t.Fatalf("notices = %+v, want one urgent notice", list)
	}
	if want := "+ Anna Lis – brak zapisanych Mszy od 30.11"; list[0].Title != want {
		t.Errorf("Title = %q, want %q", list[0].Title, want)
	}
}

func TestGregorianNoticeSkipsFullSeries(t *testing.T) {
	h := newTestHandler(t, noticesNow)
	seedSeries(t, h.db, "+ Jan Pełny", "2026-11-20 18:00", 30, 0)

	if list := gregorianNotices(activeSeries(t, h), startOfDay(noticesNow), 60, "2026-12-07"); len(list) != 0 {
		t.Errorf("notices = %+v, want none for a series with all 30 Masses", list)
	}
}

func TestExportNotice(t *testing.T) {
	if n := exportNotice(backup.State{}, noticesNow, 30); n == nil || !strings.Contains(n.Text, "Nie zapisano jeszcze kopii") {
		t.Errorf("never exported: %+v, want a reminder", n)
	}
	if n := exportNotice(backup.State{LastExport: noticesNow.AddDate(0, 0, -10)}, noticesNow, 30); n != nil {
		t.Errorf("exported 10 days ago: %+v, want no reminder", n)
	}
	n := exportNotice(backup.State{LastExport: noticesNow.AddDate(0, 0, -31)}, noticesNow, 30)
	if n == nil || !strings.Contains(n.Text, "(31 dni temu)") {
		t.Errorf("exported 31 days ago: %+v, want a reminder that says 31 days", n)
	}
	if n.Actions[0].URL != "/settings/export" || !n.Actions[0].Post {
		t.Errorf("action = %+v, want a form posted to /settings/export", n.Actions[0])
	}
}

func TestRailShowsNoticeCount(t *testing.T) {
	h := newTestHandler(t, noticesNow)
	seedSeries(t, h.db, "+ Stefan Nowicki", "2026-11-26 07:00", 13, 150000)

	for name, body := range map[string]string{
		"week":     getWeek(t, h, "/?week=2026-12-07").Body.String(),
		"settings": getSettings(t, h, "/settings?week=2026-12-07").Body.String(),
		"search":   getSearch(t, h, "/search?week=2026-12-07"),
	} {
		checkBody(t, body,
			`<a class="rail-link rail-notices" href="/?week=2026-12-07&amp;notices=1" title="Powiadomienia: 2">`,
			`<span class="count-badge" aria-hidden="true">2</span>`,
		)
		if t.Failed() {
			t.Fatalf("%s page has no notice count", name)
		}
	}
}

func TestNoticesDialog(t *testing.T) {
	h := newTestHandler(t, noticesNow)
	seedSeries(t, h.db, "+ Stefan Nowicki", "2026-11-26 07:00", 13, 150000)

	body := getWeek(t, h, "/?week=2026-12-07&notices=1").Body.String()

	checkBody(t, body,
		`<div class="dialog dialog-notices" role="dialog" aria-modal="true" aria-labelledby="notices-title">`,
		`<a class="rail-link rail-notices is-active"`,
		`<section class="notice-card is-gregorian">`,
		`&#43; Stefan Nowicki – zapisane Msze kończą się we wtorek 8.12`,
		`>Dodaj 14/30</a>`,
		`<section class="notice-card is-export">`,
		`<form method="post" action="/settings/export">
							<input type="hidden" name="week" value="2026-12-07">`,
		`<a href="/settings?week=2026-12-07#powiadomienia">Ustawienia powiadomień</a>`,
		`<header class="topbar" inert>`,
	)
}

func TestNoticesDialogWhenAllIsWell(t *testing.T) {
	h := newTestHandler(t, noticesNow)
	err := settings.SaveNotices(h.db, settings.Setting{ExportReminderOff: true})
	if err != nil {
		t.Fatal(err)
	}

	body := getWeek(t, h, "/?week=2026-12-07&notices=1").Body.String()

	checkBody(t, body, `<p class="notices-empty">Brak powiadomień – wszystko w porządku.</p>`, `title="Powiadomienia – brak">`)
	if strings.Contains(body, `rail-notices is-active" href="/?week=2026-12-07&amp;notices=1" title="Powiadomienia – brak">
			<span class="rail-icon"><svg width="22" height="22" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true" focusable="false"><path d="M6 16v-5a6 6 0 1 1 12 0v5l1.5 2h-15z M10 20.5a2 2 0 0 0 4 0"/></svg>
			<span class="count-badge`) {
		t.Error("the bell shows a count without notices")
	}
}

func TestUrgentNoticeMakesTheBadgeRed(t *testing.T) {
	h := newTestHandler(t, noticesNow)
	seedSeries(t, h.db, "+ Anna Lis", "2026-11-20 18:00", 10, 0)

	checkBody(t, getWeek(t, h, "/?week=2026-12-07").Body.String(), `<span class="count-badge is-urgent" aria-hidden="true">2</span>`)
}

func TestSettingsSaveNotices(t *testing.T) {
	h := newTestHandler(t, noticesNow)

	rec := postSettings(t, h, url.Values{
		"parish_name":    {"Parafia św. Jana"},
		"notices":        {"1"},
		"notice_export":  {"on"},
		"gregorian_days": {"10"},
		"export_days":    {"14"},
	})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusSeeOther)
	}

	setting, err := settings.Load(h.db)
	if err != nil {
		t.Fatal(err)
	}
	if !setting.GregorianNoticeOff || setting.ExportReminderOff || setting.GregorianDays() != 10 || setting.ExportDays() != 14 {
		t.Errorf("setting = %+v, want gregorian off (10 days), export on every 14 days", setting)
	}

	body := getSettings(t, h, "/settings").Body.String()
	checkBody(t, body,
		`<li><a href="#powiadomienia">Powiadomienia</a></li>`,
		`<label class="checkbox"><input type="checkbox" name="notice_gregorian"> <span>Kończące się Msze gregoriańskie</span></label>`,
		`<label class="checkbox"><input type="checkbox" name="notice_export" checked> <span>Kopia danych na pendrive</span></label>`,
		`name="gregorian_days" value="10"`,
		`name="export_days" value="14"`,
		`Ostatnia: jeszcze nie było.`,
	)
}

func TestSettingsRejectsWrongNoticeDays(t *testing.T) {
	h := newTestHandler(t, noticesNow)

	rec := postSettings(t, h, url.Values{
		"parish_name":    {"Parafia św. Jana"},
		"notices":        {"1"},
		"gregorian_days": {"0"},
		"export_days":    {"dużo"},
	})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnprocessableEntity)
	}
	checkBody(t, rec.Body.String(),
		`<p class="field-error" id="gregorian_days-error">Wpisz liczbę dni od 1 do 60.</p>`,
		`<p class="field-error" id="export_days-error">Wpisz liczbę dni od 1 do 365.</p>`,
		`name="export_days" value="dużo"`,
	)
}

func TestSettingsWithoutNoticesKeepThem(t *testing.T) {
	h := newTestHandler(t, noticesNow)
	err := settings.SaveNotices(h.db, settings.Setting{ExportReminderOff: true, GregorianNoticeDays: 12})
	if err != nil {
		t.Fatal(err)
	}

	postSettings(t, h, url.Values{"parish_name": {"Parafia św. Jana"}})

	setting, _ := settings.Load(h.db)
	if !setting.ExportReminderOff || setting.GregorianDays() != 12 {
		t.Errorf("setting = %+v, want the notice settings kept when the form has no notice section", setting)
	}
}

func TestExportRemembersTheDate(t *testing.T) {
	h := newTestHandler(t, noticesNow)

	postForm(t, h.exportData, "/settings/export", url.Values{"week": {"2026-12-07"}})

	if h.backups.State().LastExport.IsZero() {
		t.Error("the export date is not remembered")
	}
	if body := getWeek(t, h, "/?week=2026-12-07&notices=1").Body.String(); strings.Contains(body, "notice-card is-export") {
		t.Error("the pendrive reminder stays after an export")
	}
}

func TestStartPageLinksToNotices(t *testing.T) {
	h := newTestHandler(t, noticesNow)

	checkBody(t, getStart(t, h), `<p class="start-notices"><a href="/open?notices=1">1 powiadomienie – zobacz</a></p>`)

	rec := serveRouter(t, h.db, http.MethodGet, "/open?notices=1", nil)
	if got, want := rec.Header().Get("Location"), weekURL(intentions.NextWeekStart(time.Now()))+"&notices=1"; rec.Code != http.StatusSeeOther || got != want {
		t.Errorf("GET /open?notices=1: %d %q, want 303 %q", rec.Code, got, want)
	}
}
