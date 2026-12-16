package web

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"go-parafia/internal/calendar"
	"go-parafia/internal/docx"
	"go-parafia/internal/funeral"
	"go-parafia/internal/intentions"
)

type docxContent struct {
	parts      map[string]string
	paragraphs []string
	tables     int
}

func readDOCX(t *testing.T, data []byte) docxContent {
	t.Helper()

	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("not a docx: %v", err)
	}
	content := docxContent{parts: make(map[string]string)}
	for _, f := range z.File {
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		part, err := io.ReadAll(r)
		if err != nil {
			t.Fatalf("reading %s: %v", f.Name, err)
		}
		content.parts[f.Name] = string(part)
	}

	document, ok := content.parts["word/document.xml"]
	if !ok {
		t.Fatal("docx has no word/document.xml")
	}
	decoder := xml.NewDecoder(strings.NewReader(document))
	var stack []string
	var text strings.Builder
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("document.xml: %v", err)
		}
		switch el := token.(type) {
		case xml.StartElement:
			switch {
			case el.Name.Local == "p":
				text.Reset()
			case el.Name.Local == "tbl":
				content.tables++
			case el.Name.Local == "tab" && len(stack) > 0 && stack[len(stack)-1] == "r":
				text.WriteString("\t")
			}
			stack = append(stack, el.Name.Local)
		case xml.EndElement:
			stack = stack[:len(stack)-1]
			if el.Name.Local == "p" {
				content.paragraphs = append(content.paragraphs, text.String())
			}
		case xml.CharData:
			if len(stack) > 0 && stack[len(stack)-1] == "t" {
				text.Write(el)
			}
		}
	}

	return content
}

func (c docxContent) has(t *testing.T, paragraphs ...string) {
	t.Helper()

	for _, want := range paragraphs {
		if !slices.Contains(c.paragraphs, want) {
			t.Errorf("no paragraph %q in %q", want, c.paragraphs)
		}
	}
}

func (c docxContent) lacks(t *testing.T, texts ...string) {
	t.Helper()

	all := strings.Join(c.paragraphs, "\n")
	for _, text := range texts {
		if strings.Contains(all, text) {
			t.Errorf("docx contains %q", text)
		}
	}
}

func printRouter(h *handler) *chi.Mux {
	router := chi.NewRouter()
	for pattern, fn := range map[string]http.HandlerFunc{
		"/print.docx":                   h.weekDOCX,
		"/print/year.docx":              h.yearDOCX,
		"/funerals/{id}/list.docx":      h.funeralDOCX,
		"/intentions/{id}/receipt.docx": h.receiptDOCX,
		"/register.docx":                h.registerDOCX,
		"/print":                        h.printPreview,
		"/print/year":                   h.yearPrintPage,
		"/funerals/{id}/print":          h.funeralPrintPage,
		"/intentions/{id}/receipt":      h.receiptPage,
		"/register":                     h.registerPage,
	} {
		router.Get(pattern, fn)
		router.Post(pattern, fn)
	}

	return router
}

func getDOCX(t *testing.T, h *handler, target, filename string) docxContent {
	t.Helper()

	rec := httptest.NewRecorder()
	printRouter(h).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s: %d %s", target, rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Content-Type"); got != docx.ContentType {
		t.Errorf("Content-Type = %q", got)
	}
	if got, want := rec.Header().Get("Content-Disposition"), `attachment; filename="`+filename+`"`; got != want {
		t.Errorf("Content-Disposition = %q, want %q", got, want)
	}

	return readDOCX(t, rec.Body.Bytes())
}

