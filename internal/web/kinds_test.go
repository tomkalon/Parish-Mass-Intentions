package web

import (
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"go-parafia/internal/funeral"
	"go-parafia/internal/gregorian"
	"go-parafia/internal/intentions"
	"go-parafia/internal/masses"
)

func rowHTML(t *testing.T, body string, id int) string {
	t.Helper()

	marker := fmt.Sprintf(` id="i-%d"`, id)
	at := strings.Index(body, marker)
	if at < 0 {
		t.Fatalf("no row for intention %d", id)
	}
	start := strings.LastIndex(body[:at], "<li ")
	end := strings.Index(body[at:], "</li>")

	return body[start : at+end]
}

type kindCase struct {
	name     string
	build    func(t *testing.T, h *handler) intentions.Intention
	class    string
	kinds    string
	chips    []string
	notChips []string
	print    string
	amount   string
	outside  bool
}

func saveRow(t *testing.T, h *handler, i intentions.Intention) intentions.Intention {
	t.Helper()

	if i.Content == "" {
		i.Content = "+ Jan Kowalski"
	}
	if err := h.db.Create(&i).Error; err != nil {
		t.Fatalf("creating intention: %v", err)
	}

	return i
}

func at(t *testing.T, value string) time.Time {
	t.Helper()

	parsed, err := time.ParseInLocation(intentions.MassAtLayout, value, intentions.TimeZone)
	if err != nil {
		t.Fatal(err)
	}

	return parsed
}

