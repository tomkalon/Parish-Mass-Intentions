package web

import (
	"bytes"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"

	"go-parafia/internal/funeral"
	"go-parafia/internal/gregorian"
	"go-parafia/internal/intentions"
	"go-parafia/internal/settings"
)

const (
	funeralOpen    = "open"
	funeralClosed  = "done"
	funeralArchive = "archive"

	archiveShown = 20
)

var errInvalidFuneral = errors.New("invalid funeral query")

type funeralQuery struct {
	tab    string
	open   int
	search string
	form   string

	values url.Values
	errors map[string]string

	selected []int
	hand     bool
	remove   int
	add      bool

	posted     url.Values
	postedErrs map[string]string
}

func parseFuneralQuery(query url.Values) (funeralQuery, error) {
	q := funeralQuery{tab: query.Get("funeral"), search: strings.TrimSpace(query.Get("q")), form: query.Get("form")}
	if q.tab != funeralOpen && q.tab != funeralClosed && q.tab != funeralArchive {
		return funeralQuery{}, errInvalidFuneral
	}
	if param := query.Get("deceased"); param != "" {
		id, err := strconv.Atoi(param)
		if err != nil || id <= 0 {
			return funeralQuery{}, errInvalidFuneral
		}
		q.open = id
	}
	if q.form != "" && q.form != "new" && q.form != "edit" || q.form == "edit" && q.open == 0 {
		return funeralQuery{}, errInvalidFuneral
	}
	for _, param := range query["order"] {
		id, err := strconv.Atoi(param)
		if err != nil || id <= 0 {
			return funeralQuery{}, errInvalidFuneral
		}
		q.selected = append(q.selected, id)
	}
	if param := query.Get("remove"); param != "" {
		id, err := strconv.Atoi(param)
		if err != nil || id <= 0 {
			return funeralQuery{}, errInvalidFuneral
		}
		q.remove = id
	}
	q.hand = query.Get("hand") == "1" && len(q.selected) > 0
	q.add = query.Get("add") == "1"
	if (q.hand || q.remove > 0 || q.add) && q.open == 0 {
		return funeralQuery{}, errInvalidFuneral
	}

	return q, nil
}

func funeralURL(week, tab string, open int) string {
	target := "/?week=" + week + "&funeral=" + tab
	if open > 0 {
		target += "&deceased=" + strconv.Itoa(open)
	}

	return target
}

func funeralLink(week string, id int) string {
	if id == 0 {
		return ""
	}

	return funeralURL(week, funeralOpen, id) + "#z-" + strconv.Itoa(id)
}

func (v weekView) FuneralURL() string {
	return funeralURL(v.Week(), funeralOpen, 0)
}

type funeralView struct {
	Tab          string
	OpenURL      string
	ClosedURL    string
	ArchiveURL   string
	CloseURL     string
	NewURL       string
	OpenCount    int
	ClosedCount  int
	ArchiveCount int
	Search       string
	SearchHint   string
	Rows         []deceasedRow
	Form         *deceasedForm
	Week         string
	QuickAmounts []quickAmount
}

type deceasedForm struct {
	Title    string
	Action   string
	Name     string
	Died     string
	Note     string
	Errors   map[string]string
	CloseURL string
	Today    string
}

type deceasedRow struct {
	ID           int
	Name         string
	Sub          string
	Counts       string
	Status       string
	IsOpen       bool
	ToggleURL    string
	PrintURL     string
	EditURL      string
	AddURL       string
	ReopenAction string
	DeleteAction string
	Masses       []deceasedMass
	Amount       string

	Tab        string
	Pool       []poolOrder
	PoolTotal  string
	Handed     []handedOrder
	AddOrders  string
	OrdersForm *ordersForm
	HandForm   *handForm
	Remove     *poolOrder
	Back       string
}

type poolOrder struct {
	ID          int
	OrderedBy   string
	Amount      string
	AmountValue int64
	Accepted    string
	Checked     bool
	PlanURL     string
	RemoveURL   string
}

type handedOrder struct {
	OrderedBy    string
	Amount       string
	To           string
	On           string
	ReturnAction string
}

type ordersForm struct {
	Action   string
	Accepted string
	Today    string
	Rows     []ordersFormRow
	Errors   map[string]string
	CloseURL string
}

type ordersFormRow struct {
	OrderedBy string
	Amount    string
	Error     string
}

