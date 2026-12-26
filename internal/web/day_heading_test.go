package web

import (
	"slices"
	"strings"
	"testing"
	"time"

	"go-parafia/internal/intentions"
)

func headingDay(feast string) printedDay {
	return printedDay{
		date:   time.Date(2026, 12, 28, 0, 0, 0, 0, intentions.TimeZone),
		feast:  feast,
		masses: []printedMass{{time: "18:00", sortKey: "18:00", intentions: []printedIntention{{content: "+ Jan"}}}},
	}
}

func TestDayHeadingIsOneLineAboveTheMasses(t *testing.T) {
	for _, scale := range []float64{1, 1.5} {
		m := fakeMeasurer{scale: scale}
		runs := layoutDay(headingDay("Świętych Młodzianków"), scaledStyle(pdfStyles[0], m), m).Runs

		name, date, feast := findRun(t, runs, "Poniedziałek"), findRun(t, runs, "28 grudnia"), findRun(t, runs, "Świętych Młodzianków")
		if name.Baseline != date.Baseline || date.Baseline != feast.Baseline {
			t.Errorf("scale %.1f: baselines %.1f, %.1f, %.1f, want one line", scale, name.Baseline, date.Baseline, feast.Baseline)
		}
		if name.X != marginSide || date.X <= name.X+m.width(name.Text, name.Font, name.Size, 0) || feast.X <= date.X+m.width(date.Text, date.Font, date.Size, 0) {
			t.Errorf("scale %.1f: name, date and feast overlap: %.1f, %.1f, %.1f", scale, name.X, date.X, feast.X)
		}

		hour := findRun(t, runs, "18:00")
		if hour.Baseline <= name.Baseline || hour.X < marginSide-0.01 || hour.X > marginSide+0.01 {
			t.Errorf("scale %.1f: hour at %.1f, %.1f, want under the day name at the left margin", scale, hour.X, hour.Baseline)
		}
	}
}

func TestLongFeastPushesTheMassesDown(t *testing.T) {
	m := fakeMeasurer{}
	style := scaledStyle(pdfStyles[0], m)
	short := layoutDay(headingDay("święto"), style, m)
	long := layoutDay(headingDay(strings.Repeat("Świętych Młodzianków męczenników ", 8)), style, m)

	var feast []pdfRun
	for _, run := range long.Runs {
		if run.Font == fontItalic {
			feast = append(feast, run)
		}
	}
	if len(feast) < 2 {
		t.Fatalf("feast lines = %d, want at least 2", len(feast))
	}
	last := feast[len(feast)-1]
	if last.X != feast[0].X {
		t.Errorf("wrapped feast starts at %.1f, want %.1f", last.X, feast[0].X)
	}

	hour := findRun(t, long.Runs, "18:00")
	gap := findRun(t, short.Runs, "18:00").Baseline - findRun(t, short.Runs, "święto").Baseline
	if diff := hour.Baseline - last.Baseline - gap; diff < -0.01 || diff > 0.01 {
		t.Errorf("hour is %.1f under the last feast line, want %.1f", hour.Baseline-last.Baseline, gap)
	}
	if long.Height <= short.Height {
		t.Error("the day did not grow with the feast")
	}
}

func TestContinuedDayIsMarkedInTheHeading(t *testing.T) {
	day := headingDay("")
	day.continued = true
	m := fakeMeasurer{}
	runs := layoutDay(day, scaledStyle(pdfStyles[0], m), m).Runs

	if !slices.ContainsFunc(runs, func(r pdfRun) bool { return r.Text == continuedLabel }) {
		t.Error("the continued day is not marked")
	}
	if findRun(t, runs, continuedLabel).Baseline != findRun(t, runs, "28 grudnia").Baseline {
		t.Error("the mark is not in the heading line")
	}
}

func TestFeastsStartInTheSamePlaceEveryDay(t *testing.T) {
	m := fakeMeasurer{}
	style := scaledStyle(pdfStyles[0], m)
	want := 0.0
	for i := range 7 {
		day := headingDay("święto")
		day.date = time.Date(2026, 9, 28+i, 0, 0, 0, 0, intentions.TimeZone)
		runs := layoutDay(day, style, m).Runs

		feast, date := findRun(t, runs, "święto"), findRun(t, runs, dateInWords(day.date))
		if i == 0 {
			want = feast.X
		}
		if feast.X != want {
			t.Errorf("%s: feast at %.1f, want %.1f", dateInWords(day.date), feast.X, want)
		}
		if end := date.X + m.width(date.Text, date.Font, date.Size, 0); end >= feast.X {
			t.Errorf("%s: date ends at %.1f, feast starts at %.1f", date.Text, end, feast.X)
		}
	}
}

func TestMassOnlyOutsideShowsItsHourByTheLabel(t *testing.T) {
	day := headingDay("")
	day.masses[0].intentions = []printedIntention{{content: "+ Anna", outside: true}, {content: "+ Piotr", outside: true}}
	m := fakeMeasurer{}
	runs := layoutDay(day, scaledStyle(pdfStyles[0], m), m).Runs

	label := findRun(t, runs, "POZA PARAFIĄ:")
	if hour := findRun(t, runs, "18:00"); hour.Baseline != label.Baseline {
		t.Errorf("hour at %.1f, label at %.1f, want one line", hour.Baseline, label.Baseline)
	}
	if first := findRun(t, runs, "+ Anna"); first.Baseline != label.Baseline {
		t.Error("the list does not start in the line of the label")
	}
	if first, second := findRun(t, runs, "+ Anna"), findRun(t, runs, "+ Piotr"); first.X != second.X || second.Baseline <= first.Baseline {
		t.Error("the outside intentions are not in one column, each in its own line")
	}
}