func TestRowKindsMatrix(t *testing.T) {
	const (
		deceasedChip = `<span class="kind kind-deceased">`
		hiddenChip   = `<span class="kind kind-hidden">`
		gregorianAny = `kind kind-gregorian`
		funeralAny   = `kind kind-funeral`
		fixedAny     = `kind kind-fixed`
		printed      = `<span class="print-state" title="Intencja pojawi się na wydruku">`
		hiddenPrint  = `<span class="print-state is-hidden" title="Ta intencja nie pojawi się na wydruku">`
		bracketPrint = `<span class="print-state" title="Na wydruku w nawiasie, pod Mszą o tej godzinie">w nawiasie</span>`
		missing      = `<span class="amount is-missing" title="Brak wpisanej kwoty">`
		fixedMissing = `<span class="amount is-missing" title="Stała intencja – nie liczy się jako brak kwoty">—</span>`
	)
	monday := "2026-11-02 18:00"
	series := func(t *testing.T, h *handler, outside bool, amount intentions.Grosze, deceasedID int) []intentions.Intention {
		s, err := gregorian.Create(h.db, "+ Jan Kowalski", outside)
		if err != nil {
			t.Fatal(err)
		}
		first := saveRow(t, h, intentions.Intention{MassAt: at(t, "2026-11-02 18:00"), IsGregorian: true, IsDeceased: true, IsOutsideParish: outside, SeriesID: s.ID, Amount: amount, DeceasedID: deceasedID})
		second := saveRow(t, h, intentions.Intention{MassAt: at(t, "2026-11-03 18:00"), IsGregorian: true, IsDeceased: true, IsOutsideParish: outside, SeriesID: s.ID, DeceasedID: deceasedID})
		return []intentions.Intention{first, second}
	}
	jan := func(t *testing.T, h *handler) int {
		return seedDeceased(t, h, "Jan Kowalski", "2026-10-20", "", fixedNow).ID
	}
	fixed := func(t *testing.T, h *handler, deceased bool) masses.FixedIntention {
		return addFixed(t, h.db, masses.FixedIntention{Weekday: time.Monday, Time: "18:00", Content: "Intencje nowennowe", IsDeceased: deceased})
	}

	cases := []kindCase{
		{name: "zwykła z ofiarą", build: func(t *testing.T, h *handler) intentions.Intention {
			return saveRow(t, h, intentions.Intention{MassAt: at(t, monday), Content: "O zdrowie dla Anny", Amount: 5000})
		}, class: `class="intention"`, notChips: []string{"kind kind-"}, print: printed, amount: `<span class="amount">50` + nbsp + `zł</span>`},
		{name: "zwykła bez kwoty", build: func(t *testing.T, h *handler) intentions.Intention {
			return saveRow(t, h, intentions.Intention{MassAt: at(t, monday), Content: "O zdrowie dla Anny"})
		}, class: `class="intention"`, notChips: []string{"kind kind-"}, print: printed, amount: missing},
		{name: "za zmarłych", build: func(t *testing.T, h *handler) intentions.Intention {
			return saveRow(t, h, intentions.Intention{MassAt: at(t, monday), IsDeceased: true, Amount: 5000})
		}, class: `class="intention is-deceased"`, kinds: "deceased", chips: []string{deceasedChip}, notChips: []string{gregorianAny, funeralAny, fixedAny, hiddenChip}, print: printed},
		{name: "ukryta", build: func(t *testing.T, h *handler) intentions.Intention {
			return saveRow(t, h, intentions.Intention{MassAt: at(t, monday), IsHidden: true, Amount: 5000})
		}, class: `class="intention is-hidden"`, kinds: "hidden", chips: []string{hiddenChip}, notChips: []string{deceasedChip}, print: hiddenPrint},
		{name: "za zmarłych i ukryta", build: func(t *testing.T, h *handler) intentions.Intention {
			return saveRow(t, h, intentions.Intention{MassAt: at(t, monday), IsDeceased: true, IsHidden: true, Amount: 5000})
		}, class: `class="intention is-deceased is-hidden"`, kinds: "deceased hidden", chips: []string{deceasedChip, hiddenChip}, print: hiddenPrint},
		{name: "gregorianka bez serii", build: func(t *testing.T, h *handler) intentions.Intention {
			return saveRow(t, h, intentions.Intention{MassAt: at(t, monday), IsGregorian: true, IsDeceased: true})
		}, class: `class="intention is-gregorian is-deceased"`, kinds: "gregorian deceased", chips: []string{`<span class="kind kind-gregorian" title="Msza gregoriańska">`}, notChips: []string{deceasedChip}, print: printed},
		{name: "gregorianka 1/30 z ofiarą", build: func(t *testing.T, h *handler) intentions.Intention {
			return series(t, h, false, 150000, 0)[0]
		}, class: `class="intention is-gregorian is-deceased"`, kinds: "gregorian deceased", chips: []string{`<a class="kind kind-gregorian" href="/?week=2026-11-02&amp;gregorian=active&amp;series=1#s-1" title="Msza gregoriańska 1 z 30 – pokaż serię">`, `Gregoriańska 1/30</a>`}, notChips: []string{deceasedChip}, print: printed, amount: `title="Ofiara za całą serię (30 Mszy)"`},
		{name: "gregorianka 2/30", build: func(t *testing.T, h *handler) intentions.Intention {
			return series(t, h, false, 150000, 0)[1]
		}, class: `class="intention is-gregorian is-deceased"`, kinds: "gregorian deceased", chips: []string{`Gregoriańska 2/30</a>`}, print: printed, amount: `<span class="amount is-missing" title="Ofiara wpisana przy pierwszej Mszy serii">w serii</span>`},
		{name: "po pogrzebie", build: func(t *testing.T, h *handler) intentions.Intention {
			return saveRow(t, h, intentions.Intention{MassAt: at(t, monday), IsDeceased: true, DeceasedID: jan(t, h), OrderedBy: "od sąsiadów", Amount: 5000})
		}, class: `class="intention is-funeral is-deceased"`, kinds: "funeral deceased", chips: []string{`<a class="kind kind-funeral" href="/?week=2026-11-02&amp;funeral=open&amp;deceased=1#z-1"`, `Po pogrzebie</a>`, `<span class="ordered-by">– od sąsiadów</span>`}, notChips: []string{deceasedChip, gregorianAny}, print: printed},
		{name: "gregorianka po pogrzebie", build: func(t *testing.T, h *handler) intentions.Intention {
			return series(t, h, false, 30000, jan(t, h))[0]
		}, class: `class="intention is-gregorian is-funeral is-deceased"`, kinds: "gregorian funeral deceased", chips: []string{`Gregoriańska 1/30</a>`, `Po pogrzebie</a>`}, notChips: []string{deceasedChip}, print: printed},
		{name: "stała", build: func(t *testing.T, h *handler) intentions.Intention {
			return saveRow(t, h, intentions.Intention{MassAt: at(t, monday), Content: "Intencje nowennowe", FixedID: fixed(t, h, false).ID})
		}, class: `class="intention is-fixed"`, kinds: "fixed", chips: []string{`<a class="kind kind-fixed" href="/settings/schedules/1/fixed?week=2026-11-02" title="Stała intencja z porządku Mszy – pokaż stałe intencje">`, `Stała</a>`}, notChips: []string{deceasedChip}, print: printed, amount: fixedMissing},
		{name: "stała za zmarłych", build: func(t *testing.T, h *handler) intentions.Intention {
			return saveRow(t, h, intentions.Intention{MassAt: at(t, monday), Content: "Intencje zbiorowe za zmarłych", IsDeceased: true, FixedID: fixed(t, h, true).ID})
		}, class: `class="intention is-deceased is-fixed"`, kinds: "deceased fixed", chips: []string{deceasedChip, `Stała</a>`}, print: printed, amount: fixedMissing},
		{name: "stała usunięta z porządku", build: func(t *testing.T, h *handler) intentions.Intention {
			f := fixed(t, h, false)
			if err := masses.DeleteFixed(h.db, f.ScheduleID, f.ID); err != nil {
				t.Fatal(err)
			}
			return saveRow(t, h, intentions.Intention{MassAt: at(t, monday), Content: "Intencje nowennowe", FixedID: f.ID})
		}, class: `class="intention is-fixed"`, kinds: "fixed", chips: []string{`<span class="kind kind-fixed" title="Stała intencja z porządku Mszy">`}, notChips: []string{`<a class="kind kind-fixed"`}, amount: fixedMissing},
		{name: "stała z ofiarą", build: func(t *testing.T, h *handler) intentions.Intention {
			return saveRow(t, h, intentions.Intention{MassAt: at(t, monday), Content: "Intencje nowennowe", FixedID: fixed(t, h, false).ID, Amount: 3000})
		}, class: `class="intention is-fixed"`, kinds: "fixed", chips: []string{`Stała</a>`}, amount: `<span class="amount">30` + nbsp + `zł</span>`},
		{name: "poza parafią", build: func(t *testing.T, h *handler) intentions.Intention {
			return saveRow(t, h, intentions.Intention{MassAt: at(t, monday), IsOutsideParish: true, Content: "+ Zofia Lis", OrderedBy: "od sąsiadów", Amount: 5000})
		}, class: `class="intention"`, kinds: "outside", chips: []string{`<span class="intention-text">(&#43; Zofia Lis – od sąsiadów)</span>`}, notChips: []string{"kind kind-", `class="ordered-by"`}, print: bracketPrint, outside: true},
		{name: "gregorianka po pogrzebie poza parafią", build: func(t *testing.T, h *handler) intentions.Intention {
			return series(t, h, true, 30000, jan(t, h))[1]
		}, class: `class="intention is-gregorian is-funeral is-deceased"`, kinds: "gregorian funeral deceased outside", chips: []string{`Gregoriańska 2/30</a>`, `Po pogrzebie</a>`}, notChips: []string{deceasedChip}, print: bracketPrint, outside: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newTestHandler(t, fixedNow)
			intention := tc.build(t, h)
			body := getWeek(t, h, "/?week=2026-11-02").Body.String()
			row := rowHTML(t, body, intention.ID)

			checkBody(t, row, `<li `+tc.class+` id="i-`+strconv.Itoa(intention.ID)+`"`)
			if tc.kinds == "" {
				if strings.Contains(row, "data-kinds") {
					t.Errorf("row has data-kinds, want none: %s", row)
				}
			} else {
				checkBody(t, row, `data-kinds="`+tc.kinds+`"`)
			}
			checkBody(t, row, tc.chips...)
			for _, unwanted := range tc.notChips {
				if strings.Contains(row, unwanted) {
					t.Errorf("row contains %q", unwanted)
				}
			}
			if tc.print != "" {
				checkBody(t, row, tc.print)
			}
			if tc.amount != "" {
				checkBody(t, row, tc.amount)
			}

			order := []string{gregorianAny, funeralAny, deceasedChip, fixedAny, hiddenChip}
			last := -1
			for _, chip := range order {
				if i := strings.Index(row, chip); i >= 0 {
					if i < last {
						t.Errorf("chip %q out of order", chip)
					}
					last = i
				}
			}

			pocket := strings.Index(body, `<div class="outside-pocket">`)
			inPocket := pocket >= 0 && pocket < strings.Index(body, row)
			if inPocket != tc.outside {
				t.Errorf("row inside the „Poza parafią” block = %v, want %v", inPocket, tc.outside)
			}
		})
	}
}

