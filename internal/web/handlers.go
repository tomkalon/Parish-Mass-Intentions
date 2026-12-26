package web

import (
	"bytes"
	"cmp"
	"context"
	"embed"
	"errors"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/go-playground/validator/v10"
	"gorm.io/gorm"

	"go-parafia/internal/backup"
	"go-parafia/internal/calendar"
	"go-parafia/internal/database"
	"go-parafia/internal/draft"
	"go-parafia/internal/fonts"
	"go-parafia/internal/funeral"
	"go-parafia/internal/gcatholic"
	"go-parafia/internal/gregorian"
	"go-parafia/internal/intentions"
	"go-parafia/internal/masses"
	"go-parafia/internal/settings"
	"go-parafia/internal/trash"
	"go-parafia/internal/update"
)

//go:embed templates/*.html
var templateFS embed.FS

//go:embed static
var staticFS embed.FS

var weekTemplate = template.Must(template.ParseFS(templateFS, "templates/week.html", "templates/panel.html", "templates/topbar.html", "templates/daystats.html", "templates/badges.html"))

var searchTemplate = template.Must(template.ParseFS(templateFS, "templates/search.html", "templates/topbar.html", "templates/daystats.html", "templates/badges.html"))

var seriesTemplate = template.Must(template.ParseFS(templateFS, "templates/series.html", "templates/topbar.html", "templates/badges.html"))

var paymentsTemplate = template.Must(template.ParseFS(templateFS, "templates/payments.html", "templates/topbar.html"))

var funeralsTemplate = template.Must(template.ParseFS(templateFS, "templates/funerals.html", "templates/topbar.html", "templates/badges.html"))

var printTemplate = template.Must(template.ParseFS(templateFS, "templates/print.html", "templates/printfont.html"))

var settingsTemplate = template.Must(template.ParseFS(templateFS, "templates/settings.html", "templates/topbar.html", "templates/dialog.html"))

var scheduleTemplate = template.Must(template.ParseFS(templateFS, "templates/schedule.html", "templates/topbar.html"))

var fixedTemplate = template.Must(template.ParseFS(templateFS, "templates/fixed.html", "templates/topbar.html", "templates/dialog.html", "templates/badges.html"))

var startTemplate = template.Must(template.ParseFS(templateFS, "templates/start.html", "templates/topbar.html"))

type handler struct {
	now               func() time.Time
	db                *gorm.DB
	validate          *validator.Validate
	slotsMu           sync.Mutex
	fetchCelebrations func(ctx context.Context, year int) ([]gcatholic.Celebration, error)
	dataDir           string
	saveFile          func(defaultName string) (string, error)
	backups           *backup.Backups
	chooseDir         func(current string) (string, error)
	drafts            *draft.Store
	dbWarning         string
	version           string
	updater           *update.Updater
	logFile           string
	searches          searchMemory
	fullScreen        func()
	fonts             *fonts.Catalog
	submitted         submissions
	edits             editMemory
	siteHTTP          *http.Client
}

type Options struct {
	DataDir         string
	LogFile         string
	SaveFile        func(defaultName string) (string, error)
	Backups         *backup.Backups
	ChooseDir       func(current string) (string, error)
	DatabaseWarning string
	Version         string
	Updater         *update.Updater
	FullScreen      func()
	Fonts           *fonts.Catalog
}

func RegisterRoutes(router chi.Router, db *gorm.DB, opts Options) {
	client := &http.Client{Timeout: 20 * time.Second}
	h := &handler{
		now:      time.Now,
		db:       db,
		validate: intentions.NewValidator(),
		fetchCelebrations: func(ctx context.Context, year int) ([]gcatholic.Celebration, error) {
			return gcatholic.Fetch(ctx, client, gcatholic.BaseURL, year)
		},
		dataDir:    opts.DataDir,
		logFile:    opts.LogFile,
		saveFile:   opts.SaveFile,
		backups:    opts.Backups,
		chooseDir:  opts.ChooseDir,
		drafts:     draft.NewStore(draftPath(opts.DataDir)),
		dbWarning:  opts.DatabaseWarning,
		version:    opts.Version,
		updater:    opts.Updater,
		fullScreen: opts.FullScreen,
		fonts:      opts.Fonts,
		siteHTTP:   &http.Client{Timeout: siteTimeout},
	}
	if h.updater == nil {
		h.updater = update.New(opts.Version, "", nil)
	}
	if h.backups == nil {
		h.backups, _ = backup.Load(db, "")
	}

	router.Group(func(router chi.Router) {
		router.Use(friendlyErrors)
		router.Group(func(r chi.Router) {
			r.Use(h.backups.TrackChanges)

			r.Post("/intentions", h.create)
			r.Post("/masses", h.createEmptyMass)
			r.Post("/intentions/{id}", h.update)
			r.Post("/intentions/{id}/delete", h.delete)
			r.Post("/slots", h.createSlots)
			r.Post("/clear", h.clearWeek)
			r.Post("/trash/{batch}/restore", h.restoreTrash)
			r.Post("/series/{id}/stop", h.stopSeries)
			r.Post("/series/{id}/delete", h.deleteSeries)
			r.Post("/funerals", h.saveDeceased)
			r.Post("/funerals/{id}", h.saveDeceased)
			r.Post("/funerals/{id}/reopen", h.reopenDeceased)
			r.Post("/funerals/{id}/archive", h.archiveDeceased)
			r.Post("/funerals/{id}/unarchive", h.unarchiveDeceased)
			r.Post("/funerals/{id}/delete", h.deleteDeceased)
			r.Post("/funerals/{id}/orders", h.addOrders)
			r.Post("/funerals/{id}/orders/handover", h.handOverOrders)
			r.Post("/funerals/{id}/orders/{order}", h.saveOrder)
			r.Post("/funerals/{id}/orders/{order}/place", h.placeOrder)
			r.Post("/funerals/{id}/orders/{order}/return", h.returnOrder)
			r.Post("/funerals/{id}/orders/{order}/delete", h.deleteOrder)
			r.Post("/funerals/{id}/orders/{order}/restore", h.restoreOrder)
			r.Post("/funerals/{id}/orders/return", h.returnOrders)
			r.Post("/funerals/{id}/gregorian", h.startGregorian)
			r.Post("/funerals/{id}/series/{series}/orders", h.saveSeriesOrders)
			r.Post("/days/{date}", h.saveFeast)
			r.Post("/feasts/import", h.importFeasts)
			r.Post("/settings", h.saveSettings)
			r.Post("/settings/schedules", h.saveSchedule)
			r.Post("/settings/schedules/restore", h.restoreSchedules)
			r.Post("/settings/schedules/{id}", h.saveSchedule)
			r.Post("/settings/schedules/{id}/delete", h.deleteSchedule)
			r.Post("/settings/schedules/{id}/fixed", h.saveFixed)
			r.Post("/settings/schedules/{id}/fixed/{fid}", h.saveFixed)
			r.Post("/settings/schedules/{id}/fixed/{fid}/delete", h.deleteFixed)
			r.Post("/settings/import/confirm", h.confirmImport)
			r.Post("/settings/wipe", h.wipeData)
			r.Post("/settings/demo", h.seedDemo)
		})

		router.Post("/update/check", h.checkUpdate)
		router.Post("/update/install", h.installUpdate)
		router.Get("/update", h.updateProgress)
		router.Get("/update/status", h.updateStatus)
		router.Post("/draft", h.saveDraft)
		router.Post("/draft/discard", h.discardDraft)
		router.Get("/", h.home)
		router.Get("/start", h.start)
		router.Get("/theme.css", h.themeCSS)
		router.Post("/theme", h.saveTheme)
		router.Get("/open", h.openIntentions)
		router.Get("/search", h.search)
		router.Get("/series", h.seriesPage)
		router.Get("/funerals", h.funeralsPage)
		router.Get("/payments", h.paymentsPage)
		router.Get("/settings", h.settingsPage)
		router.Get("/settings/schedules/new", h.scheduleForm)
		router.Get("/settings/schedules/{id}", h.scheduleForm)
		router.Get("/settings/schedules/{id}/fixed", h.fixedPage)
		router.Post("/settings/export", h.exportData)
		router.Post("/settings/website", h.saveSiteSettings)
		router.Post("/website/send", h.sendToSite)
		router.Post("/settings/import", h.importData)
		router.Post("/settings/backup/dir", h.setBackupDir)
		router.Post("/settings/backup/days", h.setBackupDays)
		router.Post("/backup", h.runBackup)
		router.Get("/pdf", h.pdf)
		router.Get("/print.docx", h.weekDOCX)
		router.Post("/print.docx", h.weekDOCX)
		router.Get("/print/year.docx", h.yearDOCX)
		router.Post("/print/year.docx", h.yearDOCX)
		router.Get("/funerals/{id}/list.docx", h.funeralDOCX)
		router.Post("/funerals/{id}/list.docx", h.funeralDOCX)
		router.Get("/intentions/{id}/receipt.docx", h.receiptDOCX)
		router.Post("/intentions/{id}/receipt.docx", h.receiptDOCX)
		router.Get("/register.docx", h.registerDOCX)
		router.Post("/register.docx", h.registerDOCX)
		router.Get("/intentions/{id}/receipt", h.receiptPage)
		router.Get("/intentions/{id}/receipt.pdf", h.receiptPDF)
		router.Get("/print/year", h.yearPrintPage)
		router.Get("/pdf/year", h.yearPDF)
		router.Post("/print/year/save", h.saveYearPDF)
		router.Get("/funerals/{id}/print", h.funeralPrintPage)
		router.Get("/funerals/{id}/list.pdf", h.funeralPDF)
		router.Get("/register", h.registerPage)
		router.Get("/register.pdf", h.registerPDF)
		router.Get("/print", h.printPreview)
		router.Post("/print/font", h.savePrintFont)
		router.Handle("/static/*", revalidate(http.FileServerFS(staticFS)))
	})
}

func (h *handler) home(w http.ResponseWriter, r *http.Request) {
	if r.URL.RawQuery != "" {
		h.week(w, r)
		return
	}

	h.start(w, r)
}

func (h *handler) openIntentions(w http.ResponseWriter, r *http.Request) {
	if h.fullScreen != nil {
		h.fullScreen()
	}

	target := weekURL(intentions.NextWeekStart(h.now()))
	if r.URL.Query().Get("notices") == "1" {
		target += "&notices=1"
	}

	http.Redirect(w, r, target, http.StatusSeeOther)
}

