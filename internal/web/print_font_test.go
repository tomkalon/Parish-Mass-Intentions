package web

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"go-parafia/internal/fonts"
	"go-parafia/internal/funeral"
	"go-parafia/internal/intentions"
	"go-parafia/internal/settings"
)

func psalmCatalog(t *testing.T) *fonts.Catalog {
	t.Helper()

	dir := t.TempDir()
	for _, name := range []string{"LiberationSerif-Regular.ttf", "LiberationSerif-Bold.ttf", "LiberationSerif-Italic.ttf"} {
		data, err := os.ReadFile(filepath.Join("fonts", name))
		if err != nil {
			t.Fatal(err)
		}
		data = bytes.ReplaceAll(data, []byte("Serif"), []byte("Psalm"))
		data = bytes.ReplaceAll(data, []byte("\x00S\x00e\x00r\x00i\x00f"), []byte("\x00P\x00s\x00a\x00l\x00m"))
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	return fonts.NewCatalog(dir)
}

func longWeek(t *testing.T) weekView {
	t.Helper()

	start := time.Date(2026, 10, 26, 0, 0, 0, 0, intentions.TimeZone)
	var list []intentions.Intention
	for day := range 7 {
		date := start.AddDate(0, 0, day).Format(intentions.DateLayout)
		list = append(list,
			newIntention(t, 0, date+" 06:30", false, "+ Władysław Kmiecik w 59. rocznicę śmierci, żona Józefa oraz zmarli z rodziny Kmiecików i Dziadowców"),
			newIntention(t, 0, date+" 06:30", false, "O Boże błogosławieństwo dla Anny i Piotra w 25. rocznicę ślubu"),
			newIntention(t, 0, date+" 18:00", true, "+ Czesława Dziadowiec od koleżanek i kolegów z pracy"),
		)
	}
	view := newWeekView(start, list)
	view.ParishName = settings.DefaultParishName
	view.Address = "ul. Kościelna 1, 32-765 Rzezawa"

	return view
}

func checkRunsInside(t *testing.T, name string, pages []pdfPage, left, right, bottom float64, m textMeasurer) {
	t.Helper()

	for p, page := range pages {
		for _, run := range page.Runs {
			end := run.X + m.width(run.Text, run.Font, run.Size, run.Spacing)
			if run.X < left-0.01 || end > right+0.01 {
				t.Errorf("%s page %d: %q spans %.1f–%.1f, outside %.1f–%.1f", name, p+1, run.Text, run.X, end, left, right)
			}
			if run.Baseline > bottom {
				t.Errorf("%s page %d: %q at %.1f, below %.1f", name, p+1, run.Text, run.Baseline, bottom)
			}
		}
	}
}

func largestSize(pages []pdfPage) float64 {
	size := 0.0
	for _, page := range pages {
		for _, run := range page.Runs {
			size = max(size, run.Size)
		}
	}

	return size
}

func TestWeekLayoutGrowsWithTextScale(t *testing.T) {
	view := longWeek(t)

	normal := layoutWeek(view, pdfOptions{}, fakeMeasurer{})
	for _, scale := range []float64{1.1, 1.3, 1.5} {
		m := fakeMeasurer{scale: scale}
		big := layoutWeek(view, pdfOptions{}, m)

		if got, want := largestSize(big), largestSize(normal)*scale; got < want-0.01 || got > want+0.01 {
			t.Errorf("scale %.1f: largest text %.2f pt, want %.2f pt", scale, got, want)
		}
		if len(big) < len(normal) {
			t.Errorf("scale %.1f: %d pages, fewer than %d at normal size", scale, len(big), len(normal))
		}
		checkRunsInside(t, "week", big, marginSide, marginSide+contentWidth, pageHeight-marginBottom, m)
	}
}

func TestWeekLayoutKeepsDayColumnClear(t *testing.T) {
	view := longWeek(t)
	for i := range view.Days {
		view.Days[i].Feast = "wspomnienie św. Szymona i Judy Tadeusza, apostołów"
	}

	for _, scale := range []float64{1, 1.5} {
		m := fakeMeasurer{scale: scale}
		pages := layoutWeek(view, pdfOptions{}, m)

		dayEnd, rightStart := 0.0, pageWidth
		for _, page := range pages {
			for _, run := range page.Runs {
				switch {
				case run.X == marginSide:
					dayEnd = max(dayEnd, run.X+m.width(run.Text, run.Font, run.Size, run.Spacing))
				case run.Font == fontItalic && run.Text != view.ParishName:
					rightStart = min(rightStart, run.X)
				}
			}
		}
		if dayEnd == 0 || rightStart == pageWidth {
			t.Fatalf("scale %.1f: no day column or no feasts found", scale)
		}
		if dayEnd >= rightStart {
			t.Errorf("scale %.1f: day names end at %.1f, feasts start at %.1f", scale, dayEnd, rightStart)
		}
	}
}

func TestDefaultLookColumns(t *testing.T) {
	pdf, err := newPDFDocument(fonts.Faces{})
	if err != nil {
		t.Fatal(err)
	}
	m := &gopdfMeasurer{pdf: pdf}

	style := scaledStyle(pdfStyles[0], m)
	widest := max(m.width("Poniedziałek", fontBold, dayNameSize, 0), m.width("28 października", fontRegular, dayDateSize, 0))
	if style.dayColumn != widest || style.timeColumn != 46*px || style.textSize != pdfStyles[0].textSize {
		t.Errorf("default style = %+v, want the day column as wide as „Poniedziałek” or „28 października” (%.1f) and the time column 46 px", style, widest)
	}
	if m.err != nil {
		t.Fatal(m.err)
	}
}

func TestOtherLayoutsStayOnTheirPagesWhenScaled(t *testing.T) {
	m := fakeMeasurer{scale: 1.5}

	receipt := layoutReceipt(receiptView{
		ParishName: settings.DefaultParishName,
		Address:    "ul. Kościelna 1, 32-765 Rzezawa",
		Lines: []receiptLine{
			{Label: "Msza Święta:", Value: "czwartek, 3 grudnia 2026 r., godz. 18:00"},
			{Label: "Intencja:", Value: strings.Repeat("+ Władysław Kmiecik w rocznicę śmierci i zmarli z rodziny ", 6)},
			{Label: "Ofiara:", Value: "100 zł"},
			{Label: "Przyjęto dnia:", Value: "19 listopada 2026 r."},
		},
	}, m)
	checkRunsInside(t, "receipt", []pdfPage{receipt}, marginSide, marginSide+contentWidth, receiptPageSize.H-8*mm, m)

	var rows []funeralListRow
	for i := range 40 {
		rows = append(rows, funeralListRow{When: "poniedziałek, 7 grudnia 2026, 18:00", Note: "msza gregoriańska", OrderedBy: "rodzina Kowalskich z Rzezawy " + strconv.Itoa(i), Amount: "1 500 zł", Count: 1})
	}
	list := funeralListView{ParishName: settings.DefaultParishName, Name: "Jan Kowalski", Sub: "zm. 1 grudnia 2026", Rows: rows, ShowAmount: true, Pool: 3, Handed: 2, Outside: 4, Dated: 40, Total: 6000000}
	checkRunsInside(t, "funeral list", layoutFuneralList(list, m), marginSide, marginSide+contentWidth, pageHeight-marginBottom, m)

	var registerRows []intentions.Intention
	for i := range 60 {
		intention := registerIntention(t, "2026-12-30 18:00", "+ Władysław Kmiecik w rocznicę śmierci "+strconv.Itoa(i))
		intention.ID, intention.Amount, intention.AcceptedOn = i+1, 150000, "2026-12-01"
		registerRows = append(registerRows, intention)
	}
	register := newRegisterView("grudzień 2026", registerRows, nil)
	register.ParishName = settings.DefaultParishName
	checkRunsInside(t, "register", layoutRegister(register, m), registerSide, registerSide+registerContent, registerHeight-registerBottom, m)

	year := splitWeeks(2025, nil)
	for i := range year {
		year[i].ParishName = settings.DefaultParishName
	}
	checkRunsInside(t, "empty year", layoutYear(2025, year, pdfOptions{}, m), marginSide, marginSide+contentWidth, pageHeight, m)
}

func TestReceiptShrinksBackToFitItsPage(t *testing.T) {
	view := receiptView{Lines: []receiptLine{{Label: "Intencja:", Value: strings.Repeat("bardzo długa intencja ", 40)}}}

	page := layoutReceipt(view, fakeMeasurer{scale: 1.5})
	_, unfitted := layoutReceiptAt(view, 1.5, fakeMeasurer{})
	bottom := unfitted.bottom
	if bottom <= receiptPageSize.H-8*mm {
		t.Fatal("the test receipt fits at 150 %, cannot test shrinking")
	}
	for _, run := range page.Runs {
		if run.Baseline > receiptPageSize.H-8*mm {
			t.Errorf("%q at %.1f, below the A5 page", run.Text, run.Baseline)
		}
	}
}

func TestCenteredTextShrinksToItsWidth(t *testing.T) {
	m := fakeMeasurer{}
	text := strings.Repeat("Parafia ", 30)

	run := centered(text, fontItalic, 20, 2, 10, m)
	if end := run.X + m.width(run.Text, run.Font, run.Size, run.Spacing); run.X < marginSide-0.01 || end > marginSide+contentWidth+0.01 {
		t.Errorf("run spans %.1f–%.1f, want inside the margins", run.X, end)
	}
	if run.Size >= 20 || run.Spacing >= 2 {
		t.Errorf("size %.2f, spacing %.2f, want both smaller", run.Size, run.Spacing)
	}
}

func TestWritePDFWithSystemFontAndScale(t *testing.T) {
	family, ok := psalmCatalog(t).Find("Liberation Psalm")
	if !ok {
		t.Fatal("Liberation Psalm not found in the test catalog")
	}
	faces, err := family.Load()
	if err != nil {
		t.Fatal(err)
	}

	var normal, big bytes.Buffer
	if err := writeWeekPDF(&normal, longWeek(t), pdfOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := writeWeekPDF(&big, longWeek(t), pdfOptions{look: pdfLook{faces: faces, scale: 1.5}}); err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(big.Bytes(), []byte("%PDF-")) {
		t.Fatal("not a PDF")
	}
	if got, was := pdfPageCount(big.Bytes()), pdfPageCount(normal.Bytes()); got <= was || was == 0 {
		t.Errorf("pages at 150 %% = %d, at 100 %% = %d; want more pages for bigger text", got, was)
	}
}

func pdfPageCount(pdf []byte) int {
	return bytes.Count(pdf, []byte("/Type /Page")) - bytes.Count(pdf, []byte("/Type /Pages"))
}

func TestWritePDFFallsBackFromABrokenFont(t *testing.T) {
	broken := fonts.Faces{Regular: []byte("not a font"), Bold: []byte("x"), Italic: []byte("y")}

	var buf bytes.Buffer
	if err := writeWeekPDF(&buf, longWeek(t), pdfOptions{look: pdfLook{faces: broken}}); err != nil {
		t.Fatalf("writeWeekPDF: %v", err)
	}
	if !bytes.HasPrefix(buf.Bytes(), []byte("%PDF-")) {
		t.Fatal("not a PDF")
	}
}

func getPrintPage(t *testing.T, h *handler, target string) string {
	t.Helper()

	rec := httptest.NewRecorder()
	h.printPreview(rec, httptest.NewRequest(http.MethodGet, target, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s: status %d", target, rec.Code)
	}

	return rec.Body.String()
}

func TestPrintPageShowsFontBar(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 12, 15, 10, 0, 0, 0, intentions.TimeZone))
	h.fonts = psalmCatalog(t)

	body := getPrintPage(t, h, "/print?week=2026-12-21&hidden=1")
	checkBody(t, body,
		`<form class="print-fontbar" method="post" action="/print/font" aria-label="Czcionka wydruku">`,
		`<input type="hidden" name="back" value="/print?week=2026-12-21&amp;hidden=1">`,
		`<option value="" selected>Liberation Serif (domyślna)</option>`,
		`<option value="Liberation Psalm" style="font-family: &#34;Liberation Psalm&#34;, serif">Liberation Psalm</option>`,
		`<option value="100" selected>100%</option>`,
		`<option value="150">150%</option>`,
	)
	if strings.Contains(body, "print-font-problem") {
		t.Error("default look shows a problem")
	}
	if strings.Contains(body, `name="reset"`) {
		t.Error("default look shows the reset button")
	}
}

func TestSavePrintFontRemembersAndResets(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 12, 15, 10, 0, 0, 0, intentions.TimeZone))
	h.fonts = psalmCatalog(t)

	rec := postForm(t, h.savePrintFont, "/print/font", url.Values{"font": {"Liberation Psalm"}, "scale": {"130"}, "back": {"/print?week=2026-12-21"}})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/print?week=2026-12-21" {
		t.Fatalf("save: status %d, Location %q", rec.Code, rec.Header().Get("Location"))
	}
	setting, err := settings.Load(h.db)
	if err != nil {
		t.Fatal(err)
	}
	if setting.PrintFont != "Liberation Psalm" || setting.PrintPercent() != 130 {
		t.Fatalf("saved %q %d%%, want Liberation Psalm 130%%", setting.PrintFont, setting.PrintPercent())
	}
	look, problem := h.printLook(setting)
	if look.faces.Regular == nil || look.scale != 1.3 || problem != "" {
		t.Fatalf("look = scale %.2f, own faces %v, problem %q", look.scale, look.faces.Regular != nil, problem)
	}

	body := getPrintPage(t, h, "/print?week=2026-12-21")
	checkBody(t, body,
		`<option value="">Liberation Serif (domyślna)</option>`,
		`<option value="Liberation Psalm" style="font-family: &#34;Liberation Psalm&#34;, serif" selected>Liberation Psalm</option>`,
		`<option value="130" selected>130%</option>`,
		`<button class="print-reset" type="submit" name="reset" value="1" title="Wróć do czcionki Liberation Serif i wielkości 100%">`,
	)

	pdf := getPDF(t, h, "/pdf?week=2026-12-21")
	if pdf.Code != http.StatusOK || pdf.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("pdf: status %d, Cache-Control %q", pdf.Code, pdf.Header().Get("Cache-Control"))
	}

	rec = postForm(t, h.savePrintFont, "/print/font", url.Values{"font": {"Liberation Psalm"}, "scale": {"130"}, "reset": {"1"}, "back": {"/register?tab=month"}})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/register?tab=month" {
		t.Fatalf("reset: status %d, Location %q", rec.Code, rec.Header().Get("Location"))
	}
	setting, err = settings.Load(h.db)
	if err != nil {
		t.Fatal(err)
	}
	if setting.PrintFont != "" || setting.PrintPercent() != 100 {
		t.Fatalf("after reset %q %d%%, want default", setting.PrintFont, setting.PrintPercent())
	}
}

