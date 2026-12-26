package web

import (
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"go-parafia/internal/gcatholic"
	"go-parafia/internal/intentions"
	"go-parafia/internal/masses"
	"go-parafia/internal/settings"
)

const maxSettingLength = 200

type feastKind struct {
	value string
	label string
	hint  string
	kind  gcatholic.Kind
	skip  func(f *settings.FeastImport) *bool
}

var feastKinds = []feastKind{
	{value: "solemnities", label: "Uroczystości", kind: gcatholic.Solemnity, skip: func(f *settings.FeastImport) *bool { return &f.SkipSolemnities }},
	{value: "feasts", label: "Święta", kind: gcatholic.Feast, skip: func(f *settings.FeastImport) *bool { return &f.SkipFeasts }},
	{value: "memorials", label: "Wspomnienia obowiązkowe", kind: gcatholic.Memorial, skip: func(f *settings.FeastImport) *bool { return &f.SkipMemorials }},
	{value: "optional-memorials", label: "Wspomnienia dowolne", kind: gcatholic.OptionalMemorial, skip: func(f *settings.FeastImport) *bool { return &f.SkipOptionalMemorials }},
	{value: "other-days", label: "Niedziele i dni szczególne", hint: "np. „XXXII Niedziela Zwykła”, „Środa Popielcowa”, „Wielki Czwartek”", kind: gcatholic.Other, skip: func(f *settings.FeastImport) *bool { return &f.SkipOtherDays }},
}

func skipped(f settings.FeastImport, kind gcatholic.Kind) bool {
	if kind == gcatholic.Weekday {
		return true
	}

	for _, k := range feastKinds {
		if k.kind == kind {
			return *k.skip(&f)
		}
	}

	return false
}

type settingsView struct {
	Week       string
	BackURL    string
	ParishName string
	Address    string
	Kinds      []kindOption
	Designs    []printDesignOption
	NamesBold  bool
	ListBold   bool
	Errors     map[string]string

	QuickAmounts string
	QuickPreview []string

	GregorianNotice bool
	GregorianDays   string
	GregorianMax    int
	ExportReminder  bool
	ExportDays      string
	ExportMax       int
	LastExport      string
	WebsiteNotice   bool

	Site siteSettingsView

	Saved   bool
	Notice  string
	DataDir string
	LogFile string

	ImportError string

	BackupDir    string
	BackupLabel  string
	BackupError  string
	CanChooseDir bool
	DailyCopies  string
	DailyMax     int
	DailyList    string

	Update  updateView
	Version string

	Trash         []trashRow
	TrashOpen     bool
	TrashURL      string
	TrashCloseURL string

	Schedules      []scheduleItem
	NewScheduleURL string
	RestoreURL     string
	Dialog         *settingsDialog

	WipeURL    string
	DemoURL    string
	HasRecords bool

	Topbar topbarView
}

type kindOption struct {
	Value   string
	Label   string
	Hint    string
	Checked bool
}

func (v settingsView) MaxLength() int {
	return maxSettingLength
}

func (v settingsView) MaxQuickAmounts() int {
	return settings.MaxQuickAmounts
}

func (v settingsView) DefaultQuickAmounts() string {
	values := make([]string, 0, len(settings.DefaultQuickAmounts))
	for _, amount := range settings.DefaultQuickAmounts {
		values = append(values, amount.FormValue())
	}

	return strings.Join(values, ", ")
}

func newSettingsView(setting settings.Setting, schedules []masses.Schedule, week string) settingsView {
	view := settingsView{
		Week:       normalizeWeek(week),
		BackURL:    "/",
		ParishName: setting.ParishName,
		Address:    setting.Address,
		Designs:    printDesignOptions(setting.PrintDesign),
		NamesBold:  setting.PrintNamesBold,
		ListBold:   !setting.ListBoldHidden,
	}
	if view.Week != "" {
		view.BackURL = "/?week=" + view.Week
	}

	for _, k := range feastKinds {
		view.Kinds = append(view.Kinds, kindOption{
			Value:   k.value,
			Label:   k.label,
			Hint:    k.hint,
			Checked: !*k.skip(&setting.FeastImport),
		})
	}

	var preview []string
	for _, amount := range setting.QuickAmounts {
		preview = append(preview, amount.FormValue())
	}
	view.QuickAmounts = strings.Join(preview, ", ")
	view.QuickPreview = preview

	view.GregorianNotice = !setting.GregorianNoticeOff
	view.GregorianDays = strconv.Itoa(setting.GregorianDays())
	view.GregorianMax = settings.MaxGregorianNoticeDays
	view.ExportReminder = !setting.ExportReminderOff
	view.ExportDays = strconv.Itoa(setting.ExportDays())
	view.ExportMax = settings.MaxExportReminderDays
	view.WebsiteNotice = !setting.WebsiteNoticeOff

	view.Schedules = scheduleItems(schedules, view.Week)
	view.NewScheduleURL = withWeek("/settings/schedules/new", view.Week)
	view.RestoreURL = withWeek("/settings?restore=1", view.Week)

	return view
}