func (h *handler) start(w http.ResponseWriter, r *http.Request) {
	setting, err := settings.Load(h.db)
	if err != nil {
		log.Printf("error loading settings: %v", err)
	}

	render(w, http.StatusOK, startTemplate, startView{
		ParishName: setting.ParishName,
		Address:    setting.Address,
		WeekURL:    "/open",
		Draft:      h.draftNotice(),
		Warning:    h.dbWarning,
		Version:    h.version,
		Update:     h.availableUpdate(),
		Notices:    len(h.notices(intentions.NextWeekStart(h.now()).Format(intentions.DateLayout))),
	})
}

func draftPath(dataDir string) string {
	if dataDir == "" {
		return ""
	}

	return filepath.Join(dataDir, draft.FileName)
}

func (h *handler) week(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()

	start, err := h.weekStart(query)
	if err != nil {
		http.Error(w, "nieprawidłowa data tygodnia, oczekiwano RRRR-MM-DD", http.StatusBadRequest)
		return
	}

	var state weekState
	switch {
	case query.Get("draft") == "1":
		form, ok := h.restoredForm(w, start)
		if !ok {
			return
		}
		if form == nil {
			http.Redirect(w, r, weekURL(start), http.StatusSeeOther)
			return
		}
		state.form = form
	case query.Get("delete") != "":
		intention, ok := h.findIntention(w, query.Get("delete"))
		if !ok {
			return
		}

		d := newDeleteView(start, intention)
		all := query.Get("all") == "1"
		valid := !all
		seriesMasses := 0
		if intention.SeriesID > 0 {
			summary, err := gregorian.Load(h.db, intention.SeriesID, h.now())
			switch {
			case errors.Is(err, gregorian.ErrSeriesNotFound):
			case err != nil:
				log.Printf("error loading gregorian series %d: %v", intention.SeriesID, err)
				serverError(w)
				return
			default:
				seriesMasses = summary.Count()
				valid = d.addSeries(summary, intention.ID, h.now(), all)
			}
		}
		if intention.DeceasedID > 0 && (intention.SeriesID == 0 || all || seriesMasses <= 1) {
			orders, err := funeral.PlannedOrders(h.db, intention)
			if err != nil {
				log.Printf("error loading pool orders of intention %d: %v", intention.ID, err)
				serverError(w)
				return
			}
			d.addPool(orders)
		}
		if !valid {
			http.Error(w, "całą serię można usunąć tylko z pierwszej Mszy serii (1/30)", http.StatusBadRequest)
			return
		}
		state.delete = &d
	case query.Get("edit") != "":
		intention, ok := h.findIntention(w, query.Get("edit"))
		if !ok {
			return
		}

		at := intention.MassAt.In(intentions.TimeZone)
		day := cmp.Or(query.Get("day"), at.Format(intentions.DateLayout))
		massTime := cmp.Or(query.Get("time"), at.Format("15:04"))

		f := newFormView(start, day, massTime)
		f.EditID = intention.ID
		f.Content, f.Bold = intention.Content, intention.BoldRanges()
		f.IsOutsideParish = intention.IsOutsideParish
		f.IsGregorian = intention.IsGregorian
		f.IsDeceased = intention.IsDeceased
		f.IsHidden = intention.IsHidden
		f.FromFixed, f.FixedReplaced, f.SavedContent = intention.FromFixed(), intention.FixedReplaced(), intention.Content
		f.Amount = intention.Amount.FormValue()
		f.SeriesID = intention.SeriesID
		f.AcceptedOn = intention.AcceptedOn
		f.IsFuneral = intention.DeceasedID > 0
		f.DeceasedID = intention.DeceasedID
		f.OrderedBy = intention.OrderedBy
		f.placeholder = intention.IsPlaceholder
		if intention.DeceasedID > 0 {
			orders, err := funeral.PlannedOrders(h.db, intention)
			if err != nil {
				log.Printf("error checking pool orders of intention %d: %v", intention.ID, err)
				serverError(w)
				return
			}
			f.PoolLocked = len(orders) > 0
			f.HandedLocked = intention.IsOutsideParish && anyHandedTo(orders)
		}
		if intention.IsPlaceholder {
			f.AcceptedOn = h.today()
		}
		if origin, ok := parseListOrigin(query); ok {
			openedFromList(&f, origin)
		}
		state.form = &f
	case query.Get("new") == "1":
		f := newFormView(start, query.Get("day"), query.Get("time"))
		if id, err := strconv.Atoi(query.Get("series")); err == nil && id > 0 {
			f.SeriesID = id
		}
		id, err := strconv.Atoi(query.Get("deceased_id"))
		if mode, ok := parsePlanMode(query); (err != nil || id <= 0) && ok && mode.deceased > 0 {
			id, err = mode.deceased, nil
		}
		if err == nil && id > 0 {
			f.IsFuneral = true
			f.IsDeceased = true
			f.DeceasedID = id
			if order, err := strconv.Atoi(query.Get("order")); err == nil && order > 0 {
				f.OrderID = order
				f.prefillOrder = true
			}
			if orders, ok := positiveInts(query["orders"]); ok && len(orders) > 0 {
				f.ComposeOrders = orders
				f.IsGregorian = true
				f.IsOutsideParish = query.Get("outside") == "1"
				f.prefillOrder = true
			}
		}
		h.markOrigin(&f, query)
		state.form = &f
	case query.Get("clear") == "1":
		state.clear = true
	case query.Get("feast") != "":
		day, err := time.ParseInLocation(intentions.DateLayout, query.Get("feast"), intentions.TimeZone)
		if err != nil {
			http.Error(w, "nieprawidłowa data dnia, oczekiwano RRRR-MM-DD", http.StatusBadRequest)
			return
		}

		f := newFeastView(day)
		f.Feast, err = calendar.Feast(h.db, day.Format(intentions.DateLayout))
		if err != nil {
			log.Printf("error loading feast for %s: %v", day.Format(intentions.DateLayout), err)
			serverError(w)
			return
		}
		state.feast = &f
	case query.Get("calendar") != "":
		year, err := strconv.Atoi(query.Get("calendar"))
		if err != nil || year < 1000 || year > 9999 {
			http.Error(w, "nieprawidłowy rok kalendarza, oczekiwano RRRR", http.StatusBadRequest)
			return
		}

		state.calendarYear = year
	case query.Get("payments") != "":
		http.Redirect(w, r, movedURL("/payments", query, "payments", paymentsWeek), http.StatusSeeOther)
		return
	case query.Get("gregorian") != "":
		http.Redirect(w, r, movedURL("/series", query, "gregorian", seriesActive), http.StatusSeeOther)
		return
	case query.Get("funeral") != "":
		http.Redirect(w, r, movedURL("/funerals", query, "funeral", funeralOpen), http.StatusSeeOther)
		return
	case query.Get("notices") == "1":
		state.notices = true
	case query.Get("site") != "":
		if !slices.Contains([]string{"1", "confirm", "done"}, query.Get("site")) {
			http.Error(w, "nieprawidłowy krok wysyłania na stronę, oczekiwano site=1|confirm|done", http.StatusBadRequest)
			return
		}
		dialog, err := h.newSiteDialog(r.Context(), start, query)
		if err != nil {
			log.Printf("error preparing the website dialog for %s: %v", start.Format(intentions.DateLayout), err)
			serverError(w)
			return
		}
		state.site = dialog
	}

	mode, ok := parsePlanMode(query)
	if !ok {
		http.Error(w, "nieprawidłowe zamówienia do zaplanowania, oczekiwano place=ID albo greg=ID zamówień jednego zmarłego", http.StatusBadRequest)
		return
	}
	if mode.active() {
		state.mode = mode
	}
	if mode.active() && state.form == nil {
		week := start.Format(intentions.DateLayout)
		if len(mode.place) > 0 {
			placing, deceasedID, err := h.newPlacing(query["place"], week)
			switch {
			case errors.Is(err, errInvalidFuneral), errors.Is(err, errMixedPlacing):
				http.Error(w, "nieprawidłowe zamówienia do zaplanowania, oczekiwano place=ID zamówień jednego zmarłego", http.StatusBadRequest)
				return
			case errors.Is(err, funeral.ErrNotFound):
				http.Error(w, "nie znaleziono zmarłego", http.StatusNotFound)
				return
			case err != nil:
				log.Printf("error loading orders to place: %v", err)
				serverError(w)
				return
			case placing == nil:
				http.Redirect(w, r, funeralURL(week, funeralOpen, deceasedID)+"#z-"+strconv.Itoa(deceasedID), http.StatusSeeOther)
				return
			}
			state.placing = placing
		} else if len(mode.greg) > 0 {
			placing, deceasedID, err := h.newGregPlacing(query["greg"], mode.outside, week)
			switch {
			case errors.Is(err, errInvalidFuneral), errors.Is(err, errMixedPlacing):
				http.Error(w, "nieprawidłowe zamówienia do gregorianki, oczekiwano greg=ID zamówień jednego zmarłego", http.StatusBadRequest)
				return
			case errors.Is(err, funeral.ErrNotFound):
				http.Error(w, "nie znaleziono zmarłego", http.StatusNotFound)
				return
			case err != nil:
				log.Printf("error loading orders for a gregorian series: %v", err)
				serverError(w)
				return
			case placing == nil:
				http.Redirect(w, r, funeralURL(week, funeralOpen, deceasedID)+"#z-"+strconv.Itoa(deceasedID), http.StatusSeeOther)
				return
			}
			state.gregPlacing = placing
		} else {
			d, err := funeral.Find(h.db, mode.deceased)
			switch {
			case errors.Is(err, funeral.ErrNotFound):
				http.Error(w, "nie znaleziono zmarłego", http.StatusNotFound)
				return
			case err != nil:
				log.Printf("error loading deceased %d: %v", mode.deceased, err)
				serverError(w)
				return
			}
			state.massFor = &massForView{
				DeceasedID: d.ID,
				Deceased:   deceasedName(d),
				EndURL:     funeralURL(week, funeralOpen, d.ID) + "#z-" + strconv.Itoa(d.ID),
			}
		}
	}

	state.saved, _ = strconv.Atoi(query.Get("saved"))
	state.trashKept = trashKeptText(query.Get("kept"))
	state.fromSearch = query.Get("from") == fromSearch
	if origin, ok := parseListOrigin(query); ok && state.form == nil {
		state.fromList = &origin
	}
	state.undo = h.undoNotice(query.Get("deleted"))
	state.unpaid = query.Get("unpaid") == "1"

	h.renderWeek(w, http.StatusOK, start, state)
}

func (h *handler) today() string {
	return h.now().In(intentions.TimeZone).Format(intentions.DateLayout)
}