type handForm struct {
	Action   string
	IDs      []int
	Count    string
	To       string
	On       string
	Today    string
	Errors   map[string]string
	CloseURL string
}

type deceasedMass struct {
	When      string
	OrderedBy string
	Amount    string
	Outside   bool
	Done      bool
	URL       string
}

func deceasedName(d funeral.Deceased) string {
	return "+ " + d.Name
}

func deceasedSub(d funeral.Deceased) string {
	sub := "zm. " + d.Died().Format("2.1.2006")
	if d.Note != "" {
		sub += " · " + d.Note
	}

	return sub
}

func deceasedCounts(s funeral.Summary) string {
	parts := []string{countOf(s.Masses, "Msza", "Msze", "Mszy")}
	if s.Done > 0 {
		parts = append(parts, countOf(s.Done, "odprawiona", "odprawione", "odprawionych"))
	}
	if s.Planned() > 0 {
		parts = append(parts, countOf(s.Planned(), "zaplanowana", "zaplanowane", "zaplanowanych"))
	}
	if s.Outside > 0 {
		parts = append(parts, strconv.Itoa(s.Outside)+" poza parafią")
	}
	if s.Masses == 0 {
		parts = parts[:0]
	}
	if s.Pool > 0 {
		parts = append(parts, strconv.Itoa(s.Pool)+" bez terminu")
	}
	if s.Handed > 0 {
		parts = append(parts, countOf(s.Handed, "przekazana", "przekazane", "przekazanych")+" poza parafię")
	}
	if len(parts) == 0 {
		return "Brak Mszy"
	}

	return strings.Join(parts, " · ")
}

func (h *handler) funeralDialog(q funeralQuery, current time.Time) (funeralView, error) {
	now := h.now()
	week := current.Format(intentions.DateLayout)
	all, err := funeral.Lists(h.db, now)
	if err != nil {
		return funeralView{}, err
	}

	view := funeralView{
		OpenURL:    funeralURL(week, funeralOpen, 0),
		ClosedURL:  funeralURL(week, funeralClosed, 0),
		ArchiveURL: funeralURL(week, funeralArchive, 0),
		CloseURL:   weekURL(current),
		NewURL:     funeralURL(week, funeralOpen, 0) + "&form=new",
		Search:     q.search,
		Week:       week,
	}
	for _, s := range all {
		switch s.Status {
		case funeral.StatusOpen:
			view.OpenCount++
		case funeral.StatusClosed:
			view.ClosedCount++
		default:
			view.ArchiveCount++
		}
		if s.Deceased.ID == q.open {
			q.tab = statusTab(s.Status)
		}
	}
	view.Tab = q.tab

	var shown []funeral.Summary
	switch q.tab {
	case funeralArchive:
		needle := intentions.Fold(q.search)
		for _, s := range all {
			if s.Status != funeral.StatusArchived {
				continue
			}
			if needle != "" && !strings.Contains(intentions.Fold(s.Deceased.Name+" "+s.Deceased.Note), needle) {
				continue
			}
			if needle == "" && s.Deceased.ID != q.open && len(shown) >= archiveShown {
				continue
			}
			shown = append(shown, s)
		}
		switch {
		case needle != "" && len(shown) == 0:
			view.SearchHint = "Nie znaleziono nikogo o takim nazwisku w archiwum."
		case needle == "" && view.ArchiveCount > archiveShown:
			view.SearchHint = fmt.Sprintf("Pokazano %d ostatnio zakończonych – wpisz nazwisko, aby znaleźć starsze.", archiveShown)
		}
	default:
		want := funeral.StatusOpen
		if q.tab == funeralClosed {
			want = funeral.StatusClosed
		}
		for _, s := range all {
			if s.Status == want {
				shown = append(shown, s)
			}
		}
	}

	for _, s := range shown {
		row, err := h.newDeceasedRow(s, q, week, now)
		if err != nil {
			return funeralView{}, err
		}
		view.Rows = append(view.Rows, row)
	}

	if q.form != "" {
		form := &deceasedForm{
			Title:    "Nowy zmarły",
			Action:   "/funerals",
			CloseURL: funeralURL(week, q.tab, q.open),
			Today:    now.In(intentions.TimeZone).Format(intentions.DateLayout),
			Errors:   q.errors,
		}
		if q.form == "edit" {
			form.Title = "Zmień dane zmarłego"
			form.Action = "/funerals/" + strconv.Itoa(q.open)
			for _, s := range all {
				if s.Deceased.ID == q.open {
					form.Name, form.Died, form.Note = s.Deceased.Name, s.Deceased.DiedOn, s.Deceased.Note
				}
			}
		}
		if q.values != nil {
			form.Name, form.Died, form.Note = q.values.Get("name"), q.values.Get("died"), q.values.Get("note")
		}
		view.Form = form
	}

	return view, nil
}

