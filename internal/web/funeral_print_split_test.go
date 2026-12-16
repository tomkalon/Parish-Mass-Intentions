package web

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"go-parafia/internal/funeral"
	"go-parafia/internal/intentions"
	"go-parafia/internal/settings"
)

func TestFuneralListSplitsGregoriansIntoOrders(t *testing.T) {
	h := newTestHandler(t, funeralNow)
	jan := seedDeceased(t, h, "Jan Kowalski", "2026-11-28", "", funeralNow)
	o := seedPool(t, h, jan,
		funeral.Order{OrderedBy: "od rodziny", Amount: 100000},
		funeral.Order{OrderedBy: "od sąsiadów", Amount: 50000},
		funeral.Order{OrderedBy: "od chóru"},
		funeral.Order{OrderedBy: "od wnuków", Amount: 30000},
		funeral.Order{OrderedBy: "od kolegów", Amount: 10000},
	)
	seedFuneralMass(t, h, jan, "2026-12-01 18:00", "od rodziny Bielów", 10000)
	seedPlaceholder(t, h.db, "2026-12-08 18:00")
	for _, form := range []url.Values{
		startForm("2026-12-08", "18:00", false, o[0], o[1], o[2]),
		startForm("2026-12-08", "07:00", true, o[3]),
	} {
		if rec := postStart(t, h, jan, form); rec.Code != http.StatusSeeOther {
			t.Fatalf("start: %d %s", rec.Code, rec.Body.String())
		}
	}
	own := seedSeries(t, h.db, "+ Jan Kowalski", "2026-12-20 18:00", 2, 90000)
	h.db.Model(&intentions.Intention{}).Where("series_id = ?", own.ID).Updates(map[string]any{"deceased_id": jan.ID, "ordered_by": "od żony"})

	masses, _ := funeral.Masses(h.db, jan.ID)
	pool, _ := funeral.Orders(h.db, jan.ID)
	inSeries, err := funeral.OrdersInSeries(h.db, jan.ID)
	if err != nil {
		t.Fatal(err)
	}

	split := newFuneralListView(jan, masses, pool, inSeries, listOptions{amount: true, pool: true, split: true})
	type row struct{ when, note, by, amount string }
	want := []row{
		{"wt. 1.12.2026, 18:00", "", "od rodziny Bielów", "100" + nbsp + "zł"},
		{"Greg. I", "8.12.2026 · 1 z 30 · poza parafią", "od wnuków", "300" + nbsp + "zł"},
		{"Greg. II", "8.12.2026 · 1 z 30", "od rodziny", "1" + nbsp + "000" + nbsp + "zł"},
		{"Greg. II", "", "od sąsiadów", "500" + nbsp + "zł"},
		{"Greg. II", "", "od chóru", "—"},
		{"Greg. III", "20.12 – 21.12.2026 · 2 z 30", "od żony", "900" + nbsp + "zł"},
		{"", "termin do ustalenia", "od kolegów", "100" + nbsp + "zł"},
	}
	if len(split.Rows) != len(want) {
		t.Fatalf("split rows = %+v, want %d rows", split.Rows, len(want))
	}
	for i, w := range want {
		got := split.Rows[i]
		if got.When != w.when || got.Note != w.note || got.OrderedBy != w.by || got.Amount != w.amount {
			t.Errorf("row %d = %q / %q / %q / %q, want %q / %q / %q / %q", i+1, got.When, got.Note, got.OrderedBy, got.Amount, w.when, w.note, w.by, w.amount)
		}
	}

	joined := newFuneralListView(jan, masses, pool, inSeries, listOptions{amount: true, pool: true})
	if len(joined.Rows) != 5 || joined.Rows[1].When != "Msze gregoriańskie" || joined.Rows[2].OrderedBy != "od rodziny, od sąsiadów, od chóru" {
		t.Errorf("joined rows = %+v, want one row per gregorian", joined.Rows)
	}
	wantSummary := "Razem: 6 Mszy (5 z terminem, w tym 1 poza parafią; 1 bez terminu) · ofiary: 2" + nbsp + "900" + nbsp + "zł."
	for name, view := range map[string]funeralListView{"split": split, "joined": joined} {
		if got := view.Summary(); got != wantSummary {
			t.Errorf("%s Summary = %q, want %q", name, got, wantSummary)
		}
	}

	pages := layoutFuneralList(split, fakeMeasurer{})
	texts := strings.Join(pageTexts(pages[0]), "|")
	for _, text := range []string{"Greg. I", "Greg. II", "Greg. III", "od chóru", "7."} {
		if !strings.Contains(texts, text) {
			t.Errorf("printed list has no %q", text)
		}
	}
}

