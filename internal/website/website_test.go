package website

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func TestBaseURL(t *testing.T) {
	tests := []struct {
		host string
		want string
		err  error
	}{
		{host: "www.rzezawa.diecezja.tarnow.pl", want: "https://www.rzezawa.diecezja.tarnow.pl/wp-json/parish/v1"},
		{host: "  https://www.parafia.pl/  ", want: "https://www.parafia.pl/wp-json/parish/v1"},
		{host: "https://www.parafia.pl/wp-json/parish/v1/weeks?year=2026", want: "https://www.parafia.pl/wp-json/parish/v1"},
		{host: "parafia.pl/strona", want: "https://parafia.pl/strona/wp-json/parish/v1"},
		{host: "http://127.0.0.1:8081", want: "http://127.0.0.1:8081/wp-json/parish/v1"},
		{host: "http://localhost", want: "http://localhost/wp-json/parish/v1"},
		{host: "http://www.parafia.pl", err: ErrInsecure},
		{host: "ftp://www.parafia.pl", err: ErrInvalidHost},
		{host: "https://login:haslo@www.parafia.pl", err: ErrInvalidHost},
		{host: "https://", err: ErrInvalidHost},
		{host: "   ", err: ErrNoHost},
	}

	for _, tt := range tests {
		got, err := BaseURL(tt.host)
		if !errors.Is(err, tt.err) || got != tt.want {
			t.Errorf("BaseURL(%q) = %q, %v; want %q, %v", tt.host, got, err, tt.want, tt.err)
		}
	}
}

type apiCall struct {
	method string
	path   string
	query  string
	body   string
	login  string
	pass   string
}

func fakeAPI(t *testing.T, status int, answer string) (*Client, *[]apiCall) {
	t.Helper()

	var calls []apiCall
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		login, pass, _ := r.BasicAuth()
		calls = append(calls, apiCall{method: r.Method, path: r.URL.Path, query: r.URL.RawQuery, body: string(body), login: login, pass: pass})
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, answer)
	}))
	t.Cleanup(server.Close)

	client, err := NewClient(Config{Host: server.URL, Login: "kancelaria", Password: "abcd efgh"}, server.Client())
	if err != nil {
		t.Fatal(err)
	}

	return client, &calls
}

func TestWeekAtReturnsTheWeekOrNil(t *testing.T) {
	client, calls := fakeAPI(t, http.StatusOK, `[{"id":13,"start":"2026-12-21","end":"2026-12-27","status":"published","version":4,"updated_at":"2026-12-17T21:40:00","days":[{"date":"2026-12-21","feast":"","masses":[]}]}]`)

	week, err := client.WeekAt(context.Background(), "2026-12-21")
	if err != nil {
		t.Fatal(err)
	}
	if week == nil || week.ID != 13 || week.Version != 4 || week.Status != StatusPublished || len(week.Days) != 1 {
		t.Fatalf("week = %+v", week)
	}
	call := (*calls)[0]
	if call.method != http.MethodGet || call.path != "/wp-json/parish/v1/weeks" || call.query != "date=2026-12-21" {
		t.Errorf("call = %+v, want GET /wp-json/parish/v1/weeks?date=2026-12-21", call)
	}
	if call.login != "kancelaria" || call.pass != "abcd efgh" {
		t.Errorf("basic auth = %q/%q", call.login, call.pass)
	}

	empty, _ := fakeAPI(t, http.StatusOK, `[]`)
	week, err = empty.WeekAt(context.Background(), "2030-01-07")
	if err != nil || week != nil {
		t.Errorf("WeekAt on an empty website = %+v, %v; want nil, nil", week, err)
	}
}

func TestCreateSendsEveryDayWithEmptyLists(t *testing.T) {
	client, calls := fakeAPI(t, http.StatusCreated, `{"id":20,"start":"2030-01-07","end":"2030-01-13","status":"draft","version":1,"days":[]}`)

	days := []Day{
		{Date: "2030-01-07", Masses: []Mass{{Time: "07:00", Intentions: []Intention{{Text: "+ Jan Kowalski", Type: TypeDeceased}}}}},
		{Date: "2030-01-08", Masses: []Mass{}},
	}
	week, err := client.Create(context.Background(), "2030-01-07", "2030-01-13", StatusDraft, days)
	if err != nil {
		t.Fatal(err)
	}
	if week.ID != 20 || week.Version != 1 {
		t.Errorf("week = %+v", week)
	}

	call := (*calls)[0]
	if call.method != http.MethodPost || call.path != "/wp-json/parish/v1/weeks" {
		t.Errorf("call = %s %s", call.method, call.path)
	}
	var sent map[string]any
	if err := json.Unmarshal([]byte(call.body), &sent); err != nil {
		t.Fatal(err)
	}
	if sent["start"] != "2030-01-07" || sent["end"] != "2030-01-13" || sent["status"] != "draft" {
		t.Errorf("body = %s", call.body)
	}
	if !strings.Contains(call.body, `"masses":[]`) || strings.Contains(call.body, "null") {
		t.Errorf("an empty day must go as \"masses\":[], body = %s", call.body)
	}
	if !strings.Contains(call.body, `"outside_parish":false`) {
		t.Errorf("outside_parish must always be sent, body = %s", call.body)
	}
}