func TestSavePrintFontRejectsUnknownFonts(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 12, 15, 10, 0, 0, 0, intentions.TimeZone))
	h.fonts = psalmCatalog(t)

	rec := postForm(t, h.savePrintFont, "/print/font", url.Values{"font": {"Comic Sans MS"}, "scale": {"120"}, "back": {"/print"}})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status %d, want 400", rec.Code)
	}
	if setting, _ := settings.Load(h.db); setting.PrintScale != 0 {
		t.Errorf("rejected request saved scale %d", setting.PrintScale)
	}
}

func TestMissingFontFallsBackAndCanKeepItsName(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 12, 15, 10, 0, 0, 0, intentions.TimeZone))
	h.fonts = psalmCatalog(t)
	if err := settings.SavePrintLook(h.db, "Georgia", 120); err != nil {
		t.Fatal(err)
	}

	body := getPrintPage(t, h, "/print?week=2026-12-21")
	checkBody(t, body,
		`<option value="Georgia" selected>Georgia – brak na tym komputerze</option>`,
		`<span class="print-font-problem" role="status">Czcionki „Georgia” nie ma na tym komputerze – wydruk używa domyślnej.</span>`,
	)
	if pdf := getPDF(t, h, "/pdf?week=2026-12-21"); pdf.Code != http.StatusOK {
		t.Fatalf("pdf status %d", pdf.Code)
	}

	rec := postForm(t, h.savePrintFont, "/print/font", url.Values{"font": {"Georgia"}, "scale": {"140"}, "back": {"/print"}})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("keeping the missing font: status %d", rec.Code)
	}
	if setting, _ := settings.Load(h.db); setting.PrintFont != "Georgia" || setting.PrintPercent() != 140 {
		t.Errorf("saved %q %d%%, want Georgia 140%%", setting.PrintFont, setting.PrintPercent())
	}
}

