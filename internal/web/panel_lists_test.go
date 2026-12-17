package web

import (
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
)

func TestPanelFindsEveryDeceased(t *testing.T) {
	h := newTestHandler(t, funeralNow)
	var open []funeral.Deceased
	for i, name := range []string{"Jan Kowalski", "Józef Biel", "Anna Nowak", "Zofia Lis", "Maria Łukasik", "Tadeusz Mróz"} {
		open = append(open, seedDeceased(t, h, name, "2026-11-2"+strconv.Itoa(i), "", funeralNow.AddDate(0, 0, -i)))
	}
	closed := seedDeceased(t, h, "Stanisław Wiśniewski", "2026-09-28", "z Bratucic", time.Date(2026, 10, 1, 10, 0, 0, 0, intentions.TimeZone))
	archived := seedDeceased(t, h, "Helena Wójcik", "2025-12-28", "", time.Date(2026, 1, 2, 10, 0, 0, 0, intentions.TimeZone))
	jan, jozef, anna, zofia, maria, tadeusz := open[0], open[1], open[2], open[3], open[4], open[5]
	seedFuneralMass(t, h, maria, "2026-12-10 18:00", "od rodziny", 0)
	seedFuneralMass(t, h, tadeusz, "2026-12-11 18:00", "od sąsiadów", 0)
	seedFuneralMass(t, h, closed, "2026-10-05 18:00", "od rodziny", 0)
	seedFuneralMass(t, h, archived, "2026-01-10 18:00", "od rodziny", 0)

	option := func(d funeral.Deceased) string {
		return `<input type="radio" id="deceased-` + strconv.Itoa(d.ID) + `"`
	}
	order := func(t *testing.T, body string, want ...string) {
		t.Helper()
		at := -1
		for _, w := range want {
			i := strings.Index(body, w)
			if i < 0 {
				t.Fatalf("no %q", w)
			}
			if i < at {
				t.Errorf("%q comes too early", w)
			}
			at = i
		}
	}
	const picked = `<p class="deceased-group" data-deceased-group>Ostatnio wybierani</p>`
	const added = `<p class="deceased-group" data-deceased-group>Ostatnio dodani</p>`

	body := getWeek(t, h, "/?week=2026-12-07&new=1&deceased_id="+strconv.Itoa(zofia.ID)).Body.String()
	checkBody(t, body,
		`<input class="input deceased-search" type="search" placeholder="Szukaj zmarłego po nazwisku…" aria-label="Szukaj zmarłego" autocomplete="off" data-deceased-search>`,
		`<p class="hint deceased-none" data-deceased-none hidden>Nikogo takiego nie ma – sprawdź pisownię albo dodaj nowego zmarłego.</p>`,
		`<span class="deceased-status" title="Lista zakończona 31.10.2026 – wybór otworzy ją ponownie">zakończona</span>`,
		`<span class="deceased-status" title="Lista w archiwum od 1.2.2026 – wybór otworzy ją ponownie">archiwum</span>`,
		`data-search="Stanisław Wiśniewski z Bratucic 28.9.2026" data-more hidden>`,
	)
	order(t, body, picked, option(zofia), option(tadeusz), option(maria), added, option(jan), option(jozef), option(anna))
	if got := strings.Count(body, `<div class="series-option" data-search=`); got != 8 {
		t.Errorf("deceased offered = %d, want all 8 for the search", got)
	}
	if got := strings.Count(body, `" data-more hidden>`); got != 2 {
		t.Errorf("deceased behind the search = %d, want 2 (the closed and the archived list)", got)
	}

	plain := getWeek(t, h, "/?week=2026-12-07&new=1").Body.String()
	order(t, plain, picked, option(tadeusz), option(maria), added, option(jan), option(jozef), option(anna))
	for _, d := range []funeral.Deceased{zofia, closed, archived} {
		if !strings.Contains(plain, `data-search="`+d.Name+` `) || !regexp.MustCompile(`data-search="`+regexp.QuoteMeta(d.Name)+` [^"]*" data-more hidden>`).MatchString(plain) {
			t.Errorf("%s is not hidden behind the search", d.Name)
		}
	}

	few := newTestHandler(t, funeralNow)
	only := seedDeceased(t, few, "Jan Kowalski", "2026-11-28", "", funeralNow)
	fewBody := getWeek(t, few, "/?week=2026-12-07&new=1&deceased_id="+strconv.Itoa(only.ID)).Body.String()
	if strings.Contains(fewBody, "data-deceased-search") || strings.Contains(fewBody, "data-more") {
		t.Error("a short list shows a search field or hides someone")
	}
}

