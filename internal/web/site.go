package web

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"go-parafia/internal/calendar"
	"go-parafia/internal/gregorian"
	"go-parafia/internal/intentions"
	"go-parafia/internal/settings"
	"go-parafia/internal/website"
)

const (
	siteOff  = "off"
	siteSent = "sent"
	siteTodo = "todo"
	siteIdle = "idle"

	noticeWebsite = "website"

	siteTimeout = 30 * time.Second
)

type siteButton struct {
	State string
	Title string
}

type sitePayload struct {
	days        []website.Day
	fingerprint string
	masses      int
	intentions  int
}

// newSitePayload is what goes to the website: the intentions of the printout,
// without hidden ones, empty Masses and anything only the parish office sees.
func newSitePayload(view weekView) sitePayload {
	var p sitePayload
	p.days = make([]website.Day, 0, len(view.Days))
	for i, day := range view.Days {
		d := website.Day{
			Date:   view.Start.AddDate(0, 0, i).Format(intentions.DateLayout),
			Feast:  cutRunes(strings.TrimSpace(day.Feast), website.MaxFeast),
			Masses: []website.Mass{},
		}
		for _, mass := range day.Masses {
			list := append(siteIntentions(mass.Parish, false), siteIntentions(mass.Outside, true)...)
			if len(list) == 0 {
				continue
			}
			d.Masses = append(d.Masses, website.Mass{Time: mass.TimeValue, Intentions: list})
			p.masses++
			p.intentions += len(list)
		}
		p.days = append(p.days, d)
	}
	p.fingerprint = website.Fingerprint(p.days)

	return p
}

func siteIntentions(list []intentionView, outside bool) []website.Intention {
	result := []website.Intention{}
	for _, intention := range list {
		if intention.IsPlaceholder || intention.IsHidden {
			continue
		}
		result = append(result, website.Intention{
			Text:          printedContent(intention),
			Type:          siteType(intention),
			OutsideParish: outside,
		})
	}

	return result
}

func siteType(intention intentionView) string {
	switch {
	case intention.IsGregorian:
		return website.TypeGregorian
	case intention.IsDeceased:
		return website.TypeDeceased
	default:
		return website.TypeRegular
	}
}

func cutRunes(text string, limit int) string {
	if utf8.RuneCountInString(text) <= limit {
		return text
	}

	return string([]rune(text)[:limit])
}

func (p sitePayload) summary() string {
	return countOf(p.intentions, "intencja", "intencje", "intencji") + " w " + countOf(p.masses, "Mszy", "Mszach", "Mszach")
}

// newSiteButton tells from what this program remembers – without asking the
// website – whether the week still waits to be sent.
func newSiteButton(ready bool, sent website.Sent, found bool, p sitePayload, start, now time.Time) siteButton {
	switch {
	case !ready:
		return siteButton{State: siteOff, Title: "Strona parafii – najpierw wpisz dane połączenia w Ustawieniach"}
	case found && sent.Fingerprint == p.fingerprint:
		return siteButton{State: siteSent, Title: "Wysłano na stronę parafii " + backupTime(sent.SentAt, now) + " – kliknij, aby sprawdzić"}
	case p.intentions == 0 && !found:
		return siteButton{State: siteIdle, Title: "Strona parafii – w tym tygodniu nie ma intencji do wysłania"}
	}

	title := "Tego tygodnia nie wysłano jeszcze na stronę parafii"
	if found {
		title = "Intencje zmieniono po wysłaniu na stronę parafii – wyślij je ponownie"
	}
	if !start.AddDate(0, 0, 7).After(startOfDay(now.In(intentions.TimeZone))) {
		return siteButton{State: siteIdle, Title: title}
	}

	return siteButton{State: siteTodo, Title: title}
}

