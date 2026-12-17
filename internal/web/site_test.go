package web

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"gorm.io/gorm"

	"go-parafia/internal/calendar"
	"go-parafia/internal/intentions"
	"go-parafia/internal/settings"
	"go-parafia/internal/website"
)

var siteNow = time.Date(2026, 12, 17, 12, 0, 0, 0, intentions.TimeZone)

const siteWeek = "2026-12-21"

type fakeSite struct {
	mu     sync.Mutex
	weeks  map[int]*website.Week
	nextID int
	server *httptest.Server
}

func newFakeSite(t *testing.T) *fakeSite {
	t.Helper()

	s := &fakeSite{weeks: map[int]*website.Week{}, nextID: 1}
	s.server = httptest.NewServer(http.HandlerFunc(s.serve))
	t.Cleanup(s.server.Close)

	return s
}

func (s *fakeSite) serve(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()

	answer := func(status int, body any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(body)
	}
	problem := func(status int, code, message string) {
		answer(status, map[string]any{"code": code, "message": message, "data": map[string]int{"status": status}})
	}

	if login, pass, ok := r.BasicAuth(); !ok || login != "kancelaria" || strings.ReplaceAll(pass, " ", "") != "hasloaplikacji" {
		problem(http.StatusUnauthorized, "pim_forbidden", "Brak dostępu.")
		return
	}

	path := strings.TrimPrefix(r.URL.Path, "/wp-json/parish/v1")
	switch {
	case r.Method == http.MethodGet && path == "/weeks":
		date := r.URL.Query().Get("date")
		found := []website.Week{}
		for _, week := range s.weeks {
			if week.Start <= date && date <= week.End {
				found = append(found, *week)
			}
		}
		answer(http.StatusOK, found)
	case r.Method == http.MethodPost && path == "/weeks":
		var req struct {
			Start  string        `json:"start"`
			End    string        `json:"end"`
			Status string        `json:"status"`
			Days   []website.Day `json:"days"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		for _, week := range s.weeks {
			if week.Start <= req.End && req.Start <= week.End {
				problem(http.StatusConflict, "pim_conflict", "Tydzień nakłada się na inny tydzień.")
				return
			}
		}
		week := &website.Week{ID: s.nextID, Start: req.Start, End: req.End, Status: req.Status, Version: 1, UpdatedAt: "2026-12-17T21:40:00", Days: req.Days}
		s.weeks[week.ID] = week
		s.nextID++
		answer(http.StatusCreated, week)
	case r.Method == http.MethodPut && strings.HasPrefix(path, "/weeks/"):
		id, _ := strconv.Atoi(strings.TrimPrefix(path, "/weeks/"))
		week, ok := s.weeks[id]
		if !ok {
			problem(http.StatusNotFound, "pim_not_found", "Nie ma takiego tygodnia.")
			return
		}
		var req struct {
			Version int           `json:"version"`
			Status  string        `json:"status"`
			Days    []website.Day `json:"days"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.Version != week.Version {
			problem(http.StatusConflict, "pim_conflict", fmt.Sprintf("Ktoś zmienił ten tydzień w międzyczasie (aktualna wersja: %d).", week.Version))
			return
		}
		week.Version++
		week.Status = req.Status
		week.Days = req.Days
		answer(http.StatusOK, week)
	default:
		problem(http.StatusNotFound, "rest_no_route", "Nie znaleziono trasy.")
	}
}

func (s *fakeSite) week(t *testing.T, id int) website.Week {
	t.Helper()

	s.mu.Lock()
	defer s.mu.Unlock()
	week, ok := s.weeks[id]
	if !ok {
		t.Fatalf("no week %d on the website", id)
	}

	return *week
}

func (s *fakeSite) put(week website.Week) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.weeks[week.ID] = &week
	s.nextID = max(s.nextID, week.ID+1)
}

func connectSite(t *testing.T, h *handler, s *fakeSite, password string) {
	t.Helper()

	err := website.SaveConfig(h.siteConfigPath(), website.Config{Host: s.server.URL, Login: "kancelaria", Password: password})
	if err != nil {
		t.Fatal(err)
	}
	h.siteHTTP = s.server.Client()
}