func TestWeekDOCX(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))
	seedIntention(t, h.db, "2026-11-02 18:00", false, "+ Jan Kowalski")
	seedIntention(t, h.db, "2026-11-02 18:00", false, "+ Anna Nowak")
	seedIntention(t, h.db, "2026-11-02 18:00", true, "+ Tadeusz Wójcik")
	seedIntention(t, h.db, "2026-11-08 10:00", false, "Za parafian")
	hidden := newIntention(t, 0, "2026-11-04 07:00", false, "Ukryta intencja")
	hidden.IsHidden = true
	h.db.Create(&hidden)
	h.db.Create(&calendar.Day{Date: "2026-11-04", Feast: "wspomnienie św. Karola Boromeusza"})

	week := getDOCX(t, h, "/print.docx?week=2026-11-02", "intencje-2026-11-02.docx")
	week.has(t,
		"INTENCJE MSZY ŚWIĘTYCH",
		"2 – 8 listopada 2026",
		"Poniedziałek", "2 listopada",
		"\t18:00\t1.\t+ Jan Kowalski",
		"\t\t2.\t+ Anna Nowak",
		"\t\t\tpoza parafią · + Tadeusz Wójcik",
		"wspomnienie św. Karola Boromeusza",
		"— brak intencji —",
		"Niedziela", "\t10:00\tZa parafian",
	)
	week.lacks(t, "Ukryta intencja")
	if week.tables != 7 {
		t.Errorf("tables = %d, want one per day", week.tables)
	}
	document := week.parts["word/document.xml"]
	if !strings.Contains(document, `<w:smallCaps/><w:spacing w:val="13"/><w:sz w:val="21"/><w:szCs w:val="21"/></w:rPr><w:t xml:space="preserve">Niedziela</w:t>`) {
		t.Error("Sunday is not in small capitals like on the PDF")
	}
	if strings.Count(document, `<w:bottom w:val="single" w:sz="5"`) != 12 {
		t.Errorf("day lines = %d, want 6 days × 2 cells (no line under Sunday)", strings.Count(document, `<w:bottom w:val="single" w:sz="5"`))
	}
	if !strings.Contains(week.parts["word/styles.xml"], `w:ascii="Liberation Serif"`) || !strings.Contains(week.parts["word/fontTable.xml"], `<w:altName w:val="Times New Roman"/>`) {
		t.Error("built-in print font is not Liberation Serif with Times New Roman as fallback")
	}

	view, opts := newWeekView(time.Date(2026, 11, 2, 0, 0, 0, 0, intentions.TimeZone), nil), pdfOptions{}
	m, _, err := newDocxMeasurer(opts.look)
	if err != nil {
		t.Fatal(err)
	}
	days, _ := weekDays(view, opts)
	style := pickStyle(layoutHeader(view, m), days, m)
	if size := `<w:sz w:val="` + strconv.Itoa(int(style.textSize*2)) + `"/>`; !strings.Contains(document, size) {
		t.Errorf("intentions are not printed at the PDF size %.2f pt (%s)", style.textSize, size)
	}

	withHidden := getDOCX(t, h, "/print.docx?week=2026-11-02&hidden=1", "intencje-2026-11-02.docx")
	withHidden.has(t, "\t7:00\tUkryta intencja")

	day := getDOCX(t, h, "/print.docx?week=2026-11-02&day=2026-11-08", "intencje-2026-11-08.docx")
	day.has(t, "8 listopada 2026", "\t10:00\tZa parafian")
	day.lacks(t, "+ Jan Kowalski")
	if day.tables != 1 || strings.Contains(day.parts["word/document.xml"], `<w:tcBorders>`) {
		t.Errorf("day print: %d tables, want one without a line under it", day.tables)
	}

	blanks := getDOCX(t, h, "/print.docx?week=2026-11-02&set=1&blanks=1&lines=2", "intencje-2026-11-02-do-wpisania.docx")
	if got := strings.Count(blanks.parts["word/document.xml"], `w:leader="dot"`); got < 12 {
		t.Errorf("dotted lines to write on = %d, want at least two for every empty day", got)
	}

	if rec := serveRouter(t, h.db, http.MethodGet, "/print.docx?week=2026-13-01", nil); rec.Code != http.StatusBadRequest {
		t.Errorf("bad week: %d", rec.Code)
	}
}

