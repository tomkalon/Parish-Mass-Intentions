package web

import (
	"bytes"
	"cmp"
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
	"gorm.io/gorm"

	"go-parafia/internal/funeral"
	"go-parafia/internal/gregorian"
	"go-parafia/internal/intentions"
	"go-parafia/internal/settings"
	"go-parafia/internal/trash"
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
	compose  bool
	plan     bool
	add      bool
	placed   int
	saved    int

	editOrder       int
	deleteOrder     int
	deleteDeceased  bool
	archiveDeceased bool
	archived        int
	seriesOrders    int
	planHanded      int

	undo    string
	undoIDs []int
	undoTo  string
	undoOn  string

	posted     url.Values
	postedErrs map[string]string
}

func parseFuneralQuery(query url.Values) (funeralQuery, error) {
	q := funeralQuery{tab: cmp.Or(query.Get("tab"), funeralOpen), search: strings.TrimSpace(query.Get("q")), form: query.Get("form")}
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
	q.undo = query.Get("undo")
	if q.undo != "" {
		ids, ok := positiveInts(query["u"])
		if !ok || len(ids) == 0 || q.undo != "delete" && q.undo != "return" && q.undo != "hand" {
			return funeralQuery{}, errInvalidFuneral
		}
		q.undoIDs, q.undoTo, q.undoOn = ids, query.Get("to"), query.Get("on")
	}
	q.hand = query.Get("hand") == "1" && len(q.selected) > 0
	q.compose = query.Get("compose") == "1" && len(q.selected) > 0
	q.plan = query.Get("plan") == "1" && len(q.selected) > 0
	if param := query.Get("placed"); param != "" {
		id, err := strconv.Atoi(param)
		if err != nil || id <= 0 {
			return funeralQuery{}, errInvalidFuneral
		}
		q.placed = id
	}
	q.saved, _ = strconv.Atoi(query.Get("saved"))
	q.add = query.Get("add") == "1"
	q.deleteDeceased = query.Get("deldeceased") == "1"
	q.archiveDeceased = query.Get("archdeceased") == "1"
	for param, target := range map[string]*int{"editorder": &q.editOrder, "delorder": &q.deleteOrder, "archived": &q.archived, "gorders": &q.seriesOrders, "planhanded": &q.planHanded} {
		if value := query.Get(param); value != "" {
			id, err := strconv.Atoi(value)
			if err != nil || id <= 0 {
				return funeralQuery{}, errInvalidFuneral
			}
			*target = id
		}
	}
	if (q.hand || q.compose || q.plan || q.undo != "" || q.add || q.deleteDeceased || q.archiveDeceased || q.seriesOrders > 0 || q.planHanded > 0 || q.editOrder > 0 || q.deleteOrder > 0 || q.placed > 0) && q.open == 0 {
		return funeralQuery{}, errInvalidFuneral
	}

	return q, nil
}