func seedSiteIntention(t *testing.T, db *gorm.DB, massAt, content string, change func(*intentions.Intention)) {
	t.Helper()

	intention := newIntention(t, 0, massAt, false, content)
	if change != nil {
		change(&intention)
	}
	err := db.Create(&intention).Error
	if err != nil {
		t.Fatalf("creating intention: %v", err)
	}
}

func seedSiteWeek(t *testing.T, h *handler) {
	t.Helper()

	seedSiteIntention(t, h.db, "2026-12-21 07:00", "Jan Kowalski", func(i *intentions.Intention) {
		i.IsDeceased = true
		i.OrderedBy = "od żony"
		i.Amount = 15000
	})
	seedSiteIntention(t, h.db, "2026-12-21 07:00", "O zdrowie dla Anny", func(i *intentions.Intention) { i.IsOutsideParish = true })
	seedSiteIntention(t, h.db, "2026-12-22 18:00", "Intencja ukryta", func(i *intentions.Intention) { i.IsHidden = true })
	seedSiteIntention(t, h.db, "2026-12-23 18:00", "-", func(i *intentions.Intention) { i.IsPlaceholder = true })
	seedSiteIntention(t, h.db, "2026-12-24 18:00", "Maria Nowak", func(i *intentions.Intention) {
		i.IsGregorian = true
		i.IsDeceased = true
	})
	seedSiteIntention(t, h.db, "2026-12-27 10:00", "Za parafian", nil)
	err := calendar.SaveFeast(h.db, "2026-12-25", "Narodzenie Pańskie")
	if err != nil {
		t.Fatal(err)
	}
}

func siteStart(t *testing.T) time.Time {
	t.Helper()

	start, err := time.ParseInLocation(intentions.DateLayout, siteWeek, intentions.TimeZone)
	if err != nil {
		t.Fatal(err)
	}

	return start
}

func TestSitePayloadMatchesThePrintout(t *testing.T) {
	h := newTestHandler(t, siteNow)
	seedSiteWeek(t, h)

	p, err := h.sitePayload(siteStart(t))
	if err != nil {
		t.Fatal(err)
	}

	if len(p.days) != 7 || p.days[0].Date != "2026-12-21" || p.days[6].Date != "2026-12-27" {
		t.Fatalf("days = %+v, want Monday to Sunday", p.days)
	}
	want := []website.Mass{{Time: "07:00", Intentions: []website.Intention{
		{Text: "+ Jan Kowalski – od żony", Type: website.TypeDeceased},
		{Text: "O zdrowie dla Anny", Type: website.TypeRegular, OutsideParish: true},
	}}}
	if !website.Same([]website.Day{{Date: "2026-12-21", Masses: p.days[0].Masses}}, []website.Day{{Date: "2026-12-21", Masses: want}}) {
		t.Errorf("Monday = %+v, want %+v", p.days[0].Masses, want)
	}
	if len(p.days[1].Masses) != 0 || len(p.days[2].Masses) != 0 {
		t.Errorf("hidden intentions and empty Masses must stay home: %+v %+v", p.days[1], p.days[2])
	}
	if got := p.days[3].Masses; len(got) != 1 || got[0].Time != "18:00" || got[0].Intentions[0].Text != "+ Maria Nowak (greg.)" || got[0].Intentions[0].Type != website.TypeGregorian {
		t.Errorf("Christmas Eve = %+v, want a gregorian Mass", got)
	}
	if p.days[4].Feast != "Narodzenie Pańskie" {
		t.Errorf("feast = %q", p.days[4].Feast)
	}
	if got := p.days[6].Masses; len(got) != 1 || got[0].Intentions[0].Text != "Za parafian" || got[0].Intentions[0].Type != website.TypeRegular {
		t.Errorf("Sunday = %+v", got)
	}
	if p.masses != 3 || p.intentions != 4 || p.summary() != "4 intencje w 3 Mszach" {
		t.Errorf("counts = %d Masses, %d intentions, %q", p.masses, p.intentions, p.summary())
	}

	data, err := json.Marshal(p.days)
	if err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{"150", "amount", "ordered", "ukryta", "null"} {
		if strings.Contains(strings.ToLower(string(data)), private) {
			t.Errorf("payload contains %q: %s", private, data)
		}
	}
}

