package demo

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"

	"go-parafia/internal/calendar"
	"go-parafia/internal/funeral"
	"go-parafia/internal/gregorian"
	"go-parafia/internal/intentions"
	"go-parafia/internal/masses"
)

var ErrNotEmpty = errors.New("the database already has records")

const weeksAround = 6

type Summary struct {
	Intentions int
	Series     int
	Deceased   int
	Orders     int
	Feasts     int
	From, To   time.Time
}

type seeder struct {
	tx       *gorm.DB
	rng      *rand.Rand
	now      time.Time
	today    time.Time
	schedule masses.Schedule
	free     map[string][]time.Time
	summary  Summary
}

// Seed fills an empty database with a realistic parish: Mass hours and
// intentions from six weeks back to six weeks ahead, gregorian series,
// funeral lists with orders, and feasts.
func Seed(db *gorm.DB, now time.Time, schedule masses.Schedule) (Summary, error) {
	var summary Summary
	err := db.Transaction(func(tx *gorm.DB) error {
		var count int64
		for _, model := range []any{&intentions.Intention{}, &gregorian.Series{}, &funeral.Deceased{}} {
			err := tx.Model(model).Count(&count).Error
			if err != nil {
				return err
			}
			if count > 0 {
				return ErrNotEmpty
			}
		}

		now = now.In(intentions.TimeZone)
		s := &seeder{
			tx:       tx,
			rng:      rand.New(rand.NewPCG(2026, 12)),
			now:      now,
			today:    day(now),
			schedule: schedule,
			free:     map[string][]time.Time{},
		}
		err := s.run()
		summary = s.summary

		return err
	})

	return summary, err
}

func day(t time.Time) time.Time {
	y, m, d := t.In(intentions.TimeZone).Date()

	return time.Date(y, m, d, 0, 0, 0, 0, intentions.TimeZone)
}

func dateKey(t time.Time) string {
	return t.In(intentions.TimeZone).Format(intentions.DateLayout)
}

func (s *seeder) run() error {
	first := intentions.WeekStart(s.now).AddDate(0, 0, -7*weeksAround)
	last := intentions.WeekStart(s.now).AddDate(0, 0, 7*weeksAround)
	s.summary.From, s.summary.To = first, last.AddDate(0, 0, 6)

	for start := first; !start.After(last); start = start.AddDate(0, 0, 7) {
		err := s.loadWeek(start)
		if err != nil {
			return fmt.Errorf("loading hours of %s: %w", dateKey(start), err)
		}
	}

	steps := []func() error{s.gregorianSeries, s.funerals, s.outsideSeries, s.regular, s.feasts}
	for _, step := range steps {
		err := step()
		if err != nil {
			return err
		}
	}

	return nil
}

func (s *seeder) loadWeek(start time.Time) error {
	var placeholders []intentions.Intention
	for _, slot := range s.schedule.Slots(start, nil) {
		if slot.IsPlaceholder {
			placeholders = append(placeholders, slot)
			continue
		}
		err := intentions.Save(s.tx, &slot)
		if err != nil {
			return err
		}
		s.summary.Intentions++
	}
	if len(placeholders) > 0 {
		err := s.tx.Create(&placeholders).Error
		if err != nil {
			return err
		}
	}
	for _, p := range placeholders {
		key := dateKey(p.MassAt)
		s.free[key] = append(s.free[key], p.MassAt.In(intentions.TimeZone))
	}
	for key := range s.free {
		slices.SortFunc(s.free[key], func(a, b time.Time) int { return a.Compare(b) })
	}

	return masses.MarkLoaded(s.tx, start, s.schedule.ID)
}

// take reserves a free Mass on the day: the first one, or the one closest
// to the wanted hour; false when the day has no free Mass left.
func (s *seeder) take(d time.Time, hour int) (time.Time, bool) {
	list := s.free[dateKey(d)]
	if len(list) == 0 {
		return time.Time{}, false
	}

	best := 0
	if hour >= 0 {
		for i, at := range list {
			if abs(at.Hour()-hour) < abs(list[best].Hour()-hour) {
				best = i
			}
		}
	}
	at := list[best]
	s.free[dateKey(d)] = slices.Delete(list, best, best+1)

	return at, true
}