func normalizeWeek(week string) string {
	day, err := time.ParseInLocation(intentions.DateLayout, week, intentions.TimeZone)
	if err != nil {
		return ""
	}

	return intentions.WeekStart(day).Format(intentions.DateLayout)
}

func settingsFromForm(form url.Values) (settings.Setting, map[string]string) {
	setting := settings.Setting{
		ParishName: strings.TrimSpace(form.Get("parish_name")),
		Address:    strings.TrimSpace(form.Get("address")),

		PrintDesign:    string(parsePrintDesign(form.Get("print_design"))),
		PrintNamesBold: slices.Contains(form["print_names"], "1"),
		ListBoldHidden: !slices.Contains(form["list_bold"], "1"),
	}

	for _, k := range feastKinds {
		*k.skip(&setting.FeastImport) = !slices.Contains(form["import"], k.value)
	}

	errs := settingsErrors(setting)
	amounts, message := parseQuickAmounts(form.Get("quick_amounts"))
	if message != "" {
		errs["quick_amounts"] = message
	}
	setting.QuickAmounts = amounts

	if form.Has("notices") {
		setting.GregorianNoticeOff = form.Get("notice_gregorian") != "on"
		setting.ExportReminderOff = form.Get("notice_export") != "on"
		setting.WebsiteNoticeOff = form.Get("notice_website") != "on"
		setting.GregorianNoticeDays, message = parseDays(form.Get("gregorian_days"), settings.MaxGregorianNoticeDays)
		if message != "" {
			errs["gregorian_days"] = message
		}
		setting.ExportReminderDays, message = parseDays(form.Get("export_days"), settings.MaxExportReminderDays)
		if message != "" {
			errs["export_days"] = message
		}
	}

	return setting, errs
}

func parseDays(text string, limit int) (int, string) {
	days, err := strconv.Atoi(strings.TrimSpace(text))
	if err != nil || days < 1 || days > limit {
		return 0, fmt.Sprintf("Wpisz liczbę dni od 1 do %d.", limit)
	}

	return days, ""
}

const quickAmountsMessage = "Wpisz kwoty w pełnych złotych, oddzielone przecinkami, np. 50, 100, 150."

func parseQuickAmounts(text string) ([]intentions.Grosze, string) {
	var amounts []intentions.Grosze
	for part := range strings.FieldsFuncSeq(text, func(r rune) bool { return r == ',' || r == ';' }) {
		if strings.TrimSpace(part) == "" {
			continue
		}

		amount, err := intentions.ParseGrosze(part)
		if err != nil || amount <= 0 || amount%100 != 0 {
			return nil, quickAmountsMessage
		}
		if !slices.Contains(amounts, amount) {
			amounts = append(amounts, amount)
		}
	}
	if len(amounts) > settings.MaxQuickAmounts {
		return nil, fmt.Sprintf("Podaj najwyżej %d kwot.", settings.MaxQuickAmounts)
	}

	return amounts, ""
}

func settingsErrors(setting settings.Setting) map[string]string {
	errs := make(map[string]string)

	if setting.ParishName == "" {
		errs["parish_name"] = intentions.RequiredMessage
	}
	tooLong := fmt.Sprintf("Maksymalnie %d znaków.", maxSettingLength)
	if utf8.RuneCountInString(setting.ParishName) > maxSettingLength {
		errs["parish_name"] = tooLong
	}
	if utf8.RuneCountInString(setting.Address) > maxSettingLength {
		errs["address"] = tooLong
	}

	return errs
}

func settingsURL(week string, saved bool) string {
	query := url.Values{}
	if week != "" {
		query.Set("week", week)
	}
	if saved {
		query.Set("saved", "1")
	}
	if len(query) == 0 {
		return "/settings"
	}

	return "/settings?" + query.Encode()
}

func settingsBackupURL(week, name string) string {
	query := url.Values{"bak": {name}}
	if week = normalizeWeek(week); week != "" {
		query.Set("week", week)
	}

	return "/settings?" + query.Encode()
}