func TestSiteButtonStates(t *testing.T) {
	start := siteStart(t)
	p := sitePayload{fingerprint: "abc", intentions: 2, masses: 1}
	sentAt := time.Date(2026, 12, 16, 20, 15, 0, 0, intentions.TimeZone)

	tests := []struct {
		name  string
		ready bool
		sent  website.Sent
		found bool
		p     sitePayload
		start time.Time
		state string
		title string
	}{
		{name: "no settings", p: p, start: start, state: siteOff, title: "Ustawieniach"},
		{name: "not sent", ready: true, p: p, start: start, state: siteTodo, title: "nie wysłano"},
		{name: "sent", ready: true, sent: website.Sent{Fingerprint: "abc", SentAt: sentAt}, found: true, p: p, start: start, state: siteSent, title: "16.12, 20:15"},
		{name: "changed after sending", ready: true, sent: website.Sent{Fingerprint: "old"}, found: true, p: p, start: start, state: siteTodo, title: "zmieniono"},
		{name: "nothing to send", ready: true, p: sitePayload{fingerprint: "x"}, start: start, state: siteIdle, title: "nie ma intencji"},
		{name: "this week", ready: true, p: p, start: intentions.WeekStart(siteNow), state: siteTodo},
		{name: "past week", ready: true, p: p, start: start.AddDate(0, 0, -14), state: siteIdle, title: "nie wysłano"},
	}

	for _, tt := range tests {
		got := newSiteButton(tt.ready, tt.sent, tt.found, tt.p, tt.start, siteNow)
		if got.State != tt.state || !strings.Contains(got.Title, tt.title) {
			t.Errorf("%s: button = %+v, want state %q and %q in the title", tt.name, got, tt.state, tt.title)
		}
	}
}

func TestWebsiteNoticeForNextWeek(t *testing.T) {
	h := newTestHandler(t, siteNow)
	seedSiteWeek(t, h)

	if n := h.websiteNotice(settings.Setting{}); n != nil {
		t.Errorf("notice without website settings = %+v", n)
	}

	s := newFakeSite(t)
	connectSite(t, h, s, "haslo aplikacji")
	n := h.websiteNotice(settings.Setting{})
	if n == nil || n.Kind != noticeWebsite || !strings.Contains(n.Text, "21 – 27 grudnia 2026") || n.Actions[0].URL != "/?week=2026-12-21&site=1" {
		t.Fatalf("notice = %+v", n)
	}
	if n := h.websiteNotice(settings.Setting{WebsiteNoticeOff: true}); n != nil {
		t.Errorf("a switched off notice = %+v", n)
	}

	p, err := h.sitePayload(siteStart(t))
	if err != nil {
		t.Fatal(err)
	}
	err = website.SaveSent(h.db, website.Sent{Week: siteWeek, SiteID: 1, Version: 1, Status: website.StatusPublished, Fingerprint: p.fingerprint, SentAt: siteNow})
	if err != nil {
		t.Fatal(err)
	}
	if n := h.websiteNotice(settings.Setting{}); n != nil {
		t.Errorf("notice after sending = %+v", n)
	}

	seedSiteIntention(t, h.db, "2026-12-26 08:00", "Dziękczynna", nil)
	n = h.websiteNotice(settings.Setting{})
	if n == nil || !strings.Contains(n.Text, "zmieniono intencje") {
		t.Errorf("notice after a change = %+v", n)
	}
	if list := h.notices(siteWeek); len(list) == 0 || list[len(list)-1].Kind != noticeWebsite {
		t.Errorf("notices = %+v, want the website notice", list)
	}
}

func postSite(t *testing.T, h *handler, form url.Values) *httptest.ResponseRecorder {
	t.Helper()

	return postForm(t, h.sendToSite, "/website/send", form)
}