func TestYearDOCX(t *testing.T) {
	h := newTestHandler(t, yearNow)
	seedIntention(t, h.db, "2025-01-01 10:00", false, "Na nowy rok")
	seedIntention(t, h.db, "2025-06-10 18:00", false, "+ Jan Kowalski")

	year := getDOCX(t, h, "/print/year.docx?year=2025", "intencje-2025.docx")
	year.has(t, "1 – 5 stycznia 2025", "9 – 15 czerwca 2025", "\t10:00\tNa nowy rok", "\t18:00\t+ Jan Kowalski")
	document := year.parts["word/document.xml"]
	if got := strings.Count(document, "<w:pageBreakBefore/>"); got != 1 {
		t.Errorf("page breaks = %d, want the second week on a new page", got)
	}
	if !strings.Contains(year.parts["word/footer1.xml"], "Intencje mszy świętych – rok 2025 · str. ") {
		t.Errorf("footer = %s", year.parts["word/footer1.xml"])
	}

	empty := getDOCX(t, h, "/print/year.docx?year=2024", "intencje-2024.docx")
	empty.has(t, "Brak intencji w roku 2024.")

	if rec := httptest.NewRecorder(); true {
		printRouter(h).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/print/year.docx?year=2026", nil))
		if rec.Code != http.StatusBadRequest {
			t.Errorf("current year: %d, want 400", rec.Code)
		}
	}
}

func TestFuneralDOCX(t *testing.T) {
	h := newTestHandler(t, funeralNow)
	jan := seedDeceased(t, h, "Jan Kowalski", "2026-11-28", "lat 84", funeralNow)
	o := seedPool(t, h, jan, funeral.Order{OrderedBy: "od rodziny", Amount: 100000}, funeral.Order{OrderedBy: "od sąsiadów", Amount: 50000}, funeral.Order{OrderedBy: "od wnuków"})
	seedFuneralMass(t, h, jan, "2026-12-01 18:00", "od rodziny Bielów", 10000)
	seedPlaceholder(t, h.db, "2026-12-08 18:00")
	if rec := postStart(t, h, jan, startForm("2026-12-08", "18:00", false, o[0], o[1])); rec.Code != http.StatusSeeOther {
		t.Fatalf("start: %d", rec.Code)
	}
	id := strconv.Itoa(jan.ID)

	list := getDOCX(t, h, "/funerals/"+id+"/list.docx?set=1&greg=1&pool=1&amount=1", "msze-za-jan-kowalski.docx")
	list.has(t,
		"MSZE ŚWIĘTE ZAMÓWIONE ZA ZMARŁEGO", "+ Jan Kowalski", "zm. 28 listopada 2026 r. · lat 84",
		"Lp.", "Termin", "Od kogo", "Ofiara",
		"1.", "wt. 1.12.2026, 18:00", "od rodziny Bielów", "100"+nbsp+"zł",
		"2.", "Greg.", "8.12.2026 · 1 z 30", "od rodziny", "1"+nbsp+"000"+nbsp+"zł",
		"3.", "od sąsiadów", "500"+nbsp+"zł",
		"4.", "termin do ustalenia", "od wnuków", "—",
		"Razem: 3 Msze (2 z terminem; 1 bez terminu) · ofiary: 1"+nbsp+"600"+nbsp+"zł.",
	)
	document := list.parts["word/document.xml"]
	if !strings.Contains(document, `<w:tblHeader/>`) {
		t.Error("the column titles are not repeated on every page")
	}
	if _, ok := list.parts["word/footer1.xml"]; ok {
		t.Error("a one-page list has page numbers (the PDF has none)")
	}
	if !strings.Contains(list.parts["word/header1.xml"], "Msze święte za + Jan Kowalski – ciąg dalszy") || !strings.Contains(document, "<w:titlePg/>") {
		t.Error("no running title on the next pages")
	}

	joined := getDOCX(t, h, "/funerals/"+id+"/list.docx?set=1", "msze-za-jan-kowalski.docx")
	joined.has(t, "Msze gregoriańskie", "od rodziny, od sąsiadów")
	joined.lacks(t, "Ofiara", "termin do ustalenia")

	if rec := serveRouter(t, h.db, http.MethodGet, "/funerals/99/list.docx", nil); rec.Code != http.StatusNotFound {
		t.Errorf("missing deceased: %d", rec.Code)
	}
}