func siteNotice(button siteButton, start time.Time, changed bool) *notice {
	if button.State != siteTodo {
		return nil
	}

	text := fmt.Sprintf("Tydzień %s nie został jeszcze wysłany na stronę parafii.", weekInWords(start))
	if changed {
		text = fmt.Sprintf("Po wysłaniu tygodnia %s na stronę parafii zmieniono intencje. Wyślij je ponownie, żeby strona pokazywała to samo co wydruk.", weekInWords(start))
	}

	return &notice{
		Kind:    noticeWebsite,
		Title:   "Intencje na przyszły tydzień nie są na stronie parafii",
		Text:    text,
		Actions: []noticeAction{{Label: "Wyślij na stronę", URL: siteURL(start, "1"), Primary: true}},
	}
}

func siteURL(start time.Time, step string) string {
	return weekURL(start) + "&site=" + step
}

type siteDialog struct {
	Step        string
	Error       string
	SettingsURL string

	Summary string
	CanSend bool
	Clears  bool
	Publish bool

	OnSite      bool
	SiteStatus  string
	SiteSaved   string
	SiteVersion int
	Same        bool
	Overlap     string
	ID          int
	Version     int

	Done string
}

const (
	siteStepSetup   = "setup"
	siteStepError   = "error"
	siteStepCheck   = "check"
	siteStepConfirm = "confirm"
	siteStepDone    = "done"
)

func (d siteDialog) Is(step string) bool {
	return d.Step == step
}

func (d siteDialog) Overwrite() bool {
	return d.ID > 0
}

func siteStatusLabel(status string) string {
	if status == website.StatusDraft {
		return "szkic – niewidoczny na stronie"
	}

	return "opublikowany"
}

func siteSavedAt(value string) (time.Time, bool) {
	at, err := time.ParseInLocation("2006-01-02T15:04:05", value, intentions.TimeZone)

	return at, err == nil
}

func siteDayRange(week *website.Week) string {
	from, err1 := time.ParseInLocation(intentions.DateLayout, week.Start, intentions.TimeZone)
	to, err2 := time.ParseInLocation(intentions.DateLayout, week.End, intentions.TimeZone)
	if err1 != nil || err2 != nil {
		return week.Start + " – " + week.End
	}

	return rangeInWords(from, to)
}

func (h *handler) siteConfigPath() string {
	if h.dataDir == "" {
		return ""
	}

	return filepath.Join(h.dataDir, website.ConfigName)
}

func (h *handler) siteConfig() website.Config {
	cfg, err := website.LoadConfig(h.siteConfigPath())
	if err != nil {
		log.Printf("error loading the website settings: %v", err)
	}

	return cfg
}

func (h *handler) siteClient(cfg website.Config) (*website.Client, error) {
	client := h.siteHTTP
	if client == nil {
		client = &http.Client{Timeout: siteTimeout}
	}

	return website.NewClient(cfg, client)
}

func (h *handler) sitePayload(start time.Time) (sitePayload, error) {
	list, err := intentions.ForWeek(h.db, start)
	if err != nil {
		return sitePayload{}, err
	}
	feasts, err := calendar.FeastsForWeek(h.db, start)
	if err != nil {
		return sitePayload{}, err
	}
	steps, err := gregorian.Steps(h.db, seriesIDs(list))
	if err != nil {
		return sitePayload{}, err
	}

	view := newWeekView(start, list)
	setFeasts(view.Days, feasts)
	setSeriesSteps(view.Days, steps)

	return newSitePayload(view), nil
}

func (h *handler) siteButton(start time.Time, p sitePayload) (siteButton, bool) {
	sent, found, err := website.FindSent(h.db, start.Format(intentions.DateLayout))
	if err != nil {
		log.Printf("error loading what was sent to the website for %s: %v", start.Format(intentions.DateLayout), err)
	}

	return newSiteButton(h.siteConfig().Ready(), sent, found, p, start, h.now()), found
}

func (h *handler) websiteNotice(setting settings.Setting) *notice {
	if setting.WebsiteNoticeOff || !h.siteConfig().Ready() {
		return nil
	}

	start := intentions.NextWeekStart(h.now())
	p, err := h.sitePayload(start)
	if err != nil {
		log.Printf("error preparing week %s for the website: %v", start.Format(intentions.DateLayout), err)
		return nil
	}
	button, found := h.siteButton(start, p)

	return siteNotice(button, start, found)
}