func TestUpdateSendsTheVersion(t *testing.T) {
	client, calls := fakeAPI(t, http.StatusOK, `{"id":13,"start":"2026-12-21","end":"2026-12-27","status":"published","version":5,"days":[]}`)

	week, err := client.Update(context.Background(), 13, 4, StatusPublished, []Day{{Date: "2026-12-21", Masses: []Mass{}}})
	if err != nil {
		t.Fatal(err)
	}
	if week.Version != 5 {
		t.Errorf("version = %d, want 5", week.Version)
	}
	call := (*calls)[0]
	if call.method != http.MethodPut || call.path != "/wp-json/parish/v1/weeks/13" || !strings.Contains(call.body, `"version":4`) {
		t.Errorf("call = %+v", call)
	}
}

func TestErrorsCarryTheWebsiteMessage(t *testing.T) {
	client, _ := fakeAPI(t, http.StatusConflict, `{"code":"pim_conflict","message":"Ktoś zmienił ten tydzień w międzyczasie (aktualna wersja: 6).","data":{"status":409}}`)

	_, err := client.Update(context.Background(), 13, 4, StatusPublished, nil)
	var apiErr *Error
	if !errors.As(err, &apiErr) || apiErr.Status != http.StatusConflict || apiErr.Code != "pim_conflict" {
		t.Fatalf("err = %v, want a 409 pim_conflict", err)
	}
	if got := Message(err); got != "Ktoś zmienił ten tydzień w międzyczasie (aktualna wersja: 6)." {
		t.Errorf("Message = %q", got)
	}
}

