package funeral

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"gorm.io/gorm"

	"go-parafia/internal/intentions"
)

const (
	OpenDays      = 30
	ArchiveMonths = 5

	NameMax = 120
	NoteMax = 200
)

var (
	ErrNotFound = errors.New("deceased not found")
	ErrNotEmpty = errors.New("deceased still has masses")
)

type Deceased struct {
	ID         int        `json:"id"`
	Name       string     `json:"name" gorm:"not null"`
	DiedOn     string     `json:"died_on" gorm:"not null;default:''"`
	Note       string     `json:"note" gorm:"not null;default:''"`
	CreatedAt  time.Time  `json:"created_at"`
	ReopenedAt *time.Time `json:"reopened_at"`
	ArchivedAt *time.Time `json:"archived_at"`
}

func (Deceased) TableName() string {
	return "deceased"
}

func (d Deceased) Died() time.Time {
	day, err := time.ParseInLocation(intentions.DateLayout, d.DiedOn, intentions.TimeZone)
	if err != nil {
		return time.Time{}
	}

	return day
}

type Status int

const (
	StatusOpen Status = iota
	StatusClosed
	StatusArchived
)

type Summary struct {
	Deceased  Deceased
	Masses    int
	Done      int
	Outside   int
	Gregorian int
	Series    int
	Amount    intentions.Grosze
	Last      time.Time
	Status    Status
	ClosedAt  time.Time
	Manual    bool

	LastPicked int

	Pool         int
	PoolAmount   intentions.Grosze
	Handed       int
	HandedAmount intentions.Grosze
}

func (s Summary) Planned() int {
	return s.Masses - s.Done
}

func (s Summary) Empty() bool {
	return s.Masses == 0 && s.Pool == 0 && s.Handed == 0
}

func Check(name, diedOn, note, today string) map[string]string {
	errs := make(map[string]string)
	switch {
	case strings.TrimSpace(name) == "":
		errs["name"] = intentions.RequiredMessage
	case utf8.RuneCountInString(name) > NameMax:
		errs["name"] = fmt.Sprintf("Maksymalnie %d znaków.", NameMax)
	}
	if _, err := time.ParseInLocation(intentions.DateLayout, diedOn, intentions.TimeZone); diedOn == "" {
		errs["died"] = intentions.RequiredMessage
	} else if err != nil {
		errs["died"] = "Nieprawidłowy format, oczekiwano RRRR-MM-DD."
	} else if diedOn > today {
		errs["died"] = "Data śmierci nie może być późniejsza niż dzisiaj."
	}
	if utf8.RuneCountInString(note) > NoteMax {
		errs["note"] = fmt.Sprintf("Maksymalnie %d znaków.", NoteMax)
	}

	return errs
}

func Create(db *gorm.DB, d *Deceased, now time.Time) error {
	d.ID = 0
	d.CreatedAt = now.In(intentions.TimeZone)
	d.ReopenedAt = nil

	return db.Create(d).Error
}

func Find(db *gorm.DB, id int) (Deceased, error) {
	var list []Deceased
	err := db.Where("id = ?", id).Limit(1).Find(&list).Error
	if err != nil {
		return Deceased{}, err
	}
	if len(list) == 0 {
		return Deceased{}, ErrNotFound
	}

	return list[0], nil
}

func Update(db *gorm.DB, d Deceased) error {
	result := db.Model(&Deceased{}).Where("id = ?", d.ID).Updates(map[string]any{
		"name":    d.Name,
		"died_on": d.DiedOn,
		"note":    d.Note,
	})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		_, err := Find(db, d.ID)
		return err
	}

	return nil
}

func Reopen(db *gorm.DB, id int, now time.Time) error {
	return setDeceased(db, id, map[string]any{"reopened_at": now.In(intentions.TimeZone), "archived_at": nil})
}

func Archive(db *gorm.DB, id int, now time.Time) error {
	return setDeceased(db, id, map[string]any{"archived_at": now.In(intentions.TimeZone)})
}

func Unarchive(db *gorm.DB, id int) error {
	return setDeceased(db, id, map[string]any{"archived_at": nil})
}

func setDeceased(db *gorm.DB, id int, values map[string]any) error {
	result := db.Model(&Deceased{}).Where("id = ?", id).Updates(values)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrNotFound
	}

	return nil
}

func Delete(db *gorm.DB, id int) error {
	return db.Transaction(func(tx *gorm.DB) error {
		var linked, orders int64
		err := tx.Model(&intentions.Intention{}).Where("deceased_id = ?", id).Count(&linked).Error
		if err != nil {
			return err
		}
		err = tx.Model(&Order{}).Where("deceased_id = ?", id).Count(&orders).Error
		if err != nil {
			return err
		}
		if linked > 0 || orders > 0 {
			return ErrNotEmpty
		}

		result := tx.Delete(&Deceased{}, id)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return ErrNotFound
		}

		return nil
	})
}