func TestSendWeekToWebsite(t *testing.T) {
	h := newTestHandler(t, siteNow)
	seedSiteWeek(t, h)
	s := newFakeSite(t)
	connectSite(t, h, s, "haslo aplikacji")

	checkBody(t, getWeek(t, h, "/?week="+siteWeek).Body.String(), "site-button is-todo", `name="site" value="1"`)

	rec := getWeek(t, h, "/?week="+siteWeek+"&site=1")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	checkBody(t, rec.Body.String(),
		"Tego tygodnia nie ma jeszcze na stronie parafii.",
		"Do wysłania: 4 intencje w 3 Mszach",
		`name="site" value="confirm"`, `name="id" value="0"`,
		`name="publish" value="1" checked`, "Wyślij…",
	)

	rec = getWeek(t, h, "/?week="+siteWeek+"&site=confirm&id=0&version=0&publish=1")
	checkBody(t, rec.Body.String(), "Wysłać tydzień na stronę parafii?", `action="/website/send"`, "Tak, wyślij", "od razu widoczny")

	rec = postSite(t, h, url.Values{"week": {siteWeek}, "id": {"0"}, "version": {"0"}, "publish": {"1"}})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/?week="+siteWeek+"&site=done" {
		t.Fatalf("send = %d %q, body %s", rec.Code, rec.Header().Get("Location"), rec.Body.String())
	}
	week := s.week(t, 1)
	if week.Start != siteWeek || week.End != "2026-12-27" || week.Status != website.StatusPublished || len(week.Days) != 7 {
		t.Fatalf("website week = %+v", week)
	}

	checkBody(t, getWeek(t, h, "/?week="+siteWeek).Body.String(), "site-button is-sent", "site-badge")
	checkBody(t, getWeek(t, h, "/?week="+siteWeek+"&site=done").Body.String(), "Wysłano na stronę parafii", "Tydzień jest opublikowany na stronie parafii (wersja 1).")

	rec = getWeek(t, h, "/?week="+siteWeek+"&site=1")
	checkBody(t, rec.Body.String(), "Ten tydzień jest już na stronie: <strong>opublikowany</strong>, zapisany 17.12.2026, 21:40 (wersja 1).",
		"Na stronie są te same intencje co w programie.", "Nadpisz…", `name="id" value="1"`, `name="version" value="1"`)

	seedSiteIntention(t, h.db, "2026-12-26 08:00", "Dziękczynna", nil)
	checkBody(t, getWeek(t, h, "/?week="+siteWeek).Body.String(), "site-button is-todo", "zmieniono po wysłaniu")
	checkBody(t, getWeek(t, h, "/?week="+siteWeek+"&site=1").Body.String(), "Na stronie są inne intencje niż w programie.")
	checkBody(t, getWeek(t, h, "/?week="+siteWeek+"&site=confirm&id=1&version=1").Body.String(), "Nadpisać tydzień na stronie parafii?", "Tak, nadpisz", "jako szkic", "zostaną zastąpione")

	rec = postSite(t, h, url.Values{"week": {siteWeek}, "id": {"1"}, "version": {"1"}})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("overwrite = %d, body %s", rec.Code, rec.Body.String())
	}
	week = s.week(t, 1)
	if week.Version != 2 || week.Status != website.StatusDraft || week.Days[5].Masses[0].Intentions[0].Text != "Dziękczynna" {
		t.Errorf("website week after overwrite = %+v", week)
	}
	checkBody(t, getWeek(t, h, "/?week="+siteWeek+"&site=done").Body.String(), "jako szkic (wersja 2)")
	checkBody(t, getWeek(t, h, "/?week="+siteWeek).Body.String(), "site-button is-sent")

	rec = postSite(t, h, url.Values{"week": {siteWeek}, "id": {"1"}, "version": {"1"}, "publish": {"1"}})
	if rec.Code != http.StatusConflict {
		t.Fatalf("a stale version = %d, want 409", rec.Code)
	}
	checkBody(t, rec.Body.String(), "Ktoś zmienił ten tydzień w międzyczasie (aktualna wersja: 2).", "Sprawdź ponownie")
}

func TestSiteCheckFollowsTheWebsite(t *testing.T) {
	h := newTestHandler(t, siteNow)
	seedSiteWeek(t, h)
	s := newFakeSite(t)
	connectSite(t, h, s, "haslo aplikacji")

	p, err := h.sitePayload(siteStart(t))
	if err != nil {
		t.Fatal(err)
	}

	s.put(website.Week{ID: 7, Start: siteWeek, End: "2026-12-27", Status: website.StatusPublished, Version: 3, UpdatedAt: "2026-12-17T08:00:00", Days: p.days})
	checkBody(t, getWeek(t, h, "/?week="+siteWeek+"&site=1").Body.String(), "Na stronie są te same intencje co w programie.")
	sent, found, err := website.FindSent(h.db, siteWeek)
	if err != nil || !found || sent.SiteID != 7 || sent.Version != 3 || sent.Fingerprint != p.fingerprint {
		t.Fatalf("a week sent by another computer must be remembered: %+v, %v, %v", sent, found, err)
	}
	checkBody(t, getWeek(t, h, "/?week="+siteWeek).Body.String(), "site-button is-sent", "Wysłano na stronę parafii dziś, 8:00")

	s.put(website.Week{ID: 7, Start: siteWeek, End: "2026-12-27", Status: website.StatusPublished, Version: 4, Days: []website.Day{{Date: siteWeek, Masses: []website.Mass{}}}})
	checkBody(t, getWeek(t, h, "/?week="+siteWeek+"&site=1").Body.String(), "Na stronie są inne intencje niż w programie.")
	if _, found, _ := website.FindSent(h.db, siteWeek); found {
		t.Error("a week changed by someone else must not stay marked as sent")
	}
	checkBody(t, getWeek(t, h, "/?week="+siteWeek).Body.String(), "site-button is-todo")
}

