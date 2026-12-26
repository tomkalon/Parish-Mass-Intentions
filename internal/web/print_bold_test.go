package web

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"go-parafia/internal/draft"
	"go-parafia/internal/funeral"
	"go-parafia/internal/intentions"
	"go-parafia/internal/settings"
)

func boldOf(content string) string {
	var bold []string
	for _, part := range boldParts(content) {
		if part.bold {
			bold = append(bold, part.text)
		}
	}

	return strings.Join(bold, " ")
}

func plainOf(content string) string {
	var b strings.Builder
	for _, part := range boldParts(content) {
		b.WriteString(part.text)
	}

	return b.String()
}

func TestBoldContent(t *testing.T) {
	names := map[int]string{4: "Jan Kowalski"}
	manual := func(content, ranges string) []bool { return intentions.ParseBold(content, ranges) }
	tests := []struct {
		name      string
		intention intentionView
		names     map[int]string
		want      string
		plain     string
	}{
		{"funeral, switched on", intentionView{Content: "+ Jan Kowalski", DeceasedID: 4, IsDeceased: true, OrderedBy: "od Jana"}, names, "Jan", "+ Jan Kowalski – od Jana"},
		{"funeral, switched off", intentionView{Content: "+ Jan Kowalski", DeceasedID: 4, IsDeceased: true}, nil, "", "+ Jan Kowalski"},
		{"ordinary intention", intentionView{Content: "+ Jan Kowalski", IsDeceased: true}, names, "", "+ Jan Kowalski"},
		{"manual without the setting", intentionView{Content: "+ Ewa i Adam", Bold: manual("+ Ewa i Adam", "2-5,8-12")}, nil, "Ewa Adam", "+ Ewa i Adam"},
		{"manual wins", intentionView{Content: "+ Jan Kowalski", DeceasedID: 4, Bold: manual("+ Jan Kowalski", "6-14")}, names, "Kowalski", "+ Jan Kowalski"},
		{"added plus", intentionView{Content: "Jan Kowalski", DeceasedID: 4, IsDeceased: true, IsGregorian: true, SeriesStep: 3}, names, "Jan", "+ Jan Kowalski (greg. 3/30)"},
		{"many words", intentionView{Content: "+ Jan Maria Rokita", Bold: manual("+ Jan Maria Rokita", "2-18")}, nil, "Jan Maria Rokita", "+ Jan Maria Rokita"},
	}
	for _, tt := range tests {
		got := boldContent(tt.intention, tt.names)
		if boldOf(got) != tt.want || plainOf(got) != tt.plain {
			t.Errorf("%s: bold %q in %q, want %q in %q", tt.name, boldOf(got), plainOf(got), tt.want, tt.plain)
		}
	}
}

func TestBoldTextIsWrappedAndMeasured(t *testing.T) {
	content := "+ Jan Maria Kowalski od rodziny"
	marked := markBold(content, intentions.ParseBold(content, "2-20"))
	m := fakeMeasurer{}
	style := pdfStyles[0]
	width := m.width("+ Jan Maria", fontRegular, style.textSize, 0) + 1

	var block pdfBlock
	lines := layoutIntention(&block, printedIntention{content: marked}, 100, width, 0, style, m)
	if lines < 2 {
		t.Fatalf("lines = %d, want the text wrapped", lines)
	}
	bold := map[string]bool{}
	end, baseline := 0.0, -1.0
	for _, run := range block.Runs {
		if strings.ContainsAny(run.Text, "\x02\x03") {
			t.Errorf("mark printed in %q", run.Text)
		}
		if run.Baseline != baseline {
			baseline, end = run.Baseline, 100
		}
		if run.X != end {
			t.Errorf("%q starts at %v, want %v", run.Text, run.X, end)
		}
		end = run.X + m.width(run.Text, run.Font, run.Size, 0)
		for _, word := range strings.Fields(run.Text) {
			bold[word] = run.Font == fontBold
		}
	}
	for word, want := range map[string]bool{"+": false, "Jan": true, "Maria": true, "Kowalski": true, "od": false, "rodziny": false} {
		if got, ok := bold[word]; !ok || got != want {
			t.Errorf("%q bold = %v (printed %v), want %v", word, got, ok, want)
		}
	}
}