func (s *seeder) takeFrom(d time.Time, hour int) (time.Time, bool) {
	for range 7 {
		if at, ok := s.take(d, hour); ok {
			return at, true
		}
		d = d.AddDate(0, 0, 1)
	}

	return time.Time{}, false
}

func (s *seeder) placeSeries(start time.Time, count, hour int, mass func(at time.Time, n int) intentions.Intention) error {
	placed := 0
	for d := start; placed < count && !d.After(s.summary.To); d = gregorian.NextMassDay(d) {
		at, ok := s.take(d, hour)
		if !ok {
			continue
		}
		m := mass(at, placed)
		err := s.save(&m)
		if err != nil {
			return err
		}
		placed++
	}

	return nil
}

func abs(n int) int {
	if n < 0 {
		return -n
	}

	return n
}

func (s *seeder) save(intention *intentions.Intention) error {
	if intention.AcceptedOn > dateKey(s.today) {
		intention.AcceptedOn = dateKey(s.today)
	}
	err := intentions.Save(s.tx, intention)
	if err == nil {
		s.summary.Intentions++
	}

	return err
}

func (s *seeder) newSeries(content string, outside bool) (int, error) {
	series, err := gregorian.Create(s.tx, content, outside)
	if err != nil {
		return 0, err
	}
	s.summary.Series++

	return series.ID, nil
}

func (s *seeder) gregorianSeries() error {
	seriesID, err := s.newSeries("+ Józef Mazur", false)
	if err != nil {
		return err
	}

	start := s.today.AddDate(0, 0, -24)
	err = s.placeSeries(start, gregorian.Length, 6, func(at time.Time, n int) intentions.Intention {
		mass := intentions.Intention{
			MassAt:      at,
			Content:     "+ Józef Mazur",
			IsDeceased:  true,
			IsGregorian: true,
			SeriesID:    seriesID,
			OrderedBy:   "od żony z dziećmi",
			AcceptedOn:  dateKey(start.AddDate(0, 0, -6)),
		}
		if n == 0 {
			mass.Amount = 150000
		}
		return mass
	})
	if err != nil {
		return err
	}

	return gregorian.Normalize(s.tx, seriesID)
}

func (s *seeder) outsideSeries() error {
	seriesID, err := s.newSeries("+ Anna Kamińska", true)
	if err != nil {
		return err
	}

	d := s.today.AddDate(0, 0, -75)
	for n := 0; n < gregorian.Length; n++ {
		mass := intentions.Intention{
			MassAt:          d.Add(18 * time.Hour),
			Content:         "+ Anna Kamińska",
			IsOutsideParish: true,
			IsDeceased:      true,
			IsGregorian:     true,
			SeriesID:        seriesID,
			OrderedBy:       "od syna Piotra",
			AcceptedOn:      dateKey(s.today.AddDate(0, 0, -80)),
		}
		if n == 0 {
			mass.Amount = 150000
		}
		err = s.save(&mass)
		if err != nil {
			return err
		}
		d = gregorian.NextMassDay(d)
	}

	return gregorian.Normalize(s.tx, seriesID)
}

func (s *seeder) deceased(name, died string, created time.Time) (funeral.Deceased, error) {
	d := funeral.Deceased{Name: name, DiedOn: died}
	err := funeral.Create(s.tx, &d, created)
	if err == nil {
		s.summary.Deceased++
	}

	return d, err
}

func (s *seeder) orders(d funeral.Deceased, accepted time.Time, list ...funeral.Order) ([]funeral.Order, error) {
	for i := range list {
		list[i].AcceptedOn = dateKey(accepted)
	}
	err := funeral.AddOrders(s.tx, d.ID, list, accepted)
	if err != nil {
		return nil, err
	}
	s.summary.Orders += len(list)

	var created []funeral.Order
	err = s.tx.Where("deceased_id = ?", d.ID).Order("id").Find(&created).Error

	return created, err
}