func (h *handler) newSiteDialog(ctx context.Context, start time.Time, query url.Values) (*siteDialog, error) {
	week := start.Format(intentions.DateLayout)
	d := &siteDialog{SettingsURL: siteSettingsURL(week, "") + "#strona"}

	cfg := h.siteConfig()
	if !cfg.Ready() {
		d.Step = siteStepSetup
		d.Error = website.Message(website.ErrNotConfigured)
		return d, nil
	}

	switch query.Get("site") {
	case "done":
		d.Step = siteStepDone
		sent, found, err := website.FindSent(h.db, week)
		if err != nil {
			return nil, err
		}
		d.Done = "Tydzień jest na stronie parafii."
		if found {
			d.Done = siteDoneText(sent)
		}
		return d, nil
	case "confirm":
		p, err := h.sitePayload(start)
		if err != nil {
			return nil, err
		}
		d.Step = siteStepConfirm
		d.Summary = p.summary()
		d.Publish = query.Get("publish") == "1"
		d.ID, _ = strconv.Atoi(query.Get("id"))
		d.Version, _ = strconv.Atoi(query.Get("version"))
		if d.ID < 0 || d.Version < 0 {
			d.ID, d.Version = 0, 0
		}
		d.Clears = p.intentions == 0 && d.Overwrite()
		d.CanSend = p.intentions > 0 || d.Clears
		return d, nil
	}

	return h.checkSite(ctx, cfg, start, d)
}

func siteDoneText(sent website.Sent) string {
	if sent.Status == website.StatusDraft {
		return fmt.Sprintf("Tydzień jest na stronie parafii jako szkic (wersja %d) – nie będzie widoczny, dopóki nie opublikujesz go w WordPressie.", sent.Version)
	}

	return fmt.Sprintf("Tydzień jest opublikowany na stronie parafii (wersja %d).", sent.Version)
}

func (h *handler) checkSite(ctx context.Context, cfg website.Config, start time.Time, d *siteDialog) (*siteDialog, error) {
	week := start.Format(intentions.DateLayout)
	p, err := h.sitePayload(start)
	if err != nil {
		return nil, err
	}

	client, err := h.siteClient(cfg)
	if err != nil {
		d.Step = siteStepError
		d.Error = website.HostMessage(err)
		return d, nil
	}

	ctx, cancel := context.WithTimeout(ctx, siteTimeout)
	defer cancel()
	onSite, err := client.WeekAt(ctx, week)
	if err != nil {
		log.Printf("error checking week %s on the website: %v", week, err)
		d.Step = siteStepError
		d.Error = website.Message(err)
		return d, nil
	}

	d.Step = siteStepCheck
	d.Summary = p.summary()
	d.CanSend = p.intentions > 0
	d.Publish = true

	sent, found, err := website.FindSent(h.db, week)
	if err != nil {
		return nil, err
	}

	switch {
	case onSite == nil:
		if found {
			err = website.ForgetSent(h.db, week)
		}
	case onSite.Start != week || onSite.End != start.AddDate(0, 0, 6).Format(intentions.DateLayout):
		d.Overlap = siteDayRange(onSite)
		d.CanSend = false
	default:
		d.OnSite = true
		d.ID, d.Version, d.SiteVersion = onSite.ID, onSite.Version, onSite.Version
		d.SiteStatus = siteStatusLabel(onSite.Status)
		if at, ok := siteSavedAt(onSite.UpdatedAt); ok {
			d.SiteSaved = at.Format("2.1.2006") + ", " + clockLabel(at)
		}
		d.Same = website.Same(onSite.Days, p.days)
		d.Clears = p.intentions == 0 && !d.Same
		d.CanSend = d.CanSend || d.Clears
		switch {
		case d.Same:
			at := h.now()
			if found && sent.Fingerprint == p.fingerprint {
				at = sent.SentAt
			} else if saved, ok := siteSavedAt(onSite.UpdatedAt); ok {
				at = saved
			}
			err = website.SaveSent(h.db, website.Sent{Week: week, SiteID: onSite.ID, Version: onSite.Version, Status: onSite.Status, Fingerprint: p.fingerprint, SentAt: at})
		case found:
			err = website.ForgetSent(h.db, week)
		}
	}
	if err != nil {
		log.Printf("error remembering the website state of week %s: %v", week, err)
	}

	return d, nil
}

