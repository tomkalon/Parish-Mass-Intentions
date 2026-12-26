package settings

import (
	"slices"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"go-parafia/internal/intentions"
)

const (
	settingID         = 1
	DefaultParishName = "Parafia pw. Trójcy Przenajświętszej i św. Leopolda w Rzezawie"
	MaxQuickAmounts   = 6

	DefaultGregorianNoticeDays = 7
	MaxGregorianNoticeDays     = 60
	DefaultExportReminderDays  = 30
	MaxExportReminderDays      = 365

	DefaultPrintScale = 100
)

var PrintScales = []int{100, 110, 120, 130, 140, 150}

var DefaultQuickAmounts = []intentions.Grosze{5000, 10000, 15000, 20000}

type Setting struct {
	ID                 int                 `json:"id"`
	ParishName         string              `json:"parish_name"`
	Address            string              `json:"address"`
	SelectedScheduleID int                 `json:"selected_schedule_id"`
	FeastImport        FeastImport         `json:"feast_import" gorm:"embedded;embeddedPrefix:feast_import_"`
	QuickAmounts       []intentions.Grosze `json:"quick_amounts" gorm:"serializer:json"`
	PrintHidden        string              `json:"print_hidden" gorm:"not null;default:''"`
	CalendarMarks      string              `json:"calendar_marks" gorm:"not null;default:''"`
	Theme              string              `json:"theme" gorm:"not null;default:''"`
	PrintFont          string              `json:"print_font" gorm:"not null;default:''"`
	PrintScale         int                 `json:"print_scale" gorm:"not null;default:0"`
	PrintDesign        string              `json:"print_design" gorm:"not null;default:''"`
	PrintAddressHidden bool                `json:"print_address_hidden" gorm:"not null;default:false"`
	PrintSingleNumber  bool                `json:"print_single_number" gorm:"not null;default:false"`
	ListBoldHidden     bool                `json:"list_bold_hidden" gorm:"not null;default:false"`
	PrintNamesBold     bool                `json:"print_names_bold" gorm:"not null;default:false"`
	FuneralGregJoined  bool                `json:"funeral_greg_joined" gorm:"not null;default:false"`

	GregorianNoticeOff  bool `json:"gregorian_notice_off" gorm:"not null;default:false"`
	GregorianNoticeDays int  `json:"gregorian_notice_days" gorm:"not null;default:0"`
	ExportReminderOff   bool `json:"export_reminder_off" gorm:"not null;default:false"`
	ExportReminderDays  int  `json:"export_reminder_days" gorm:"not null;default:0"`
	WebsiteNoticeOff    bool `json:"website_notice_off" gorm:"not null;default:false"`
}

// GregorianDays is how many days before the last planned Mass of a gregorian series to warn.
func (s Setting) GregorianDays() int {
	if s.GregorianNoticeDays <= 0 {
		return DefaultGregorianNoticeDays
	}

	return s.GregorianNoticeDays
}

// PrintPercent is the size of the text on printouts in percent of the default size.
func (s Setting) PrintPercent() int {
	if !slices.Contains(PrintScales, s.PrintScale) {
		return DefaultPrintScale
	}

	return s.PrintScale
}

// PrintedAddress is the parish address for printouts, empty when the user has hidden it.
func (s Setting) PrintedAddress() string {
	if s.PrintAddressHidden {
		return ""
	}

	return s.Address
}

// ExportDays is how many days after the last export to remind about a copy on a pendrive.
func (s Setting) ExportDays() int {
	if s.ExportReminderDays <= 0 {
		return DefaultExportReminderDays
	}

	return s.ExportReminderDays
}

type FeastImport struct {
	SkipSolemnities       bool `json:"skip_solemnities"`
	SkipFeasts            bool `json:"skip_feasts"`
	SkipMemorials         bool `json:"skip_memorials"`
	SkipOptionalMemorials bool `json:"skip_optional_memorials"`
	SkipOtherDays         bool `json:"skip_other_days"`
}

func Load(db *gorm.DB) (Setting, error) {
	var setting Setting
	err := db.Limit(1).Find(&setting, settingID).Error
	if setting.ParishName == "" {
		setting.ParishName = DefaultParishName
	}
	if len(setting.QuickAmounts) == 0 {
		setting.QuickAmounts = slices.Clone(DefaultQuickAmounts)
	}

	return setting, err
}

func SaveSchedule(db *gorm.DB, id int) error {
	return upsert(db, Setting{SelectedScheduleID: id}, "selected_schedule_id")
}

func SavePrintHidden(db *gorm.DB, value string) error {
	return upsert(db, Setting{PrintHidden: value}, "print_hidden")
}

func SaveFuneralGregJoined(db *gorm.DB, joined bool) error {
	return upsert(db, Setting{FuneralGregJoined: joined}, "funeral_greg_joined")
}

func SaveNotices(db *gorm.DB, setting Setting) error {
	return upsert(db, setting, "gregorian_notice_off", "gregorian_notice_days", "export_reminder_off", "export_reminder_days", "website_notice_off")
}

func SavePrintLook(db *gorm.DB, font string, scale int) error {
	if !slices.Contains(PrintScales, scale) {
		scale = DefaultPrintScale
	}
	if scale == DefaultPrintScale {
		scale = 0
	}

	return upsert(db, Setting{PrintFont: font, PrintScale: scale}, "print_font", "print_scale")
}

func SavePrintDesign(db *gorm.DB, design string) error {
	return upsert(db, Setting{PrintDesign: design}, "print_design")
}

func SavePrintSingleNumber(db *gorm.DB, on bool) error {
	return upsert(db, Setting{PrintSingleNumber: on}, "print_single_number")
}

func SaveListBoldHidden(db *gorm.DB, hidden bool) error {
	return upsert(db, Setting{ListBoldHidden: hidden}, "list_bold_hidden")
}

func SavePrintNamesBold(db *gorm.DB, bold bool) error {
	return upsert(db, Setting{PrintNamesBold: bold}, "print_names_bold")
}

func SavePrintAddressHidden(db *gorm.DB, hidden bool) error {
	return upsert(db, Setting{PrintAddressHidden: hidden}, "print_address_hidden")
}

func SaveCalendarMarks(db *gorm.DB, value string) error {
	return upsert(db, Setting{CalendarMarks: value}, "calendar_marks")
}

func SaveTheme(db *gorm.DB, value string) error {
	return upsert(db, Setting{Theme: value}, "theme")
}

func SaveParish(db *gorm.DB, setting Setting) error {
	return upsert(db, setting,
		"parish_name",
		"address",
		"feast_import_skip_solemnities",
		"feast_import_skip_feasts",
		"feast_import_skip_memorials",
		"feast_import_skip_optional_memorials",
		"feast_import_skip_other_days",
		"quick_amounts",
	)
}

func upsert(db *gorm.DB, setting Setting, columns ...string) error {
	setting.ID = settingID

	return db.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "id"}},
		DoUpdates: clause.AssignmentColumns(columns),
	}).Create(&setting).Error
}
