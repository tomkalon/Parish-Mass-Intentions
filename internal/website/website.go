package website

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

const (
	StatusDraft     = "draft"
	StatusPublished = "published"

	TypeRegular   = "regular"
	TypeDeceased  = "deceased"
	TypeGregorian = "gregorian"

	MaxFeast = 200

	maxResponse = 4 << 20
)

type Week struct {
	ID        int    `json:"id"`
	Start     string `json:"start"`
	End       string `json:"end"`
	Status    string `json:"status"`
	Version   int    `json:"version"`
	UpdatedAt string `json:"updated_at"`
	Days      []Day  `json:"days"`
}

type Day struct {
	Date   string `json:"date"`
	Feast  string `json:"feast"`
	Masses []Mass `json:"masses"`
}

type Mass struct {
	Time       string      `json:"time"`
	Place      string      `json:"place"`
	Intentions []Intention `json:"intentions"`
}

type Intention struct {
	Text          string `json:"text"`
	Type          string `json:"type"`
	OutsideParish bool   `json:"outside_parish"`
}

type createRequest struct {
	Start  string `json:"start"`
	End    string `json:"end"`
	Status string `json:"status"`
	Days   []Day  `json:"days"`
}

type updateRequest struct {
	Version int    `json:"version"`
	Status  string `json:"status"`
	Days    []Day  `json:"days"`
}

// Error is an answer of the website API other than 2xx.
type Error struct {
	Status  int
	Code    string
	Message string
}

func (e *Error) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("website API: HTTP %d", e.Status)
	}

	return fmt.Sprintf("website API: HTTP %d %s: %s", e.Status, e.Code, e.Message)
}

var ErrNotConfigured = errors.New("website connection is not configured")

type Client struct {
	baseURL  string
	login    string
	password string
	http     *http.Client
}

func NewClient(cfg Config, httpClient *http.Client) (*Client, error) {
	if !cfg.Ready() {
		return nil, ErrNotConfigured
	}
	base, err := BaseURL(cfg.Host)
	if err != nil {
		return nil, err
	}

	guarded := *httpClient
	guarded.CheckRedirect = checkRedirect

	return &Client{baseURL: base, login: cfg.Login, password: cfg.Password, http: &guarded}, nil
}

// RedirectError stops a request that the website sent to another address.
type RedirectError struct {
	Host     string
	Insecure bool
}

func (e *RedirectError) Error() string {
	return "website API: refused redirect to " + e.Host
}

// checkRedirect keeps the password on encrypted connections and refuses
// redirects that would turn a PUT or POST into a GET.
func checkRedirect(req *http.Request, via []*http.Request) error {
	if req.URL.Scheme != "https" && !isLoopback(req.URL.Hostname()) {
		return &RedirectError{Host: req.URL.Host, Insecure: true}
	}
	if len(via) >= 10 {
		return errors.New("website API: too many redirects")
	}
	switch req.Response.StatusCode {
	case http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
		return nil
	}

	return &RedirectError{Host: req.URL.Host}
}

// WeekAt returns the week on the website that contains day, or nil when there is none.
func (c *Client) WeekAt(ctx context.Context, day string) (*Week, error) {
	var weeks []Week
	err := c.do(ctx, http.MethodGet, "/weeks?date="+url.QueryEscape(day), nil, &weeks)
	if err != nil {
		return nil, err
	}
	if len(weeks) == 0 {
		return nil, nil
	}

	return &weeks[0], nil
}

func (c *Client) Create(ctx context.Context, start, end, status string, days []Day) (Week, error) {
	var week Week
	err := c.do(ctx, http.MethodPost, "/weeks", createRequest{Start: start, End: end, Status: status, Days: days}, &week)

	return week, err
}

func (c *Client) Update(ctx context.Context, id, version int, status string, days []Day) (Week, error) {
	var week Week
	err := c.do(ctx, http.MethodPut, fmt.Sprintf("/weeks/%d", id), updateRequest{Version: version, Status: status, Days: days}, &week)

	return week, err
}