func (h *handler) weekStart(query url.Values) (time.Time, error) {
	param := query.Get("week")
	if param == "" {
		return intentions.NextWeekStart(h.now()), nil
	}

	day, err := time.ParseInLocation(intentions.DateLayout, param, intentions.TimeZone)
	if err != nil {
		return time.Time{}, err
	}

	return intentions.WeekStart(day), nil
}

func (h *handler) printPreview(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()

	start, err := h.weekStart(query)
	if err != nil {
		http.Error(w, "nieprawidłowa data tygodnia, oczekiwano RRRR-MM-DD", http.StatusBadRequest)
		return
	}

	list, err := intentions.ForWeek(h.db, start)
	if err != nil {
		log.Printf("error loading week intention: %v", err)
		serverError(w)
		return
	}

	day, ok := parsePrintDay(query.Get("day"), start)
	if !ok {
		http.Error(w, "nieprawidłowy dzień wydruku, oczekiwano RRRR-MM-DD w wybranym tygodniu", http.StatusBadRequest)
		return
	}

	setting, schedules, ok := h.printSettings(w)
	if !ok {
		return
	}
	opts := parsePrintOptions(query, setting.SelectedScheduleID, schedules, rememberedHidden(setting.PrintHidden, countHidden(list, day)))
	opts.Day = day

	if query.Has("hidden") && opts.Hidden.param() != setting.PrintHidden {
		err = settings.SavePrintHidden(h.db, opts.Hidden.param())
		if err != nil {
			log.Printf("error saving the hidden intentions print choice: %v", err)
		}
	}

	view := newPrintView(start, list, opts, schedules)
	view.Font = h.printFontBar(r)
	view.Font.HasSingle = true
	view.DOCX = newDocxSave(r, view.DOCXURL())
	view.Message = savedMessage(r)
	render(w, http.StatusOK, printTemplate, view)
}

func (h *handler) printSettings(w http.ResponseWriter) (settings.Setting, []masses.Schedule, bool) {
	setting, err := settings.Load(h.db)
	if err != nil {
		log.Printf("error loading settings: %v", err)
	}

	schedules, err := masses.Load(h.db)
	if err != nil {
		log.Printf("error loading schedules: %v", err)
		serverError(w)
		return settings.Setting{}, nil, false
	}

	return setting, schedules, true
}

func (h *handler) plannedForPrint(start time.Time, opts printOptions, schedules []masses.Schedule) (map[string][]time.Time, error) {
	if !opts.Blanks || !opts.Planned {
		return nil, nil
	}

	for i := range schedules {
		if schedules[i].ID != opts.ScheduleID {
			continue
		}

		list, err := masses.InRange(h.db, start, start.AddDate(0, 0, 7), &schedules[i])
		if err != nil {
			return nil, err
		}

		planned := make(map[string][]time.Time)
		for _, m := range list {
			if m.Planned {
				date := m.At.Format(intentions.DateLayout)
				planned[date] = append(planned[date], m.At)
			}
		}

		return planned, nil
	}

	return nil, nil
}

func (h *handler) pdf(w http.ResponseWriter, r *http.Request) {
	view, opts, name, ok := h.weekPrint(w, r)
	if !ok {
		return
	}

	var buf bytes.Buffer
	err := writeWeekPDF(&buf, view, opts)
	if err != nil {
		log.Printf("error generating pdf for week %s: %v", view.Week(), err)
		serverError(w)
		return
	}

	writePDFResponse(w, &buf, name+".pdf")
}

func (h *handler) weekDOCX(w http.ResponseWriter, r *http.Request) {
	view, opts, name, ok := h.weekPrint(w, r)
	if !ok {
		return
	}

	file, err := weekDOCX(view, opts, name+".docx")
	if err != nil {
		log.Printf("error generating docx for week %s: %v", view.Week(), err)
		serverError(w)
		return
	}

	h.sendDOCX(w, r, file)
}

func (h *handler) weekPrint(w http.ResponseWriter, r *http.Request) (weekView, pdfOptions, string, bool) {
	query := r.URL.Query()

	start, err := h.weekStart(query)
	if err != nil {
		http.Error(w, "nieprawidłowa data tygodnia, oczekiwano RRRR-MM-DD", http.StatusBadRequest)
		return weekView{}, pdfOptions{}, "", false
	}

	list, err := intentions.ForWeek(h.db, start)
	if err != nil {
		log.Printf("error loading week intention: %v", err)
		serverError(w)
		return weekView{}, pdfOptions{}, "", false
	}

	setting, schedules, ok := h.printSettings(w)
	if !ok {
		return weekView{}, pdfOptions{}, "", false
	}
	options := parsePrintOptions(query, setting.SelectedScheduleID, schedules, hiddenSkip)
	options.Day, ok = parsePrintDay(query.Get("day"), start)
	if !ok {
		http.Error(w, "nieprawidłowy dzień wydruku, oczekiwano RRRR-MM-DD w wybranym tygodniu", http.StatusBadRequest)
		return weekView{}, pdfOptions{}, "", false
	}
	planned, err := h.plannedForPrint(start, options, schedules)
	if err != nil {
		log.Printf("error loading planned masses for week %s: %v", start.Format(intentions.DateLayout), err)
		serverError(w)
		return weekView{}, pdfOptions{}, "", false
	}
	opts := pdfOptions{hidden: options.Hidden, day: options.Day, planned: planned, names: h.boldNames()}
	opts.look, _ = h.printLook(setting)
	if options.Blanks {
		opts.blanks = options.Lines
		opts.extra = options.Extra
	}

	feasts, err := calendar.FeastsForWeek(h.db, start)
	if err != nil {
		log.Printf("error loading week feasts: %v", err)
		serverError(w)
		return weekView{}, pdfOptions{}, "", false
	}

	setting, err = settings.Load(h.db)
	if err != nil {
		log.Printf("error loading settings: %v", err)
		serverError(w)
		return weekView{}, pdfOptions{}, "", false
	}

	steps, err := gregorian.Steps(h.db, seriesIDs(list))
	if err != nil {
		log.Printf("error loading gregorian series steps: %v", err)
		serverError(w)
		return weekView{}, pdfOptions{}, "", false
	}

	view := newWeekView(start, list)
	setFeasts(view.Days, feasts)
	setSeriesSteps(view.Days, steps)
	view.ParishName = setting.ParishName
	view.Address = setting.PrintedAddress()

	return view, opts, printFileName(start, options), true
}

func (h *handler) create(w http.ResponseWriter, r *http.Request) {
	h.save(w, r, intentions.Intention{})
}

func (h *handler) createEmptyMass(w http.ResponseWriter, r *http.Request) {
	err := r.ParseForm()
	if err != nil {
		http.Error(w, "nieprawidłowe dane formularza", http.StatusBadRequest)
		return
	}

	day := r.PostForm.Get("day")
	massTime := r.PostForm.Get("time")
	input := intentions.Input{MassAt: day + " " + massTime, Content: "-"}
	err = h.validate.Struct(input)
	messages, ok := intentions.ValidationMessages(err)
	if err != nil && !ok {
		log.Printf("unexpected validation error: %v", err)
		serverError(w)
		return
	}

	massAtOnly := make(map[string]string)
	if message, found := messages["mass_at"]; found {
		massAtOnly["mass_at"] = message
	}
	errs := formErrors(day, massTime, massAtOnly, nil)

	var mass intentions.Intention
	if len(errs) == 0 {
		mass.MassAt, _ = time.ParseInLocation(intentions.MassAtLayout, input.MassAt, intentions.TimeZone)
		mass.IsPlaceholder = true

		var taken int64
		err = h.db.Model(&intentions.Intention{}).Where("mass_at = ? AND is_outside_parish = ?", mass.MassAt, false).Count(&taken).Error
		if err != nil {
			log.Printf("error checking the Mass at %s: %v", input.MassAt, err)
			serverError(w)
			return
		}
		if taken > 0 {
			errs["time"] = "O tej godzinie jest już Msza – dodaj do niej intencję."
		}
	}

	if len(errs) > 0 {
		start := intentions.NextWeekStart(h.now())
		if week, parseErr := time.ParseInLocation(intentions.DateLayout, r.PostForm.Get("week"), intentions.TimeZone); parseErr == nil {
			start = intentions.WeekStart(week)
		}

		form := newFormView(start, day, massTime)
		form.Content, form.Bold = r.PostForm.Get("content"), r.PostForm.Get("bold")
		form.IsOutsideParish = r.PostForm.Get("outside") == "on"
		form.IsGregorian = r.PostForm.Get("gregorian") == "on"
		form.IsDeceased = r.PostForm.Get("deceased") == "on"
		form.IsHidden = r.PostForm.Get("hidden") == "on"
		form.Amount = r.PostForm.Get("amount")
		form.AcceptedOn = strings.TrimSpace(r.PostForm.Get("accepted"))
		form.SeriesID, _ = strconv.Atoi(r.PostForm.Get("series"))
		form.Errors = errs
		if token := r.PostForm.Get("draft_token"); len(token) <= maxDraftToken {
			form.DraftToken = token
		}
		h.markOrigin(&form, r.PostForm)

		mode, _ := parsePlanMode(r.PostForm)
		h.renderWeek(w, http.StatusUnprocessableEntity, start, weekState{form: &form, mode: mode})
		return
	}

	err = intentions.Save(h.db, &mass)
	if err != nil {
		log.Printf("error adding an empty Mass at %s: %v", input.MassAt, err)
		serverError(w)
		return
	}
	h.finishDraft(r.PostForm.Get("draft_token"))

	week := intentions.WeekStart(mass.MassAt).Format(intentions.DateLayout)
	if r.PostForm.Get("from") == fromSearch {
		http.Redirect(w, r, h.backToSearchURL(week, mass.ID), http.StatusSeeOther)
		return
	}

	if origin, ok := parseListOrigin(r.PostForm); ok {
		http.Redirect(w, r, shownInWeekURL(week, mass.ID, origin), http.StatusSeeOther)
		return
	}

	http.Redirect(w, r, keepMode(fmt.Sprintf("/?week=%s&saved=%d#i-%d", week, mass.ID, mass.ID), r.PostForm), http.StatusSeeOther)
}

func (h *handler) update(w http.ResponseWriter, r *http.Request) {
	intention, ok := h.findIntention(w, chi.URLParam(r, "id"))
	if !ok {
		return
	}

	h.save(w, r, intention)
}