func statusTab(status funeral.Status) string {
	switch status {
	case funeral.StatusClosed:
		return funeralClosed
	case funeral.StatusArchived:
		return funeralArchive
	default:
		return funeralOpen
	}
}

func (h *handler) newDeceasedRow(s funeral.Summary, q funeralQuery, week string, now time.Time) (deceasedRow, error) {
	id := s.Deceased.ID
	row := deceasedRow{
		ID:       id,
		Name:     deceasedName(s.Deceased),
		Sub:      deceasedSub(s.Deceased),
		Counts:   deceasedCounts(s),
		IsOpen:   q.open == id,
		PrintURL: funeralPrintURL(id) + "?week=" + week,
		EditURL:  funeralURL(week, q.tab, id) + "&form=edit",
		AddURL:   newIntentionURL(intentions.NextWeekStart(now).Format(intentions.DateLayout), "", "") + "&deceased_id=" + strconv.Itoa(id),
	}
	row.ToggleURL = funeralURL(week, q.tab, id) + searchParam(q) + "#z-" + strconv.Itoa(id)
	if row.IsOpen {
		row.ToggleURL = funeralURL(week, q.tab, 0) + searchParam(q)
	}
	if s.Amount > 0 {
		row.Amount = s.Amount.String()
	}

	switch s.Status {
	case funeral.StatusClosed:
		row.Status = "zakończona " + s.ClosedAt.Format("2.1.2006")
		row.ReopenAction = "/funerals/" + strconv.Itoa(id) + "/reopen"
	case funeral.StatusArchived:
		row.Status = "w archiwum · zakończona " + s.ClosedAt.Format("2.1.2006")
		row.ReopenAction = "/funerals/" + strconv.Itoa(id) + "/reopen"
	}
	if s.Empty() {
		row.DeleteAction = "/funerals/" + strconv.Itoa(id) + "/delete"
	}

	if !row.IsOpen {
		return row, nil
	}

	masses, err := funeral.Masses(h.db, id)
	if err != nil {
		return deceasedRow{}, err
	}
	for _, m := range masses {
		at := m.MassAt.In(intentions.TimeZone)
		mass := deceasedMass{
			When:      weekdayShortNames[at.Weekday()] + " " + at.Format("2.1.2006") + ", " + clockLabel(at),
			OrderedBy: m.OrderedBy,
			Outside:   m.IsOutsideParish,
			Done:      at.Before(now),
			URL:       editURL(intentions.WeekStart(at).Format(intentions.DateLayout), m.ID),
		}
		if m.Amount > 0 {
			mass.Amount = m.Amount.String()
		}
		row.Masses = append(row.Masses, mass)
	}

	return row, h.addPool(&row, s, q, week, now)
}