func TestSiteCheckFindsAnOverlappingWeek(t *testing.T) {
	h := newTestHandler(t, siteNow)
	seedSiteWeek(t, h)
	s := newFakeSite(t)
	connectSite(t, h, s, "haslo aplikacji")
	s.put(website.Week{ID: 3, Start: "2026-12-20", End: "2026-12-26", Status: website.StatusPublished, Version: 1})

	body := getWeek(t, h, "/?week="+siteWeek+"&site=1").Body.String()
	checkBody(t, body, "Na stronie jest tydzień 20 – 26 grudnia 2026", "od poniedziałku do niedzieli")
	if strings.Contains(body, "Wyślij…") || strings.Contains(body, "Nadpisz…") {
		t.Error("an overlapping week must not offer sending")
	}

	rec := postSite(t, h, url.Values{"week": {siteWeek}, "publish": {"1"}})
	if rec.Code != http.StatusConflict {
		t.Fatalf("send over an overlapping week = %d, want 409", rec.Code)
	}
	checkBody(t, rec.Body.String(), "nakłada się")
}

func TestSiteDialogProblems(t *testing.T) {
	h := newTestHandler(t, siteNow)
	seedSiteWeek(t, h)

	checkBody(t, getWeek(t, h, "/?week="+siteWeek).Body.String(), "site-button is-off")
	body := getWeek(t, h, "/?week="+siteWeek+"&site=1").Body.String()
	checkBody(t, body, "Przejdź do ustawień", `href="/settings?week=2026-12-21#strona"`)
	rec := postSite(t, h, url.Values{"week": {siteWeek}, "publish": {"1"}})
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "Przejdź do ustawień") {
		t.Errorf("send without settings = %d", rec.Code)
	}

	s := newFakeSite(t)
	connectSite(t, h, s, "złe hasło")
	checkBody(t, getWeek(t, h, "/?week="+siteWeek+"&site=1").Body.String(), "nie przyjęła loginu albo hasła aplikacji", "Sprawdź ponownie")

	if rec := getWeek(t, h, "/?week="+siteWeek+"&site=send"); rec.Code != http.StatusBadRequest {
		t.Errorf("unknown step = %d, want 400", rec.Code)
	}

	connectSite(t, h, s, "haslo aplikacji")
	empty := "2027-01-04"
	rec = postSite(t, h, url.Values{"week": {empty}, "publish": {"1"}})
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "nie ma intencji do wysłania") {
		t.Errorf("an empty week = %d", rec.Code)
	}
	for _, form := range []url.Values{
		{"week": {siteWeek}, "id": {"x"}},
		{"week": {siteWeek}, "id": {"1"}, "version": {"0"}},
		{"week": {"zły"}},
	} {
		if rec := postSite(t, h, form); rec.Code != http.StatusBadRequest {
			t.Errorf("form %v = %d, want 400", form, rec.Code)
		}
	}
}