func (h *handler) delete(w http.ResponseWriter, r *http.Request) {
	intention, ok := h.findIntention(w, chi.URLParam(r, "id"))
	if !ok {
		return
	}

	var batch int64
	err := h.db.Transaction(func(tx *gorm.DB) error {
		var err error
		batch, err = trash.Move(tx, []intentions.Intention{intention}, time.Time{}, h.now())
		if err != nil {
			return err
		}
		err = tx.Delete(&intention).Error
		if err != nil {
			return err
		}

		return gregorian.Release(tx, []intentions.Intention{intention})
	})
	if err != nil {
		log.Printf("error deleting intention %d: %v", intention.ID, err)
		serverError(w)
		return
	}
	err = h.drafts.DiscardEdit(intention.ID)
	if err != nil {
		log.Printf("error removing draft of deleted intention %d: %v", intention.ID, err)
	}

	_ = r.ParseForm()
	http.Redirect(w, r, keepMode(deletedURL(intentions.WeekStart(intention.MassAt), batch), r.PostForm), http.StatusSeeOther)
}

func (h *handler) settingsPage(w http.ResponseWriter, r *http.Request) {
	setting, err := settings.Load(h.db)
	if err != nil {
		log.Printf("error loading settings: %v", err)
		serverError(w)
		return
	}

	query := r.URL.Query()
	view, ok := h.settingsView(w, setting, query.Get("week"))
	if !ok {
		return
	}
	view.Saved = query.Get("saved") == "1"
	if path := query.Get("exported"); path != "" {
		view.Notice = exportedNotice(path)
	}
	if backupName := query.Get("imported"); backupName != "" {
		view.Notice = importedNotice(backupName, h.dataDir)
	}
	if notice := backupDirNotice(query.Get("backup_dir")); notice != "" {
		view.Notice = notice
	}
	if n, err := strconv.Atoi(query.Get("backup_days")); err == nil {
		view.Notice = backupDaysNotice(n)
	}
	view.BackupError = backupErrorMessage(query.Get("backup_error"), view.BackupDir)
	if name := query.Get("bak"); name != "" {
		view.Notice = backupNotice(name)
	}
	if query.Get("wiped") != "" {
		view.Notice = wipedNotice(query)
	}
	if query.Get("demo_added") != "" {
		view.Notice = demoNotice(query)
	}
	view.Site.Notice = siteSettingsNotice(query.Get("site"))

	closeURL := settingsURL(view.Week, false) + "#porzadki"
	switch {
	case query.Get("wipe") == "1":
		view.Dialog = wipeDialog(view.Week, "")
	case query.Get("demo") == "1":
		view.Dialog = demoDialog(view.Week, "")
		if view.HasRecords {
			view.Dialog.Error = "W bazie są już intencje albo listy „Po pogrzebie”. Dane testowe można dodać tylko do pustej bazy – najpierw ją wyczyść."
		}
	case query.Get("delete_schedule") != "":
		id, err := strconv.Atoi(query.Get("delete_schedule"))
		if err != nil {
			http.Error(w, "nieprawidłowy identyfikator porządku", http.StatusBadRequest)
			return
		}

		schedule, err := masses.Find(h.db, id)
		if errors.Is(err, masses.ErrScheduleNotFound) {
			http.Error(w, "nie znaleziono porządku mszy", http.StatusNotFound)
			return
		}
		if err != nil {
			log.Printf("error loading schedule %d: %v", id, err)
			serverError(w)
			return
		}

		view.Dialog = &settingsDialog{
			Title:    "Usunąć porządek mszy?",
			Text:     scheduleDeleteText(schedule),
			Note:     "Przed usunięciem program zapisze kopię danych (plik .bak w folderze danych).",
			Action:   "/settings/schedules/" + strconv.Itoa(id) + "/delete",
			Button:   "Usuń porządek",
			Week:     view.Week,
			CloseURL: closeURL,
		}
	case query.Get("restore") == "1":
		view.Dialog = &settingsDialog{
			Title:    "Przywrócić domyślne porządki?",
			Text:     "Wszystkie porządki mszy zostaną zastąpione domyślnymi z programu. Własne zmiany w porządkach i stałe intencje przepadną.",
			Note:     "Przed zmianą program zapisze kopię danych (plik .bak w folderze danych), z której można je odzyskać.",
			Action:   "/settings/schedules/restore",
			Button:   "Przywróć domyślne",
			Week:     view.Week,
			CloseURL: closeURL,
		}
	case query.Get("import") == "1":
		h.importDialog(&view, settingsURL(view.Week, false))
	case query.Get("trash") == "1":
		view.openTrash(query.Get("restore"))
	}

	render(w, http.StatusOK, settingsTemplate, view)
}

func (h *handler) settingsView(w http.ResponseWriter, setting settings.Setting, week string) (settingsView, bool) {
	schedules, err := masses.Load(h.db)
	if err != nil {
		log.Printf("error loading schedules: %v", err)
		serverError(w)
		return settingsView{}, false
	}

	view := newSettingsView(setting, schedules, week)
	view.Topbar = h.topbar(view.Week, railSettings)
	view.WipeURL = databaseSectionURL(view.Week, "wipe")
	view.DemoURL = databaseSectionURL(view.Week, "demo")
	view.HasRecords, err = database.HasRecords(h.db)
	if err != nil {
		log.Printf("error checking for records: %v", err)
		view.HasRecords = true
	}

	batches, err := trash.List(h.db, h.now())
	if err != nil {
		log.Printf("error loading the trash: %v", err)
	}
	view.Trash = newTrashRows(batches, h.now(), view.Week)
	view.TrashURL = settingsTrashURL(view.Week, 0)
	view.DataDir = h.dataDir
	view.LogFile = h.logFile

	state := h.backups.State()
	view.BackupDir = state.Dir
	view.BackupLabel = backupLabel(state, h.now())
	view.LastExport = "jeszcze nie było"
	if !state.LastExport.IsZero() {
		view.LastExport = backupTime(state.LastExport, h.now())
	}
	view.CanChooseDir = h.chooseDir != nil
	view.DailyCopies = strconv.Itoa(state.DailyCopies)
	view.DailyMax = backup.MaxDailyCopies
	view.DailyList = dailyCopiesLabel(state)
	view.Update = newUpdateView(h.updater, h.now())
	view.Version = h.version
	view.Site = newSiteSettingsView(h.siteConfig())

	return view, true
}

func (h *handler) topbar(week, active string) topbarView {
	setting, err := settings.Load(h.db)
	if err != nil {
		log.Printf("error loading settings: %v", err)
	}

	topbar := newTopbarView(setting, h.backups.State(), h.now())
	topbar.Draft = h.draftNotice()
	topbar.Nav = h.railNav(week, active)

	return topbar
}

func (h *handler) scheduleForm(w http.ResponseWriter, r *http.Request) {
	week := r.URL.Query().Get("week")

	idParam := chi.URLParam(r, "id")
	if idParam == "" {
		h.renderSchedule(w, http.StatusOK, newScheduleFormView(masses.Schedule{}, week))
		return
	}

	id, err := strconv.Atoi(idParam)
	if err != nil {
		http.Error(w, "nieprawidłowy identyfikator porządku", http.StatusBadRequest)
		return
	}

	schedule, err := masses.Find(h.db, id)
	if errors.Is(err, masses.ErrScheduleNotFound) {
		http.Error(w, "nie znaleziono porządku mszy", http.StatusNotFound)
		return
	}
	if err != nil {
		log.Printf("error loading schedule %d: %v", id, err)
		serverError(w)
		return
	}

	h.renderSchedule(w, http.StatusOK, newScheduleFormView(schedule, week))
}

func (h *handler) renderSchedule(w http.ResponseWriter, status int, view scheduleFormView) {
	view.Topbar = h.topbar(view.Week, railSettings)
	render(w, status, scheduleTemplate, view)
}

const duplicateScheduleMessage = "Porządek o tej nazwie już istnieje."

func (h *handler) saveSchedule(w http.ResponseWriter, r *http.Request) {
	id := 0
	if idParam := chi.URLParam(r, "id"); idParam != "" {
		var err error
		id, err = strconv.Atoi(idParam)
		if err != nil {
			http.Error(w, "nieprawidłowy identyfikator porządku", http.StatusBadRequest)
			return
		}
	}

	err := r.ParseForm()
	if err != nil {
		http.Error(w, "nieprawidłowe dane formularza", http.StatusBadRequest)
		return
	}
	week := r.PostForm.Get("week")

	schedule, errs := scheduleFromForm(r.PostForm)
	schedule.ID = id
	if errs["name"] == "" {
		taken, err := masses.NameTaken(h.db, schedule.Name, id)
		if err != nil {
			log.Printf("error checking schedule name: %v", err)
			serverError(w)
			return
		}
		if taken {
			errs["name"] = duplicateScheduleMessage
		}
	}
	var drops []fixedDrop
	if len(errs) == 0 && id != 0 {
		current, err := masses.Find(h.db, id)
		switch {
		case errors.Is(err, masses.ErrScheduleNotFound):
			http.Error(w, "nie znaleziono porządku mszy", http.StatusNotFound)
			return
		case err != nil:
			log.Printf("error loading schedule %d: %v", id, err)
			serverError(w)
			return
		}

		orphans := masses.Orphans(current.Fixed, schedule.Masses)
		if unconfirmedDrops(orphans, r.PostForm["drop"]) {
			drops = fixedDrops(orphans)
		}
	}
	if len(errs) == 0 && len(drops) == 0 {
		_, err = masses.Save(h.db, schedule)
		switch {
		case errors.Is(err, masses.ErrDuplicateName):
			errs["name"] = duplicateScheduleMessage
		case errors.Is(err, masses.ErrScheduleNotFound):
			http.Error(w, "nie znaleziono porządku mszy", http.StatusNotFound)
			return
		case err != nil:
			log.Printf("error saving schedule %d: %v", id, err)
			serverError(w)
			return
		}
	}

	if len(errs) > 0 || len(drops) > 0 {
		view := newScheduleFormView(schedule, week)
		view.Name = r.PostForm.Get("name")
		for i := range view.Days {
			view.Days[i].Value = r.PostForm.Get(view.Days[i].Field)
			view.Days[i].Error = errs[view.Days[i].Field]
		}
		if len(errs) > 0 {
			view.Errors = errs
		}
		view.Drops = drops
		h.renderSchedule(w, http.StatusUnprocessableEntity, view)
		return
	}

	http.Redirect(w, r, settingsURL(week, true)+"#porzadki", http.StatusSeeOther)
}