func funeralURL(week, tab string, open int) string {
	target := "/funerals?week=" + week
	if tab != funeralOpen {
		target += "&tab=" + tab
	}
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

type funeralView struct {
	Topbar topbarView

	Tab          string
	OpenURL      string
	ClosedURL    string
	ArchiveURL   string
	BackURL      string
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
	Undo         *poolUndo
	Placed       *savedNotice
}

func (v funeralView) HasDialog() bool {
	return v.Form != nil
}

func (v funeralView) HasInlineForm() bool {
	for _, row := range v.Rows {
		if row.OrdersForm != nil || row.HandForm != nil || row.OrderEdit != nil || row.OrderDelete != nil || row.DeleteConfirm != nil || row.ArchiveConfirm != nil || row.Compose != nil || row.SeriesOrders != nil || row.HandedPlan != nil {
			return true
		}
	}

	return false
}

type poolUndo struct {
	Text   string
	Action string
	Fields []previewField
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

	OldName string
	Renames int64
	Rename  bool
}

type deceasedRow struct {
	ID           int
	Name         string
	Sub          string
	Chips        []funeralChip
	MassesLabel  string
	SheetDay     string
	SheetMonth   string
	SheetStatus  string
	Status       string
	IsOpen       bool
	ToggleURL    string
	PrintURL     string
	EditURL      string
	AddURL       string
	ReopenAction string
	DeleteAction string
	DeleteURL    string
	ArchiveURL   string
	Unarchive    string
	Masses       []deceasedMass
	Amount       string

	DeleteConfirm  *confirmBox
	ArchiveConfirm *confirmBox
	Compose        *composeChoice
	SeriesOrders   *seriesOrdersForm
	HandedPlan     *handedPlanForm
	OrderEdit      *orderEditForm
	OrderDelete    *confirmBox

	Tab        string
	Pool       []poolOrder
	PoolTotal  string
	Handed     []handedOrder
	AddOrders  string
	OrdersForm *ordersForm
	HandForm   *handForm
	Back       string
}

type poolOrder struct {
	Number      int
	ID          int
	OrderedBy   string
	Amount      string
	AmountValue int64
	Accepted    string
	Checked     bool
	PlanURL     string
	EditURL     string
	DeleteURL   string
}

type handedOrder struct {
	Number       int
	OrderedBy    string
	Amount       string
	To           string
	On           string
	ReturnAction string
	EditURL      string
	PlanURL      string
}

type handedPlanForm struct {
	Week      string
	RowID     int
	Action    string
	OrderedBy string
	To        string
	Day       string
	Times     []timeOption
	CloseURL  string
}

type confirmBox struct {
	Week     string
	Action   string
	Title    string
	Note     string
	Warning  string
	Confirm  string
	CloseURL string
	Plain    bool
}

type orderEditForm struct {
	Week      string
	RowID     int
	Action    string
	OrderedBy string
	Amount    string
	Accepted  string
	Handed    bool
	To        string
	On        string
	Today     string
	Errors    map[string]string
	CloseURL  string
}

type ordersForm struct {
	Filled   string
	Token    string
	Action   string
	Accepted string
	Today    string
	Rows     []ordersFormRow
	Errors   map[string]string
	CloseURL string
}

type ordersFormRow struct {
	Number    int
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
	Number    int
	When      string
	OrderedBy string
	Amount    string
	Outside   bool
	Done      bool
	Series    bool
	URL       string
	OrdersURL string
	HandedTo  string
	Progress  int
}

type deceasedEntry struct {
	First    intentions.Intention
	Last     intentions.Intention
	Count    int
	Amount   intentions.Grosze
	SeriesID int
}

func groupMasses(masses []intentions.Intention) []deceasedEntry {
	var entries []deceasedEntry
	index := make(map[int]int)
	for _, m := range masses {
		if m.SeriesID > 0 {
			if i, ok := index[m.SeriesID]; ok {
				entries[i].Last = m
				entries[i].Count++
				entries[i].Amount += m.Amount
				continue
			}
			index[m.SeriesID] = len(entries)
		}
		entries = append(entries, deceasedEntry{First: m, Last: m, Count: 1, Amount: m.Amount, SeriesID: m.SeriesID})
	}

	return entries
}

func seriesSpan(e deceasedEntry) string {
	first := e.First.MassAt.In(intentions.TimeZone)
	last := e.Last.MassAt.In(intentions.TimeZone)
	if first.Format(intentions.DateLayout) == last.Format(intentions.DateLayout) {
		return first.Format("2.1.2006")
	}

	return first.Format("2.1") + " – " + last.Format("2.1.2006")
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

type funeralChip struct {
	Text string
	Kind string
}

func deceasedChips(s funeral.Summary) []funeralChip {
	var chips []funeralChip
	if s.Masses > 0 {
		text := countOf(s.Masses, "Msza", "Msze", "Mszy")
		switch {
		case s.Done == s.Masses:
			text += " · odprawione"
		case s.Done > 0:
			text += " · " + countOf(s.Done, "odprawiona", "odprawione", "odprawionych")
		}
		chips = append(chips, funeralChip{Text: text})
	}
	switch {
	case s.Series == 1:
		chips = append(chips, funeralChip{Text: "gregorianka " + strconv.Itoa(s.Gregorian) + "/30", Kind: "gregorian"})
	case s.Series > 1:
		chips = append(chips, funeralChip{Text: countOf(s.Series, "gregorianka", "gregorianki", "gregorianek"), Kind: "gregorian"})
	}
	if s.Pool > 0 {
		chips = append(chips, funeralChip{Text: strconv.Itoa(s.Pool) + " bez terminu", Kind: "pool"})
	}
	if s.Handed > 0 {
		chips = append(chips, funeralChip{Text: countOf(s.Handed, "przekazana", "przekazane", "przekazanych") + " poza parafię"})
	}
	if len(chips) == 0 {
		chips = append(chips, funeralChip{Text: "Brak Mszy"})
	}
	if s.Amount > 0 {
		chips = append(chips, funeralChip{Text: "ofiary " + s.Amount.String()})
	}

	return chips
}

var romanMonths = [...]string{"I", "II", "III", "IV", "V", "VI", "VII", "VIII", "IX", "X", "XI", "XII"}

func deathSheet(d funeral.Deceased) (string, string) {
	died := d.Died()
	if died.IsZero() {
		return "—", ""
	}

	return strconv.Itoa(died.Day()), romanMonths[died.Month()-1]
}

func sheetStatus(status funeral.Status) string {
	switch status {
	case funeral.StatusClosed:
		return "done"
	case funeral.StatusArchived:
		return "archive"
	default:
		return "open"
	}
}

func (h *handler) funeralsPage(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()

	start, err := h.weekStart(query)
	if err != nil {
		http.Error(w, "nieprawidłowa data tygodnia, oczekiwano RRRR-MM-DD", http.StatusBadRequest)
		return
	}
	q, err := parseFuneralQuery(query)
	if err != nil {
		http.Error(w, "nieprawidłowe parametry listy „Po pogrzebie”, oczekiwano tab=open|done|archive[&deceased=ID][&q=…][&form=new|edit]", http.StatusBadRequest)
		return
	}

	upcoming := intentions.NextWeekStart(h.now()).Format(intentions.DateLayout)
	if q.plan {
		http.Redirect(w, r, placingURL(upcoming, q.selected), http.StatusSeeOther)
		return
	}

	h.renderFunerals(w, http.StatusOK, start, q)
}

func (h *handler) renderFunerals(w http.ResponseWriter, status int, start time.Time, q funeralQuery) {
	view, err := h.funeralList(q, start)
	if err != nil {
		log.Printf("error loading the deceased lists: %v", err)
		serverError(w)
		return
	}

	setting, err := settings.Load(h.db)
	if err != nil {
		log.Printf("error loading settings: %v", err)
	}
	view.QuickAmounts = quickAmountOptions(setting.QuickAmounts, "")
	view.Topbar = newTopbarView(setting, h.backups.State(), h.now())
	view.Topbar.Week = view.Week
	view.Topbar.Draft = h.draftNotice()
	view.Topbar.Nav = h.railNav(view.Week, railFuneral)

	render(w, status, funeralsTemplate, view)
}

func (h *handler) funeralList(q funeralQuery, current time.Time) (funeralView, error) {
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
		BackURL:    weekURL(current),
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

	if q.placed > 0 {
		var placed []intentions.Intention
		err = h.db.Where("id = ? AND deceased_id = ?", q.placed, q.open).Limit(1).Find(&placed).Error
		if err != nil {
			return funeralView{}, err
		}
		if len(placed) > 0 {
			week := intentions.WeekStart(placed[0].MassAt).Format(intentions.DateLayout)
			text := placedText(placed[0])
			if placed[0].IsGregorian {
				text = gregorianPlacedText(placed[0])
			}
			view.Placed = &savedNotice{Text: text, URL: shownInWeekURL(week, placed[0].ID, listOrigin{Kind: fromFunerals, ID: q.open})}
		}
	} else {
		view.Placed = h.savedNotice(q.saved, listOrigin{Kind: fromFunerals, ID: q.open})
	}
	view.Undo, err = h.poolUndo(q)
	if err != nil {
		return funeralView{}, err
	}
	if view.Undo == nil {
		view.Undo, err = h.archivedUndo(q)
		if err != nil {
			return funeralView{}, err
		}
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
					form.OldName = s.Deceased.Name
				}
			}
			form.Renames, err = funeral.MassesNamed(h.db, q.open, form.OldName)
			if err != nil {
				return funeralView{}, err
			}
			form.Rename = true
		}
		if q.values != nil {
			form.Name, form.Died, form.Note = q.values.Get("name"), q.values.Get("died"), q.values.Get("note")
			form.Rename = q.values.Get("rename_masses") == "1"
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
		Chips:    deceasedChips(s),
		IsOpen:   q.open == id,
		PrintURL: funeralPrintURL(id) + "?week=" + week,
		EditURL:  funeralURL(week, q.tab, id) + "&form=edit",
		AddURL:   massForURL(intentions.NextWeekStart(now).Format(intentions.DateLayout), id),
	}
	row.MassesLabel = countOf(s.Masses, "Msza", "Msze", "Mszy")
	if s.Done > 0 {
		row.MassesLabel += " · " + countOf(s.Done, "odprawiona", "odprawione", "odprawionych")
	}
	row.SheetDay, row.SheetMonth = deathSheet(s.Deceased)
	row.SheetStatus = sheetStatus(s.Status)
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
		if s.Manual {
			row.Status = "w archiwum od " + s.ClosedAt.Format("2.1.2006")
			row.ReopenAction = ""
			row.Unarchive = "/funerals/" + strconv.Itoa(id) + "/unarchive"
		}
	}
	if s.Status != funeral.StatusArchived {
		row.ArchiveURL = funeralURL(week, q.tab, id) + "&archdeceased=1#z-" + strconv.Itoa(id)
	}
	if s.Empty() {
		row.DeleteAction = "/funerals/" + strconv.Itoa(id) + "/delete"
		row.DeleteURL = funeralURL(week, q.tab, id) + "&deldeceased=1#z-" + strconv.Itoa(id)
	}

	if !row.IsOpen {
		return row, nil
	}
	if q.deleteDeceased && row.DeleteAction != "" {
		row.DeleteConfirm = &confirmBox{
			Week:     week,
			Action:   row.DeleteAction,
			Title:    "Usunąć zmarłego „" + s.Deceased.Name + "” z listy?",
			Note:     "Lista jest pusta – nie ma na niej Mszy ani zamówień. Imię, data śmierci i uwaga zostaną usunięte na stałe, tego nie da się cofnąć.",
			Confirm:  "Tak, usuń zmarłego",
			CloseURL: funeralURL(week, q.tab, id) + "#z-" + strconv.Itoa(id),
		}
	}

	if q.archiveDeceased && row.ArchiveURL != "" {
		row.ArchiveConfirm = &confirmBox{
			Week:     week,
			Action:   "/funerals/" + strconv.Itoa(id) + "/archive?tab=" + q.tab,
			Title:    "Przenieść „" + s.Deceased.Name + "” do archiwum?",
			Note:     "Msze zostają w tygodniach, a listę dalej można otworzyć i wydrukować z zakładki „Archiwum”. Dodanie nowej Mszy za tego zmarłego otworzy listę ponownie.",
			Warning:  archiveWarning(s, now),
			Confirm:  "Tak, przenieś do archiwum",
			CloseURL: funeralURL(week, q.tab, id) + "#z-" + strconv.Itoa(id),
			Plain:    true,
		}
	}

	masses, err := funeral.Masses(h.db, id)
	if err != nil {
		return deceasedRow{}, err
	}
	handedTo, err := funeral.HandedMasses(h.db, id)
	if err != nil {
		return deceasedRow{}, err
	}
	for _, e := range groupMasses(masses) {
		at := e.First.MassAt.In(intentions.TimeZone)
		mass := deceasedMass{
			Number:    len(row.Masses) + 1,
			When:      weekdayShortNames[at.Weekday()] + " " + at.Format("2.1.2006") + ", " + clockLabel(at),
			OrderedBy: e.First.OrderedBy,
			Outside:   e.First.IsOutsideParish,
			Done:      e.Last.MassAt.Before(now),
			URL:       editURL(intentions.WeekStart(at).Format(intentions.DateLayout), e.First.ID) + listOrigin{Kind: fromFunerals, ID: id}.param(),
			HandedTo:  handedTo[e.First.ID],
		}
		if e.SeriesID > 0 {
			mass.When = "Msze gregoriańskie (" + strconv.Itoa(e.Count) + "/30) · " + seriesSpan(e)
			mass.URL = gregorianURL(week, seriesActive, e.SeriesID) + listOrigin{Kind: fromFunerals, ID: id}.param() + "#s-" + strconv.Itoa(e.SeriesID)
			mass.Series = true
			mass.Progress = e.Count
			mass.OrdersURL = funeralURL(week, q.tab, id) + "&gorders=" + strconv.Itoa(e.SeriesID) + "#z-" + strconv.Itoa(id)
			if q.seriesOrders == e.SeriesID {
				row.SeriesOrders, err = h.newSeriesOrdersForm(id, e.SeriesID, week, funeralURL(week, q.tab, id)+"#z-"+strconv.Itoa(id))
				if err != nil {
					return deceasedRow{}, err
				}
			}
		}
		if e.Amount > 0 {
			mass.Amount = e.Amount.String()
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
		orderPath := "/funerals/" + strconv.Itoa(id) + "/orders/" + strconv.Itoa(o.ID)
		anchor := "#z-" + strconv.Itoa(id)
		if q.editOrder == o.ID {
			row.OrderEdit = newOrderEditForm(o, orderPath, base+anchor, today, week, q)
		}
		if !o.InPool() {
			row.Handed = append(row.Handed, handedOrder{
				Number:       len(row.Handed) + 1,
				OrderedBy:    o.OrderedBy,
				Amount:       amount,
				To:           o.HandedTo,
				On:           shortDay(o.HandedOn),
				ReturnAction: orderPath + "/return",
				EditURL:      base + "&editorder=" + strconv.Itoa(o.ID) + anchor,
				PlanURL:      base + "&planhanded=" + strconv.Itoa(o.ID) + anchor,
			})
			if q.planHanded == o.ID {
				row.HandedPlan = &handedPlanForm{
					Week:      week,
					RowID:     id,
					Action:    orderPath + "/place",
					OrderedBy: o.OrderedBy,
					To:        o.HandedTo,
					Day:       today,
					Times:     timeOptions("18:00"),
					CloseURL:  base + anchor,
				}
			}
			continue
		}
		if q.deleteOrder == o.ID {
			title := "Usunąć z puli zamówienie „" + o.OrderedBy + "”"
			if o.Amount > 0 {
				title += " (" + o.Amount.String() + ")"
			}
			row.OrderDelete = &confirmBox{
				Week:     week,
				Action:   orderPath + "/delete",
				Title:    title + "?",
				Note:     "Zniknie z puli, z sumy i z listy do druku. Zaraz po usunięciu możesz je jeszcze przywrócić przyciskiem „Cofnij”.",
				Confirm:  "Tak, usuń zamówienie",
				CloseURL: base + anchor,
			}
		}

		poolTotal += o.Amount
		order := poolOrder{
			Number:      len(row.Pool) + 1,
			ID:          o.ID,
			OrderedBy:   o.OrderedBy,
			Amount:      amount,
			AmountValue: int64(o.Amount),
			Accepted:    shortDay(o.AcceptedOn),
			Checked:     slices.Contains(q.selected, o.ID),
			PlanURL:     placingURL(upcoming, []int{o.ID}),
			EditURL:     base + "&editorder=" + strconv.Itoa(o.ID) + anchor,
			DeleteURL:   base + "&delorder=" + strconv.Itoa(o.ID) + anchor,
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
			Token:    newFormToken(),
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
		filled := 0
		for i := range form.Rows {
			form.Rows[i].Number = i + 1
			if strings.TrimSpace(form.Rows[i].OrderedBy) != "" {
				filled++
			}
		}
		form.Filled = filledLabel(filled)
		row.OrdersForm = form
	}

	if q.compose {
		row.Compose = newComposeChoice(row.Pool, orders, upcoming, closeURL)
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

func newOrderEditForm(o funeral.Order, orderPath, closeURL, today, week string, q funeralQuery) *orderEditForm {
	form := &orderEditForm{
		Week:      week,
		RowID:     o.DeceasedID,
		Action:    orderPath,
		OrderedBy: o.OrderedBy,
		Amount:    o.Amount.FormValue(),
		Accepted:  o.AcceptedOn,
		Handed:    o.HandedTo != "",
		To:        o.HandedTo,
		On:        o.HandedOn,
		Today:     today,
		Errors:    q.postedErrs,
		CloseURL:  closeURL,
	}
	if q.posted != nil {
		form.OrderedBy, form.Amount, form.Accepted = q.posted.Get("ordered_by"), q.posted.Get("amount"), q.posted.Get("accepted")
		if form.Handed {
			form.To, form.On = q.posted.Get("to"), q.posted.Get("on")
		}
	}

	return form
}

func filledLabel(n int) string {
	if n == 0 {
		return "Nie wpisano jeszcze żadnego zamówienia."
	}

	return "Wpisano " + countOf(n, "zamówienie", "zamówienia", "zamówień") + "."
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
		h.renderFunerals(w, http.StatusUnprocessableEntity, start, q)
		return
	}

	if id == 0 {
		err = funeral.Create(h.db, &d, h.now())
	} else {
		err = h.db.Transaction(func(tx *gorm.DB) error {
			old, err := funeral.Find(tx, id)
			if err != nil {
				return err
			}
			err = funeral.Update(tx, d)
			if err != nil || r.PostForm.Get("rename_masses") != "1" {
				return err
			}
			_, err = funeral.RenameInMasses(tx, id, old.Name, d.Name)
			return err
		})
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

func archiveWarning(s funeral.Summary, now time.Time) string {
	var parts []string
	if s.Pool > 0 {
		parts = append(parts, countOf(s.Pool, "zamówienie bez terminu nie jest zaplanowane", "zamówienia bez terminu nie są zaplanowane", "zamówień bez terminu nie jest zaplanowanych"))
	}
	if planned := s.Planned(); planned > 0 && s.Last.After(now) {
		parts = append(parts, countOf(planned, "Msza jeszcze się nie odbyła", "Msze jeszcze się nie odbyły", "Mszy jeszcze się nie odbyło"))
	}
	if len(parts) == 0 {
		return ""
	}

	return "Uwaga: " + strings.Join(parts, ", a ") + "."
}

func (h *handler) archiveDeceased(w http.ResponseWriter, r *http.Request) {
	id, week, ok := h.deceasedPost(w, r)
	if !ok {
		return
	}
	tab := r.URL.Query().Get("tab")
	if tab != funeralClosed {
		tab = funeralOpen
	}

	err := funeral.Archive(h.db, id, h.now())
	if !h.deceasedSaved(w, id, err) {
		return
	}

	http.Redirect(w, r, funeralURL(week, tab, 0)+"&archived="+strconv.Itoa(id), http.StatusSeeOther)
}

func (h *handler) unarchiveDeceased(w http.ResponseWriter, r *http.Request) {
	id, week, ok := h.deceasedPost(w, r)
	if !ok {
		return
	}

	err := funeral.Unarchive(h.db, id)
	if !h.deceasedSaved(w, id, err) {
		return
	}
	s, err := funeral.Load(h.db, id, h.now())
	if !h.deceasedSaved(w, id, err) {
		return
	}

	http.Redirect(w, r, funeralURL(week, statusTab(s.Status), id)+"#z-"+strconv.Itoa(id), http.StatusSeeOther)
}

func (h *handler) deceasedPost(w http.ResponseWriter, r *http.Request) (int, string, bool) {
	id, ok := h.funeralID(w, r)
	if !ok {
		return 0, "", false
	}
	err := r.ParseForm()
	if err != nil {
		http.Error(w, "nieprawidłowe dane formularza", http.StatusBadRequest)
		return 0, "", false
	}
	start, err := postedWeekStart(r)
	if err != nil {
		http.Error(w, "nieprawidłowa data tygodnia, oczekiwano RRRR-MM-DD", http.StatusBadRequest)
		return 0, "", false
	}

	return id, start.Format(intentions.DateLayout), true
}

func (h *handler) deceasedSaved(w http.ResponseWriter, id int, err error) bool {
	switch {
	case errors.Is(err, funeral.ErrNotFound):
		http.Error(w, "nie znaleziono zmarłego", http.StatusNotFound)
		return false
	case err != nil:
		log.Printf("error changing deceased %d: %v", id, err)
		serverError(w)
		return false
	}

	return true
}

func (h *handler) archivedUndo(q funeralQuery) (*poolUndo, error) {
	if q.archived == 0 {
		return nil, nil
	}
	d, err := funeral.Find(h.db, q.archived)
	if errors.Is(err, funeral.ErrNotFound) || err == nil && d.ArchivedAt == nil {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	return &poolUndo{
		Text:   "Przeniesiono „" + d.Name + "” do archiwum.",
		Action: "/funerals/" + strconv.Itoa(d.ID) + "/unarchive",
	}, nil
}

func (h *handler) reopenDeceased(w http.ResponseWriter, r *http.Request) {
	h.deceasedAction(w, r, func(id int) error { return funeral.Reopen(h.db, id, h.now()) }, true)
}

func (h *handler) deleteDeceased(w http.ResponseWriter, r *http.Request) {
	h.deceasedAction(w, r, func(id int) error {
		return h.db.Transaction(func(tx *gorm.DB) error {
			inTrash, err := trash.HasDeceased(tx, id)
			if err != nil {
				return err
			}
			if inTrash {
				return errDeceasedInTrash
			}

			return funeral.Delete(tx, id)
		})
	}, false)
}

var errDeceasedInTrash = errors.New("deceased still has masses in the trash")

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
	case errors.Is(err, errDeceasedInTrash):
		http.Error(w, "nie można usunąć zmarłego, którego Msze są jeszcze w koszu – przywróć je albo poczekaj, aż kosz je usunie", http.StatusConflict)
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

const recentDeceased = 3

type deceasedOption struct {
	ID      int
	Name    string
	Meta    string
	Checked bool
	Pool    []poolChoice
	Search  string
	Recent  bool
	Closed  bool
	Group   string

	Status      string
	StatusTitle string
	PoolChosen  bool
}

type poolChoice struct {
	ID          int
	OrderedBy   string
	Amount      string
	AmountLabel string
	Paid        bool
	Accepted    string
	Meta        string
	Selected    bool
}

func (h *handler) prepareFuneralForm(form *formView) error {
	all, err := funeral.Lists(h.db, h.now())
	if err != nil {
		return err
	}

	form.DeceasedOptions = form.DeceasedOptions[:0]
	picked, added := recentlyUsed(all, form)
	form.DeceasedSearch = len(all) > len(picked)+len(added)
	ordered := make([]funeral.Summary, 0, len(all))
	ordered = append(ordered, picked...)
	ordered = append(ordered, added...)
	for _, s := range all {
		if !slices.ContainsFunc(ordered, func(o funeral.Summary) bool { return o.Deceased.ID == s.Deceased.ID }) {
			ordered = append(ordered, s)
		}
	}
	for i, s := range ordered {
		meta := deceasedSub(s.Deceased)
		if s.Masses > 0 {
			meta += " · " + countOf(s.Masses, "Msza", "Msze", "Mszy")
		}
		if s.Pool > 0 {
			meta += " · " + strconv.Itoa(s.Pool) + " w puli"
		}
		status, statusTitle := "", ""
		switch s.Status {
		case funeral.StatusClosed:
			status, statusTitle = "zakończona", "Lista zakończona "+s.ClosedAt.Format("2.1.2006")+" – wybór otworzy ją ponownie"
		case funeral.StatusArchived:
			status, statusTitle = "archiwum", "Lista w archiwum od "+s.ClosedAt.Format("2.1.2006")+" – wybór otworzy ją ponownie"
		}
		option := deceasedOption{
			Status:      status,
			StatusTitle: statusTitle,
			ID:          s.Deceased.ID,
			Name:        s.Deceased.Name,
			Meta:        meta,
			Checked:     !form.NewDeceased && s.Deceased.ID == form.DeceasedID,
			Search:      s.Deceased.Name + " " + s.Deceased.Note + " " + s.Deceased.Died().Format("2.1.2006"),
			Closed:      s.Status != funeral.StatusOpen,
		}
		switch {
		case i == 0 && len(picked) > 0:
			option.Group = "Ostatnio wybierani"
		case i == len(picked) && len(added) > 0:
			option.Group = "Ostatnio dodani"
		}
		option.Recent = i < len(picked)+len(added)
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
					ID:          o.ID,
					OrderedBy:   o.OrderedBy,
					Amount:      o.Amount.FormValue(),
					AmountLabel: "bez kwoty",
					Accepted:    o.AcceptedOn,
					Selected:    option.Checked && o.ID == form.OrderID,
				}
				if o.Amount > 0 {
					choice.AmountLabel, choice.Paid = o.Amount.String(), true
				}
				if day := shortDay(o.AcceptedOn); day != "" {
					choice.Meta = "przyjęto " + day
				}
				if choice.Selected {
					option.PoolChosen = true
				}
				if choice.Selected && form.prefillOrder {
					form.OrderedBy, form.Amount, form.AcceptedOn = o.OrderedBy, choice.Amount, o.AcceptedOn
				}
				option.Pool = append(option.Pool, choice)
			}
		}
		form.DeceasedOptions = append(form.DeceasedOptions, option)
	}

	return h.prepareCompose(form)
}

// recentlyUsed picks the open lists shown without a search: the deceased
// most recently chosen for a Mass and the ones most recently added, three
// each; the one already chosen in the form always comes first.
func recentlyUsed(all []funeral.Summary, form *formView) (picked, added []funeral.Summary) {
	var open []funeral.Summary
	for _, s := range all {
		chosen := !form.NewDeceased && s.Deceased.ID == form.DeceasedID
		switch {
		case chosen:
			picked = append(picked, s)
		case s.Status == funeral.StatusOpen:
			open = append(open, s)
		}
	}

	byPick := slices.Clone(open)
	slices.SortStableFunc(byPick, func(a, b funeral.Summary) int { return b.LastPicked - a.LastPicked })
	for _, s := range byPick {
		if s.LastPicked > 0 && len(picked) < recentDeceased {
			picked = append(picked, s)
		}
	}

	byAdded := slices.Clone(open)
	slices.SortStableFunc(byAdded, func(a, b funeral.Summary) int {
		if order := b.Deceased.CreatedAt.Compare(a.Deceased.CreatedAt); order != 0 {
			return order
		}
		return b.Deceased.ID - a.Deceased.ID
	})
	for _, s := range byAdded {
		if len(added) == recentDeceased {
			break
		}
		if !slices.ContainsFunc(picked, func(p funeral.Summary) bool { return p.Deceased.ID == s.Deceased.ID }) {
			added = append(added, s)
		}
	}

	return picked, added
}

func (h *handler) prepareCompose(form *formView) error {
	if len(form.ComposeOrders) == 0 || form.DeceasedID == 0 {
		return nil
	}

	orders, err := funeral.Orders(h.db, form.DeceasedID)
	if err != nil {
		return err
	}

	var ids []int
	var items, by []string
	var total intentions.Grosze
	earliest := ""
	for _, o := range orders {
		if !o.InPool() || !slices.Contains(form.ComposeOrders, o.ID) {
			continue
		}
		ids = append(ids, o.ID)
		item := o.OrderedBy
		if o.Amount > 0 {
			item += " · " + o.Amount.String()
		}
		items = append(items, item)
		by = append(by, o.OrderedBy)
		total += o.Amount
		if o.AcceptedOn != "" && (earliest == "" || o.AcceptedOn < earliest) {
			earliest = o.AcceptedOn
		}
	}
	if len(ids) == 0 {
		return nil
	}
	if form.prefillOrder {
		form.ComposeOrders = ids
		form.OrderedBy = strings.Join(by, ", ")
		form.Amount = total.FormValue()
		if earliest != "" {
			form.AcceptedOn = earliest
		}
	}

	form.Compose = &composeView{Count: countOf(len(ids), "zamówienia", "zamówień", "zamówień"), Total: "bez kwoty", Items: items}
	if total > 0 {
		form.Compose.Total = total.String()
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
	masses, err := funeral.Masses(h.db, id)
	if err != nil {
		log.Printf("error loading masses of deceased %d: %v", id, err)
		serverError(w)
		return
	}
	setting, err := settings.Load(h.db)
	if err != nil {
		log.Printf("error loading settings: %v", err)
	}

	query := r.URL.Query()
	week := intentions.NextWeekStart(h.now()).Format(intentions.DateLayout)
	if day, err := time.ParseInLocation(intentions.DateLayout, query.Get("week"), intentions.TimeZone); err == nil {
		week = intentions.WeekStart(day).Format(intentions.DateLayout)
	}
	opts := parseListOptions(query, !setting.FuneralGregJoined)
	series := countSeries(masses)
	if series == 0 {
		opts.split = !setting.FuneralGregJoined
	}
	if query.Get("set") == "1" && opts.split == setting.FuneralGregJoined {
		err = settings.SaveFuneralGregJoined(h.db, !opts.split)
		if err != nil {
			log.Printf("error saving the gregorian print choice: %v", err)
		}
	}

	pdfQuery := url.Values{"set": {"1"}}
	for name, on := range map[string]bool{"amount": opts.amount, "pool": opts.pool, "handed": opts.handed, "greg": opts.split} {
		if on {
			pdfQuery.Set(name, "1")
		}
	}

	renderPreview(w, r, previewView{
		Title:     "Msze za " + deceasedName(d),
		BackURL:   funeralURL(week, funeralOpen, id) + "#z-" + strconv.Itoa(id),
		BackLabel: "Wróć do listy",
		Note:      "MSZE ZA " + strings.ToUpper(deceasedName(d)) + " · A4 pionowo",
		PDFURL:    "/funerals/" + strconv.Itoa(id) + "/list.pdf?" + pdfQuery.Encode(),
		Action:    funeralPrintURL(id),
		Hidden:    []previewField{{Name: "set", Value: "1"}, {Name: "week", Value: week}},
		Checks: []previewCheck{
			{Name: "greg", Label: "Gregorianki – każde zamówienie osobno", Checked: opts.split, Disabled: series == 0},
			{Name: "pool", Label: "Zamówienia bez terminu", Checked: opts.pool},
			{Name: "handed", Label: "Przekazane poza parafię", Checked: opts.handed},
			{Name: "amount", Label: "Ofiary", Checked: opts.amount},
		},
		DOCX: newDocxSave(r, "/funerals/"+strconv.Itoa(id)+"/list.docx?"+pdfQuery.Encode()),
		Font: h.printFontBar(r),
	})
}

func countSeries(masses []intentions.Intention) int {
	seen := make(map[int]bool)
	for _, m := range masses {
		if m.SeriesID > 0 {
			seen[m.SeriesID] = true
		}
	}

	return len(seen)
}

func (h *handler) funeralPDF(w http.ResponseWriter, r *http.Request) {
	view, look, name, ok := h.funeralPrint(w, r)
	if !ok {
		return
	}

	var buf bytes.Buffer
	err := writeFuneralPDF(&buf, view, look)
	if err != nil {
		log.Printf("error generating the list of %s: %v", view.Name, err)
		serverError(w)
		return
	}

	writePDFResponse(w, &buf, name+".pdf")
}

func (h *handler) funeralDOCX(w http.ResponseWriter, r *http.Request) {
	view, look, name, ok := h.funeralPrint(w, r)
	if !ok {
		return
	}

	file, err := funeralDOCX(view, look, name+".docx")
	if err != nil {
		log.Printf("error generating the docx list of %s: %v", view.Name, err)
		serverError(w)
		return
	}

	h.sendDOCX(w, r, file)
}

func (h *handler) funeralPrint(w http.ResponseWriter, r *http.Request) (funeralListView, pdfLook, string, bool) {
	id, ok := h.funeralID(w, r)
	if !ok {
		return funeralListView{}, pdfLook{}, "", false
	}
	d, err := funeral.Find(h.db, id)
	if errors.Is(err, funeral.ErrNotFound) {
		http.Error(w, "nie znaleziono zmarłego", http.StatusNotFound)
		return funeralListView{}, pdfLook{}, "", false
	}
	if err != nil {
		log.Printf("error loading deceased %d: %v", id, err)
		serverError(w)
		return funeralListView{}, pdfLook{}, "", false
	}

	masses, err := funeral.Masses(h.db, id)
	if err != nil {
		log.Printf("error loading masses of deceased %d: %v", id, err)
		serverError(w)
		return funeralListView{}, pdfLook{}, "", false
	}
	setting, err := settings.Load(h.db)
	if err != nil {
		log.Printf("error loading settings: %v", err)
		serverError(w)
		return funeralListView{}, pdfLook{}, "", false
	}

	orders, err := funeral.Orders(h.db, id)
	if err != nil {
		log.Printf("error loading orders of deceased %d: %v", id, err)
		serverError(w)
		return funeralListView{}, pdfLook{}, "", false
	}
	inSeries, err := funeral.OrdersInSeries(h.db, id)
	if err != nil {
		log.Printf("error loading gregorian orders of deceased %d: %v", id, err)
		serverError(w)
		return funeralListView{}, pdfLook{}, "", false
	}

	view := newFuneralListView(d, masses, orders, inSeries, parseListOptions(r.URL.Query(), !setting.FuneralGregJoined))
	view.ParishName = setting.ParishName
	view.Address = setting.PrintedAddress()
	look, _ := h.printLook(setting)

	return view, look, "msze-za-" + fileSlug(d.Name), true
}

type listOptions struct {
	amount bool
	pool   bool
	handed bool
	split  bool
}

func parseListOptions(query url.Values, split bool) listOptions {
	if query.Get("set") != "1" {
		return listOptions{pool: true, handed: true, split: split}
	}

	return listOptions{amount: query.Get("amount") == "1", pool: query.Get("pool") == "1", handed: query.Get("handed") == "1", split: query.Get("greg") == "1"}
}

func newFuneralListView(d funeral.Deceased, masses []intentions.Intention, orders []funeral.Order, inSeries map[int][]funeral.Order, opts listOptions) funeralListView {
	sub := "zm. " + longDate(d.Died())
	if d.Note != "" {
		sub += " · " + d.Note
	}

	view := funeralListView{Name: deceasedName(d), Sub: sub, ShowAmount: opts.amount}
	amount := func(g intentions.Grosze) string {
		if g > 0 {
			return g.String()
		}
		return "—"
	}

	groups := groupMasses(masses)
	series, gregorians := 0, 0
	for _, e := range groups {
		if e.SeriesID > 0 {
			gregorians++
		}
	}
	for _, e := range groups {
		at := e.First.MassAt.In(intentions.TimeZone)
		row := funeralListRow{
			When:      strings.ToLower(weekdayShortNames[at.Weekday()]) + ". " + at.Format("2.1.2006") + ", " + clockLabel(at),
			OrderedBy: e.First.OrderedBy,
			Amount:    amount(e.Amount),
			Count:     e.Count,
		}
		if e.SeriesID > 0 {
			series++
			row.When = "Msze gregoriańskie"
			if opts.split {
				row.When = gregorianLabel(series, gregorians)
			}
			row.Note = seriesSpan(e) + " · " + strconv.Itoa(e.Count) + " z 30"
		}
		if e.First.IsOutsideParish {
			row.Note = strings.TrimPrefix(row.Note+" · poza parafią", " · ")
			view.Outside += e.Count
		}
		view.Total += e.Amount
		view.Dated += e.Count

		paid := inSeries[e.SeriesID]
		if e.SeriesID == 0 || !opts.split || len(paid) == 0 {
			view.Rows = append(view.Rows, row)
			continue
		}
		for i, o := range paid {
			part := funeralListRow{When: row.When, OrderedBy: o.OrderedBy, Amount: amount(o.Amount)}
			if i == 0 {
				part.Note, part.Count = row.Note, row.Count
			}
			view.Rows = append(view.Rows, part)
		}
	}

	for _, inPool := range []bool{true, false} {
		if inPool && !opts.pool || !inPool && !opts.handed {
			continue
		}
		for _, o := range orders {
			if o.InPool() != inPool {
				continue
			}
			row := funeralListRow{OrderedBy: o.OrderedBy, Amount: amount(o.Amount), Note: "termin do ustalenia", Count: 1}
			if inPool {
				view.Pool++
			} else {
				row.Note = "przekazana: " + o.HandedTo
				if day := shortDay(o.HandedOn); day != "" {
					row.Note += ", " + day
				}
				view.Handed++
			}
			view.Total += o.Amount
			view.Rows = append(view.Rows, row)
		}
	}

	return view
}

func gregorianLabel(n, of int) string {
	if of < 2 {
		return "Greg."
	}

	return "Greg. " + romanNumeral(n)
}

func romanNumeral(n int) string {
	var b strings.Builder
	for _, step := range []struct {
		value  int
		symbol string
	}{{1000, "M"}, {900, "CM"}, {500, "D"}, {400, "CD"}, {100, "C"}, {90, "XC"}, {50, "L"}, {40, "XL"}, {10, "X"}, {9, "IX"}, {5, "V"}, {4, "IV"}, {1, "I"}} {
		for n >= step.value {
			b.WriteString(step.symbol)
			n -= step.value
		}
	}

	return b.String()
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
	token := r.PostForm.Get("form_token")
	if _, done := h.submitted.lookup(token, r.PostForm); done {
		h.funeralDone(w, r, start, id, nil)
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
		h.renderFunerals(w, http.StatusUnprocessableEntity, start, q)
		return
	}

	err := funeral.AddOrders(h.db, id, orders, h.now())
	if err == nil {
		h.submitted.remember(token, r.PostForm, id)
	}
	h.funeralDone(w, r, start, id, err)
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
		h.renderFunerals(w, http.StatusUnprocessableEntity, start, q)
		return
	}

	err := funeral.HandOver(h.db, id, ids, to, on)
	if err == nil {
		http.Redirect(w, r, undoURL(start.Format(intentions.DateLayout), id, "hand", ids, to, ""), http.StatusSeeOther)
		return
	}
	h.funeralDone(w, r, start, id, err)
}

func (h *handler) saveOrder(w http.ResponseWriter, r *http.Request) {
	id, start, ok := h.funeralForm(w, r)
	if !ok {
		return
	}
	orderID, ok := h.orderID(w, r)
	if !ok {
		return
	}

	current, err := funeral.FindOrder(h.db, id, orderID)
	if err == nil && current.Planned() {
		err = funeral.ErrOrderTaken
	}
	if err != nil {
		h.funeralDone(w, r, start, id, err)
		return
	}

	errs := make(map[string]string)
	o := funeral.Order{ID: orderID, OrderedBy: strings.TrimSpace(r.PostForm.Get("ordered_by")), AcceptedOn: strings.TrimSpace(r.PostForm.Get("accepted"))}
	switch {
	case o.OrderedBy == "":
		errs["ordered_by"] = "Wpisz, od kogo jest zamówienie."
	case utf8.RuneCountInString(o.OrderedBy) > orderedByMax:
		errs["ordered_by"] = fmt.Sprintf("Maksymalnie %d znaków.", orderedByMax)
	}
	o.Amount, err = intentions.ParseGrosze(strings.TrimSpace(r.PostForm.Get("amount")))
	if err != nil {
		errs["amount"] = intentions.AmountMessage(err)
	}
	if day, err := time.ParseInLocation(intentions.DateLayout, o.AcceptedOn, intentions.TimeZone); err != nil {
		errs["accepted"] = "Podaj datę przyjęcia (RRRR-MM-DD)."
	} else if day.Format(intentions.DateLayout) > h.today() {
		errs["accepted"] = "Data przyjęcia nie może być późniejsza niż dzisiaj."
	}
	if current.HandedTo != "" {
		o.HandedTo, o.HandedOn = strings.TrimSpace(r.PostForm.Get("to")), strings.TrimSpace(r.PostForm.Get("on"))
		switch {
		case o.HandedTo == "":
			errs["to"] = "Wpisz, komu przekazano Msze."
		case utf8.RuneCountInString(o.HandedTo) > orderedByMax:
			errs["to"] = fmt.Sprintf("Maksymalnie %d znaków.", orderedByMax)
		}
		if day, err := time.ParseInLocation(intentions.DateLayout, o.HandedOn, intentions.TimeZone); err != nil {
			errs["on"] = "Podaj datę przekazania (RRRR-MM-DD)."
		} else if day.Format(intentions.DateLayout) > h.today() {
			errs["on"] = "Data przekazania nie może być późniejsza niż dzisiaj."
		}
	}
	if len(errs) > 0 {
		q := funeralQuery{tab: funeralOpen, open: id, editOrder: orderID, posted: r.PostForm, postedErrs: errs}
		h.renderFunerals(w, http.StatusUnprocessableEntity, start, q)
		return
	}

	h.funeralDone(w, r, start, id, funeral.UpdateOrder(h.db, id, o))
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

	order, err := funeral.FindOrder(h.db, id, orderID)
	if err == nil {
		err = funeral.ReturnToPool(h.db, id, orderID)
	}
	if err == nil {
		http.Redirect(w, r, undoURL(start.Format(intentions.DateLayout), id, "return", []int{orderID}, order.HandedTo, order.HandedOn), http.StatusSeeOther)
		return
	}
	h.funeralDone(w, r, start, id, err)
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

	err := funeral.DeleteOrder(h.db, id, orderID)
	if err == nil {
		http.Redirect(w, r, undoURL(start.Format(intentions.DateLayout), id, "delete", []int{orderID}, "", ""), http.StatusSeeOther)
		return
	}
	h.funeralDone(w, r, start, id, err)
}

func composeURL(week string, deceasedID int, orders []int) string {
	return newIntentionURL(week, "", "") + "&deceased_id=" + strconv.Itoa(deceasedID) + "&gregorian=1" + ordersParam(orders)
}

func ordersParam(ids []int) string {
	param := ""
	for _, id := range ids {
		param += "&orders=" + strconv.Itoa(id)
	}

	return param
}

type composeView struct {
	Count string
	Total string
	Items []string
}

func positiveInts(values []string) ([]int, bool) {
	var ids []int
	for _, value := range values {
		id, err := strconv.Atoi(value)
		if err != nil || id <= 0 {
			return nil, false
		}
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}

	return ids, true
}

func (h *handler) poolUndo(q funeralQuery) (*poolUndo, error) {
	if q.undo == "" || q.open == 0 {
		return nil, nil
	}

	orders := "/funerals/" + strconv.Itoa(q.open) + "/orders"
	switch q.undo {
	case "delete":
		o, err := funeral.FindDeletedOrder(h.db, q.open, q.undoIDs[0])
		if errors.Is(err, funeral.ErrOrderTaken) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		return &poolUndo{
			Text:   "Usunięto z puli zamówienie „" + o.OrderedBy + "”.",
			Action: orders + "/" + strconv.Itoa(o.ID) + "/restore",
		}, nil
	case "return":
		o, err := funeral.FindOrder(h.db, q.open, q.undoIDs[0])
		if errors.Is(err, funeral.ErrOrderTaken) || err == nil && !o.InPool() || q.undoTo == "" {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		return &poolUndo{
			Text:   "Zamówienie „" + o.OrderedBy + "” wróciło do puli.",
			Action: orders + "/handover",
			Fields: []previewField{{Name: "order", Value: strconv.Itoa(o.ID)}, {Name: "to", Value: q.undoTo}, {Name: "on", Value: q.undoOn}},
		}, nil
	default:
		fields := make([]previewField, 0, len(q.undoIDs))
		for _, id := range q.undoIDs {
			fields = append(fields, previewField{Name: "order", Value: strconv.Itoa(id)})
		}
		handed, err := funeral.LoadOrders(h.db, q.undoIDs)
		if err != nil {
			return nil, err
		}
		if len(handed) != len(q.undoIDs) || slices.ContainsFunc(handed, func(o funeral.Order) bool { return !o.Handed() }) {
			return nil, nil
		}
		text := "Przekazano poza parafię: " + countOf(len(q.undoIDs), "zamówienie", "zamówienia", "zamówień")
		if q.undoTo != "" {
			text += " (" + q.undoTo + ")"
		}
		return &poolUndo{Text: text + ".", Action: orders + "/return", Fields: fields}, nil
	}
}

func undoURL(week string, id int, kind string, ids []int, to, on string) string {
	query := url.Values{"undo": {kind}}
	for _, orderID := range ids {
		query.Add("u", strconv.Itoa(orderID))
	}
	if to != "" {
		query.Set("to", to)
	}
	if on != "" {
		query.Set("on", on)
	}

	return funeralURL(week, funeralOpen, id) + "&" + query.Encode() + "#z-" + strconv.Itoa(id)
}

func (h *handler) restoreOrder(w http.ResponseWriter, r *http.Request) {
	id, start, ok := h.funeralForm(w, r)
	if !ok {
		return
	}
	orderID, ok := h.orderID(w, r)
	if !ok {
		return
	}

	h.funeralDone(w, r, start, id, funeral.RestoreOrder(h.db, id, orderID))
}

func (h *handler) returnOrders(w http.ResponseWriter, r *http.Request) {
	id, start, ok := h.funeralForm(w, r)
	if !ok {
		return
	}
	ids, ok := positiveInts(r.PostForm["order"])
	if !ok || len(ids) == 0 {
		http.Error(w, "nieprawidłowy identyfikator zamówienia", http.StatusBadRequest)
		return
	}

	h.funeralDone(w, r, start, id, funeral.ReturnToPool(h.db, id, ids...))
}

func (f deceasedForm) RenamesLabel() string {
	return countOf(int(f.Renames), "zapisanej Mszy", "zapisanych Mszy", "zapisanych Mszy")
}
