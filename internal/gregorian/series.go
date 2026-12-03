package gregorian

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"gorm.io/gorm"

	"go-parafia/internal/intentions"
)

const Length = 30

var ErrSeriesNotFound = errors.New("gregorian series not found")

type Series struct {
	ID              int        `json:"id"`
	Content         string     `json:"content"`
	IsOutsideParish bool       `json:"is_outside_parish" gorm:"not null;default:false"`
	StoppedAt       *time.Time `json:"stopped_at"`
}

func (Series) TableName() string {
	return "gregorian_series"
}

type Status int

const (
	StatusActive Status = iota
	StatusFinished
	StatusStopped
)

type Mass struct {
	ID         int
	MassAt     time.Time
	Amount     intentions.Grosze
	AcceptedOn string
}

func (m Mass) Date() string {
	return m.MassAt.In(intentions.TimeZone).Format(intentions.DateLayout)
}

type Summary struct {
	Series Series
	Masses []Mass
	Done   int
	Status Status

	GapsAfter []int
	Gaps      []time.Time
	NextDay   time.Time
	End       time.Time
}

func (s Summary) Count() int {
	return len(s.Masses)
}

func (s Summary) Amount() intentions.Grosze {
	var total intentions.Grosze
	for _, m := range s.Masses {
		total += m.Amount
	}

	return total
}

func (s Summary) FirstID() int {
	if len(s.Masses) == 0 {
		return 0
	}

	return s.Masses[0].ID
}

func (s Summary) First() time.Time {
	if len(s.Masses) == 0 {
		return time.Time{}
	}

	return s.Masses[0].MassAt.In(intentions.TimeZone)
}

func (s Summary) Last() time.Time {
	if len(s.Masses) == 0 {
		return time.Time{}
	}

	return s.Masses[len(s.Masses)-1].MassAt.In(intentions.TimeZone)
}

func (s Summary) HasDay(date string) bool {
	return s.MassOn(date) != nil
}

func (s Summary) MassOn(date string) *Mass {
	for i := range s.Masses {
		if s.Masses[i].Date() == date {
			return &s.Masses[i]
		}
	}

	return nil
}

func (s Summary) StepOn(date string) int {
	step := 1
	for _, m := range s.Masses {
		if m.Date() < date {
			step++
		}
	}

	return step
}

func (s Summary) NextTime() string {
	if len(s.Masses) == 0 {
		return ""
	}

	return s.Last().Format("15:04")
}

func (s Summary) Dates() []string {
	dates := make([]string, 0, len(s.Masses))
	for _, m := range s.Masses {
		dates = append(dates, m.Date())
	}

	return dates
}

func (s Summary) Planned() []time.Time {
	var days []time.Time
	if s.NextDay.IsZero() {
		return days
	}

	day := s.NextDay
	for len(s.Masses)+len(days) < Length {
		days = append(days, day)
		day = NextMassDay(day)
	}

	return days
}

func Create(db *gorm.DB, content string, outside bool) (Series, error) {
	series := Series{Content: content, IsOutsideParish: outside}
	err := db.Create(&series).Error

	return series, err
}

func Find(db *gorm.DB, id int) (Series, error) {
	var series Series
	err := db.Limit(1).Find(&series, id).Error
	if err != nil {
		return Series{}, err
	}
	if series.ID == 0 {
		return Series{}, ErrSeriesNotFound
	}

	return series, nil
}

func Load(db *gorm.DB, id int, now time.Time) (Summary, error) {
	series, err := Find(db, id)
	if err != nil {
		return Summary{}, err
	}

	summaries, err := summarize(db, []Series{series}, now)
	if err != nil {
		return Summary{}, err
	}

	return summaries[0], nil
}

func Active(db *gorm.DB, now time.Time) ([]Summary, error) {
	var ids []int
	err := db.Model(&intentions.Intention{}).
		Where("series_id > 0").
		Group("series_id").
		Having("COUNT(*) < ? OR MAX(mass_at) >= ?", Length, now.In(intentions.TimeZone)).
		Pluck("series_id", &ids).Error
	if err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, nil
	}

	var series []Series
	err = db.Where("id IN ? AND stopped_at IS NULL", ids).Find(&series).Error
	if err != nil {
		return nil, err
	}

	summaries, err := summarize(db, series, now)
	if err != nil {
		return nil, err
	}
	slices.SortFunc(summaries, func(a, b Summary) int {
		return a.First().Compare(b.First())
	})

	return summaries, nil
}