func (s *seeder) funeralMass(d funeral.Deceased, at time.Time, by string, amount intentions.Grosze) (intentions.Intention, error) {
	mass := intentions.Intention{
		MassAt:     at,
		Content:    "+ " + d.Name,
		IsDeceased: true,
		DeceasedID: d.ID,
		OrderedBy:  by,
		Amount:     amount,
		AcceptedOn: dateKey(d.CreatedAt),
	}

	return mass, s.save(&mass)
}

func (s *seeder) funerals() error {
	jan, err := s.deceased("Jan Kowalski", dateKey(s.today.AddDate(0, 0, -12)), s.now.AddDate(0, 0, -10))
	if err != nil {
		return err
	}
	janOrders, err := s.orders(jan, s.today.AddDate(0, 0, -9),
		funeral.Order{OrderedBy: "od rodziny Bielów", Amount: 10000},
		funeral.Order{OrderedBy: "od sąsiadów z ulicy Polnej", Amount: 5000},
		funeral.Order{OrderedBy: "od koleżanek z pracy", Amount: 15000},
		funeral.Order{OrderedBy: "od chóru parafialnego"},
		funeral.Order{OrderedBy: "od wnuków", Amount: 20000},
		funeral.Order{OrderedBy: "od Róży Różańcowej", Amount: 5000},
		funeral.Order{OrderedBy: "od kolegów z OSP", Amount: 10000},
		funeral.Order{OrderedBy: "od chrześniaka Marka", Amount: 10000},
	)
	if err != nil {
		return err
	}
	for i, offset := range []int{3, 8, 13} {
		at, ok := s.takeFrom(s.today.AddDate(0, 0, offset), 18)
		if !ok {
			continue
		}
		o := janOrders[i]
		mass, err := s.funeralMass(jan, at, o.OrderedBy, o.Amount)
		if err != nil {
			return err
		}
		err = funeral.TakeOrders(s.tx, jan.ID, []int{o.ID}, mass)
		if err != nil {
			return err
		}
	}
	err = funeral.HandOver(s.tx, jan.ID, []int{janOrders[3].ID}, "o. Paweł, franciszkanie w Krakowie", dateKey(s.today.AddDate(0, 0, -3)))
	if err != nil {
		return err
	}

	maria, err := s.deceased("Maria Nowak", dateKey(s.today.AddDate(0, 0, -20)), s.now.AddDate(0, 0, -18))
	if err != nil {
		return err
	}
	mariaOrders, err := s.orders(maria, s.today.AddDate(0, 0, -17),
		funeral.Order{OrderedBy: "od córki z rodziną", Amount: 50000},
		funeral.Order{OrderedBy: "od syna z rodziną", Amount: 50000},
		funeral.Order{OrderedBy: "od rodzeństwa", Amount: 30000},
		funeral.Order{OrderedBy: "od sąsiadów", Amount: 10000},
		funeral.Order{OrderedBy: "od przyjaciół z pielgrzymki", Amount: 10000},
		funeral.Order{OrderedBy: "od uczniów", Amount: 5000},
	)
	if err != nil {
		return err
	}
	err = s.composedSeries(maria, mariaOrders[:5], s.today.AddDate(0, 0, -6), 9)
	if err != nil {
		return err
	}

	stanislaw, err := s.deceased("Stanisław Wiśniewski", dateKey(s.today.AddDate(0, 0, -122)), s.now.AddDate(0, 0, -120))
	if err != nil {
		return err
	}
	for i, by := range []string{"od rodziny", "od sąsiadów", "od kolegów z pracy", "od wnuczki Zosi"} {
		_, err = s.funeralMass(stanislaw, s.today.AddDate(0, 0, -112+5*i).Add(18*time.Hour), by, 10000)
		if err != nil {
			return err
		}
	}

	helena, err := s.deceased("Helena Zielińska", dateKey(s.today.AddDate(0, 0, -62)), s.now.AddDate(0, 0, -60))
	if err != nil {
		return err
	}
	for i, by := range []string{"od męża", "od córek"} {
		_, err = s.funeralMass(helena, s.today.AddDate(0, 0, -55+4*i).Add(18*time.Hour), by, 10000)
		if err != nil {
			return err
		}
	}
	err = funeral.Archive(s.tx, helena.ID, s.now.AddDate(0, 0, -5))
	if err != nil {
		return err
	}

	_, err = s.deceased("Krzysztof Lewandowski", dateKey(s.today.AddDate(0, 0, -2)), s.now.AddDate(0, 0, -1))

	return err
}