func (h *handler) addPool(row *deceasedRow, s funeral.Summary, q funeralQuery, week string, now time.Time) error {
	id := s.Deceased.ID
	base := funeralURL(week, q.tab, id)
	today := now.In(intentions.TimeZone).Format(intentions.DateLayout)
	upcoming := intentions.NextWeekStart(now).Format(intentions.DateLayout)
	row.Tab = q.tab
	row.AddOrders = base + "&add=1#z-" + strconv.Itoa(id)

	orders, err := funeral.Orders(h.db, id)
	if err != nil {
		return err
	}
	var poolTotal intentions.Grosze
	for _, o := range orders {
		amount := "—"
		if o.Amount > 0 {
			amount = o.Amount.String()
		}
		if !o.InPool() {
			row.Handed = append(row.Handed, handedOrder{
				OrderedBy:    o.OrderedBy,
				Amount:       amount,
				To:           o.HandedTo,
				On:           shortDay(o.HandedOn),
				ReturnAction: "/funerals/" + strconv.Itoa(id) + "/orders/" + strconv.Itoa(o.ID) + "/return",
			})
			continue
		}

		poolTotal += o.Amount
		order := poolOrder{
			ID:          o.ID,
			OrderedBy:   o.OrderedBy,
			Amount:      amount,
			AmountValue: int64(o.Amount),
			Accepted:    shortDay(o.AcceptedOn),
			Checked:     slices.Contains(q.selected, o.ID),
			PlanURL:     newIntentionURL(upcoming, "", "") + "&deceased_id=" + strconv.Itoa(id) + "&order=" + strconv.Itoa(o.ID),
			RemoveURL:   base + "&remove=" + strconv.Itoa(o.ID) + "#z-" + strconv.Itoa(id),
		}
		if q.remove == o.ID {
			remove := order
			row.Remove = &remove
		}
		row.Pool = append(row.Pool, order)
	}
	if len(row.Pool) > 0 {
		row.PoolTotal = countOf(len(row.Pool), "zamówienie", "zamówienia", "zamówień")
		if poolTotal > 0 {
			row.PoolTotal += " · razem " + poolTotal.String()
		}
	}

	closeURL := base + "#z-" + strconv.Itoa(id)
	row.Back = closeURL
	if q.add {
		form := &ordersForm{
			Action:   "/funerals/" + strconv.Itoa(id) + "/orders",
			Accepted: today,
			Today:    today,
			Errors:   q.postedErrs,
			CloseURL: closeURL,
		}
		if q.posted != nil {
			form.Accepted = q.posted.Get("accepted")
			by, amounts := q.posted["ordered_by"], q.posted["amount"]
			for i := range max(len(by), len(amounts)) {
				r := ordersFormRow{}
				if i < len(by) {
					r.OrderedBy = by[i]
				}
				if i < len(amounts) {
					r.Amount = amounts[i]
				}
				r.Error = q.postedErrs["row"+strconv.Itoa(i)]
				form.Rows = append(form.Rows, r)
			}
		}
		for len(form.Rows) < 5 {
			form.Rows = append(form.Rows, ordersFormRow{})
		}
		row.OrdersForm = form
	}

	if q.hand {
		var ids []int
		for _, o := range row.Pool {
			if o.Checked {
				ids = append(ids, o.ID)
			}
		}
		if len(ids) > 0 {
			form := &handForm{
				Action:   "/funerals/" + strconv.Itoa(id) + "/orders/handover",
				IDs:      ids,
				Count:    countOf(len(ids), "zamówienie", "zamówienia", "zamówień"),
				On:       today,
				Today:    today,
				Errors:   q.postedErrs,
				CloseURL: closeURL,
			}
			if q.posted != nil {
				form.To, form.On = q.posted.Get("to"), q.posted.Get("on")
			}
			row.HandForm = form
		}
	}

	return nil
}

func shortDay(value string) string {
	day, err := time.ParseInLocation(intentions.DateLayout, value, intentions.TimeZone)
	if err != nil {
		return ""
	}

	return day.Format("2.1.2006")
}

func searchParam(q funeralQuery) string {
	if q.tab != funeralArchive || q.search == "" {
		return ""
	}

	return "&q=" + url.QueryEscape(q.search)
}

func funeralPrintURL(id int) string {
	return "/funerals/" + strconv.Itoa(id) + "/print"
}

func (h *handler) funeralID(w http.ResponseWriter, r *http.Request) (int, bool) {
	id, err := strconv.Atoi(chi.URLParam(r, "id"))
	if err != nil || id <= 0 {
		http.Error(w, "nieprawidłowy identyfikator zmarłego", http.StatusBadRequest)
		return 0, false
	}

	return id, true
}

func (h *handler) saveDeceased(w http.ResponseWriter, r *http.Request) {
	id := 0
	if chi.URLParam(r, "id") != "" {
		var ok bool
		id, ok = h.funeralID(w, r)
		if !ok {
			return
		}
	}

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

	d := funeral.Deceased{
		ID:     id,
		Name:   strings.TrimSpace(r.PostForm.Get("name")),
		DiedOn: strings.TrimSpace(r.PostForm.Get("died")),
		Note:   strings.TrimSpace(r.PostForm.Get("note")),
	}
	errs := funeral.Check(d.Name, d.DiedOn, d.Note, h.today())
	if len(errs) > 0 {
		form := "new"
		if id > 0 {
			form = "edit"
		}
		q := funeralQuery{tab: funeralOpen, open: id, form: form, values: r.PostForm, errors: errs}
		h.renderWeek(w, http.StatusUnprocessableEntity, start, weekState{funeral: &q})
		return
	}

	if id == 0 {
		err = funeral.Create(h.db, &d, h.now())
	} else {
		err = funeral.Update(h.db, d)
	}
	if errors.Is(err, funeral.ErrNotFound) {
		http.Error(w, "nie znaleziono zmarłego", http.StatusNotFound)
		return
	}
	if err != nil {
		log.Printf("error saving deceased %d: %v", id, err)
		serverError(w)
		return
	}

	week := start.Format(intentions.DateLayout)
	http.Redirect(w, r, funeralURL(week, funeralOpen, d.ID)+"#z-"+strconv.Itoa(d.ID), http.StatusSeeOther)
}