func TestBrokenFontFileShowsProblem(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 12, 15, 10, 0, 0, 0, intentions.TimeZone))
	h.fonts = psalmCatalog(t)
	family, _ := h.fonts.Find("Liberation Psalm")
	if err := settings.SavePrintLook(h.db, family.Name, 100); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(family.Bold); err != nil {
		t.Fatal(err)
	}

	setting, _ := settings.Load(h.db)
	look, problem := h.printLook(setting)
	if look.faces.Regular != nil || !strings.Contains(problem, "nie da się użyć") {
		t.Fatalf("look with own faces %v, problem %q", look.faces.Regular != nil, problem)
	}
}

func TestLocalTarget(t *testing.T) {
	tests := map[string]string{
		"/print?week=2026-12-21&hidden=1": "/print?week=2026-12-21&hidden=1",
		"/funerals/3/print?set=1":         "/funerals/3/print?set=1",
		"":                                "/",
		"print":                           "/",
		"//evil.example/print":            "/",
		`/\evil.example`:                  "/",
		"https://evil.example/print":      "/",
		"javascript:alert(1)":             "/",
	}
	for back, want := range tests {
		if got := localTarget(back); got != want {
			t.Errorf("localTarget(%q) = %q, want %q", back, got, want)
		}
	}
}