func TestRegisterAndReceiptDOCX(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 11, 20, 10, 0, 0, 0, intentions.TimeZone))
	seedPaymentsWeek(t, h.db)
	var jan intentions.Intention
	h.db.Where("content = ?", "+ Jan Kowalski").First(&jan)
	h.db.Model(&jan).Update("accepted_on", "2026-11-02")

	register := getDOCX(t, h, "/register.docx?week=2026-11-09&tab=week", "ksiega-intencji-2026-11-09.docx")
	register.has(t, "KSIĘGA INTENCJI MSZALNYCH", "9 – 15 listopada 2026",
		"Lp.", "Przyjęto", "Msza", "Intencja", "Ofiara", "Podpis celebransa",
		"2.11.2026", "Pn 9.11.2026, 18:00", "+ Jan Kowalski", "150"+nbsp+"zł",
		"poza parafią · + Anna Nowak",
	)
	if !strings.Contains(register.parts["word/document.xml"], `w:orient="landscape"`) || !strings.Contains(register.parts["word/footer1.xml"], "NUMPAGES") {
		t.Error("register is not landscape with page numbers")
	}

	receipt := getDOCX(t, h, receiptURL(jan.ID)+".docx", "potwierdzenie-intencji-2026-11-09.docx")
	receipt.has(t, "POTWIERDZENIE PRZYJĘCIA INTENCJI MSZALNEJ", "Msza Święta:", "poniedziałek, 9 listopada 2026 r., godz. 18:00", "Intencja:", "+ Jan Kowalski", "Ofiara:", "150"+nbsp+"zł", "Przyjęto dnia:", "2 listopada 2026 r.")
	document := receipt.parts["word/document.xml"]
	if !strings.Contains(document, `<w:pgSz w:w="11900" w:h="8400" w:orient="landscape"/>`) {
		t.Errorf("receipt is not A5 landscape: %s", document[strings.Index(document, "<w:pgSz"):][:80])
	}
	if !strings.Contains(receipt.parts["word/footer1.xml"], "pieczęć i podpis") || !strings.Contains(receipt.parts["word/footer1.xml"], `w:val="dotted"`) {
		t.Error("the signature line is not at the bottom of the page")
	}

	noAmount := getDOCX(t, h, receiptURL(jan.ID)+".docx?set=1", "potwierdzenie-intencji-2026-11-09.docx")
	noAmount.lacks(t, "Ofiara:")
}

func TestDOCXRoutesAreRegistered(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))
	jan := seedDeceased(t, h, "Jan Kowalski", "2026-09-28", "", funeralNow)
	seedIntention(t, h.db, "2026-11-02 18:00", false, "+ Jan Kowalski")

	for _, target := range []string{
		"/print.docx?week=2026-11-02",
		"/print/year.docx?year=2025",
		"/funerals/" + strconv.Itoa(jan.ID) + "/list.docx",
		"/intentions/1/receipt.docx",
		"/register.docx?week=2026-11-02&tab=week",
	} {
		for _, method := range []string{http.MethodGet, http.MethodPost} {
			rec := serveRouter(t, h.db, method, target, url.Values{"back": {"/"}})
			if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != docx.ContentType {
				t.Errorf("%s %s: %d %q", method, target, rec.Code, rec.Header().Get("Content-Type"))
			}
		}
	}
}

func TestPreviewPagesOfferDOCX(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 11, 20, 10, 0, 0, 0, intentions.TimeZone))
	seedPaymentsWeek(t, h.db)
	jan := seedDeceased(t, h, "Jan Kowalski", "2026-09-28", "", funeralNow)

	for page, action := range map[string]string{
		"/print?week=2026-11-09&day=2026-11-10":             `/print.docx?week=2026-11-09&amp;day=2026-11-10`,
		"/print/year?year=2025&week=2026-11-09":             `/print/year.docx?year=2025`,
		"/funerals/" + strconv.Itoa(jan.ID) + "/print":      `/funerals/` + strconv.Itoa(jan.ID) + `/list.docx?greg=1&amp;handed=1&amp;pool=1&amp;set=1`,
		"/intentions/1/receipt":                             `/intentions/1/receipt.docx?amount=1&amp;set=1`,
		"/register?week=2026-11-09&tab=month&month=2026-11": `/register.docx?`,
	} {
		rec := httptest.NewRecorder()
		printRouter(h).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, page, nil))
		body := rec.Body.String()
		if rec.Code != http.StatusOK {
			t.Errorf("%s: %d", page, rec.Code)
			continue
		}
		if !strings.Contains(body, `<form class="print-save" method="post" action="`+action) || !strings.Contains(body, `>Zapisz do DOCX</button>`) {
			t.Errorf("%s has no DOCX button posting to %s", page, action)
		}
		if !strings.Contains(body, `<input type="hidden" name="back" value="`+strings.ReplaceAll(page, "&", "&amp;")+`">`) {
			t.Errorf("%s: the DOCX button does not come back to the page", page)
		}
	}
}