func (h *handler) sendToSite(w http.ResponseWriter, r *http.Request) {
	err := r.ParseForm()
	if err != nil {
		http.Error(w, "nieprawidłowe dane formularza", http.StatusBadRequest)
		return
	}

	start, err := postedWeekStart(r)
	if err != nil {
		http.Error(w, "nieprawidłowa data tygodnia, oczekiwano RRRR-MM-DD", http.StatusBadRequest)
		return
	}
	id, err := strconv.Atoi(cmp.Or(strings.TrimSpace(r.PostForm.Get("id")), "0"))
	if err != nil || id < 0 {
		http.Error(w, "nieprawidłowy numer tygodnia na stronie", http.StatusBadRequest)
		return
	}
	version, err := strconv.Atoi(cmp.Or(strings.TrimSpace(r.PostForm.Get("version")), "0"))
	if err != nil || version < 0 || (id > 0 && version == 0) {
		http.Error(w, "nieprawidłowa wersja tygodnia na stronie", http.StatusBadRequest)
		return
	}
	mode, ok := parsePlanMode(r.PostForm)
	if !ok {
		mode = planMode{}
	}

	week := start.Format(intentions.DateLayout)
	fail := func(status int, message string) {
		d := &siteDialog{Step: siteStepError, Error: message, SettingsURL: siteSettingsURL(week, "") + "#strona"}
		h.renderWeek(w, status, start, weekState{site: d})
	}

	cfg := h.siteConfig()
	if !cfg.Ready() {
		h.renderWeek(w, http.StatusConflict, start, weekState{site: &siteDialog{Step: siteStepSetup, Error: website.Message(website.ErrNotConfigured), SettingsURL: siteSettingsURL(week, "") + "#strona"}})
		return
	}
	client, err := h.siteClient(cfg)
	if err != nil {
		fail(http.StatusConflict, website.HostMessage(err))
		return
	}

	p, err := h.sitePayload(start)
	if err != nil {
		log.Printf("error preparing week %s for the website: %v", week, err)
		serverError(w)
		return
	}
	if p.intentions == 0 && id == 0 {
		fail(http.StatusConflict, "W tym tygodniu nie ma intencji do wysłania – ukryte intencje i puste Msze nie trafiają na stronę.")
		return
	}

	status := website.StatusDraft
	if r.PostForm.Get("publish") == "1" {
		status = website.StatusPublished
	}

	ctx, cancel := context.WithTimeout(r.Context(), siteTimeout)
	defer cancel()
	var saved website.Week
	if id > 0 {
		saved, err = client.Update(ctx, id, version, status, p.days)
	} else {
		saved, err = client.Create(ctx, week, start.AddDate(0, 0, 6).Format(intentions.DateLayout), status, p.days)
	}
	if err != nil {
		log.Printf("error sending week %s to the website: %v", week, err)
		code := http.StatusBadGateway
		var apiErr *website.Error
		if errors.As(err, &apiErr) && apiErr.Status == http.StatusConflict {
			code = http.StatusConflict
		}
		fail(code, website.Message(err))
		return
	}

	err = website.SaveSent(h.db, website.Sent{
		Week:        week,
		SiteID:      saved.ID,
		Version:     saved.Version,
		Status:      cmp.Or(saved.Status, status),
		Fingerprint: p.fingerprint,
		SentAt:      h.now(),
	})
	if err != nil {
		log.Printf("error remembering week %s as sent to the website: %v", week, err)
	}

	http.Redirect(w, r, withMode(siteURL(start, "done"), activeMode(mode)), http.StatusSeeOther)
}