func (h *handler) deleteSchedule(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(chi.URLParam(r, "id"))
	if err != nil {
		http.Error(w, "nieprawidłowy identyfikator porządku", http.StatusBadRequest)
		return
	}

	err = r.ParseForm()
	if err != nil {
		http.Error(w, "nieprawidłowe dane formularza", http.StatusBadRequest)
		return
	}

	_, err = masses.Find(h.db, id)
	if errors.Is(err, masses.ErrScheduleNotFound) {
		http.Error(w, "nie znaleziono porządku mszy", http.StatusNotFound)
		return
	}
	if err != nil {
		log.Printf("error loading schedule %d: %v", id, err)
		serverError(w)
		return
	}
	name, err := h.backupBefore("przed-usunieciem-porzadku")
	if err != nil {
		http.Error(w, "nie udało się zapisać kopii danych, więc porządek mszy nie został usunięty", http.StatusInternalServerError)
		return
	}

	err = masses.Delete(h.db, id)
	if err != nil {
		log.Printf("error deleting schedule %d: %v", id, err)
		serverError(w)
		return
	}

	http.Redirect(w, r, settingsBackupURL(r.PostForm.Get("week"), name)+"#porzadki", http.StatusSeeOther)
}

func (h *handler) restoreSchedules(w http.ResponseWriter, r *http.Request) {
	err := r.ParseForm()
	if err != nil {
		http.Error(w, "nieprawidłowe dane formularza", http.StatusBadRequest)
		return
	}

	name, err := h.backupBefore("przed-przywroceniem-porzadkow")
	if err != nil {
		http.Error(w, "nie udało się zapisać kopii danych, więc porządki mszy zostały bez zmian", http.StatusInternalServerError)
		return
	}

	err = masses.RestoreDefaults(h.db)
	if err != nil {
		log.Printf("error restoring default schedules: %v", err)
		serverError(w)
		return
	}

	http.Redirect(w, r, settingsBackupURL(r.PostForm.Get("week"), name)+"#porzadki", http.StatusSeeOther)
}

func (h *handler) saveSettings(w http.ResponseWriter, r *http.Request) {
	err := r.ParseForm()
	if err != nil {
		http.Error(w, "nieprawidłowe dane formularza", http.StatusBadRequest)
		return
	}

	setting, errs := settingsFromForm(r.PostForm)
	view, ok := h.settingsView(w, setting, r.PostForm.Get("week"))
	if !ok {
		return
	}

	if len(errs) > 0 {
		view.Errors = errs
		view.QuickAmounts = r.PostForm.Get("quick_amounts")
		view.QuickPreview = nil
		if r.PostForm.Has("notices") {
			view.GregorianDays = r.PostForm.Get("gregorian_days")
			view.ExportDays = r.PostForm.Get("export_days")
		}
		render(w, http.StatusUnprocessableEntity, settingsTemplate, view)
		return
	}

	err = settings.SaveParish(h.db, setting)
	if err != nil {
		log.Printf("error saving settings: %v", err)
		serverError(w)
		return
	}
	if r.PostForm.Has("print_names") {
		err = settings.SavePrintNamesBold(h.db, setting.PrintNamesBold)
		if err != nil {
			log.Printf("error saving bold names on printouts: %v", err)
			serverError(w)
			return
		}
	}
	if r.PostForm.Has("list_bold") {
		err = settings.SaveListBoldHidden(h.db, setting.ListBoldHidden)
		if err != nil {
			log.Printf("error saving bold text on the list: %v", err)
			serverError(w)
			return
		}
	}
	if r.PostForm.Has("print_design") {
		err = settings.SavePrintDesign(h.db, setting.PrintDesign)
		if err != nil {
			log.Printf("error saving the print design: %v", err)
			serverError(w)
			return
		}
	}
	if r.PostForm.Has("notices") {
		err = settings.SaveNotices(h.db, setting)
		if err != nil {
			log.Printf("error saving notice settings: %v", err)
			serverError(w)
			return
		}
	}

	http.Redirect(w, r, settingsURL(view.Week, true), http.StatusSeeOther)
}

const importErrorMessage = "Nie udało się pobrać kalendarza z GCatholic. Sprawdź połączenie z internetem i spróbuj ponownie."

func (h *handler) importFeasts(w http.ResponseWriter, r *http.Request) {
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

	years := []int{start.Year()}
	if end := start.AddDate(0, 0, 6); end.Year() != start.Year() {
		years = append(years, end.Year())
	}

	setting, err := settings.Load(h.db)
	if err != nil {
		log.Printf("error loading settings: %v", err)
		serverError(w)
		return
	}

	feasts := make(map[string]string)
	for _, year := range years {
		celebrations, err := h.fetchCelebrations(r.Context(), year)
		if err != nil {
			log.Printf("error fetching GCatholic calendar %d: %v", year, err)
			h.renderWeek(w, http.StatusBadGateway, start, weekState{importError: importErrorMessage})
			return
		}

		celebrations = slices.DeleteFunc(celebrations, func(c gcatholic.Celebration) bool {
			return skipped(setting.FeastImport, c.Kind())
		})
		texts := gcatholic.Texts(celebrations)
		for i := range 7 {
			date := start.AddDate(0, 0, i).Format(intentions.DateLayout)
			if text, ok := texts[date]; ok {
				feasts[date] = text
			}
		}
	}

	err = h.db.Transaction(func(tx *gorm.DB) error {
		added, err := calendar.AddMissing(tx, feasts)
		if err != nil {
			return err
		}

		return calendar.MarkImported(tx, start, added, h.now())
	})
	if err != nil {
		log.Printf("error saving imported feasts for week %s: %v", start.Format(intentions.DateLayout), err)
		serverError(w)
		return
	}

	http.Redirect(w, r, keepMode("/?week="+start.Format(intentions.DateLayout), r.PostForm), http.StatusSeeOther)
}

func (h *handler) saveFeast(w http.ResponseWriter, r *http.Request) {
	day, err := time.ParseInLocation(intentions.DateLayout, chi.URLParam(r, "date"), intentions.TimeZone)
	if err != nil {
		http.Error(w, "nieprawidłowa data dnia, oczekiwano RRRR-MM-DD", http.StatusBadRequest)
		return
	}

	err = r.ParseForm()
	if err != nil {
		http.Error(w, "nieprawidłowe dane formularza", http.StatusBadRequest)
		return
	}

	date := day.Format(intentions.DateLayout)
	start := intentions.WeekStart(day)
	feast := strings.TrimSpace(r.PostForm.Get("feast"))

	if utf8.RuneCountInString(feast) > maxFeastLength {
		f := newFeastView(day)
		f.Feast = feast
		f.Error = fmt.Sprintf("Maksymalnie %d znaków.", maxFeastLength)
		h.renderWeek(w, http.StatusUnprocessableEntity, start, weekState{feast: &f})
		return
	}

	err = calendar.SaveFeast(h.db, date, feast)
	if err != nil {
		log.Printf("error saving feast for %s: %v", date, err)
		serverError(w)
		return
	}

	http.Redirect(w, r, keepMode("/?week="+start.Format(intentions.DateLayout)+"#d-"+date, r.PostForm), http.StatusSeeOther)
}

func (h *handler) clearWeek(w http.ResponseWriter, r *http.Request) {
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

	onlyEmpty := r.PostForm.Get("only") == "empty"
	var batch int64
	err = h.db.Transaction(func(tx *gorm.DB) error {
		list, err := intentions.ForWeek(tx, start)
		if err != nil {
			return err
		}
		if onlyEmpty {
			list = slices.DeleteFunc(list, func(i intentions.Intention) bool { return !i.IsPlaceholder })
			if len(list) == 0 {
				return nil
			}
		}
		batch, err = trash.Move(tx, list, start, h.now())
		if err != nil {
			return err
		}
		if onlyEmpty {
			ids := make([]int, 0, len(list))
			for _, i := range list {
				ids = append(ids, i.ID)
			}
			err = tx.Delete(&intentions.Intention{}, ids).Error
		} else {
			err = intentions.DeleteWeek(tx, start)
		}
		if err != nil {
			return err
		}
		err = masses.Unmark(tx, start)
		if err != nil {
			return err
		}

		return gregorian.Release(tx, list)
	})
	if err != nil {
		log.Printf("error clearing week %s: %v", start.Format(intentions.DateLayout), err)
		serverError(w)
		return
	}

	http.Redirect(w, r, keepMode(deletedURL(start, batch), r.PostForm), http.StatusSeeOther)
}

func postedWeekStart(r *http.Request) (time.Time, error) {
	day, err := time.ParseInLocation(intentions.DateLayout, r.PostForm.Get("week"), intentions.TimeZone)
	if err != nil {
		return time.Time{}, err
	}

	return intentions.WeekStart(day), nil
}

func (h *handler) createSlots(w http.ResponseWriter, r *http.Request) {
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

	id, err := strconv.Atoi(r.PostForm.Get("schedule"))
	if err != nil {
		http.Error(w, "nieznany porządek mszy", http.StatusBadRequest)
		return
	}

	schedule, err := masses.Find(h.db, id)
	if errors.Is(err, masses.ErrScheduleNotFound) {
		http.Error(w, "nieznany porządek mszy", http.StatusBadRequest)
		return
	}
	if err != nil {
		log.Printf("error loading schedule %d: %v", id, err)
		serverError(w)
		return
	}

	h.slotsMu.Lock()
	defer h.slotsMu.Unlock()

	existing, err := intentions.ForWeek(h.db, start)
	if err != nil {
		log.Printf("error loading week intention: %v", err)
		serverError(w)
		return
	}

	var placeholders, fixed []intentions.Intention
	for _, slot := range schedule.Slots(start, existing) {
		if slot.IsPlaceholder {
			placeholders = append(placeholders, slot)
		} else {
			fixed = append(fixed, slot)
		}
	}

	err = h.db.Transaction(func(tx *gorm.DB) error {
		if len(placeholders) > 0 {
			err := tx.Create(&placeholders).Error
			if err != nil {
				return err
			}
		}

		for i := range fixed {
			err := intentions.Save(tx, &fixed[i])
			if err != nil {
				return err
			}
		}

		return masses.MarkLoaded(tx, start, schedule.ID)
	})
	if err != nil {
		log.Printf("error creating slots for week %s: %v", start.Format(intentions.DateLayout), err)
		serverError(w)
		return
	}

	err = settings.SaveSchedule(h.db, schedule.ID)
	if err != nil {
		log.Printf("error saving selected schedule %d: %v", schedule.ID, err)
	}

	http.Redirect(w, r, keepMode("/?week="+start.Format(intentions.DateLayout), r.PostForm), http.StatusSeeOther)
}

func (h *handler) findIntention(w http.ResponseWriter, idParam string) (intentions.Intention, bool) {
	id, err := strconv.Atoi(idParam)
	if err != nil {
		http.Error(w, "nieprawidłowy identyfikator intencji", http.StatusBadRequest)
		return intentions.Intention{}, false
	}

	var intention intentions.Intention
	err = h.db.First(&intention, id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		http.Error(w, "nie znaleziono intencji", http.StatusNotFound)
		return intentions.Intention{}, false
	}
	if err != nil {
		log.Printf("error finding intention %d: %v", id, err)
		serverError(w)
		return intentions.Intention{}, false
	}

	return intention, true
}