func TestChoosingAClosedListReopensIt(t *testing.T) {
	h := newTestHandler(t, funeralNow)
	closed := seedDeceased(t, h, "Stanisław Wiśniewski", "2026-09-28", "", time.Date(2026, 10, 1, 10, 0, 0, 0, intentions.TimeZone))
	status := func(d funeral.Deceased) funeral.Status {
		s, err := funeral.Load(h.db, d.ID, funeralNow)
		if err != nil {
			t.Fatal(err)
		}
		return s.Status
	}
	if status(closed) != funeral.StatusClosed {
		t.Fatalf("seed: list is not closed")
	}

	old := intentions.Intention{MassAt: at(t, "2026-10-05 18:00"), Content: "+ Stanisław Wiśniewski", IsDeceased: true, DeceasedID: closed.ID, OrderedBy: "od rodziny"}
	if err := h.db.Create(&old).Error; err != nil {
		t.Fatal(err)
	}
	edit := url.Values{"week": {"2026-10-05"}, "day": {"2026-10-05"}, "time": {"18:00"}, "content": {"+ Stanisław Wiśniewski (poprawka)"}, "funeral": {"on"}, "deceased_id": {strconv.Itoa(closed.ID)}, "ordered_by": {"od rodziny"}, "accepted": {"2026-10-01"}}
	if rec := postRoute(t, "/intentions/{id}", "/intentions/"+strconv.Itoa(old.ID), h.update, edit); rec.Code != http.StatusSeeOther {
		t.Fatalf("editing an old Mass: %d: %s", rec.Code, rec.Body.String())
	}
	if status(closed) != funeral.StatusClosed {
		t.Error("correcting an old Mass reopened the closed list")
	}

	form := funeralForm(map[string]string{"deceased_id": strconv.Itoa(closed.ID), "content": "+ Stanisław Wiśniewski", "ordered_by": "od sąsiadów", "day": "2026-12-08", "time": "07:00"})
	if rec := postIntention(t, h, form); rec.Code != http.StatusSeeOther {
		t.Fatalf("adding a Mass for a closed list: %d: %s", rec.Code, rec.Body.String())
	}
	if status(closed) != funeral.StatusOpen {
		t.Error("adding a Mass did not reopen the closed list")
	}
}

func TestPoolCardsAndSeriesList(t *testing.T) {
	h := newTestHandler(t, funeralNow)
	jan := seedDeceased(t, h, "Jan Kowalski", "2026-11-28", "", funeralNow)
	list := seedPool(t, h, jan, funeral.Order{OrderedBy: "od chóru", AcceptedOn: "2026-12-02"})
	id, order := strconv.Itoa(jan.ID), strconv.Itoa(list[0].ID)

	panel := getWeek(t, h, "/?week=2026-12-07&new=1&deceased_id="+id).Body.String()
	checkBody(t, panel,
		`<fieldset class="pool-choice" data-pool-for="`+id+`">`,
		`<legend class="label">Z puli zamówień</legend>`,
		`<input type="radio" id="order-`+id+`-new" name="order" value="" checked>`,
		`<input type="radio" id="order-`+id+`-`+order+`" name="order" value="`+order+`"`,
		`<span class="series-step-big pool-amount is-missing">bez kwoty</span>`,
		`<span class="series-meta">przyjęto 2.12.2026</span>`,
	)
	if strings.Contains(panel, "<select class=\"select pool-select\"") {
		t.Error("the pool is still a plain drop-down")
	}

	for i, name := range []string{"Helena Wiśniewska", "Piotr Zając"} {
		s, err := gregorian.Create(h.db, "+ "+name, false)
		if err != nil {
			t.Fatal(err)
		}
		mass := intentions.Intention{MassAt: at(t, "2026-12-0"+strconv.Itoa(1+i)+" 07:30"), Content: "+ " + name, IsGregorian: true, IsDeceased: true, SeriesID: s.ID}
		if err := intentions.Save(h.db, &mass); err != nil {
			t.Fatal(err)
		}
	}
	series := getWeek(t, h, "/?week=2026-12-07&new=1").Body.String()
	checkBody(t, series,
		`<div class="series-more" data-series-more hidden>`,
		`<button class="link-action" type="button" data-series-more-toggle>Pokaż pozostałe (<span data-series-more-count>0</span>)</button>`,
		`aria-label="Szukaj serii gregoriańskiej" autocomplete="off" data-series-search>`,
	)
	if strings.Index(series, `data-series-more hidden`) > strings.Index(series, `id="series-none"`) {
		t.Error("the „Pokaż pozostałe” controls come after „Inna intencja”")
	}
}