var pressedFilter = regexp.MustCompile(`data-kind="[a-z]+" aria-pressed="true"`)

func TestWeekKindFilterAndColumns(t *testing.T) {
	h := newTestHandler(t, fixedNow)

	empty := getWeek(t, h, "/?week=2026-11-02").Body.String()
	for _, unwanted := range []string{"data-kind-filter", `class="mass-columns"`} {
		if strings.Contains(empty, unwanted) {
			t.Errorf("empty week shows %q", unwanted)
		}
	}

	seedIntention(t, h.db, "2026-11-02 18:00", false, "O zdrowie dla Anny")
	if rec := postSlots(t, h, url.Values{"week": {"2026-11-02"}, "schedule": {"1"}}); rec.Code != http.StatusSeeOther {
		t.Fatalf("loading hours: %d", rec.Code)
	}
	body := getWeek(t, h, "/?week=2026-11-02").Body.String()
	checkBody(t, body,
		`<div class="kind-filter" role="group" aria-label="Pokaż tylko wybrane rodzaje intencji" data-kind-filter>`,
		`<button class="kind-clear" type="button" data-kind-clear hidden>Wyczyść filtry</button>`,
		`<p class="kind-filter-empty" data-kind-empty hidden>W tym tygodniu nie ma intencji wybranego rodzaju.</p>`,
		`<div class="mass-columns" aria-hidden="true"><span>Godz.</span><span class="mass-columns-row"><span>Nr</span><span>Rodzaj</span><span>Intencja</span><span class="print-state">Druk</span><span class="amount">Ofiara</span>`,
	)
	for _, kind := range []string{"gregorian", "funeral", "deceased", "fixed", "outside", "hidden"} {
		checkBody(t, body, `data-kind="`+kind+`" aria-pressed="false"`)
	}
	if got := len(pressedFilter.FindAllString(body, -1)); got != 0 {
		t.Errorf("%d filters start switched on, want none – filters are never remembered", got)
	}
	if got, days := strings.Count(body, `class="mass-columns"`), strings.Count(body, `<section class="day`); got != 2 || days < 2 {
		t.Errorf("column headers = %d over %d days, want one per day with Masses (Monday and Sunday)", got, days)
	}
	placeholder := body[strings.Index(body, `<span class="placeholder">`)-400 : strings.Index(body, `<span class="placeholder">`)]
	if strings.Contains(placeholder[strings.LastIndex(placeholder, "<li "):], "data-kinds") {
		t.Error("an empty Mass has data-kinds and would survive a filter")
	}

	again := getWeek(t, h, "/?week=2026-11-02&gregorian=1&kind=gregorian").Body.String()
	if pressedFilter.MatchString(again) {
		t.Error("a query parameter switched a filter on")
	}
}