func (s *seeder) composedSeries(d funeral.Deceased, orders []funeral.Order, start time.Time, planned int) error {
	seriesID, err := s.newSeries("+ "+d.Name, false)
	if err != nil {
		return err
	}

	var total intentions.Grosze
	var by []string
	ids := make([]int, 0, len(orders))
	for _, o := range orders {
		total += o.Amount
		by = append(by, o.OrderedBy)
		ids = append(ids, o.ID)
	}

	err = s.placeSeries(start, planned, 7, func(at time.Time, n int) intentions.Intention {
		mass := intentions.Intention{
			MassAt:      at,
			Content:     "+ " + d.Name,
			IsDeceased:  true,
			IsGregorian: true,
			SeriesID:    seriesID,
			DeceasedID:  d.ID,
			OrderedBy:   strings.Join(by, ", "),
			AcceptedOn:  dateKey(start.AddDate(0, 0, -5)),
		}
		if n == 0 {
			mass.Amount = total
		}
		return mass
	})
	if err != nil {
		return err
	}

	err = funeral.TakeOrders(s.tx, d.ID, ids, intentions.Intention{SeriesID: seriesID})
	if err != nil {
		return err
	}

	return gregorian.Normalize(s.tx, seriesID)
}

func (s *seeder) regular() error {
	days := make([]string, 0, len(s.free))
	for key := range s.free {
		days = append(days, key)
	}
	slices.Sort(days)

	for _, key := range days {
		for i, at := range s.free[key] {
			if at.Weekday() == time.Sunday && i == 0 && s.rng.IntN(3) > 0 {
				err := s.save(&intentions.Intention{MassAt: at, Content: "Za parafian", AcceptedOn: dateKey(at.AddDate(0, 0, -30))})
				if err != nil {
					return err
				}
				continue
			}
			if s.rng.Float64() > s.fillChance(at) {
				continue
			}

			count := 1
			if s.rng.IntN(100) < 18 {
				count = 2
			}
			for range count {
				err := s.save(s.intention(at, false))
				if err != nil {
					return err
				}
			}
			if s.rng.IntN(100) < 6 {
				err := s.save(s.intention(at, true))
				if err != nil {
					return err
				}
			}
		}
	}

	return nil
}

func (s *seeder) fillChance(at time.Time) float64 {
	weeks := at.Sub(s.now).Hours() / (24 * 7)
	if weeks <= 0 {
		return 0.92
	}

	return max(0.35, 0.85-0.08*weeks)
}

func (s *seeder) intention(at time.Time, outside bool) *intentions.Intention {
	content, deceased := s.content()
	intention := &intentions.Intention{
		MassAt:          at,
		Content:         content,
		IsDeceased:      deceased,
		IsOutsideParish: outside,
		IsHidden:        s.rng.IntN(100) < 3,
	}
	if s.rng.IntN(100) < 60 {
		intention.OrderedBy = pick(s.rng, orderedBy)
	}
	if s.rng.IntN(100) < 72 {
		intention.Amount = intentions.Grosze(pick(s.rng, []int{50, 50, 100, 100, 100, 150, 200}) * 100)
	}
	accepted := day(at).AddDate(0, 0, -3-s.rng.IntN(45))
	if accepted.After(s.today) {
		accepted = s.today
	}
	intention.AcceptedOn = dateKey(accepted)

	return intention
}