func TestSiteSettings(t *testing.T) {
	h := newTestHandler(t, siteNow)
	path := h.siteConfigPath()

	body := getSettings(t, h, "/settings?week="+siteWeek).Body.String()
	checkBody(t, body, `<li><a href="#strona">Strona parafii</a></li>`, `action="/settings/website"`, `name="site_host" value=""`, `name="notice_website" checked`)
	if strings.Contains(body, "Usuń dane połączenia") {
		t.Error("nothing to remove yet")
	}

	rec := postForm(t, h.saveSiteSettings, "/settings/website", url.Values{"week": {siteWeek}, "site_host": {" www.parafia.pl "}, "site_login": {"kancelaria"}, "site_password": {" abcd efgh\tijkl\nmnop "}, "action": {"save"}})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/settings?site=saved&week=2026-12-21#strona" {
		t.Fatalf("save = %d %q", rec.Code, rec.Header().Get("Location"))
	}
	cfg, err := website.LoadConfig(path)
	if err != nil || cfg != (website.Config{Host: "www.parafia.pl", Login: "kancelaria", Password: "abcdefghijklmnop"}) {
		t.Fatalf("config = %+v, %v", cfg, err)
	}

	body = getSettings(t, h, "/settings?site=saved&week="+siteWeek).Body.String()
	checkBody(t, body, "Zapisano dane połączenia ze stroną parafii.", `value="www.parafia.pl"`, `value="kancelaria"`, "zapisane – wpisz nowe", "Usuń dane połączenia")
	if strings.Contains(body, "abcdefghijklmnop") || strings.Contains(body, "abcd efgh") {
		t.Error("the password must never go back to the page")
	}

	rec = postForm(t, h.saveSiteSettings, "/settings/website", url.Values{"site_host": {"www.parafia.pl"}, "site_login": {"proboszcz"}, "site_password": {""}, "action": {"save"}})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("save without a new password = %d", rec.Code)
	}
	if cfg, _ := website.LoadConfig(path); cfg.Password != "abcdefghijklmnop" || cfg.Login != "proboszcz" {
		t.Errorf("an empty password field must keep the saved one: %+v", cfg)
	}

	rec = postForm(t, h.saveSiteSettings, "/settings/website", url.Values{"site_host": {"http://www.parafia.pl"}, "site_login": {""}, "action": {"save"}})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("invalid = %d", rec.Code)
	}
	checkBody(t, rec.Body.String(), "https://", "Wpisz login", `value="http://www.parafia.pl"`)
	if cfg, _ := website.LoadConfig(path); cfg.Host != "www.parafia.pl" {
		t.Errorf("invalid data must not be saved: %+v", cfg)
	}

	s := newFakeSite(t)
	h.siteHTTP = s.server.Client()
	rec = postForm(t, h.saveSiteSettings, "/settings/website", url.Values{"site_host": {s.server.URL}, "site_login": {"kancelaria"}, "site_password": {"złe"}, "action": {"test"}})
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("test with a wrong password = %d", rec.Code)
	}
	checkBody(t, rec.Body.String(), "nie przyjęła loginu albo hasła aplikacji")

	rec = postForm(t, h.saveSiteSettings, "/settings/website", url.Values{"site_host": {s.server.URL}, "site_login": {"kancelaria"}, "site_password": {"haslo aplikacji"}, "action": {"test"}})
	if rec.Code != http.StatusSeeOther || !strings.Contains(rec.Header().Get("Location"), "site=ok") {
		t.Fatalf("test = %d %q, body %s", rec.Code, rec.Header().Get("Location"), rec.Body.String())
	}
	checkBody(t, getSettings(t, h, "/settings?site=ok").Body.String(), "Połączenie działa")

	rec = postForm(t, h.saveSiteSettings, "/settings/website", url.Values{"action": {"forget"}})
	if rec.Code != http.StatusSeeOther || !strings.Contains(rec.Header().Get("Location"), "site=forgotten") {
		t.Fatalf("forget = %d", rec.Code)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("forget must remove %s: %v", filepath.Base(path), err)
	}
}

func TestWebsiteNoticeSetting(t *testing.T) {
	h := newTestHandler(t, siteNow)

	form := url.Values{"parish_name": {"Parafia"}, "notices": {"1"}, "notice_gregorian": {"on"}, "gregorian_days": {"7"}, "notice_export": {"on"}, "export_days": {"30"}}
	rec := postSettings(t, h, form)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("save = %d, body %s", rec.Code, rec.Body.String())
	}
	setting, err := settings.Load(h.db)
	if err != nil || !setting.WebsiteNoticeOff {
		t.Fatalf("unchecked website notice must be off: %+v, %v", setting, err)
	}
	checkBody(t, getSettings(t, h, "/settings").Body.String(), `<input type="checkbox" name="notice_website"> `)

	form.Set("notice_website", "on")
	postSettings(t, h, form)
	if setting, _ := settings.Load(h.db); setting.WebsiteNoticeOff {
		t.Error("checked website notice must be on")
	}
}