func Steps(db *gorm.DB, ids []int) (map[int]int, error) {
	masses, err := loadMasses(db, ids)
	if err != nil {
		return nil, err
	}

	steps := make(map[int]int)
	for _, list := range masses {
		for i, m := range list {
			steps[m.ID] = i + 1
		}
	}

	return steps, nil
}

type Closing struct {
	ID       int
	ClosedAt time.Time
	Stopped  bool
	Masses   int
	Amount   intentions.Grosze
}

type YearStats struct {
	Year     int
	Series   int
	Finished int
	Stopped  int
	Masses   int
	Amount   intentions.Grosze
}

type seriesTotals struct {
	SeriesID int
	Masses   int
	Amount   int64
	LastAt   string
}

func Closings(db *gorm.DB, now time.Time) ([]Closing, error) {
	var totals []seriesTotals
	err := db.Model(&intentions.Intention{}).
		Select("series_id, COUNT(*) AS masses, COALESCE(SUM(amount), 0) AS amount, MAX(mass_at) AS last_at").
		Where("series_id > 0").
		Group("series_id").
		Scan(&totals).Error
	if err != nil {
		return nil, err
	}
	if len(totals) == 0 {
		return nil, nil
	}

	var series []Series
	err = db.Find(&series).Error
	if err != nil {
		return nil, err
	}
	stopped := make(map[int]*time.Time, len(series))
	for _, s := range series {
		stopped[s.ID] = s.StoppedAt
	}

	var list []Closing
	for _, t := range totals {
		stoppedAt, known := stopped[t.SeriesID]
		if !known {
			continue
		}
		last, err := parseStoredTime(t.LastAt)
		if err != nil {
			return nil, fmt.Errorf("reading the last Mass of gregorian series %d: %w", t.SeriesID, err)
		}

		c := Closing{ID: t.SeriesID, Masses: t.Masses, Amount: intentions.Grosze(t.Amount)}
		switch {
		case stoppedAt != nil:
			c.Stopped = true
			c.ClosedAt = stoppedAt.In(intentions.TimeZone)
		case t.Masses >= Length && last.Before(now):
			c.ClosedAt = last.In(intentions.TimeZone)
		default:
			continue
		}
		list = append(list, c)
	}

	slices.SortFunc(list, func(a, b Closing) int {
		if order := b.ClosedAt.Compare(a.ClosedAt); order != 0 {
			return order
		}
		return b.ID - a.ID
	})

	return list, nil
}

func parseStoredTime(value string) (time.Time, error) {
	for _, layout := range []string{"2006-01-02 15:04:05.999999999-07:00", time.RFC3339Nano, "2006-01-02 15:04:05.999999999"} {
		t, err := time.ParseInLocation(layout, value, intentions.TimeZone)
		if err == nil {
			return t, nil
		}
	}

	return time.Time{}, fmt.Errorf("unknown time format %q", value)
}

func ArchiveStats(list []Closing) []YearStats {
	var stats []YearStats
	for _, c := range list {
		year := c.ClosedAt.In(intentions.TimeZone).Year()
		i := slices.IndexFunc(stats, func(s YearStats) bool { return s.Year == year })
		if i < 0 {
			stats = append(stats, YearStats{Year: year})
			i = len(stats) - 1
		}
		stats[i].Series++
		if c.Stopped {
			stats[i].Stopped++
		} else {
			stats[i].Finished++
		}
		stats[i].Masses += c.Masses
		stats[i].Amount += c.Amount
	}
	slices.SortFunc(stats, func(a, b YearStats) int {
		return b.Year - a.Year
	})

	return stats
}