func (h *handler) save(w http.ResponseWriter, r *http.Request, intention intentions.Intention) {
	err := r.ParseForm()
	if err != nil {
		http.Error(w, "nieprawidłowe dane formularza", http.StatusBadRequest)
		return
	}

	token := r.PostForm.Get("draft_token")
	isNew := intention.ID == 0
	wasEmpty := intention.IsPlaceholder
	before := intentionValues(intention)
	if isNew {
		if id, ok := h.submitted.lookup(token, r.PostForm); ok {
			var done intentions.Intention
			if err := h.db.Limit(1).Find(&done, id).Error; err == nil && done.ID != 0 {
				h.redirectSaved(w, r, done, r.PostForm.Get("copy") == "1")
				return
			}
		}
	}

	day := r.PostForm.Get("day")
	massTime := r.PostForm.Get("time")
	content := r.PostForm.Get("content")
	bold := intentions.ParseBold(content, r.PostForm.Get("bold"))
	if !r.PostForm.Has("bold") && content == intention.Content {
		bold = intention.BoldRunes()
	}
	outside := r.PostForm.Get("outside") == "on"
	isGregorian := r.PostForm.Get("gregorian") == "on"
	deceased := r.PostForm.Get("deceased") == "on"
	hidden := r.PostForm.Get("hidden") == "on"
	amountText := r.PostForm.Get("amount")
	amount, amountErr := intentions.ParseGrosze(amountText)
	copying := r.PostForm.Get("copy") == "1"
	acceptedOn := strings.TrimSpace(r.PostForm.Get("accepted"))
	funeralOn := r.PostForm.Get("funeral") == "on"
	deceasedChoice := r.PostForm.Get("deceased_id")
	orderedBy := strings.TrimSpace(r.PostForm.Get("ordered_by"))
	newDeceased := funeral.Deceased{
		Name:   strings.TrimSpace(r.PostForm.Get("deceased_name")),
		DiedOn: strings.TrimSpace(r.PostForm.Get("deceased_died")),
		Note:   strings.TrimSpace(r.PostForm.Get("deceased_note")),
	}
	if funeralOn && copying {
		orderedBy = ""
		amount, amountErr, amountText = 0, nil, ""
	}

	seriesID := intention.SeriesID
	if intention.ID == 0 {
		seriesID = 0
		if param := r.PostForm.Get("series"); param != "" {
			seriesID, err = strconv.Atoi(param)
			if err != nil || seriesID < 0 {
				http.Error(w, "nieprawidłowy identyfikator serii", http.StatusBadRequest)
				return
			}
		}
	}

	var summary gregorian.Summary
	seriesErr := ""
	if seriesID > 0 {
		summary, err = gregorian.Load(h.db, seriesID, h.now())
		switch {
		case errors.Is(err, gregorian.ErrSeriesNotFound):
			if intention.ID == 0 {
				seriesErr = "Ta seria gregoriańska już nie istnieje."
			}
			seriesID = 0
		case err != nil:
			log.Printf("error loading gregorian series %d: %v", seriesID, err)
			serverError(w)
			return
		}
	}

	step := 0
	if seriesID > 0 {
		isGregorian, deceased = true, true
		for i, m := range summary.Masses {
			if m.ID == intention.ID {
				step = i + 1
			}
		}
		if step != 1 {
			outside = summary.Series.IsOutsideParish
			first, err := h.seriesFirstMass(summary)
			if err != nil {
				log.Printf("error loading the first Mass of gregorian series %d: %v", seriesID, err)
				serverError(w)
				return
			}
			funeralOn = first.DeceasedID > 0
			deceasedChoice = strconv.Itoa(first.DeceasedID)
			orderedBy = first.OrderedBy
			content, bold = summary.Series.Content, nil
			if first.Content == content {
				bold = first.BoldRunes()
			}
			amount, amountErr = 0, nil
			if len(summary.Masses) > 0 && summary.Masses[0].AcceptedOn != "" {
				acceptedOn = summary.Masses[0].AcceptedOn
			}
		}
		if other := summary.MassOn(day); other != nil && other.ID != intention.ID {
			seriesErr = "Ta seria ma już Mszę w tym dniu."
		}
		if intention.ID == 0 {
			switch {
			case summary.Status != gregorian.StatusActive:
				seriesErr = "Ta seria jest już zakończona albo przerwana."
			case summary.Count() >= gregorian.Length:
				seriesErr = "Ta seria ma już 30 Mszy."
			}
		}
	} else if copying && isGregorian {
		amount = 0
	}

	fixedReplaced := intention.FixedReplaced()
	if r.PostForm.Get("from_fixed") == "1" {
		fixedReplaced = r.PostForm.Get("fixed_replaced") == "on"
	}

	today := h.today()
	if acceptedOn == "" && (intention.ID == 0 || intention.IsPlaceholder) {
		acceptedOn = today
	}

	poolLocked, handedLocked := false, false
	if intention.ID > 0 && intention.DeceasedID > 0 {
		orders, err := funeral.PlannedOrders(h.db, intention)
		if err != nil {
			log.Printf("error checking pool orders of intention %d: %v", intention.ID, err)
			serverError(w)
			return
		}
		if len(orders) > 0 {
			poolLocked = true
			funeralOn, deceasedChoice = true, strconv.Itoa(intention.DeceasedID)
			handedLocked = intention.IsOutsideParish && anyHandedTo(orders)
			outside = outside || handedLocked
		}
	}

	deceasedID := 0
	reopenList := false
	funeralErrs := make(map[string]string)
	if funeralOn {
		deceased = true
		switch deceasedChoice {
		case "new":
			for field, message := range funeral.Check(newDeceased.Name, newDeceased.DiedOn, newDeceased.Note, today) {
				funeralErrs["deceased_"+field] = message
			}
		case "", "0":
			funeralErrs["deceased"] = "Wybierz zmarłego z listy albo dodaj nowego."
		default:
			id, err := strconv.Atoi(deceasedChoice)
			if err != nil || id <= 0 {
				http.Error(w, "nieprawidłowy identyfikator zmarłego", http.StatusBadRequest)
				return
			}
			list, err := funeral.Load(h.db, id, h.now())
			switch {
			case errors.Is(err, funeral.ErrNotFound):
				funeralErrs["deceased"] = "Tego zmarłego nie ma już w programie – wybierz innego albo dodaj nowego."
			case err != nil:
				log.Printf("error loading deceased %d: %v", id, err)
				serverError(w)
				return
			default:
				reopenList = list.Status != funeral.StatusOpen && (intention.ID == 0 || intention.DeceasedID != id)
			}
			deceasedID = id
		}
	} else {
		orderedBy = ""
	}

	composeIDs, ok := positiveInts(r.PostForm["orders"])
	if !ok {
		http.Error(w, "nieprawidłowy identyfikator zamówienia", http.StatusBadRequest)
		return
	}
	if !funeralOn || deceasedID == 0 || intention.ID != 0 || seriesID != 0 || copying {
		composeIDs = nil
	}
	if len(composeIDs) > 0 {
		if !isGregorian {
			funeralErrs["compose"] = "Zamówienia z puli łączysz w gregoriankę – zostaw zaznaczone „Msza gregoriańska”."
		}
		for _, id := range composeIDs {
			order, err := funeral.FindOrder(h.db, deceasedID, id)
			switch {
			case errors.Is(err, funeral.ErrOrderTaken) || err == nil && !order.InPool():
				funeralErrs["compose"] = "Część zamówień nie jest już w puli – wróć do listy i zaznacz je jeszcze raz."
			case err != nil:
				log.Printf("error loading order %d: %v", id, err)
				serverError(w)
				return
			}
		}
	}

	orderID := 0
	if param := r.PostForm.Get("order"); param != "" && len(composeIDs) == 0 && funeralOn && deceasedID > 0 && intention.ID == 0 && seriesID == 0 && !copying {
		orderID, err = strconv.Atoi(param)
		if err != nil || orderID <= 0 {
			http.Error(w, "nieprawidłowy identyfikator zamówienia", http.StatusBadRequest)
			return
		}
		order, err := funeral.FindOrder(h.db, deceasedID, orderID)
		switch {
		case errors.Is(err, funeral.ErrOrderTaken) || err == nil && !order.InPool():
			funeralErrs["order"] = "Tego zamówienia nie ma już w puli – wybierz inne albo wpisz nowe."
		case err != nil:
			log.Printf("error loading order %d: %v", orderID, err)
			serverError(w)
			return
		}
	}

	trimmed, trimmedBold := intentions.TrimBold(content, bold)
	input := intentions.Input{
		MassAt:          day + " " + massTime,
		Content:         trimmed,
		IsOutsideParish: outside,
		IsGregorian:     isGregorian,
		IsDeceased:      deceased,
		IsHidden:        hidden,
		Amount:          amount,
		AcceptedOn:      acceptedOn,
		OrderedBy:       orderedBy,
	}

	err = h.validate.Struct(input)
	messages, ok := intentions.ValidationMessages(err)
	if err != nil && !ok {
		log.Printf("unexpected validation error: %v", err)
		serverError(w)
		return
	}

	errs := formErrors(day, massTime, messages, amountErr)
	if _, bad := errs["accepted"]; !bad && acceptedOn > today {
		errs["accepted"] = "Data przyjęcia nie może być późniejsza niż dzisiaj."
	}
	if seriesErr != "" {
		errs["series"] = seriesErr
	}
	if message, ok := messages["ordered_by"]; ok {
		errs["ordered_by"] = message
	}
	for field, message := range funeralErrs {
		errs[field] = message
	}
	if len(errs) > 0 {
		start := intentions.NextWeekStart(h.now())
		if week, parseErr := time.ParseInLocation(intentions.DateLayout, r.PostForm.Get("week"), intentions.TimeZone); parseErr == nil {
			start = intentions.WeekStart(week)
		}

		form := newFormView(start, day, massTime)
		form.Content, form.Bold = content, intentions.FormatBold(content, bold)
		form.IsOutsideParish = outside
		form.IsGregorian = isGregorian
		form.IsDeceased = deceased
		form.IsHidden = hidden
		form.Amount = amountText
		form.AcceptedOn = acceptedOn
		form.Errors = errs
		form.EditID = intention.ID
		form.placeholder = intention.IsPlaceholder
		form.SeriesID = seriesID
		form.IsFuneral = funeralOn
		form.PoolLocked = poolLocked
		form.FromFixed, form.FixedReplaced, form.SavedContent = intention.FromFixed(), fixedReplaced, intention.Content
		form.HandedLocked = handedLocked
		form.DeceasedID = deceasedID
		form.NewDeceased = deceasedChoice == "new"
		form.DeceasedName, form.DeceasedDied, form.DeceasedNote = newDeceased.Name, newDeceased.DiedOn, newDeceased.Note
		form.OrderedBy = orderedBy
		form.OrderID = orderID
		form.ComposeOrders = composeIDs
		if token := r.PostForm.Get("draft_token"); len(token) <= maxDraftToken {
			form.DraftToken = token
		}
		h.markOrigin(&form, r.PostForm)

		mode, _ := parsePlanMode(r.PostForm)
		h.renderWeek(w, http.StatusUnprocessableEntity, start, weekState{form: &form, mode: mode})
		return
	}

	newSeries := intention.ID == 0 && seriesID == 0 && isGregorian && !copying
	rename := seriesID > 0 && step == 1 && input.Content != summary.Series.Content
	syncAccepted := seriesID > 0 && step == 1 && input.AcceptedOn != "" && input.AcceptedOn != intention.AcceptedOn
	moveSeries := seriesID > 0 && step == 1 && input.IsOutsideParish != summary.Series.IsOutsideParish
	syncFuneral := seriesID > 0 && step == 1 && (deceasedChoice == "new" || deceasedID != intention.DeceasedID || orderedBy != intention.OrderedBy)

	err = h.db.Transaction(func(tx *gorm.DB) error {
		switch {
		case newSeries:
			series, err := gregorian.Create(tx, input.Content, input.IsOutsideParish)
			if err != nil {
				return err
			}
			intention.SeriesID = series.ID
		case seriesID > 0:
			intention.SeriesID = seriesID
		}
		if rename {
			err := gregorian.Rename(tx, seriesID, input.Content)
			if err != nil {
				return err
			}
		}
		if syncAccepted {
			err := gregorian.SetAccepted(tx, seriesID, input.AcceptedOn)
			if err != nil {
				return err
			}
		}
		if moveSeries {
			err := gregorian.SetOutside(tx, seriesID, input.IsOutsideParish)
			if err != nil {
				return err
			}
		}

		if funeralOn && deceasedChoice == "new" {
			err := funeral.Create(tx, &newDeceased, h.now())
			if err != nil {
				return err
			}
			deceasedID = newDeceased.ID
		}
		if reopenList {
			err := funeral.Reopen(tx, deceasedID, h.now())
			if err != nil {
				return err
			}
		}
		if syncFuneral {
			err := tx.Model(&intentions.Intention{}).Where("series_id = ?", seriesID).Updates(map[string]any{"deceased_id": deceasedID, "ordered_by": orderedBy}).Error
			if err != nil {
				return err
			}
		}
		intention.Apply(input)
		intention.SetBold(trimmedBold)
		if seriesID > 0 && step == 1 {
			err := tx.Model(&intentions.Intention{}).Where("series_id = ?", seriesID).Update("bold", intention.Bold).Error
			if err != nil {
				return err
			}
		}
		intention.SetFixedReplaced(fixedReplaced)
		intention.DeceasedID = deceasedID
		err := intentions.Save(tx, &intention)
		if err != nil {
			return err
		}
		taken := composeIDs
		if orderID > 0 {
			taken = []int{orderID}
		}
		err = funeral.TakeOrders(tx, deceasedID, taken, intention)
		if err != nil {
			return err
		}
		if intention.SeriesID > 0 {
			return gregorian.Normalize(tx, intention.SeriesID)
		}

		return nil
	})
	if errors.Is(err, funeral.ErrOrderTaken) {
		http.Error(w, "tego zamówienia nie ma już w puli", http.StatusConflict)
		return
	}
	if err != nil {
		log.Printf("error saving intention %d: %v", intention.ID, err)
		serverError(w)
		return
	}
	h.finishDraft(token)
	if isNew {
		h.submitted.remember(token, r.PostForm, intention.ID)
	} else if !copying && !wasEmpty {
		var saved intentions.Intention
		if err := h.db.Limit(1).Find(&saved, intention.ID).Error; err == nil && saved.ID != 0 {
			h.edits.remember(intention.ID, before, intentionValues(saved))
		}
	}

	h.redirectSaved(w, r, intention, copying)
}