func activeMode(mode planMode) planMode {
	if mode.active() {
		return mode
	}

	return planMode{}
}

type siteSettingsView struct {
	Host        string
	Login       string
	HasPassword bool
	Ready       bool
	Errors      map[string]string
	Notice      string
	Error       string
}

func newSiteSettingsView(cfg website.Config) siteSettingsView {
	return siteSettingsView{Host: cfg.Host, Login: cfg.Login, HasPassword: cfg.Password != "", Ready: cfg.Ready()}
}

func siteSettingsNotice(result string) string {
	switch result {
	case "saved":
		return "Zapisano dane połączenia ze stroną parafii."
	case "ok":
		return "Połączenie działa – strona parafii przyjęła login i hasło aplikacji."
	case "forgotten":
		return "Usunięto z tego komputera dane połączenia ze stroną parafii."
	}

	return ""
}

func siteSettingsURL(week, result string) string {
	query := url.Values{}
	if week != "" {
		query.Set("week", week)
	}
	if result != "" {
		query.Set("site", result)
	}
	if len(query) == 0 {
		return "/settings"
	}

	return "/settings?" + query.Encode()
}

func (h *handler) saveSiteSettings(w http.ResponseWriter, r *http.Request) {
	err := r.ParseForm()
	if err != nil {
		http.Error(w, "nieprawidłowe dane formularza", http.StatusBadRequest)
		return
	}

	week := normalizeWeek(r.PostForm.Get("week"))
	path := h.siteConfigPath()
	action := r.PostForm.Get("action")

	if action == "forget" {
		err = website.SaveConfig(path, website.Config{})
		if err != nil {
			log.Printf("error removing the website settings: %v", err)
			serverError(w)
			return
		}
		http.Redirect(w, r, siteSettingsURL(week, "forgotten")+"#strona", http.StatusSeeOther)
		return
	}

	current := h.siteConfig()
	cfg := website.Config{
		Host:     strings.TrimSpace(r.PostForm.Get("site_host")),
		Login:    strings.TrimSpace(r.PostForm.Get("site_login")),
		Password: strings.TrimSpace(r.PostForm.Get("site_password")),
	}
	if cfg.Password == "" {
		cfg.Password = current.Password
	}

	errs := map[string]string{}
	if _, err := website.BaseURL(cfg.Host); err != nil {
		errs["site_host"] = website.HostMessage(err)
	}
	if cfg.Login == "" {
		errs["site_login"] = "Wpisz login konta, które ma dostęp do intencji na stronie."
	}
	if cfg.Password == "" {
		errs["site_password"] = "Wpisz hasło aplikacji z WordPressa."
	}

	show := func(status int, site siteSettingsView) {
		setting, err := settings.Load(h.db)
		if err != nil {
			log.Printf("error loading settings: %v", err)
		}
		view, ok := h.settingsView(w, setting, week)
		if !ok {
			return
		}
		view.Site = site
		render(w, status, settingsTemplate, view)
	}

	if len(errs) > 0 {
		site := newSiteSettingsView(website.Config{Host: cfg.Host, Login: cfg.Login, Password: current.Password})
		site.Errors = errs
		show(http.StatusUnprocessableEntity, site)
		return
	}

	err = website.SaveConfig(path, cfg)
	if err != nil {
		log.Printf("error saving the website settings: %v", err)
		serverError(w)
		return
	}

	if action != "test" {
		http.Redirect(w, r, siteSettingsURL(week, "saved")+"#strona", http.StatusSeeOther)
		return
	}

	client, err := h.siteClient(cfg)
	if err == nil {
		ctx, cancel := context.WithTimeout(r.Context(), siteTimeout)
		defer cancel()
		_, err = client.WeekAt(ctx, h.today())
	}
	if err != nil {
		log.Printf("website connection test failed: %v", err)
		site := newSiteSettingsView(cfg)
		site.Error = website.Message(err)
		show(http.StatusBadGateway, site)
		return
	}

	http.Redirect(w, r, siteSettingsURL(week, "ok")+"#strona", http.StatusSeeOther)
}