func (h *handler) reopenDeceased(w http.ResponseWriter, r *http.Request) {
	h.deceasedAction(w, r, func(id int) error { return funeral.Reopen(h.db, id, h.now()) }, true)
}

func (h *handler) deleteDeceased(w http.ResponseWriter, r *http.Request) {
	h.deceasedAction(w, r, func(id int) error { return funeral.Delete(h.db, id) }, false)
}

func (h *handler) deceasedAction(w http.ResponseWriter, r *http.Request, action func(id int) error, keepOpen bool) {
	id, ok := h.funeralID(w, r)
	if !ok {
		return
	}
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

	err = action(id)
	switch {
	case errors.Is(err, funeral.ErrNotFound):
		http.Error(w, "nie znaleziono zmarłego", http.StatusNotFound)
		return
	case errors.Is(err, funeral.ErrNotEmpty):
		http.Error(w, "nie można usunąć zmarłego, który ma zapisane Msze", http.StatusConflict)
		return
	case err != nil:
		log.Printf("error changing deceased %d: %v", id, err)
		serverError(w)
		return
	}

	week := start.Format(intentions.DateLayout)
	target := funeralURL(week, funeralOpen, 0)
	if keepOpen {
		target = funeralURL(week, funeralOpen, id) + "#z-" + strconv.Itoa(id)
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
}

type deceasedOption struct {
	ID      int
	Name    string
	Meta    string
	Checked bool
	Pool    []poolChoice
}

type poolChoice struct {
	ID        int
	Label     string
	OrderedBy string
	Amount    string
	Accepted  string
	Selected  bool
}

func (h *handler) prepareFuneralForm(form *formView) error {
	all, err := funeral.Lists(h.db, h.now())
	if err != nil {
		return err
	}

	form.DeceasedOptions = form.DeceasedOptions[:0]
	for _, s := range all {
		if s.Status != funeral.StatusOpen && s.Deceased.ID != form.DeceasedID {
			continue
		}
		meta := deceasedSub(s.Deceased)
		if s.Masses > 0 {
			meta += " · " + countOf(s.Masses, "Msza", "Msze", "Mszy")
		}
		if s.Pool > 0 {
			meta += " · " + strconv.Itoa(s.Pool) + " w puli"
		}
		option := deceasedOption{
			ID:      s.Deceased.ID,
			Name:    s.Deceased.Name,
			Meta:    meta,
			Checked: !form.NewDeceased && s.Deceased.ID == form.DeceasedID,
		}
		if option.Checked && form.IsFuneral && form.EditID == 0 && strings.TrimSpace(form.Content) == "" {
			form.Content = "+ " + s.Deceased.Name
		}
		if s.Pool > 0 && form.OffersPool() {
			orders, err := funeral.Orders(h.db, s.Deceased.ID)
			if err != nil {
				return err
			}
			for _, o := range orders {
				if !o.InPool() {
					continue
				}
				choice := poolChoice{
					ID:        o.ID,
					Label:     o.OrderedBy,
					OrderedBy: o.OrderedBy,
					Amount:    o.Amount.FormValue(),
					Accepted:  o.AcceptedOn,
					Selected:  option.Checked && o.ID == form.OrderID,
				}
				if o.Amount > 0 {
					choice.Label += " · " + o.Amount.String()
				}
				if day := shortDay(o.AcceptedOn); day != "" {
					choice.Label += " · przyjęto " + day
				}
				if choice.Selected && form.prefillOrder {
					form.OrderedBy, form.Amount, form.AcceptedOn = o.OrderedBy, choice.Amount, o.AcceptedOn
				}
				option.Pool = append(option.Pool, choice)
			}
		}
		form.DeceasedOptions = append(form.DeceasedOptions, option)
	}

	return nil
}

func (h *handler) seriesFirstMass(s gregorian.Summary) (intentions.Intention, error) {
	if len(s.Masses) == 0 {
		return intentions.Intention{}, nil
	}

	var first intentions.Intention
	err := h.db.Limit(1).Find(&first, s.Masses[0].ID).Error

	return first, err
}

func (h *handler) funeralPrintPage(w http.ResponseWriter, r *http.Request) {
	id, ok := h.funeralID(w, r)
	if !ok {
		return
	}
	d, err := funeral.Find(h.db, id)
	if errors.Is(err, funeral.ErrNotFound) {
		http.Error(w, "nie znaleziono zmarłego", http.StatusNotFound)
		return
	}
	if err != nil {
		log.Printf("error loading deceased %d: %v", id, err)
		serverError(w)
		return
	}

	query := r.URL.Query()
	week := intentions.NextWeekStart(h.now()).Format(intentions.DateLayout)
	if day, err := time.ParseInLocation(intentions.DateLayout, query.Get("week"), intentions.TimeZone); err == nil {
		week = intentions.WeekStart(day).Format(intentions.DateLayout)
	}
	opts := parseListOptions(query)

	pdfQuery := url.Values{"set": {"1"}}
	for name, on := range map[string]bool{"amount": opts.amount, "pool": opts.pool, "handed": opts.handed} {
		if on {
			pdfQuery.Set(name, "1")
		}
	}

	renderPreview(w, previewView{
		Title:     "Msze za " + deceasedName(d),
		BackURL:   funeralURL(week, funeralOpen, id) + "#z-" + strconv.Itoa(id),
		BackLabel: "Wróć do listy",
		Note:      "MSZE ZA " + strings.ToUpper(deceasedName(d)) + " · A4 pionowo",
		PDFURL:    "/funerals/" + strconv.Itoa(id) + "/list.pdf?" + pdfQuery.Encode(),
		Action:    funeralPrintURL(id),
		Hidden:    []previewField{{Name: "set", Value: "1"}, {Name: "week", Value: week}},
		Checks: []previewCheck{
			{Name: "pool", Label: "Zamówienia bez terminu", Checked: opts.pool},
			{Name: "handed", Label: "Przekazane poza parafię", Checked: opts.handed},
			{Name: "amount", Label: "Ofiary", Checked: opts.amount},
		},
	})
}

func (h *handler) funeralPDF(w http.ResponseWriter, r *http.Request) {
	id, ok := h.funeralID(w, r)
	if !ok {
		return
	}
	d, err := funeral.Find(h.db, id)
	if errors.Is(err, funeral.ErrNotFound) {
		http.Error(w, "nie znaleziono zmarłego", http.StatusNotFound)
		return
	}
	if err != nil {
		log.Printf("error loading deceased %d: %v", id, err)
		serverError(w)
		return
	}

	masses, err := funeral.Masses(h.db, id)
	if err != nil {
		log.Printf("error loading masses of deceased %d: %v", id, err)
		serverError(w)
		return
	}
	setting, err := settings.Load(h.db)
	if err != nil {
		log.Printf("error loading settings: %v", err)
		serverError(w)
		return
	}

	orders, err := funeral.Orders(h.db, id)
	if err != nil {
		log.Printf("error loading orders of deceased %d: %v", id, err)
		serverError(w)
		return
	}

	view := newFuneralListView(d, masses, orders, parseListOptions(r.URL.Query()))
	view.ParishName = setting.ParishName
	view.Address = setting.Address

	var buf bytes.Buffer
	err = writeFuneralPDF(&buf, view)
	if err != nil {
		log.Printf("error generating the list of deceased %d: %v", id, err)
		serverError(w)
		return
	}

	writePDFResponse(w, &buf, "msze-za-"+fileSlug(d.Name)+".pdf")
}

type listOptions struct {
	amount bool
	pool   bool
	handed bool
}

func parseListOptions(query url.Values) listOptions {
	if query.Get("set") != "1" {
		return listOptions{pool: true, handed: true}
	}

	return listOptions{amount: query.Get("amount") == "1", pool: query.Get("pool") == "1", handed: query.Get("handed") == "1"}
}

func newFuneralListView(d funeral.Deceased, masses []intentions.Intention, orders []funeral.Order, opts listOptions) funeralListView {
	sub := "zm. " + longDate(d.Died())
	if d.Note != "" {
		sub += " · " + d.Note
	}

	view := funeralListView{Name: deceasedName(d), Sub: sub, ShowAmount: opts.amount}
	for _, m := range masses {
		at := m.MassAt.In(intentions.TimeZone)
		row := funeralListRow{
			When:      strings.ToLower(weekdayShortNames[at.Weekday()]) + ". " + at.Format("2.1.2006") + ", " + clockLabel(at),
			OrderedBy: m.OrderedBy,
			Amount:    "—",
		}
		if m.IsOutsideParish {
			row.Note = "poza parafią"
			view.Outside++
		}
		if m.Amount > 0 {
			row.Amount = m.Amount.String()
			view.Total += m.Amount
		}
		view.Rows = append(view.Rows, row)
		view.Dated++
	}

	for _, inPool := range []bool{true, false} {
		if inPool && !opts.pool || !inPool && !opts.handed {
			continue
		}
		for _, o := range orders {
			if o.InPool() != inPool {
				continue
			}
			row := funeralListRow{OrderedBy: o.OrderedBy, Amount: "—", Note: "termin do ustalenia"}
			if inPool {
				view.Pool++
			} else {
				row.Note = "przekazana: " + o.HandedTo
				if day := shortDay(o.HandedOn); day != "" {
					row.Note += ", " + day
				}
				view.Handed++
			}
			if o.Amount > 0 {
				row.Amount = o.Amount.String()
				view.Total += o.Amount
			}
			view.Rows = append(view.Rows, row)
		}
	}

	return view
}

func fileSlug(name string) string {
	var b strings.Builder
	dash := false
	for _, r := range intentions.Fold(name) {
		switch {
		case r >= 'a' && r <= 'z' || r >= '0' && r <= '9':
			b.WriteRune(r)
			dash = false
		case !dash && b.Len() > 0:
			b.WriteByte('-')
			dash = true
		}
	}

	return strings.TrimSuffix(b.String(), "-")
}

const orderedByMax = 200

func (h *handler) funeralForm(w http.ResponseWriter, r *http.Request) (int, time.Time, bool) {
	id, ok := h.funeralID(w, r)
	if !ok {
		return 0, time.Time{}, false
	}
	err := r.ParseForm()
	if err != nil {
		http.Error(w, "nieprawidłowe dane formularza", http.StatusBadRequest)
		return 0, time.Time{}, false
	}
	start, err := postedWeekStart(r)
	if err != nil {
		http.Error(w, "nieprawidłowa data tygodnia, oczekiwano RRRR-MM-DD", http.StatusBadRequest)
		return 0, time.Time{}, false
	}

	return id, start, true
}

func (h *handler) funeralDone(w http.ResponseWriter, r *http.Request, start time.Time, id int, err error) {
	switch {
	case errors.Is(err, funeral.ErrNotFound):
		http.Error(w, "nie znaleziono zmarłego", http.StatusNotFound)
	case errors.Is(err, funeral.ErrOrderTaken):
		http.Error(w, "tego zamówienia nie ma już w puli", http.StatusConflict)
	case err != nil:
		log.Printf("error changing the orders of deceased %d: %v", id, err)
		serverError(w)
	default:
		week := start.Format(intentions.DateLayout)
		http.Redirect(w, r, funeralURL(week, funeralOpen, id)+"#z-"+strconv.Itoa(id), http.StatusSeeOther)
	}
}

func (h *handler) addOrders(w http.ResponseWriter, r *http.Request) {
	id, start, ok := h.funeralForm(w, r)
	if !ok {
		return
	}

	errs := make(map[string]string)
	accepted := strings.TrimSpace(r.PostForm.Get("accepted"))
	if day, err := time.ParseInLocation(intentions.DateLayout, accepted, intentions.TimeZone); err != nil {
		errs["accepted"] = "Podaj datę przyjęcia (RRRR-MM-DD)."
	} else if day.Format(intentions.DateLayout) > h.today() {
		errs["accepted"] = "Data przyjęcia nie może być późniejsza niż dzisiaj."
	}

	by, amounts := r.PostForm["ordered_by"], r.PostForm["amount"]
	var orders []funeral.Order
	for i := range max(len(by), len(amounts)) {
		var orderedBy, amountText string
		if i < len(by) {
			orderedBy = strings.TrimSpace(by[i])
		}
		if i < len(amounts) {
			amountText = strings.TrimSpace(amounts[i])
		}
		if orderedBy == "" && amountText == "" {
			continue
		}

		amount, err := intentions.ParseGrosze(amountText)
		switch {
		case orderedBy == "":
			errs["row"+strconv.Itoa(i)] = "Wpisz, od kogo jest zamówienie."
		case utf8.RuneCountInString(orderedBy) > orderedByMax:
			errs["row"+strconv.Itoa(i)] = fmt.Sprintf("„Od kogo”: maksymalnie %d znaków.", orderedByMax)
		case err != nil:
			errs["row"+strconv.Itoa(i)] = intentions.AmountMessage(err)
		}
		orders = append(orders, funeral.Order{OrderedBy: orderedBy, Amount: amount, AcceptedOn: accepted})
	}
	if len(orders) == 0 && len(errs) == 0 {
		errs["rows"] = "Wpisz przynajmniej jedno zamówienie."
	}

	if len(errs) > 0 {
		q := funeralQuery{tab: funeralOpen, open: id, add: true, posted: r.PostForm, postedErrs: errs}
		h.renderWeek(w, http.StatusUnprocessableEntity, start, weekState{funeral: &q})
		return
	}

	h.funeralDone(w, r, start, id, funeral.AddOrders(h.db, id, orders, h.now()))
}

func (h *handler) handOverOrders(w http.ResponseWriter, r *http.Request) {
	id, start, ok := h.funeralForm(w, r)
	if !ok {
		return
	}

	var ids []int
	for _, param := range r.PostForm["order"] {
		orderID, err := strconv.Atoi(param)
		if err != nil || orderID <= 0 {
			http.Error(w, "nieprawidłowy identyfikator zamówienia", http.StatusBadRequest)
			return
		}
		ids = append(ids, orderID)
	}
	if len(ids) == 0 {
		http.Error(w, "nie zaznaczono zamówień", http.StatusBadRequest)
		return
	}

	to := strings.TrimSpace(r.PostForm.Get("to"))
	on := strings.TrimSpace(r.PostForm.Get("on"))
	errs := make(map[string]string)
	switch {
	case to == "":
		errs["to"] = "Wpisz, komu przekazano Msze."
	case utf8.RuneCountInString(to) > orderedByMax:
		errs["to"] = fmt.Sprintf("Maksymalnie %d znaków.", orderedByMax)
	}
	if day, err := time.ParseInLocation(intentions.DateLayout, on, intentions.TimeZone); err != nil {
		errs["on"] = "Podaj datę przekazania (RRRR-MM-DD)."
	} else if day.Format(intentions.DateLayout) > h.today() {
		errs["on"] = "Data przekazania nie może być późniejsza niż dzisiaj."
	}
	if len(errs) > 0 {
		q := funeralQuery{tab: funeralOpen, open: id, hand: true, selected: ids, posted: r.PostForm, postedErrs: errs}
		h.renderWeek(w, http.StatusUnprocessableEntity, start, weekState{funeral: &q})
		return
	}

	h.funeralDone(w, r, start, id, funeral.HandOver(h.db, id, ids, to, on))
}

func (h *handler) orderID(w http.ResponseWriter, r *http.Request) (int, bool) {
	id, err := strconv.Atoi(chi.URLParam(r, "order"))
	if err != nil || id <= 0 {
		http.Error(w, "nieprawidłowy identyfikator zamówienia", http.StatusBadRequest)
		return 0, false
	}

	return id, true
}

func (h *handler) returnOrder(w http.ResponseWriter, r *http.Request) {
	id, start, ok := h.funeralForm(w, r)
	if !ok {
		return
	}
	orderID, ok := h.orderID(w, r)
	if !ok {
		return
	}

	h.funeralDone(w, r, start, id, funeral.ReturnToPool(h.db, id, orderID))
}

func (h *handler) deleteOrder(w http.ResponseWriter, r *http.Request) {
	id, start, ok := h.funeralForm(w, r)
	if !ok {
		return
	}
	orderID, ok := h.orderID(w, r)
	if !ok {
		return
	}

	h.funeralDone(w, r, start, id, funeral.DeleteOrder(h.db, id, orderID))
}