func TestMessages(t *testing.T) {
	unauthorized, _ := fakeAPI(t, http.StatusUnauthorized, `{"code":"pim_forbidden","message":"Brak dostępu."}`)
	_, err := unauthorized.WeekAt(context.Background(), "2026-12-21")
	if got := Message(err); !strings.Contains(got, "loginu albo hasła") {
		t.Errorf("401 message = %q", got)
	}

	noPlugin, _ := fakeAPI(t, http.StatusNotFound, `<html>Nie znaleziono</html>`)
	_, err = noPlugin.WeekAt(context.Background(), "2026-12-21")
	if got := Message(err); !strings.Contains(got, "wtyczki") {
		t.Errorf("404 without an API code = %q", got)
	}

	server := httptest.NewServer(http.NotFoundHandler())
	server.Close()
	offline, err := NewClient(Config{Host: server.URL, Login: "a", Password: "b"}, &http.Client{Timeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	_, err = offline.WeekAt(context.Background(), "2026-12-21")
	if got := Message(err); !strings.Contains(got, "Nie udało się połączyć") {
		t.Errorf("offline message = %q (err %v)", got, err)
	}

	if got := Message(ErrNotConfigured); !strings.Contains(got, "Ustawieniach") {
		t.Errorf("not configured = %q", got)
	}
}

func TestNewClientNeedsTheWholeConfig(t *testing.T) {
	_, err := NewClient(Config{Host: "www.parafia.pl", Login: "kancelaria"}, http.DefaultClient)
	if !errors.Is(err, ErrNotConfigured) {
		t.Errorf("err = %v, want ErrNotConfigured", err)
	}
	_, err = NewClient(Config{Host: "http://www.parafia.pl", Login: "a", Password: "b"}, http.DefaultClient)
	if !errors.Is(err, ErrInsecure) {
		t.Errorf("err = %v, want ErrInsecure", err)
	}
}

func TestSameIgnoresWhatTheWebsiteTidies(t *testing.T) {
	ours := []Day{{Date: "2026-12-21", Masses: []Mass{{Time: "07:00", Intentions: []Intention{{Text: "+ Jan  Kowalski\n– od żony ", Type: TypeDeceased}, {Text: "Za parafian"}}}}}}
	stored := []Day{{Date: "2026-12-21", Feast: "", Masses: []Mass{{Time: "07:00", Place: "", Intentions: []Intention{{Text: "+ Jan Kowalski – od żony", Type: TypeDeceased}, {Text: "Za parafian", Type: TypeRegular}}}}}}
	if !Same(ours, stored) {
		t.Error("the same intentions after tidying must count as the same")
	}

	changed := []Day{{Date: "2026-12-21", Masses: []Mass{{Time: "07:00", Intentions: []Intention{{Text: "+ Jan Kowalski – od żony", Type: TypeGregorian}, {Text: "Za parafian"}}}}}}
	if Same(changed, stored) {
		t.Error("a different type must count as a change")
	}
	reordered := []Day{{Date: "2026-12-21", Masses: []Mass{{Time: "07:00", Intentions: []Intention{{Text: "Za parafian"}, {Text: "+ Jan Kowalski – od żony", Type: TypeDeceased}}}}}}
	if Same(reordered, stored) {
		t.Error("the order of intentions in a Mass must count")
	}
	if Fingerprint(ours) == "" || Fingerprint(ours) != Fingerprint(stored) {
		t.Error("fingerprints of the same days must match")
	}
}

func TestConfigFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), ConfigName)

	cfg, err := LoadConfig(path)
	if err != nil || cfg != (Config{}) {
		t.Fatalf("missing file = %+v, %v; want empty", cfg, err)
	}

	want := Config{Host: "www.parafia.pl", Login: "kancelaria", Password: "abcd efgh ijkl"}
	if err := SaveConfig(path, want); err != nil {
		t.Fatal(err)
	}
	cfg, err = LoadConfig(path)
	if err != nil || cfg != want {
		t.Fatalf("loaded %+v, %v; want %+v", cfg, err, want)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Errorf("permissions = %v, want 0600", info.Mode().Perm())
		}
	}

	if err := SaveConfig(path, Config{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("an empty config must remove the file, stat err = %v", err)
	}
	if err := SaveConfig(path, Config{}); err != nil {
		t.Errorf("removing a missing file: %v", err)
	}
}

func TestSentRecords(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "test.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&Sent{}); err != nil {
		t.Fatal(err)
	}

	_, ok, err := FindSent(db, "2026-12-21")
	if err != nil || ok {
		t.Fatalf("FindSent on an empty table = %v, %v", ok, err)
	}

	at := time.Date(2026, 12, 17, 21, 40, 0, 0, time.UTC)
	if err := SaveSent(db, Sent{Week: "2026-12-21", SiteID: 13, Version: 4, Status: StatusDraft, Fingerprint: "a", SentAt: at}); err != nil {
		t.Fatal(err)
	}
	if err := SaveSent(db, Sent{Week: "2026-12-21", SiteID: 13, Version: 5, Status: StatusPublished, Fingerprint: "b", SentAt: at.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	sent, ok, err := FindSent(db, "2026-12-21")
	if err != nil || !ok || sent.Version != 5 || sent.Status != StatusPublished || sent.Fingerprint != "b" || !sent.SentAt.Equal(at.Add(time.Hour)) {
		t.Fatalf("FindSent = %+v, %v, %v", sent, ok, err)
	}

	if err := ForgetSent(db, "2026-12-21"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := FindSent(db, "2026-12-21"); ok {
		t.Error("the record must be gone after ForgetSent")
	}
}

func TestCheckRedirect(t *testing.T) {
	tests := []struct {
		target   string
		status   int
		refused  bool
		insecure bool
	}{
		{target: "https://www.parafia.pl/x", status: http.StatusPermanentRedirect},
		{target: "https://www.parafia.pl/x", status: http.StatusMovedPermanently, refused: true},
		{target: "http://parafia.pl/x", status: http.StatusPermanentRedirect, refused: true, insecure: true},
		{target: "http://127.0.0.1/x", status: http.StatusTemporaryRedirect},
	}
	for _, tt := range tests {
		req, err := http.NewRequest(http.MethodPut, tt.target, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Response = &http.Response{StatusCode: tt.status}

		var redirect *RedirectError
		refused := errors.As(checkRedirect(req, []*http.Request{req}), &redirect)
		if refused != tt.refused || refused && redirect.Insecure != tt.insecure {
			t.Errorf("%d to %s: refused = %v (%+v)", tt.status, tt.target, refused, redirect)
		}
	}
}
