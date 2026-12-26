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
	if got := numbers(pdfOptions{look: pdfLook{single: true}}); !slices.Equal(got, []int{1, 1, 1}) {
		t.Errorf("numbers = %v, want 1 everywhere", got)
	}
}

func TestSingleNumberChoiceIsRemembered(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 12, 15, 10, 0, 0, 0, intentions.TimeZone))
	h.fonts = psalmCatalog(t)
	seedPaid(t, h.db, "2025-05-06 18:00", false, "+ Jan", 0)
	seedPaid(t, h.db, "2026-12-21 18:00", false, "+ Jan", 0)
	checked := `id="p-single" name="single" value="1" checked`

	printed := func(target string) bool {
		t.Helper()
		rec := serveRouter(t, h.db, http.MethodGet, target, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status %d", target, rec.Code)
		}

		return slices.ContainsFunc(readDOCX(t, rec.Body.Bytes()).paragraphs, func(p string) bool {
			return strings.Contains(p, "1.\t+ Jan")
		})
	}

	steps := []struct {
		name   string
		single []string
		want   bool
	}{
		{"nothing chosen yet", nil, false},
		{"checked", []string{"0", "1"}, true},
		{"form without the field keeps the choice", nil, true},
		{"unchecked", []string{"0"}, false},
	}
	for _, step := range steps {
		form := url.Values{"font": {""}, "scale": {"100"}, "back": {"/print"}}
		if step.single != nil {
			form["single"] = step.single
		}
		if rec := postForm(t, h.savePrintFont, "/print/font", form); rec.Code != http.StatusSeeOther {
			t.Fatalf("%s: status %d", step.name, rec.Code)
		}

		for _, page := range []string{"/print?week=2026-12-21", "/print?week=2026-12-28", "/print?week=2026-12-21&day=2026-12-21", "/print/year?year=2025"} {
			body := serveRouter(t, h.db, http.MethodGet, page, nil).Body.String()
			checkBody(t, body, `id="p-single"`)
			if got := strings.Contains(body, checked); got != step.want {
				t.Errorf("%s: %s checked = %v, want %v", step.name, page, got, step.want)
			}
		}
		for _, file := range []string{"/print.docx?week=2026-12-21", "/print.docx?week=2026-12-21&day=2026-12-21", "/print/year.docx?year=2025"} {
			if got := printed(file); got != step.want {
				t.Errorf("%s: %s numbered = %v, want %v", step.name, file, got, step.want)
			}
		}
	}

	if body := serveRouter(t, h.db, http.MethodGet, "/register?week=2026-12-21", nil).Body.String(); strings.Contains(body, `name="single"`) {
		t.Error("the register offers numbering, which it does not use")
	}
}