func Masses(db *gorm.DB, id int) ([]intentions.Intention, error) {
	var list []intentions.Intention
	err := db.Where("deceased_id = ? AND is_placeholder = ?", id, false).Order("mass_at, id").Find(&list).Error

	return list, err
}

type poolTotals struct {
	DeceasedID   int
	Pool         int
	PoolAmount   int64
	Handed       int
	HandedAmount int64
}

type totals struct {
	DeceasedID int
	Masses     int
	Done       int
	Outside    int
	Gregorian  int
	Series     int
	Amount     int64
	LastAt     string
	LastID     int
}

func Lists(db *gorm.DB, now time.Time) ([]Summary, error) {
	var people []Deceased
	err := db.Find(&people).Error
	if err != nil {
		return nil, err
	}

	return summarize(db, people, now)
}

func Load(db *gorm.DB, id int, now time.Time) (Summary, error) {
	d, err := Find(db, id)
	if err != nil {
		return Summary{}, err
	}

	list, err := summarize(db, []Deceased{d}, now)
	if err != nil {
		return Summary{}, err
	}

	return list[0], nil
}

func summarize(db *gorm.DB, people []Deceased, now time.Time) ([]Summary, error) {
	if len(people) == 0 {
		return nil, nil
	}
	ids := make([]int, 0, len(people))
	for _, d := range people {
		ids = append(ids, d.ID)
	}

	var rows []totals
	err := db.Model(&intentions.Intention{}).
		Select("deceased_id, COUNT(*) AS masses, SUM(CASE WHEN mass_at < ? THEN 1 ELSE 0 END) AS done, SUM(CASE WHEN is_outside_parish THEN 1 ELSE 0 END) AS outside, SUM(CASE WHEN series_id > 0 THEN 1 ELSE 0 END) AS gregorian, COUNT(DISTINCT CASE WHEN series_id > 0 THEN series_id END) AS series, COALESCE(SUM(amount), 0) AS amount, MAX(mass_at) AS last_at, MAX(id) AS last_id", now.In(intentions.TimeZone)).
		Where("deceased_id IN ? AND is_placeholder = ?", ids, false).
		Group("deceased_id").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	byID := make(map[int]totals, len(rows))
	for _, row := range rows {
		byID[row.DeceasedID] = row
	}

	var pools []poolTotals
	err = db.Model(&Order{}).
		Select("deceased_id, SUM(CASE WHEN handed_to = '' THEN 1 ELSE 0 END) AS pool, SUM(CASE WHEN handed_to = '' THEN amount ELSE 0 END) AS pool_amount, SUM(CASE WHEN handed_to <> '' THEN 1 ELSE 0 END) AS handed, SUM(CASE WHEN handed_to <> '' THEN amount ELSE 0 END) AS handed_amount").
		Where("deceased_id IN ? AND "+unplanned, ids).
		Group("deceased_id").
		Scan(&pools).Error
	if err != nil {
		return nil, err
	}
	poolByID := make(map[int]poolTotals, len(pools))
	for _, row := range pools {
		poolByID[row.DeceasedID] = row
	}

	list := make([]Summary, 0, len(people))
	for _, d := range people {
		s := Summary{Deceased: d}
		if row, ok := byID[d.ID]; ok {
			s.Masses, s.Done, s.Outside, s.Amount = row.Masses, row.Done, row.Outside, intentions.Grosze(row.Amount)
			s.Gregorian, s.Series, s.LastPicked = row.Gregorian, row.Series, row.LastID
			s.Last, err = intentions.ParseStoredTime(row.LastAt)
			if err != nil {
				return nil, fmt.Errorf("reading the last Mass for deceased %d: %w", d.ID, err)
			}
			s.Last = s.Last.In(intentions.TimeZone)
		}
		if row, ok := poolByID[d.ID]; ok {
			s.Pool, s.PoolAmount = row.Pool, intentions.Grosze(row.PoolAmount)
			s.Handed, s.HandedAmount = row.Handed, intentions.Grosze(row.HandedAmount)
		}
		s.Status, s.ClosedAt = status(d, s.Last, now)
		if s.Pool > 0 {
			s.Status, s.ClosedAt = StatusOpen, time.Time{}
		}
		if d.ArchivedAt != nil {
			s.Status, s.ClosedAt, s.Manual = StatusArchived, d.ArchivedAt.In(intentions.TimeZone), true
		}
		list = append(list, s)
	}

	slices.SortFunc(list, func(a, b Summary) int {
		if a.Status != b.Status {
			return int(a.Status) - int(b.Status)
		}
		if a.Status == StatusOpen {
			if order := strings.Compare(b.Deceased.DiedOn, a.Deceased.DiedOn); order != 0 {
				return order
			}
			return b.Deceased.ID - a.Deceased.ID
		}
		if order := b.ClosedAt.Compare(a.ClosedAt); order != 0 {
			return order
		}
		return b.Deceased.ID - a.Deceased.ID
	})

	return list, nil
}

