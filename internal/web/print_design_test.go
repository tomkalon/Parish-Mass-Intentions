package web

import (
	"bytes"
	"math"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"go-parafia/internal/fonts"
	"go-parafia/internal/intentions"
	"go-parafia/internal/settings"
)

var allDesigns = []printDesign{designLines, designBars, designStripes}

func fillsOf(pages []pdfPage) int {
	count := 0
	for _, page := range pages {
		count += len(page.Fills)
	}

	return count
}

func TestDesignsStayOnThePage(t *testing.T) {
	view := longWeek(t)
	for i := range view.Days {
		view.Days[i].Feast = "Świętych Bazylego Wielkiego i Grzegorza z Nazjanzu, biskupów i doktorów Kościoła, wspomnienie"
	}

	for _, design := range allDesigns {
		for _, scale := range []float64{1, 1.5} {
			m := fakeMeasurer{scale: scale}
			pages := layoutWeek(view, pdfOptions{look: pdfLook{design: design}}, m)
			checkRunsInside(t, "week "+string(design), pages, marginSide, marginSide+contentWidth, pageHeight-marginBottom, m)
			for _, page := range pages {
				for _, fill := range page.Fills {
					if fill.X < marginSide || fill.X+fill.Width > marginSide+contentWidth+0.01 || fill.Y+fill.Height > pageHeight-marginBottom+0.01 {
						t.Errorf("%q: background outside the page content: %+v", design, fill)
					}
				}
			}
		}
	}
}

func TestDesignBackgrounds(t *testing.T) {
	view := longWeek(t)
	day := view.Start.AddDate(0, 0, 1)

	tests := []struct {
		design    printDesign
		week, one int
	}{
		{designLines, 0, 0},
		{designBars, 7, 1},
		{designStripes, 3, 0},
	}
	for _, tt := range tests {
		look := pdfLook{design: tt.design}
		if got := fillsOf(layoutWeek(view, pdfOptions{look: look}, fakeMeasurer{})); got < tt.week || (tt.week == 0 && got > 0) {
			t.Errorf("%q: %d backgrounds in a week, want at least %d", tt.design, got, tt.week)
		}
		if got := fillsOf(layoutWeek(view, pdfOptions{look: look, day: day}, fakeMeasurer{})); got != tt.one {
			t.Errorf("%q: %d backgrounds on a one-day print, want %d", tt.design, got, tt.one)
		}
	}
}

func TestStripesShadeEveryOtherDay(t *testing.T) {
	start := time.Date(2026, 11, 2, 0, 0, 0, 0, intentions.TimeZone)
	want := []bool{false, true, false, true, false, true, false}
	for i, day := range printableDays(newWeekView(start, nil), pdfOptions{look: pdfLook{design: designStripes}}) {
		if day.shaded() != want[i] {
			t.Errorf("day %d shaded = %v, want %v", i, day.shaded(), want[i])
		}
	}
}

func TestBarsHeaderPutsTheParishWhereItFits(t *testing.T) {
	view := longWeek(t)
	view.ParishName = "Parafia św. Jana"
	view.Address = "ul. Kościelna 1"

	m := fakeMeasurer{}
	if h := newBarsHeader(view, "2 – 8 listopada 2026", m); h.stacked || len(h.parish) != 2 {
		t.Errorf("short names: stacked %v, %d lines, want beside the title", h.stacked, len(h.parish))
	}

	big := fakeMeasurer{scale: 1.5}
	if h := newBarsHeader(view, "28 grudnia 2026 – 3 stycznia 2027", big); !h.stacked {
		t.Error("no room beside the title, want the parish above it")
	}

	for _, m := range []fakeMeasurer{m, big} {
		block := layoutHeaderRange(view, "28 grudnia 2026 – 3 stycznia 2027", designBars, m)
		for i, a := range block.Runs {
			for _, b := range block.Runs[i+1:] {
				endA, endB := a.X+m.width(a.Text, a.Font, a.Size, a.Spacing), b.X+m.width(b.Text, b.Font, b.Size, b.Spacing)
				if math.Abs(a.Baseline-b.Baseline) < min(a.Size, b.Size)*0.7 && a.X < endB && b.X < endA {
					t.Errorf("scale %.1f: %q overlaps %q", m.textScale(), a.Text, b.Text)
				}
			}
		}
	}
}

func TestEveryDesignMakesPDFAndDOCX(t *testing.T) {
	view := longWeek(t)
	for _, design := range allDesigns {
		opts := pdfOptions{look: pdfLook{faces: fonts.Faces{}, design: design}}

		var pdf bytes.Buffer
		if err := writeWeekPDF(&pdf, view, opts); err != nil || !bytes.HasPrefix(pdf.Bytes(), []byte("%PDF-")) {
			t.Errorf("%q: pdf error %v", design, err)
		}
		if file, err := weekDOCX(view, opts, "test.docx"); err != nil || len(file.data) == 0 {
			t.Errorf("%q: docx error %v", design, err)
		}
	}
}

func TestPrintDesignIsChosenInSettings(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 12, 15, 10, 0, 0, 0, intentions.TimeZone))
	form := url.Values{"parish_name": {"Parafia"}, "print_design": {"stripes"}}

	save := func(want string) {
		t.Helper()
		if rec := postForm(t, h.saveSettings, "/settings", form); rec.Code != http.StatusSeeOther {
			t.Fatalf("status %d", rec.Code)
		}
		setting, err := settings.Load(h.db)
		if err != nil {
			t.Fatal(err)
		}
		if setting.PrintDesign != want || string(h.loadPrintLook().design) != want {
			t.Errorf("saved %q, printed %q, want %q", setting.PrintDesign, h.loadPrintLook().design, want)
		}
	}
	save("stripes")

	page := serveRouter(t, h.db, http.MethodGet, "/settings", nil).Body.String()
	checkBody(t, page, `name="print_design" value="stripes" checked`)
	if strings.Count(page, `name="print_design"`) != 3 {
		t.Errorf("designs to choose = %d, want 3", strings.Count(page, `name="print_design"`))
	}

	form.Del("print_design")
	save("stripes")
	form.Set("print_design", "nieznany")
	save("")
}

func TestBarsHeaderLeavesRoomForTheTitle(t *testing.T) {
	m := fakeMeasurer{}
	view := weekView{ParishName: "Parafia pw. św. Jana Apostoła"}
	for _, rangeText := range []string{"1 maja 2027", "28 grudnia 2026 – 3 stycznia 2027"} {
		h := newBarsHeader(view, rangeText, m)
		title := m.width(printTitle, fontBold, h.titleSize, 0.2*h.titleSize)
		if !h.stacked && contentWidth-h.parishWidth < title {
			t.Errorf("%q: %v left for a title of %v", rangeText, contentWidth-h.parishWidth, title)
		}
	}
}