type person struct{ name, genitive string }

var (
	men = []person{
		{"Jan", "Jana"}, {"Piotr", "Piotra"}, {"Józef", "Józefa"}, {"Tomasz", "Tomasza"},
		{"Krzysztof", "Krzysztofa"}, {"Andrzej", "Andrzeja"}, {"Stanisław", "Stanisława"},
		{"Marek", "Marka"}, {"Paweł", "Pawła"}, {"Wojciech", "Wojciecha"}, {"Kazimierz", "Kazimierza"},
		{"Władysław", "Władysława"}, {"Zbigniew", "Zbigniewa"}, {"Tadeusz", "Tadeusza"},
	}
	women = []person{
		{"Anna", "Anny"}, {"Maria", "Marii"}, {"Katarzyna", "Katarzyny"}, {"Barbara", "Barbary"},
		{"Zofia", "Zofii"}, {"Teresa", "Teresy"}, {"Agnieszka", "Agnieszki"}, {"Elżbieta", "Elżbiety"},
		{"Helena", "Heleny"}, {"Jadwiga", "Jadwigi"}, {"Krystyna", "Krystyny"}, {"Stanisława", "Stanisławy"},
		{"Halina", "Haliny"}, {"Janina", "Janiny"},
	}
	surnames = []struct{ man, woman, family string }{
		{"Kowalski", "Kowalska", "Kowalskich"}, {"Nowak", "Nowak", "Nowaków"},
		{"Wiśniewski", "Wiśniewska", "Wiśniewskich"}, {"Wójcik", "Wójcik", "Wójcików"},
		{"Kamiński", "Kamińska", "Kamińskich"}, {"Lewandowski", "Lewandowska", "Lewandowskich"},
		{"Zieliński", "Zielińska", "Zielińskich"}, {"Szymański", "Szymańska", "Szymańskich"},
		{"Woźniak", "Woźniak", "Woźniaków"}, {"Dąbrowski", "Dąbrowska", "Dąbrowskich"},
		{"Kozłowski", "Kozłowska", "Kozłowskich"}, {"Mazur", "Mazur", "Mazurów"},
		{"Krawczyk", "Krawczyk", "Krawczyków"}, {"Piotrowski", "Piotrowska", "Piotrowskich"},
		{"Grabowski", "Grabowska", "Grabowskich"}, {"Pawlak", "Pawlak", "Pawlaków"},
		{"Michalski", "Michalska", "Michalskich"}, {"Król", "Król", "Królów"},
	}
	orderedBy = []string{
		"od rodziny", "od córki z rodziną", "od syna z rodziną", "od sąsiadów", "od wnuków",
		"od koleżanek z pracy", "od Róży Różańcowej", "od żony", "od męża", "od rodziców chrzestnych",
		"od siostry", "od brata z rodziną", "od przyjaciół",
	}
)

func pick[T any](rng *rand.Rand, list []T) T {
	return list[rng.IntN(len(list))]
}

func (s *seeder) someone() (person, string) {
	surname := pick(s.rng, surnames)
	if s.rng.IntN(2) == 0 {
		return pick(s.rng, men), surname.man
	}

	return pick(s.rng, women), surname.woman
}