func status(d Deceased, last, now time.Time) (Status, time.Time) {
	until := d.CreatedAt.AddDate(0, 0, OpenDays)
	if last.After(until) {
		until = last
	}
	if d.ReopenedAt != nil {
		if reopened := d.ReopenedAt.AddDate(0, 0, OpenDays); reopened.After(until) {
			until = reopened
		}
	}

	switch {
	case !until.Before(now):
		return StatusOpen, time.Time{}
	case until.Before(now.AddDate(0, -ArchiveMonths, 0)):
		return StatusArchived, until.In(intentions.TimeZone)
	default:
		return StatusClosed, until.In(intentions.TimeZone)
	}
}

// MassesNamed counts the Masses of a deceased whose text holds the name.
func MassesNamed(db *gorm.DB, id int, name string) (int64, error) {
	list, err := namedMasses(db, id, name)
	if err != nil {
		return 0, err
	}

	var count int64
	for _, row := range list {
		if replaceName(row.Content, name, "") != row.Content {
			count++
		}
	}

	return count, nil
}

type namedRow struct {
	ID      int
	Content string
	Bold    string
}

func namedMasses(db *gorm.DB, id int, name string) ([]namedRow, error) {
	var list []namedRow
	err := db.Model(&intentions.Intention{}).
		Where("deceased_id = ? AND is_placeholder = ? AND instr(content, ?) > 0", id, false, name).
		Find(&list).Error

	return list, err
}

// RenameInMasses puts the new name in place of the old one in the text of
// the deceased's Masses and of their gregorian series.
func RenameInMasses(tx *gorm.DB, id int, old, name string) (int64, error) {
	if old == "" || old == name {
		return 0, nil
	}

	var series []namedRow
	err := tx.Table("gregorian_series").
		Where("id IN (?) AND instr(content, ?) > 0", tx.Model(&intentions.Intention{}).Distinct("series_id").Where("deceased_id = ? AND series_id > 0", id), old).
		Find(&series).Error
	if err != nil {
		return 0, err
	}
	_, err = renameRows(tx, "gregorian_series", series, old, name)
	if err != nil {
		return 0, err
	}

	list, err := namedMasses(tx, id, old)
	if err != nil {
		return 0, err
	}

	return renameRows(tx, "intentions", list, old, name)
}

func renameRows(tx *gorm.DB, table string, rows []namedRow, old, name string) (int64, error) {
	var changed int64
	for _, row := range rows {
		mass := intentions.Intention{Content: row.Content, Bold: row.Bold}
		content, bold := replaceNameBold(row.Content, old, name, mass.BoldRunes())
		if content == row.Content {
			continue
		}
		fields := map[string]any{"content": content}
		if row.Bold != "" {
			mass.Content = content
			mass.SetBold(bold)
			fields["bold"] = mass.Bold
		}
		err := tx.Table(table).Where("id = ?", row.ID).Updates(fields).Error
		if err != nil {
			return 0, err
		}
		changed++
	}

	return changed, nil
}

// replaceName changes old to name where old stands as whole words and is not
// already a part of name.
func replaceName(text, old, name string) string {
	replaced, _ := replaceNameBold(text, old, name, nil)

	return replaced
}

func replaceNameBold(text, old, name string, flags []bool) (string, []bool) {
	flags = append(slices.Clone(flags), make([]bool, max(0, utf8.RuneCountInString(text)-len(flags)))...)
	var b strings.Builder
	var bold []bool
	before := ' '
	for rest := text; rest != ""; {
		free := !isNameRune(before)
		taken := 0
		switch {
		case free && strings.Contains(name, old) && startsWithName(rest, name):
			b.WriteString(name)
			rest = rest[len(name):]
			taken = utf8.RuneCountInString(name)
			bold = append(bold, flags[:taken]...)
			before, _ = utf8.DecodeLastRuneInString(name)
		case free && startsWithName(rest, old):
			b.WriteString(name)
			rest = rest[len(old):]
			taken = utf8.RuneCountInString(old)
			bold = append(bold, renamedBold(old, name, flags[:taken])...)
			before, _ = utf8.DecodeLastRuneInString(old)
		default:
			r, size := utf8.DecodeRuneInString(rest)
			b.WriteString(rest[:size])
			rest = rest[size:]
			taken = 1
			bold = append(bold, flags[0])
			before = r
		}
		flags = flags[taken:]
	}

	return b.String(), bold
}

func startsWithName(text, name string) bool {
	rest, ok := strings.CutPrefix(text, name)
	if !ok {
		return false
	}
	next, _ := utf8.DecodeRuneInString(rest)

	return rest == "" || !isNameRune(next)
}

func isNameRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-'
}