func TestFixedIntentionsThroughAWeek(t *testing.T) {
	h := newTestHandler(t, fixedNow)
	novena := addFixed(t, h.db, masses.FixedIntention{Weekday: time.Monday, Time: "18:00", Content: "Intencje nowennowe"})
	dead := addFixed(t, h.db, masses.FixedIntention{Weekday: time.Sunday, Time: "10:00", Content: "Intencje zbiorowe za zmarłych", IsDeceased: true})
	if rec := postSlots(t, h, url.Values{"week": {"2026-11-02"}, "schedule": {"1"}}); rec.Code != http.StatusSeeOther {
		t.Fatalf("loading hours: %d", rec.Code)
	}
	form := validForm()
	form.Set("day", "2026-11-02")
	form.Set("time", "06:30")
	form.Set("content", "O zdrowie dla Anny")
	form.Del("amount")
	if rec := postIntention(t, h, form); rec.Code != http.StatusSeeOther {
		t.Fatalf("adding an unpaid intention: %d: %s", rec.Code, rec.Body.String())
	}
	form.Set("day", "2026-11-08")
	form.Set("time", "07:00")
	form.Set("content", "+ Maria Nowak")
	form.Set("amount", "50")
	if rec := postIntention(t, h, form); rec.Code != http.StatusSeeOther {
		t.Fatalf("adding a paid intention: %d", rec.Code)
	}

	var novenaMass, deadMass intentions.Intention
	h.db.Where("fixed_id = ?", novena.ID).First(&novenaMass)
	h.db.Where("fixed_id = ?", dead.ID).First(&deadMass)
	unpaid := loadByContent(t, h, "O zdrowie dla Anny")

	week := getWeek(t, h, "/?week=2026-11-02").Body.String()
	checkBody(t, week,
		`title="Podsumowanie wpłat · kwota wpisana przy 1 z 2 intencji">50`+nbsp+`zł</a>`,
		`<a class="week-unpaid" href="/?week=2026-11-02&amp;unpaid=1#i-`+strconv.Itoa(unpaid.ID)+`"`,
		`>1 bez kwoty</a>`,
	)
	checkBody(t, rowHTML(t, week, novenaMass.ID), `class="intention is-fixed"`, `href="/settings/schedules/1/fixed?week=2026-11-02"`, `title="Stała intencja – nie liczy się jako brak kwoty">—</span>`)
	checkBody(t, rowHTML(t, week, deadMass.ID), `class="intention is-deceased is-fixed"`, `data-kinds="deceased fixed"`)

	marked := getWeek(t, h, "/?week=2026-11-02&unpaid=1").Body.String()
	if got := strings.Count(marked, " is-unpaid"); got != 1 {
		t.Errorf("highlighted rows = %d, want only „O zdrowie dla Anny”", got)
	}
	checkBody(t, rowHTML(t, marked, unpaid.ID), "is-unpaid")
	for _, id := range []int{novenaMass.ID, deadMass.ID} {
		if strings.Contains(rowHTML(t, marked, id), "is-unpaid") {
			t.Errorf("fixed intention %d is highlighted as missing an offering", id)
		}
	}

	counts, err := intentions.CountByDay(h.db, at(t, "2026-11-02 00:00"), at(t, "2026-11-09 00:00"))
	if err != nil {
		t.Fatal(err)
	}
	if monday := counts["2026-11-02"]; monday.Unpaid != 1 || monday.Filled != 2 {
		t.Errorf("Monday counts = %+v, want 2 filled and 1 without an offering", monday)
	}
	if sunday := counts["2026-11-08"]; sunday.Unpaid != 0 || sunday.Paid != 1 {
		t.Errorf("Sunday counts = %+v, want the fixed one left out of „bez kwoty”", sunday)
	}

	edit := url.Values{"week": {"2026-11-02"}, "day": {"2026-11-02"}, "time": {"18:00"}, "content": {"Intencje nowennowe"}, "amount": {"30"}}
	if rec := postRoute(t, "/intentions/{id}", "/intentions/"+strconv.Itoa(novenaMass.ID), h.update, edit); rec.Code != http.StatusSeeOther {
		t.Fatalf("giving the fixed intention an offering: %d: %s", rec.Code, rec.Body.String())
	}
	paid := getWeek(t, h, "/?week=2026-11-02").Body.String()
	checkBody(t, paid, `title="Podsumowanie wpłat · kwota wpisana przy 2 z 3 intencji">80`+nbsp+`zł</a>`, `>1 bez kwoty</a>`)
	checkBody(t, rowHTML(t, paid, novenaMass.ID), `class="intention is-fixed"`, `<span class="amount">30`+nbsp+`zł</span>`)

	if err := masses.DeleteFixed(h.db, 1, dead.ID); err != nil {
		t.Fatal(err)
	}
	orphan := rowHTML(t, getWeek(t, h, "/?week=2026-11-02").Body.String(), deadMass.ID)
	checkBody(t, orphan, `<span class="kind kind-fixed" title="Stała intencja z porządku Mszy">`)
	if strings.Contains(orphan, "/settings/schedules/") {
		t.Error("a fixed intention removed from the schedule still links to it")
	}

	rec := postRoute(t, "/intentions/{id}/delete", "/intentions/"+strconv.Itoa(novenaMass.ID)+"/delete", h.delete, url.Values{})
	batch := strconv.FormatInt(deletedBatch(t, rec.Header().Get("Location")), 10)
	if rec := postRoute(t, "/trash/{batch}/restore", "/trash/"+batch+"/restore", h.restoreTrash, url.Values{}); rec.Code != http.StatusSeeOther {
		t.Fatalf("restoring: %d", rec.Code)
	}
	restored := getWeek(t, h, "/?week=2026-11-02").Body.String()
	checkBody(t, rowHTML(t, restored, novenaMass.ID), `class="intention is-fixed"`, `Stała</a>`)
	if rec := postSlots(t, h, url.Values{"week": {"2026-11-02"}, "schedule": {"1"}}); rec.Code != http.StatusSeeOther {
		t.Fatalf("loading hours again: %d", rec.Code)
	}
	if got := strings.Count(getWeek(t, h, "/?week=2026-11-02").Body.String(), `>Intencje nowennowe</span>`); got != 1 {
		t.Errorf("„Intencje nowennowe” rows after reloading the hours = %d, want 1", got)
	}
}