func anyHandedTo(orders []funeral.Order) bool {
	return slices.ContainsFunc(orders, func(o funeral.Order) bool { return o.HandedTo != "" })
}

func (h *handler) redirectSaved(w http.ResponseWriter, r *http.Request, intention intentions.Intention, copying bool) {
	week := intentions.WeekStart(intention.MassAt).Format(intentions.DateLayout)
	if copying {
		query := url.Values{}
		query.Set("week", week)
		query.Set("edit", strconv.Itoa(intention.ID))
		query.Set("saved", strconv.Itoa(intention.ID))
		if origin, ok := parseListOrigin(r.PostForm); ok {
			query.Set("from", origin.Kind)
			if origin.ID > 0 {
				query.Set("back", strconv.Itoa(origin.ID))
			}
		}
		http.Redirect(w, r, keepMode("/?"+query.Encode(), r.PostForm), http.StatusSeeOther)
		return
	}

	if r.PostForm.Get("from") == fromSearch {
		http.Redirect(w, r, h.backToSearchURL(week, intention.ID), http.StatusSeeOther)
		return
	}
	if origin, ok := parseListOrigin(r.PostForm); ok {
		http.Redirect(w, r, savedListURL(origin, week, intention.ID), http.StatusSeeOther)
		return
	}
	if mode, ok := parsePlanMode(r.PostForm); ok && mode.deceased > 0 && intention.DeceasedID == mode.deceased {
		http.Redirect(w, r, savedListURL(listOrigin{Kind: fromFunerals, ID: mode.deceased}, week, intention.ID), http.StatusSeeOther)
		return
	}

	http.Redirect(w, r, keepMode(fmt.Sprintf("/?week=%s&saved=%d#i-%d", week, intention.ID, intention.ID), r.PostForm), http.StatusSeeOther)
}

func formErrors(day, massTime string, messages map[string]string, amountErr error) map[string]string {
	errs := make(map[string]string)

	if day == "" {
		errs["day"] = intentions.RequiredMessage
	}
	if massTime == "" {
		errs["time"] = intentions.RequiredMessage
	}
	if message, ok := messages["mass_at"]; ok && day != "" && massTime != "" {
		errs["time"] = message
	}
	if message, ok := messages["content"]; ok {
		errs["content"] = message
	}
	if amountErr != nil {
		errs["amount"] = intentions.AmountMessage(amountErr)
	} else if message, ok := messages["amount"]; ok {
		errs["amount"] = message
	}
	if message, ok := messages["accepted_on"]; ok {
		errs["accepted"] = message
	}

	return errs
}

type weekState struct {
	form         *formView
	delete       *deleteView
	feast        *feastView
	clear        bool
	calendarYear int
	saved        int
	trashKept    string
	unpaid       bool
	importError  string
	undo         *undoView
	fromSearch   bool
	fromList     *listOrigin
	notices      bool
	placing      *placingView
	gregPlacing  *gregPlacing
	massFor      *massForView
	mode         planMode
	site         *siteDialog
}