func TestFontStyleOnlyForPlainNames(t *testing.T) {
	if got := fontStyle("Segoe UI"); got != `font-family: "Segoe UI", serif` {
		t.Errorf("fontStyle(Segoe UI) = %q", got)
	}
	for _, name := range []string{`Evil"; color: red`, "a;b", "x</style>"} {
		if got := fontStyle(name); got != "" {
			t.Errorf("fontStyle(%q) = %q, want none", name, got)
		}
	}
}

func TestEveryPrintPreviewHasFontBar(t *testing.T) {
	h := newTestHandler(t, time.Now())
	intention := newIntention(t, 0, "2026-12-03 18:00", false, "+ Jan Kowalski")
	if err := h.db.Create(&intention).Error; err != nil {
		t.Fatal(err)
	}
	d := funeral.Deceased{Name: "Jan Kowalski"}
	if err := funeral.Create(h.db, &d, time.Now()); err != nil {
		t.Fatal(err)
	}
	year := strconv.Itoa(time.Now().Year() - 1)

	for _, target := range []string{
		"/print?week=2026-11-30",
		"/print?week=2026-11-30&day=2026-12-03",
		receiptURL(intention.ID),
		"/register?tab=month&month=2026-12",
		"/print/year?year=" + year,
		"/funerals/" + strconv.Itoa(d.ID) + "/print?week=2026-12-07",
	} {
		rec := serveRouter(t, h.db, http.MethodGet, target, nil)
		if rec.Code != http.StatusOK {
			t.Errorf("GET %s: status %d", target, rec.Code)
			continue
		}
		body := rec.Body.String()
		if !strings.Contains(body, `action="/print/font"`) || !strings.Contains(body, `name="back" value="`+strings.ReplaceAll(target, "&", "&amp;")+`"`) {
			t.Errorf("GET %s: no font bar returning to the page", target)
		}
	}
}