func loadByContent(t *testing.T, h *handler, content string) intentions.Intention {
	t.Helper()

	var found intentions.Intention
	if err := h.db.Where("content = ?", content).First(&found).Error; err != nil {
		t.Fatalf("finding %q: %v", content, err)
	}

	return found
}

func TestPoolMassKeepsItsKindsAfterReturning(t *testing.T) {
	w := newPoolWorld(t)
	jan := w.deceased("Jan Kowalski")
	orders := w.addOrders(jan, funeral.Order{OrderedBy: "od sąsiadów", Amount: 5000}, funeral.Order{OrderedBy: "od kolegów", Amount: 6000})
	first := w.compose(jan, orders, "2026-12-08 18:00")
	w.extend(first.SeriesID, "2026-12-09 18:00")

	row := rowHTML(t, getWeek(t, w.h, "/?week=2026-12-07").Body.String(), first.ID)
	checkBody(t, row, `class="intention is-gregorian is-funeral is-deceased"`, `data-kinds="gregorian funeral deceased"`, `Gregoriańska 1/30</a>`, `Po pogrzebie</a>`)

	batch := w.deleteSeries(first.SeriesID)
	if code := w.undo(batch); code != http.StatusSeeOther {
		t.Fatalf("undo: %d", code)
	}
	restored := rowHTML(t, getWeek(t, w.h, "/?week=2026-12-07").Body.String(), first.ID)
	checkBody(t, restored, `class="intention is-gregorian is-funeral is-deceased"`, `Gregoriańska 1/30</a>`, `Po pogrzebie</a>`)
	w.check("restored")
}