func (h *handler) renderWeek(w http.ResponseWriter, status int, start time.Time, state weekState) {
	list, err := intentions.ForWeek(h.db, start)
	if err != nil {
		log.Printf("error loading week intention: %v", err)
		serverError(w)
		return
	}

	feasts, err := calendar.FeastsForWeek(h.db, start)
	if err != nil {
		log.Printf("error loading week feasts: %v", err)
		serverError(w)
		return
	}

	schedules, err := masses.Load(h.db)
	if err != nil {
		log.Printf("error loading schedules: %v", err)
		serverError(w)
		return
	}

	view := newWeekView(start, list)
	view.SearchURL, view.SearchRemembered = h.searches.url(start.Format(intentions.DateLayout))
	setFeasts(view.Days, feasts)
	if last, ok, err := calendar.LastImport(h.db, start); err != nil {
		log.Printf("error loading the feast import of week %s: %v", start.Format(intentions.DateLayout), err)
	} else if ok {
		view.FeastImport = newFeastImportView(last, h.now())
	}
	upcoming := intentions.NextWeekStart(h.now())
	view.IsUpcoming = start.Equal(upcoming)
	view.Relation = newWeekRelation(start, h.now())
	view.UpcomingURL = weekURL(upcoming)
	view.Schedules = schedules

	setting, err := settings.Load(h.db)
	if err != nil {
		log.Printf("error loading settings: %v", err)
	}
	view.SelectedScheduleID = setting.SelectedScheduleID
	view.Theme = setting.Theme
	view.Topbar = newTopbarView(setting, h.backups.State(), h.now())
	view.Topbar.Week = view.Week()
	if state.form == nil {
		view.Topbar.Draft = h.draftNotice()
	}

	active, err := gregorian.Active(h.db, h.now())
	if err != nil {
		log.Printf("error loading gregorian series: %v", err)
		serverError(w)
		return
	}
	steps, err := gregorian.Steps(h.db, seriesIDs(list))
	if err != nil {
		log.Printf("error loading gregorian series steps: %v", err)
		serverError(w)
		return
	}
	setSeriesSteps(view.Days, steps)
	h.setListBold(view.Days, !setting.ListBoldHidden)
	view.Site, _ = h.siteButton(start, newSitePayload(view))
	view.SiteDialog = state.site
	setFixedLinks(view.Days, schedules, view.Week())
	view.ActiveSeries = len(active)
	markSeriesDue(view.Days, active, view.Week())
	view.SeriesNotices = seriesNotices(active, start)

	if state.form != nil {
		state.form.Today = h.today()
		if state.form.EditID == 0 && state.form.AcceptedOn == "" {
			state.form.AcceptedOn = state.form.Today
		}
		err = h.prepareSeriesForm(state.form, active)
		if err != nil {
			log.Printf("error loading gregorian series for the form: %v", err)
			serverError(w)
			return
		}
		err = h.prepareFuneralForm(state.form)
		if err != nil {
			log.Printf("error loading the deceased for the form: %v", err)
			serverError(w)
			return
		}
		state.form.QuickAmounts = quickAmountOptions(setting.QuickAmounts, state.form.Amount)
		state.form.OtherDraft = h.otherDraft(state.form.DraftToken)
		view.Form = state.form
		markSelected(view.Days, state.form.Day, state.form.Time)
		markEditing(view.Days, state.form.EditID)
		state.form.SharedWarning = sharedWarning(view.Days, state.form)
	}
	if state.fromSearch {
		h.searches.openWeek(view.Week())
	}
	view.Return = h.returnToSearch(view.Week(), state.form)
	if state.fromList != nil {
		view.Return = listReturn(*state.fromList, view.Week())
	}
	view.Delete = state.delete
	if state.clear && len(list) > 0 {
		c := newClearView(list)
		view.Clear = &c
	}
	view.Feast = state.feast
	if state.calendarYear != 0 {
		from, to := calendarRange(state.calendarYear)
		counts, err := intentions.CountByDay(h.db, from, to)
		if err != nil {
			log.Printf("error counting intentions for %d: %v", state.calendarYear, err)
			serverError(w)
			return
		}

		yearMasses, err := masses.InRange(h.db, from, to, nil)
		if err != nil {
			log.Printf("error loading masses for %d: %v", state.calendarYear, err)
			serverError(w)
			return
		}

		c := newCalendarView(state.calendarYear, start, h.now(), counts, massesByDay(yearMasses))
		if state.calendarYear < h.now().In(intentions.TimeZone).Year() && yearHasIntentions(state.calendarYear, counts) {
			c.YearPrintURL = yearPrintURL(state.calendarYear, start.Format(intentions.DateLayout))
		}
		view.Calendar = &c
	}
	if state.unpaid {
		view.ShowUnpaid = true
		markUnpaid(view.Days)
	}
	view.ImportError = state.importError
	view.Undo = state.undo
	view.TrashKept = state.trashKept
	if state.undo == nil {
		view.EditUndo = h.editUndo(state.saved, state.mode)
	}
	markSaved(view.Days, state.saved)
	notices := h.notices(view.Week())
	view.Placing = state.placing
	view.GregPlacing = state.gregPlacing
	view.MassFor = state.massFor
	view.Mode = state.mode
	keepModeInWeek(&view, state.mode)
	if view.Calendar != nil {
		view.Calendar.keepMode(state.mode)
	}
	for i := range view.Days {
		view.Days[i].FeastURL = withMode(view.Days[i].FeastURL, state.mode)
	}
	if view.Feast != nil {
		view.Feast.CloseURL = withMode(view.Feast.CloseURL, state.mode)
		view.Feast.Mode = state.mode
	}
	if state.notices {
		view.Notices = &noticesView{
			List:        notices,
			CloseURL:    view.WeekURL(),
			SettingsURL: settingsURL(view.Week(), false) + "#powiadomienia",
			Week:        view.Week(),
			Saved:       h.savedNotice(state.saved, listOrigin{Kind: fromNotices}),
		}
	}
	view.Topbar.Nav = view.railNav(h.now())
	view.Topbar.Nav.setNotices(notices)
	view.Topbar.Nav.CalendarURL = withMode(view.Topbar.Nav.CalendarURL, state.mode)
	view.Topbar.Nav.UpcomingURL = withMode(view.Topbar.Nav.UpcomingURL, state.mode)
	hoursLoaded, hoursKnown := len(schedules) == 0, true
	if !hoursLoaded {
		loaded, err := masses.LoadedSchedule(h.db, start)
		if err != nil {
			log.Printf("error checking loaded Mass hours of week %s: %v", view.Week(), err)
			hoursKnown = false
		}
		hoursLoaded = loaded > 0
	}
	if !start.Before(intentions.WeekStart(h.now())) {
		view.FeastsMissing = view.FeastImport == nil
		view.HoursMissing = hoursKnown && !hoursLoaded
	}
	view.WeekDone = hoursKnown && hoursLoaded && view.FeastImport != nil

	render(w, status, weekTemplate, view)
}

func render(w http.ResponseWriter, status int, tmpl *template.Template, data any) {
	var buf bytes.Buffer

	err := tmpl.Execute(&buf, data)
	if err != nil {
		log.Printf("error rendering template %s: %v", tmpl.Name(), err)
		serverError(w)
		return
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)

	_, err = buf.WriteTo(w)
	if err != nil {
		log.Printf("error writing response: %v", err)
	}
}

func (h *handler) prepareSeriesForm(form *formView, active []gregorian.Summary) error {
	if form.EditID > 0 {
		if form.SeriesID == 0 {
			return nil
		}

		summary, err := gregorian.Load(h.db, form.SeriesID, h.now())
		if errors.Is(err, gregorian.ErrSeriesNotFound) {
			form.SeriesID = 0
			return nil
		}
		if err != nil {
			return err
		}

		form.SeriesLocked = true
		for i, m := range summary.Masses {
			if m.ID == form.EditID {
				form.SeriesStep = i + 1
			}
		}
		form.SeriesPaid = paidLabel(summary)
		form.IsGregorian = true
		form.IsDeceased = true
		if form.SeriesStep != 1 {
			form.IsOutsideParish = summary.Series.IsOutsideParish
			form.FuneralLocked = true
		}

		return nil
	}

	form.SeriesOptions = newSeriesOptions(active, form.Day, form.SeriesID)
	selected := form.SeriesID
	form.SeriesID = 0
	for _, option := range form.SeriesOptions {
		if option.ID != selected || !option.Checked {
			continue
		}

		form.SeriesID = option.ID
		form.SeriesStep = option.Step
		form.SeriesPaid = option.Paid
		form.Content = option.Content
		form.IsGregorian = true
		form.IsDeceased = true
		form.IsOutsideParish = option.Outside
		if form.Time == "" {
			form.Time = option.Time
			form.Times = timeOptions(form.Time)
		}
	}

	return nil
}

func sharedWarning(days []dayView, form *formView) bool {
	for _, day := range days {
		if day.Date != form.Day {
			continue
		}
		for _, mass := range day.Masses {
			if mass.TimeValue != form.Time {
				continue
			}

			if form.IsOutsideParish {
				return false
			}

			others, gregorians := mass.ParishFilled(), mass.ParishGregorians()
			for _, intention := range mass.Parish {
				if intention.ID != form.EditID || intention.IsPlaceholder {
					continue
				}
				others--
				if intention.IsGregorian {
					gregorians--
				}
			}

			return others > 0 && (form.IsGregorian || form.SeriesID > 0 || gregorians > 0)
		}
	}

	return false
}

func (h *handler) stopSeries(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(chi.URLParam(r, "id"))
	if err != nil {
		http.Error(w, "nieprawidłowy identyfikator serii", http.StatusBadRequest)
		return
	}

	err = r.ParseForm()
	if err != nil {
		http.Error(w, "nieprawidłowe dane formularza", http.StatusBadRequest)
		return
	}

	start, err := postedWeekStart(r)
	if err != nil {
		http.Error(w, "nieprawidłowa data tygodnia, oczekiwano RRRR-MM-DD", http.StatusBadRequest)
		return
	}

	future := r.PostForm.Get("future")
	if future != "" && future != "keep" && future != "delete" {
		http.Error(w, "nieprawidłowy wybór, oczekiwano future=keep|delete", http.StatusBadRequest)
		return
	}

	var batch int64
	var removed []intentions.Intention
	gone := false
	err = h.db.Transaction(func(tx *gorm.DB) error {
		if future == "delete" {
			var err error
			removed, err = gregorian.Intentions(tx, id, h.now())
			if err != nil {
				return err
			}
			if len(removed) > 0 {
				batch, err = h.trashIntentions(tx, removed)
				if err != nil {
					return err
				}
				err = trash.MarkStopped(tx, batch, id)
				if err != nil {
					return err
				}
				_, err = gregorian.Find(tx, id)
				if errors.Is(err, gregorian.ErrSeriesNotFound) {
					gone = true
					return nil
				}
				if err != nil {
					return err
				}
			}
		}

		return gregorian.Stop(tx, id, h.now())
	})
	if errors.Is(err, gregorian.ErrSeriesNotFound) {
		http.Error(w, "nie znaleziono serii gregoriańskiej", http.StatusNotFound)
		return
	}
	if err != nil {
		log.Printf("error stopping gregorian series %d: %v", id, err)
		serverError(w)
		return
	}
	h.discardDrafts(removed)

	week := start.Format(intentions.DateLayout)
	target := gregorianURL(week, seriesClosed, id)
	if gone {
		target = gregorianURL(week, seriesActive, 0)
	}
	if batch > 0 {
		target += "&deleted=" + strconv.FormatInt(batch, 10)
	}

	http.Redirect(w, r, target, http.StatusSeeOther)
}

func (h *handler) trashIntentions(tx *gorm.DB, list []intentions.Intention) (int64, error) {
	batch, err := trash.Move(tx, list, time.Time{}, h.now())
	if err != nil {
		return 0, err
	}

	ids := make([]int, 0, len(list))
	for _, intention := range list {
		ids = append(ids, intention.ID)
	}
	err = tx.Delete(&intentions.Intention{}, ids).Error
	if err != nil {
		return 0, err
	}

	return batch, gregorian.Release(tx, list)
}

func (h *handler) discardDrafts(list []intentions.Intention) {
	for _, intention := range list {
		err := h.drafts.DiscardEdit(intention.ID)
		if err != nil {
			log.Printf("error removing draft of deleted intention %d: %v", intention.ID, err)
		}
	}
}

func (h *handler) deleteSeries(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(chi.URLParam(r, "id"))
	if err != nil {
		http.Error(w, "nieprawidłowy identyfikator serii", http.StatusBadRequest)
		return
	}

	err = r.ParseForm()
	if err != nil {
		http.Error(w, "nieprawidłowe dane formularza", http.StatusBadRequest)
		return
	}

	start, err := postedWeekStart(r)
	if err != nil {
		http.Error(w, "nieprawidłowa data tygodnia, oczekiwano RRRR-MM-DD", http.StatusBadRequest)
		return
	}

	var batch int64
	var removed []intentions.Intention
	err = h.db.Transaction(func(tx *gorm.DB) error {
		var err error
		removed, err = gregorian.Intentions(tx, id, time.Time{})
		if err != nil {
			return err
		}
		if len(removed) == 0 {
			return gregorian.ErrSeriesNotFound
		}

		batch, err = h.trashIntentions(tx, removed)
		return err
	})
	if errors.Is(err, gregorian.ErrSeriesNotFound) {
		http.Error(w, "nie znaleziono serii gregoriańskiej", http.StatusNotFound)
		return
	}
	if err != nil {
		log.Printf("error deleting gregorian series %d: %v", id, err)
		serverError(w)
		return
	}
	h.discardDrafts(removed)

	http.Redirect(w, r, keepMode(deletedURL(start, batch), r.PostForm), http.StatusSeeOther)
}