func TestSaveDOCXWithTheDialog(t *testing.T) {
	back := "/print?week=2026-11-02&hidden=1"
	post := func(t *testing.T, h *handler, form url.Values) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/print.docx?week=2026-11-02&hidden=1", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rec := httptest.NewRecorder()
		printRouter(h).ServeHTTP(rec, req)
		return rec
	}
	setup := func(t *testing.T) *handler {
		h := newTestHandler(t, time.Date(2026, 10, 29, 10, 0, 0, 0, intentions.TimeZone))
		seedIntention(t, h.db, "2026-11-02 18:00", false, "+ Jan Kowalski")
		return h
	}

	t.Run("saved", func(t *testing.T) {
		h := setup(t)
		path := filepath.Join(t.TempDir(), "tydzien")
		var offered string
		h.saveFile = func(name string) (string, error) {
			offered = name
			return path, nil
		}

		rec := post(t, h, url.Values{"back": {back}})
		if rec.Code != http.StatusSeeOther || offered != "intencje-2026-11-02.docx" {
			t.Fatalf("status %d, offered %q", rec.Code, offered)
		}
		if got, want := rec.Header().Get("Location"), "/print?hidden=1&saved="+url.QueryEscape(path+".docx")+"&week=2026-11-02"; got != want {
			t.Errorf("Location = %q, want %q", got, want)
		}
		data, err := os.ReadFile(path + ".docx")
		if err != nil {
			t.Fatalf("saved file: %v", err)
		}
		readDOCX(t, data).has(t, "\t18:00\t+ Jan Kowalski")

		again := httptest.NewRecorder()
		printRouter(h).ServeHTTP(again, httptest.NewRequest(http.MethodGet, rec.Header().Get("Location"), nil))
		checkBody(t, again.Body.String(), `<p class="print-message" role="status">Zapisano plik: `+path+`.docx</p>`, `<input type="hidden" name="back" value="/print?hidden=1&amp;week=2026-11-02">`)
	})

	t.Run("cancelled", func(t *testing.T) {
		h := setup(t)
		h.saveFile = func(string) (string, error) { return "", nil }

		rec := post(t, h, url.Values{"back": {back}})
		if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != back {
			t.Errorf("status %d, Location %q, want back to %q", rec.Code, rec.Header().Get("Location"), back)
		}
	})

	t.Run("dialog error", func(t *testing.T) {
		h := setup(t)
		h.saveFile = func(string) (string, error) { return "", errors.New("window is not ready") }

		if rec := post(t, h, url.Values{"back": {back}}); rec.Code != http.StatusInternalServerError {
			t.Errorf("status = %d, want 500", rec.Code)
		}
	})

	t.Run("only local pages to come back to", func(t *testing.T) {
		for _, target := range []string{"https://example.com/x", "//example.com/x", `/\example.com`, "", "javascript:alert(1)"} {
			if got := localURL(target); got != "/" {
				t.Errorf("localURL(%q) = %q, want /", target, got)
			}
		}
		if got := localURL(back); got != back {
			t.Errorf("localURL(%q) = %q", back, got)
		}
	})
}

func TestWrapKeepsAmountsWithTheirUnit(t *testing.T) {
	measure := func(s string) float64 { return float64(len([]rune(s))) }
	lines := wrapText("ofiary: 1"+nbsp+"500"+nbsp+"zł.", 12, 12, measure)
	if len(lines) != 2 || lines[1] != "1"+nbsp+"500"+nbsp+"zł." {
		t.Errorf("lines = %q, want the amount kept together on the second line", lines)
	}
}