func (s *seeder) content() (string, bool) {
	p, surname := s.someone()
	q, _ := s.someone()
	family := pick(s.rng, surnames).family
	other := pick(s.rng, surnames).family
	years := 1 + s.rng.IntN(30)

	switch s.rng.IntN(14) {
	case 0, 1, 2:
		return fmt.Sprintf("+ %s %s", p.name, surname), true
	case 3, 4:
		return fmt.Sprintf("+ %s %s w %d. rocznicę śmierci", p.name, surname, years), true
	case 5:
		return fmt.Sprintf("+ %s %s oraz zmarli z rodzin %s i %s", p.name, surname, family, other), true
	case 6:
		return fmt.Sprintf("+ %s i %s z rodziny %s", p.name, q.name, family), true
	case 7:
		return "Za dusze w czyśćcu cierpiące", true
	case 8:
		return fmt.Sprintf("O Boże błogosławieństwo i potrzebne łaski dla %s w %d. rocznicę urodzin", p.genitive, 18+years), false
	case 9:
		return fmt.Sprintf("O zdrowie i Boże błogosławieństwo dla rodziny %s", family), false
	case 10:
		return fmt.Sprintf("Dziękczynna w %d. rocznicę ślubu %s i %s, z prośbą o dalsze łaski", 10+years, p.genitive, q.genitive), false
	case 11:
		return fmt.Sprintf("O szczęśliwą operację i powrót do zdrowia dla %s", p.genitive), false
	case 12:
		return fmt.Sprintf("W intencji %s z okazji imienin", p.genitive), false
	default:
		return fmt.Sprintf("O dary Ducha Świętego dla %s", p.genitive), false
	}
}

var fixedFeasts = map[string]string{
	"01-01": "uroczystość Świętej Bożej Rodzicielki Maryi",
	"01-06": "uroczystość Objawienia Pańskiego",
	"01-21": "wspomnienie św. Agnieszki, dziewicy i męczennicy",
	"01-25": "święto Nawrócenia św. Pawła Apostoła",
	"02-02": "święto Ofiarowania Pańskiego",
	"02-11": "wspomnienie Najświętszej Maryi Panny z Lourdes",
	"02-22": "święto Katedry św. Piotra Apostoła",
	"03-19": "uroczystość św. Józefa, Oblubieńca NMP",
	"03-25": "uroczystość Zwiastowania Pańskiego",
	"04-23": "uroczystość św. Wojciecha, biskupa i męczennika",
	"05-03": "uroczystość NMP Królowej Polski",
	"05-08": "uroczystość św. Stanisława, biskupa i męczennika",
	"06-24": "uroczystość Narodzenia św. Jana Chrzciciela",
	"06-29": "uroczystość św. Apostołów Piotra i Pawła",
	"07-22": "święto św. Marii Magdaleny",
	"08-06": "święto Przemienienia Pańskiego",
	"08-15": "uroczystość Wniebowzięcia NMP",
	"08-26": "uroczystość NMP Częstochowskiej",
	"09-08": "święto Narodzenia NMP",
	"09-14": "święto Podwyższenia Krzyża Świętego",
	"09-29": "święto św. Archaniołów Michała, Gabriela i Rafała",
	"10-07": "wspomnienie NMP Różańcowej",
	"10-22": "wspomnienie św. Jana Pawła II, papieża",
	"11-01": "uroczystość Wszystkich Świętych",
	"11-02": "wspomnienie wszystkich wiernych zmarłych",
	"11-11": "wspomnienie św. Marcina z Tours, biskupa",
	"11-30": "święto św. Andrzeja Apostoła",
	"12-06": "wspomnienie św. Mikołaja, biskupa",
	"12-08": "uroczystość Niepokalanego Poczęcia NMP",
	"12-24": "Wigilia Bożego Narodzenia",
	"12-25": "uroczystość Narodzenia Pańskiego",
	"12-26": "święto św. Szczepana, pierwszego męczennika",
	"12-27": "święto św. Jana, Apostoła i Ewangelisty",
	"12-28": "święto św. Młodzianków, męczenników",
}

func (s *seeder) feasts() error {
	for d := s.summary.From; !d.After(s.summary.To); d = d.AddDate(0, 0, 1) {
		feast, ok := fixedFeasts[d.Format("01-02")]
		if !ok {
			continue
		}
		err := calendar.SaveFeast(s.tx, dateKey(d), feast)
		if err != nil {
			return err
		}
		s.summary.Feasts++
	}

	return nil
}
