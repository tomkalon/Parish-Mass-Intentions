package web

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"go-parafia/internal/intentions"
	"go-parafia/internal/settings"
)

func TestPrintAddressChoiceIsRemembered(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 12, 15, 10, 0, 0, 0, intentions.TimeZone))
	h.fonts = psalmCatalog(t)
	if err := settings.SaveParish(h.db, settings.Setting{ParishName: "Parafia", Address: "Rzezawa 1"}); err != nil {
		t.Fatal(err)
	}

	checkBody(t, getPrintPage(t, h, "/print?week=2026-12-21"),
		`<input type="hidden" name="address" value="0">`,
		`id="p-address" name="address" value="1" checked data-autosubmit>`,
	)

	steps := []struct {
		name    string
		address []string
		want    string
	}{
		{"unchecked", []string{"0"}, ""},
		{"form without the field keeps the choice", nil, ""},
		{"checked", []string{"0", "1"}, "Rzezawa 1"},
	}
	for _, step := range steps {
		form := url.Values{"font": {""}, "scale": {"120"}, "back": {"/print"}}
		if step.address != nil {
			form["address"] = step.address
		}
		if rec := postForm(t, h.savePrintFont, "/print/font", form); rec.Code != http.StatusSeeOther {
			t.Fatalf("%s: status %d", step.name, rec.Code)
		}
		setting, err := settings.Load(h.db)
		if err != nil {
			t.Fatal(err)
		}
		if setting.PrintedAddress() != step.want || setting.Address != "Rzezawa 1" || setting.PrintPercent() != 120 {
			t.Errorf("%s: printed %q, address %q, scale %d", step.name, setting.PrintedAddress(), setting.Address, setting.PrintPercent())
		}

		page := getPrintPage(t, h, "/print?week=2026-12-21")
		if checked := strings.Contains(page, `id="p-address" name="address" value="1" checked`); checked != (step.want != "") {
			t.Errorf("%s: checkbox checked = %v", step.name, checked)
		}

		seedPaid(t, h.db, "2025-05-06 18:00", false, "+ Jan", 0)
		weeks, err := h.yearWeeks(2025)
		if err != nil || len(weeks) == 0 {
			t.Fatalf("yearWeeks: %d weeks, %v", len(weeks), err)
		}
		if weeks[0].Address != step.want {
			t.Errorf("%s: year print address %q, want %q", step.name, weeks[0].Address, step.want)
		}
	}
}

func TestPrintAddressDisabledWithoutAddress(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 12, 15, 10, 0, 0, 0, intentions.TimeZone))
	h.fonts = psalmCatalog(t)

	page := getPrintPage(t, h, "/print?week=2026-12-21")
	checkBody(t, page, `id="p-address" name="address" value="1" disabled data-autosubmit>`)
	if strings.Contains(page, `name="address" value="0"`) {
		t.Error("the form would save the address as hidden although there is none")
	}
}

func TestSingleIntentionNumber(t *testing.T) {
	numbers := func(opts pdfOptions) []int {
		var got []int
		for _, day := range printableDays(blankTestWeek(t), opts) {
			for _, mass := range day.masses {
				for _, intention := range mass.intentions {
					got = append(got, intention.number)
				}
			}
		}
		return got
	}

	if got := numbers(pdfOptions{}); !slices.Equal(got, []int{0, 0, 0}) {
		t.Errorf("default numbers = %v, want none", got)
	}
	if got := numbers(pdfOptions{single: true}); !slices.Equal(got, []int{1, 1, 1}) {
		t.Errorf("numbers = %v, want 1 everywhere", got)
	}
}

func TestSingleNumberChoiceIsNotRemembered(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 12, 15, 10, 0, 0, 0, intentions.TimeZone))

	checked := `id="p-single" name="single" value="1" checked`
	page := getPrintPage(t, h, "/print?week=2026-12-21&single=1")
	checkBody(t, page, checked, `/pdf?week=2026-12-21&amp;single=1`, `/print.docx?week=2026-12-21&amp;single=1`)
	if strings.Contains(getPrintPage(t, h, "/print?week=2026-12-21"), checked) {
		t.Error("the choice was remembered")
	}
}