func TestEveryPDFWorksWithBigText(t *testing.T) {
	h := newTestHandler(t, time.Now())
	intention := newIntention(t, 0, "2026-12-03 18:00", false, "+ Jan Kowalski")
	if err := h.db.Create(&intention).Error; err != nil {
		t.Fatal(err)
	}
	d := funeral.Deceased{Name: "Jan Kowalski"}
	if err := funeral.Create(h.db, &d, time.Now()); err != nil {
		t.Fatal(err)
	}
	year := strconv.Itoa(time.Now().Year() - 1)
	targets := []string{
		"/pdf?week=2026-11-30",
		receiptURL(intention.ID) + ".pdf",
		"/register.pdf?tab=month&month=2026-12",
		"/pdf/year?year=" + year,
		"/funerals/" + strconv.Itoa(d.ID) + "/list.pdf",
	}

	if err := settings.SavePrintLook(h.db, "", 150); err != nil {
		t.Fatal(err)
	}
	for _, target := range targets {
		rec := serveRouter(t, h.db, http.MethodGet, target, nil)
		if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("GET %s: status %d, Cache-Control %q", target, rec.Code, rec.Header().Get("Cache-Control"))
		}
		if !bytes.HasPrefix(rec.Body.Bytes(), []byte("%PDF-")) {
			t.Errorf("GET %s: not a PDF", target)
		}
	}
}

func TestBuiltinFontIsListedOnce(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 12, 15, 10, 0, 0, 0, intentions.TimeZone))
	h.fonts = fonts.NewCatalog("fonts")
	if _, ok := h.fonts.Find(builtinFontName); !ok {
		t.Fatal("the bundled font folder has no Liberation Serif")
	}

	rec := postForm(t, h.savePrintFont, "/print/font", url.Values{"font": {builtinFontName}, "scale": {"100"}, "back": {"/print"}})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status %d", rec.Code)
	}
	if setting, _ := settings.Load(h.db); setting.PrintFont != "" {
		t.Errorf("saved %q, want the built-in font stored as empty", setting.PrintFont)
	}
	if n := strings.Count(getPrintPage(t, h, "/print?week=2026-12-21"), ">Liberation Serif"); n != 1 {
		t.Errorf("Liberation Serif listed %d times, want once", n)
	}
}