func TestBoldIsSavedFromThePanel(t *testing.T) {
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, intentions.TimeZone)
	h := newTestHandler(t, now)
	form := url.Values{"day": {"2026-12-21"}, "time": {"18:00"}, "content": {"  + Ewa Lis, od Ewy"}, "bold": {"4-7"}}
	last := func() intentions.Intention {
		t.Helper()
		var i intentions.Intention
		if err := h.db.Last(&i).Error; err != nil {
			t.Fatal(err)
		}
		return i
	}
	post := func(target string) {
		t.Helper()
		if rec := serveRouter(t, h.db, http.MethodPost, target, form); rec.Code != http.StatusSeeOther {
			t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
		}
	}

	post("/intentions")
	saved := last()
	if saved.Content != "+ Ewa Lis, od Ewy" || saved.BoldRanges() != "2-5" {
		t.Fatalf("saved %q bold %q", saved.Content, saved.BoldRanges())
	}
	edit := "/intentions/" + strconv.Itoa(saved.ID)
	page := serveRouter(t, h.db, http.MethodGet, "/?week=2026-12-21&edit="+strconv.Itoa(saved.ID), nil).Body.String()
	checkBody(t, page, `name="bold" value="2-5"`, "data-bold-toggle")

	if got := intentionValues(saved).Get("bold"); got != "2-5" {
		t.Errorf("undo would restore bold %q", got)
	}

	form.Set("content", saved.Content)
	form.Del("bold")
	post(edit)
	if got := last().BoldRanges(); got != "2-5" {
		t.Errorf("form without the field changed bold to %q", got)
	}

	form.Set("bold", "")
	post(edit)
	if got := last().Bold; got != "" {
		t.Errorf("bold was not cleared: %q", got)
	}
}

func TestBoldOfASeriesFollowsItsFirstMass(t *testing.T) {
	h := newTestHandler(t, time.Date(2026, 12, 15, 10, 0, 0, 0, intentions.TimeZone))
	form := url.Values{"day": {"2026-12-21"}, "time": {"18:00"}, "content": {"+ Ewa Lis"}, "bold": {"2-5"}, "gregorian": {"on"}, "deceased": {"on"}}
	post := func(target string) {
		t.Helper()
		if rec := serveRouter(t, h.db, http.MethodPost, target, form); rec.Code != http.StatusSeeOther {
			t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
		}
	}
	check := func(want string) {
		t.Helper()
		var list []intentions.Intention
		h.db.Order("mass_at").Find(&list)
		if len(list) != 2 {
			t.Fatalf("Masses = %d, want 2", len(list))
		}
		for i, m := range list {
			if m.BoldRanges() != want {
				t.Errorf("Mass %d bold %q, want %q", i+1, m.BoldRanges(), want)
			}
		}
	}

	post("/intentions")
	var first intentions.Intention
	h.db.First(&first)
	form.Set("day", "2026-12-22")
	form.Set("series", strconv.Itoa(first.SeriesID))
	form.Set("bold", "0-1")
	post("/intentions")
	check("2-5")

	form.Del("series")
	form.Set("day", "2026-12-21")
	form.Set("content", "+ Ewa Lis z domu Mak")
	form.Set("bold", "2-9")
	post("/intentions/" + strconv.Itoa(first.ID))
	check("2-9")
}

func TestBoldSurvivesADraft(t *testing.T) {
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, intentions.TimeZone)
	h := newTestHandler(t, now)
	h.drafts = draft.NewStore(filepath.Join(t.TempDir(), draft.FileName))
	d, ok := draftFromForm(url.Values{"draft_token": {"abc"}, "day": {"2026-12-21"}, "content": {"+ Ewa"}, "bold": {"2-5"}})
	if !ok {
		t.Fatal("draft rejected")
	}
	if err := h.drafts.Save(d); err != nil {
		t.Fatal(err)
	}

	form, ok := h.restoredForm(httptest.NewRecorder(), intentions.WeekStart(now))
	if !ok || form == nil || form.Content != "+ Ewa" || form.Bold != "2-5" {
		t.Errorf("restored form = %+v", form)
	}
}