func LoadMany(db *gorm.DB, ids []int, now time.Time) ([]Summary, error) {
	if len(ids) == 0 {
		return nil, nil
	}

	var series []Series
	err := db.Where("id IN ?", ids).Find(&series).Error
	if err != nil {
		return nil, err
	}

	summaries, err := summarize(db, series, now)
	if err != nil {
		return nil, err
	}
	slices.SortStableFunc(summaries, func(a, b Summary) int {
		return slices.Index(ids, a.Series.ID) - slices.Index(ids, b.Series.ID)
	})

	return summaries, nil
}

func Intentions(db *gorm.DB, id int, from time.Time) ([]intentions.Intention, error) {
	query := db.Where("series_id = ?", id)
	if !from.IsZero() {
		query = query.Where("mass_at >= ?", from.In(intentions.TimeZone))
	}

	var list []intentions.Intention
	err := query.Order("mass_at, id").Find(&list).Error

	return list, err
}

func SetOutside(db *gorm.DB, id int, outside bool) error {
	return db.Transaction(func(tx *gorm.DB) error {
		err := tx.Model(&Series{}).Where("id = ?", id).Update("is_outside_parish", outside).Error
		if err != nil {
			return err
		}

		list, err := Intentions(tx, id, time.Time{})
		if err != nil {
			return err
		}
		for i := range list {
			if list[i].IsOutsideParish == outside {
				continue
			}
			list[i].IsOutsideParish = outside
			err = intentions.Save(tx, &list[i])
			if err != nil {
				return err
			}
		}

		return nil
	})
}

func Resume(db *gorm.DB, id int) error {
	return db.Model(&Series{}).Where("id = ?", id).Update("stopped_at", nil).Error
}

func (s Summary) Without(id int, now time.Time) Summary {
	masses := make([]Mass, 0, len(s.Masses))
	for _, m := range s.Masses {
		if m.ID != id {
			masses = append(masses, m)
		}
	}

	return newSummary(s.Series, masses, now)
}

func Stop(db *gorm.DB, id int, now time.Time) error {
	result := db.Model(&Series{}).Where("id = ? AND stopped_at IS NULL", id).Update("stopped_at", now.In(intentions.TimeZone))
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		_, err := Find(db, id)
		return err
	}

	return nil
}

func SetAccepted(db *gorm.DB, id int, acceptedOn string) error {
	return db.Model(&intentions.Intention{}).Where("series_id = ?", id).Update("accepted_on", acceptedOn).Error
}

func Rename(db *gorm.DB, id int, content string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		err := tx.Model(&Series{}).Where("id = ?", id).Update("content", content).Error
		if err != nil {
			return err
		}

		return tx.Model(&intentions.Intention{}).Where("series_id = ?", id).Update("content", content).Error
	})
}

func Normalize(db *gorm.DB, id int) error {
	var masses []intentions.Intention
	err := db.Select("id", "amount").Where("series_id = ?", id).Order("mass_at, id").Find(&masses).Error
	if err != nil {
		return err
	}
	if len(masses) == 0 {
		return db.Delete(&Series{}, id).Error
	}

	var total intentions.Grosze
	for _, m := range masses {
		total += m.Amount
	}
	for i, m := range masses {
		want := intentions.Grosze(0)
		if i == 0 {
			want = total
		}
		if m.Amount == want {
			continue
		}
		err = db.Model(&intentions.Intention{}).Where("id = ?", m.ID).Update("amount", want).Error
		if err != nil {
			return err
		}
	}

	return nil
}

func Release(db *gorm.DB, deleted []intentions.Intention) error {
	extra := make(map[int]intentions.Grosze)
	var ids []int
	for _, intention := range deleted {
		if intention.SeriesID == 0 {
			continue
		}
		if !slices.Contains(ids, intention.SeriesID) {
			ids = append(ids, intention.SeriesID)
		}
		extra[intention.SeriesID] += intention.Amount
	}

	for _, id := range ids {
		if extra[id] > 0 {
			var first intentions.Intention
			err := db.Select("id", "amount").Where("series_id = ?", id).Order("mass_at, id").Limit(1).Find(&first).Error
			if err != nil {
				return err
			}
			if first.ID > 0 {
				err = db.Model(&intentions.Intention{}).Where("id = ?", first.ID).Update("amount", first.Amount+extra[id]).Error
				if err != nil {
					return err
				}
			}
		}

		err := Normalize(db, id)
		if err != nil {
			return err
		}
	}

	return nil
}