func TestOneGregorianIsJustGreg(t *testing.T) {
	h := newTestHandler(t, funeralNow)
	jan := seedDeceased(t, h, "Jan Kowalski", "2026-11-28", "", funeralNow)
	o := seedPool(t, h, jan, funeral.Order{OrderedBy: "od rodziny"}, funeral.Order{OrderedBy: "od sąsiadów"})
	seedPlaceholder(t, h.db, "2026-12-08 18:00")
	if rec := postStart(t, h, jan, startForm("2026-12-08", "18:00", false, o...)); rec.Code != http.StatusSeeOther {
		t.Fatalf("start: %d", rec.Code)
	}

	masses, _ := funeral.Masses(h.db, jan.ID)
	inSeries, _ := funeral.OrdersInSeries(h.db, jan.ID)
	view := newFuneralListView(jan, masses, nil, inSeries, listOptions{split: true})
	if len(view.Rows) != 2 || view.Rows[0].When != "Greg." || view.Rows[1].When != "Greg." || view.Rows[0].Count != 1 || view.Rows[1].Count != 0 {
		t.Errorf("rows = %+v, want two „Greg.” rows counting one Mass", view.Rows)
	}
}

func TestFuneralPrintRemembersGregorianChoice(t *testing.T) {
	h := newTestHandler(t, funeralNow)
	jan := seedDeceased(t, h, "Jan Kowalski", "2026-11-28", "", funeralNow)
	anna := seedDeceased(t, h, "Anna Nowak", "2026-11-29", "", funeralNow)
	seedFuneralMass(t, h, anna, "2026-12-01 18:00", "od męża", 0)
	o := seedPool(t, h, jan, funeral.Order{OrderedBy: "od rodziny"}, funeral.Order{OrderedBy: "od sąsiadów"})
	seedPlaceholder(t, h.db, "2026-12-08 18:00")
	if rec := postStart(t, h, jan, startForm("2026-12-08", "18:00", false, o...)); rec.Code != http.StatusSeeOther {
		t.Fatalf("start: %d", rec.Code)
	}
	id := strconv.Itoa(jan.ID)
	preview := func(query string) string {
		t.Helper()
		return serveRouter(t, h.db, http.MethodGet, "/funerals/"+id+"/print?week=2026-12-07"+query, nil).Body.String()
	}
	joined := func() bool {
		t.Helper()
		s, err := settings.Load(h.db)
		if err != nil {
			t.Fatal(err)
		}
		return s.FuneralGregJoined
	}
	checkbox := `<input type="checkbox" name="greg" value="1"`

	checkBody(t, preview(""), checkbox+` checked data-autosubmit> Gregorianki – każde zamówienie osobno`, `list.pdf?greg=1&amp;handed=1&amp;pool=1&amp;set=1"`)

	checkBody(t, preview("&set=1&pool=1"), checkbox+` data-autosubmit>`, `list.pdf?pool=1&amp;set=1"`)
	if !joined() {
		t.Fatal("unchecking was not remembered")
	}
	checkBody(t, preview(""), checkbox+` data-autosubmit>`, `list.pdf?handed=1&amp;pool=1&amp;set=1"`)

	pdf := func(query string) []string {
		t.Helper()
		masses, _ := funeral.Masses(h.db, jan.ID)
		inSeries, _ := funeral.OrdersInSeries(h.db, jan.ID)
		s, _ := settings.Load(h.db)
		view := newFuneralListView(jan, masses, nil, inSeries, parseListOptions(url.Values{"set": {query}}, !s.FuneralGregJoined))
		var when []string
		for _, row := range view.Rows {
			when = append(when, row.When)
		}
		return when
	}
	if got := pdf(""); len(got) != 1 || got[0] != "Msze gregoriańskie" {
		t.Errorf("remembered joined: rows %q", got)
	}

	checkBody(t, preview("&set=1&greg=1"), checkbox+` checked data-autosubmit>`)
	if joined() {
		t.Fatal("checking again was not remembered")
	}
	if got := pdf(""); len(got) != 2 || got[0] != "Greg." {
		t.Errorf("remembered split: rows %q", got)
	}

	other := serveRouter(t, h.db, http.MethodGet, "/funerals/"+strconv.Itoa(anna.ID)+"/print?week=2026-12-07&set=1", nil).Body.String()
	checkBody(t, other, checkbox+` checked disabled data-autosubmit>`)
	if joined() {
		t.Error("a list without gregorians changed the remembered choice")
	}
}