func TestBoldNamesAreChosenInSettings(t *testing.T) {
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, intentions.TimeZone)
	h := newTestHandler(t, now)
	jan := funeral.Deceased{Name: "Jan Kowalski"}
	if err := funeral.Create(h.db, &jan, now); err != nil {
		t.Fatal(err)
	}
	mass := intentions.Intention{MassAt: time.Date(2026, 12, 21, 18, 0, 0, 0, intentions.TimeZone), Content: "+ Jan Kowalski", DeceasedID: jan.ID}
	if err := h.db.Create(&mass).Error; err != nil {
		t.Fatal(err)
	}
	if h.boldNames() != nil {
		t.Error("names are bold before anybody asked for it")
	}

	save := func(want bool, values ...string) {
		t.Helper()
		form := url.Values{"parish_name": {"Parafia"}}
		if values != nil {
			form["print_names"] = values
		}
		if rec := postForm(t, h.saveSettings, "/settings", form); rec.Code != http.StatusSeeOther {
			t.Fatalf("status %d", rec.Code)
		}
		setting, _ := settings.Load(h.db)
		if setting.PrintNamesBold != want {
			t.Errorf("after %v saved %v, want %v", values, setting.PrintNamesBold, want)
		}
	}
	save(true, "0", "1")
	save(true)
	checkBody(t, serveRouter(t, h.db, http.MethodGet, "/settings", nil).Body.String(), `name="print_names" value="1" checked`)

	docx := serveRouter(t, h.db, http.MethodGet, "/print.docx?week=2026-12-21", nil)
	if docx.Code != http.StatusOK {
		t.Fatalf("docx status %d", docx.Code)
	}
	if xml := readDOCX(t, docx.Body.Bytes()).parts["word/document.xml"]; !strings.Contains(xml, ">Jan</w:t>") {
		t.Error("the first name is not a run of its own in DOCX")
	}
	var buf bytes.Buffer
	view := newWeekView(time.Date(2026, 12, 21, 0, 0, 0, 0, intentions.TimeZone), []intentions.Intention{mass})
	if err := writeWeekPDF(&buf, view, pdfOptions{names: h.boldNames()}); err != nil || buf.Len() == 0 {
		t.Errorf("PDF: %v", err)
	}
	save(false, "0")
}

func TestBoldIsShownInTheWeek(t *testing.T) {
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, intentions.TimeZone)
	h := newTestHandler(t, now)
	jan := funeral.Deceased{Name: "Jan Kowalski"}
	if err := funeral.Create(h.db, &jan, now); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 21, 18, 0, 0, 0, intentions.TimeZone)
	ewa := intentions.Intention{MassAt: at, Content: "+ Ewa <Lis>, od Ewy", IsOutsideParish: true}
	ewa.SetBold(intentions.ParseBold(ewa.Content, "2-5"))
	for _, m := range []intentions.Intention{{MassAt: at, Content: "+ Jan Kowalski", DeceasedID: jan.ID, OrderedBy: "od Jana"}, {MassAt: at, Content: "+ Jan Kowalski, ojciec"}, ewa} {
		if err := h.db.Create(&m).Error; err != nil {
			t.Fatal(err)
		}
	}
	week := func() string {
		return strings.ReplaceAll(serveRouter(t, h.db, http.MethodGet, "/?week=2026-12-21", nil).Body.String(), "&#43;", "+")
	}

	save := func(names, list string) {
		t.Helper()
		form := url.Values{"parish_name": {"Parafia"}, "print_names": {"0", names}, "list_bold": {"0", list}}
		if rec := postForm(t, h.saveSettings, "/settings", form); rec.Code != http.StatusSeeOther {
			t.Fatalf("status %d", rec.Code)
		}
	}

	const (
		manual = `(+ <strong>Ewa</strong> &lt;Lis&gt;, od Ewy)`
		plain  = `(+ Ewa &lt;Lis&gt;, od Ewy)`
		jans   = `Kowalski <span class="ordered-by">– od Jana</span>`
	)
	checkBody(t, week(), manual, `+ Jan `+jans)
	checkBody(t, serveRouter(t, h.db, http.MethodGet, "/settings", nil).Body.String(), `name="list_bold" value="1" checked`)
	save("1", "")
	checkBody(t, week(), plain, `+ Jan `+jans)
	save("", "1")
	checkBody(t, week(), manual, `+ Jan `+jans)
	save("1", "1")
	checkBody(t, week(), manual, `+ <strong>Jan</strong> `+jans, `+ Jan Kowalski, ojciec`)
	checkBody(t, serveRouter(t, h.db, http.MethodGet, "/settings", nil).Body.String(), `name="list_bold" value="1" checked`)

	form := url.Values{"parish_name": {"Parafia"}}
	postForm(t, h.saveSettings, "/settings", form)
	checkBody(t, week(), manual)
	save("1", "")
	checkBody(t, week(), plain)
}