func NextMassDay(day time.Time) time.Time {
	next := day.AddDate(0, 0, 1)
	for withoutMass(next) {
		next = next.AddDate(0, 0, 1)
	}

	return next
}

func withoutMass(day time.Time) bool {
	easterDay := Easter(day.Year())
	y, m, d := day.Date()
	date := time.Date(y, m, d, 0, 0, 0, 0, intentions.TimeZone)

	return date.Equal(easterDay.AddDate(0, 0, -2)) || date.Equal(easterDay.AddDate(0, 0, -1))
}

func Easter(year int) time.Time {
	a := year % 19
	b := year / 100
	c := year % 100
	d := b / 4
	e := b % 4
	f := (b + 8) / 25
	g := (b - f + 1) / 3
	h := (19*a + b - d - g + 15) % 30
	i := c / 4
	k := c % 4
	l := (32 + 2*e + 2*i - h - k) % 7
	m := (a + 11*h + 22*l) / 451
	month := (h + l - 7*m + 114) / 31
	day := (h+l-7*m+114)%31 + 1

	return time.Date(year, time.Month(month), day, 0, 0, 0, 0, intentions.TimeZone)
}

func loadMasses(db *gorm.DB, ids []int) (map[int][]Mass, error) {
	masses := make(map[int][]Mass)
	if len(ids) == 0 {
		return masses, nil
	}

	var list []intentions.Intention
	err := db.Select("id", "series_id", "mass_at", "amount", "accepted_on").
		Where("series_id IN ?", ids).
		Order("mass_at, id").
		Find(&list).Error
	if err != nil {
		return nil, err
	}

	for _, intention := range list {
		masses[intention.SeriesID] = append(masses[intention.SeriesID], Mass{
			ID:         intention.ID,
			MassAt:     intention.MassAt.In(intentions.TimeZone),
			Amount:     intention.Amount,
			AcceptedOn: intention.AcceptedOn,
		})
	}

	return masses, nil
}

func summarize(db *gorm.DB, series []Series, now time.Time) ([]Summary, error) {
	ids := make([]int, 0, len(series))
	for _, s := range series {
		ids = append(ids, s.ID)
	}

	masses, err := loadMasses(db, ids)
	if err != nil {
		return nil, err
	}

	summaries := make([]Summary, 0, len(series))
	for _, s := range series {
		summaries = append(summaries, newSummary(s, masses[s.ID], now))
	}

	return summaries, nil
}

func newSummary(series Series, masses []Mass, now time.Time) Summary {
	s := Summary{Series: series, Masses: masses}

	for _, m := range masses {
		if m.MassAt.Before(now) {
			s.Done++
		}
	}

	switch {
	case series.StoppedAt != nil:
		s.Status = StatusStopped
	case len(masses) >= Length && !s.Last().After(now):
		s.Status = StatusFinished
	default:
		s.Status = StatusActive
	}

	for i := 1; i < len(masses); i++ {
		day := midnight(masses[i-1].MassAt)
		current := midnight(masses[i].MassAt)
		gap := false
		for next := NextMassDay(day); next.Before(current); next = NextMassDay(next) {
			s.Gaps = append(s.Gaps, next)
			gap = true
		}
		if gap {
			s.GapsAfter = append(s.GapsAfter, i)
		}
	}

	if len(masses) > 0 && len(masses) < Length && s.Status == StatusActive {
		s.NextDay = NextMassDay(midnight(s.Last()))
		planned := s.Planned()
		s.End = planned[len(planned)-1]
	} else if len(masses) > 0 {
		s.End = midnight(s.Last())
	}

	return s
}

func midnight(t time.Time) time.Time {
	y, m, d := t.In(intentions.TimeZone).Date()

	return time.Date(y, m, d, 0, 0, 0, 0, intentions.TimeZone)
}