func (c *Client) do(ctx context.Context, method, path string, body, out any) error {
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(data)
	}

	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, reader)
	if err != nil {
		return err
	}
	req.SetBasicAuth(c.login, c.password)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse))
	if err != nil {
		return err
	}

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		apiErr := &Error{Status: resp.StatusCode}
		var payload struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		}
		if json.Unmarshal(data, &payload) == nil {
			apiErr.Code = payload.Code
			apiErr.Message = strings.TrimSpace(payload.Message)
		}
		return apiErr
	}

	err = json.Unmarshal(data, out)
	if err != nil {
		return fmt.Errorf("website API: unexpected answer to %s %s: %w", method, path, err)
	}

	return nil
}

// Message describes err in words for the parish office.
func Message(err error) string {
	var apiErr *Error
	var redirect *RedirectError
	switch {
	case errors.As(err, &redirect) && redirect.Insecure:
		return "Strona parafii przekierowuje na połączenie bez szyfrowania, więc program nie wysłał tam hasła. Zgłoś to osobie, która opiekuje się stroną."
	case errors.As(err, &redirect):
		return fmt.Sprintf("Strona parafii przekierowuje pod inny adres (%s). Wpisz w Ustawieniach, w części „Strona parafii”, dokładnie ten adres, pod którym strona się otwiera.", redirect.Host)
	case errors.Is(err, ErrNotConfigured):
		return "Program nie ma jeszcze danych do połączenia ze stroną parafii. Wpisz je w Ustawieniach, w części „Strona parafii”."
	case errors.As(err, &apiErr):
		switch {
		case apiErr.Status == http.StatusUnauthorized:
			return "Strona parafii nie przyjęła loginu albo hasła aplikacji. Sprawdź je w Ustawieniach, w części „Strona parafii”."
		case apiErr.Status == http.StatusNotFound && apiErr.Code == "":
			return "Pod tym adresem nie ma wtyczki „Intencje mszalne”. Sprawdź adres strony w Ustawieniach."
		case apiErr.Message != "":
			return apiErr.Message
		}
		return fmt.Sprintf("Strona parafii odpowiedziała błędem (HTTP %d). Spróbuj ponownie za chwilę.", apiErr.Status)
	case errors.Is(err, context.DeadlineExceeded):
		return "Strona parafii nie odpowiedziała na czas. Sprawdź połączenie z internetem i spróbuj ponownie."
	}

	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		if urlErr.Timeout() {
			return "Strona parafii nie odpowiedziała na czas. Sprawdź połączenie z internetem i spróbuj ponownie."
		}
		return "Nie udało się połączyć ze stroną parafii. Sprawdź połączenie z internetem i adres strony w Ustawieniach."
	}

	return "Strona parafii odpowiedziała w nieoczekiwany sposób. Sprawdź adres strony w Ustawieniach."
}

// Fingerprint identifies the content of days the way the website stores it.
func Fingerprint(days []Day) string {
	data, err := json.Marshal(normalized(days))
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(data)

	return hex.EncodeToString(sum[:16])
}

// Same reports whether two lists of days hold the same intentions once the website has tidied the texts.
func Same(a, b []Day) bool {
	return Fingerprint(a) == Fingerprint(b)
}

func normalized(days []Day) []Day {
	result := make([]Day, 0, len(days))
	for _, day := range days {
		d := Day{Date: day.Date, Feast: tidy(day.Feast), Masses: make([]Mass, 0, len(day.Masses))}
		for _, mass := range day.Masses {
			m := Mass{Time: mass.Time, Place: tidy(mass.Place), Intentions: make([]Intention, 0, len(mass.Intentions))}
			for _, intention := range mass.Intentions {
				m.Intentions = append(m.Intentions, Intention{
					Text:          tidy(intention.Text),
					Type:          cmp.Or(intention.Type, TypeRegular),
					OutsideParish: intention.OutsideParish,
				})
			}
			d.Masses = append(d.Masses, m)
		}
		result = append(result, d)
	}

	return result
}

func tidy(text string) string {
	return strings.Join(strings.Fields(text), " ")
}
