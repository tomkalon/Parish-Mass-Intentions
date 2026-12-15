package web

import (
	"io"
	"strconv"
	"strings"

	"github.com/signintech/gopdf"

	"go-parafia/internal/intentions"
)

const (
	funeralTextSize = 10.5
	funeralLine     = 1.35
	funeralHeadSize = 8.5
	funeralPad      = 5.0
	funeralFootSize = 8.0
)

type funeralColumn struct {
	title string
	width float64
	right bool
}

type funeralListView struct {
	ParishName string
	Address    string
	Name       string
	Sub        string
	Rows       []funeralListRow
	ShowAmount bool
	Total      intentions.Grosze
	Outside    int
	Dated      int
	Pool       int
	Handed     int
}

type funeralListRow struct {
	When      string
	Note      string
	OrderedBy string
	Amount    string
	Count     int
}

func (v funeralListView) masses() int {
	total := 0
	for _, row := range v.Rows {
		total += max(row.Count, 1)
	}

	return total
}

func (v funeralListView) columns(m textMeasurer) []funeralColumn {
	k := m.textScale()
	pad := 2 * funeralPad * k
	widest := func(base float64, font pdfFont, size float64, texts ...string) float64 {
		for _, text := range texts {
			base = max(base, m.width(text, font, size, 0)+pad)
		}
		return base
	}

	number := widest(28, fontBold, funeralHeadSize*k, "Lp.")
	number = widest(number, fontRegular, funeralTextSize*k, strconv.Itoa(len(v.Rows))+".")
	columns := []funeralColumn{
		{title: "Lp.", width: number, right: true},
		{title: "Termin", width: 150 * k},
		{title: "Od kogo"},
	}
	if v.ShowAmount {
		amounts := []string{}
		for _, row := range v.Rows {
			amounts = append(amounts, row.Amount)
		}
		amount := widest(widest(72, fontBold, funeralHeadSize*k, "Ofiara"), fontRegular, funeralTextSize*k, amounts...)
		columns = append(columns, funeralColumn{title: "Ofiara", width: amount, right: true})
	}

	fixed := 0.0
	for _, column := range columns {
		fixed += column.width
	}
	if rest := contentWidth - fixed; rest < columns[1].width {
		columns[1].width = (rest + columns[1].width) / 2
		fixed = contentWidth - columns[1].width
	}
	for i := range columns {
		if columns[i].width == 0 {
			columns[i].width = contentWidth - fixed
		}
	}

	return columns
}

func (v funeralListView) Summary() string {
	if len(v.Rows) == 0 {
		return "Nie zapisano jeszcze żadnej Mszy."
	}

	text := "Razem: " + countOf(v.masses(), "Msza", "Msze", "Mszy")
	outside := ""
	if v.Outside > 0 {
		outside = "w tym " + strconv.Itoa(v.Outside) + " poza parafią"
	}
	if v.Pool == 0 && v.Handed == 0 {
		if outside != "" {
			text += " (" + outside + ")"
		}
	} else {
		dated := strconv.Itoa(v.Dated) + " z terminem"
		if outside != "" {
			dated += ", " + outside
		}
		parts := []string{dated}
		if v.Pool > 0 {
			parts = append(parts, strconv.Itoa(v.Pool)+" bez terminu")
		}
		if v.Handed > 0 {
			parts = append(parts, countOf(v.Handed, "przekazana", "przekazane", "przekazanych")+" innym księżom")
		}
		text += " (" + strings.Join(parts, "; ") + ")"
	}
	if v.ShowAmount && v.Total > 0 {
		text += " · ofiary: " + v.Total.String()
	}

	return text + "."
}

func writeFuneralPDF(w io.Writer, view funeralListView, look pdfLook) error {
	return writePDF(w, "Msze święte za "+view.Name, gopdf.PageSizeA4, look, func(m textMeasurer) []pdfPage {
		return layoutFuneralList(view, m)
	})
}

func layoutFuneralList(view funeralListView, m textMeasurer) []pdfPage {
	k := m.textScale()
	columns := view.columns(m)
	xs := make([]float64, len(columns))
	x := marginSide
	for i, column := range columns {
		xs[i] = x
		x += column.width
	}

	head := layoutFuneralHead(columns, xs, m)
	footSize := funeralFootSize * k
	footerTop := pageHeight - marginBottom - footSize*1.4

	var pages []pdfPage
	var page pdfPage
	var y float64
	start := func() {
		page = pdfPage{}
		y = marginTop
		if len(pages) == 0 {
			title := layoutFuneralTitle(view, m)
			page.place(title, y)
			y += title.Height
		} else {
			running := layoutParagraph("Msze święte za "+view.Name+" – ciąg dalszy", fontItalic, 8.5*k, 1.4, marginSide, contentWidth, m)
			page.place(running, y)
			y += running.Height + 4*k
		}
		page.place(head, y)
		y += head.Height
	}

	start()
	for i, row := range view.Rows {
		block := layoutFuneralRow(i+1, row, columns, xs, m)
		if y+block.Height > footerTop {
			pages = append(pages, page)
			start()
		}
		page.place(block, y)
		y += block.Height
	}

	summary := layoutParagraph(view.Summary(), fontBold, funeralTextSize*k, 1.4, marginSide, contentWidth, m)
	if y+8*k+summary.Height > footerTop {
		pages = append(pages, page)
		page = pdfPage{}
		y = marginTop
	}
	page.place(summary, y+8*k)
	pages = append(pages, page)

	if len(pages) > 1 {
		for i := range pages {
			label := "str. " + strconv.Itoa(i+1) + " z " + strconv.Itoa(len(pages))
			pages[i].Runs = append(pages[i].Runs, centered(label, fontRegular, footSize, 0, footerTop+baseline(footSize, 1.4), m))
		}
	}

	return pages
}

func layoutFuneralTitle(view funeralListView, m textMeasurer) pdfBlock {
	var block pdfBlock
	y := 0.0
	k := m.textScale()
	if view.ParishName != "" {
		size := 12.0 * k
		for _, text := range wrapText(view.ParishName, contentWidth, contentWidth, func(s string) float64 { return m.width(s, fontItalic, size, 0) }) {
			block.Runs = append(block.Runs, centered(text, fontItalic, size, 0, y+baseline(size, 1.3), m))
			y += size * 1.3
		}
	}
	if view.Address != "" {
		size := 9.0 * k
		block.Runs = append(block.Runs, centered(view.Address, fontRegular, size, 0, y+baseline(size, 1.3), m))
		y += size * 1.3
	}
	y += 10 * k

	titleSize := 9.5 * k
	block.Runs = append(block.Runs, centered("MSZE ŚWIĘTE ZAMÓWIONE ZA ZMARŁEGO", fontBold, titleSize, 0.3*titleSize, y+baseline(titleSize, 1.3), m))
	y += titleSize*1.3 + 4*k

	nameSize := 18.0 * k
	for _, text := range wrapText(view.Name, contentWidth, contentWidth, func(s string) float64 { return m.width(s, fontBold, nameSize, 0) }) {
		block.Runs = append(block.Runs, centered(text, fontBold, nameSize, 0, y+baseline(nameSize, 1.25), m))
		y += nameSize * 1.25
	}
	subSize := 11.0 * k
	block.Runs = append(block.Runs, centered(view.Sub, fontItalic, subSize, 0, y+baseline(subSize, 1.3), m))
	y += subSize*1.3 + 14*k

	block.Height = y

	return block
}

func layoutFuneralHead(columns []funeralColumn, xs []float64, m textMeasurer) pdfBlock {
	k := m.textScale()
	size := funeralHeadSize * k
	pad := funeralPad * k
	line := size * funeralLine
	block := pdfBlock{Height: line + 2*pad}
	for i, column := range columns {
		run := pdfRun{X: xs[i] + pad, Baseline: pad + baseline(size, funeralLine), Font: fontBold, Size: size, Text: column.title}
		if column.right {
			run.X = xs[i] + column.width - pad - m.width(column.title, fontBold, size, 0)
		}
		block.Runs = append(block.Runs, run)
	}
	right := marginSide + contentWidth
	block.Rules = append(block.Rules,
		pdfRule{X1: marginSide, X2: right, Y: 0, Width: 0.8},
		pdfRule{X1: marginSide, X2: right, Y: block.Height, Width: 0.8},
	)

	return block
}

func layoutFuneralRow(number int, row funeralListRow, columns []funeralColumn, xs []float64, m textMeasurer) pdfBlock {
	k := m.textScale()
	size := funeralTextSize * k
	pad := funeralPad * k
	line := size * funeralLine
	textBaseline := pad + baseline(size, funeralLine)
	var block pdfBlock

	cell := func(i int, lines []string, font pdfFont) int {
		for j, text := range lines {
			run := pdfRun{X: xs[i] + pad, Baseline: textBaseline + float64(j)*line, Font: font, Size: size, Text: text}
			if columns[i].right {
				run.X = xs[i] + columns[i].width - pad - m.width(text, font, size, 0)
			}
			block.Runs = append(block.Runs, run)
		}
		return len(lines)
	}
	wrap := func(i int, text string, font pdfFont) []string {
		width := columns[i].width - 2*pad
		return wrapText(text, width, width, func(s string) float64 { return m.width(s, font, size, 0) })
	}

	lines := cell(0, []string{strconv.Itoa(number) + "."}, fontRegular)
	when := 0
	if row.When != "" {
		when = cell(1, wrap(1, row.When, fontRegular), fontRegular)
	}
	if row.Note != "" {
		notes := wrap(1, row.Note, fontItalic)
		for j, text := range notes {
			block.Runs = append(block.Runs, pdfRun{X: xs[1] + pad, Baseline: textBaseline + float64(when+j)*line, Font: fontItalic, Size: size, Text: text})
		}
		when += len(notes)
	}
	lines = max(lines, when, cell(2, wrap(2, row.OrderedBy, fontRegular), fontRegular))
	if len(columns) > 3 {
		lines = max(lines, cell(3, []string{row.Amount}, fontRegular))
	}

	block.Height = float64(max(lines, 1))*line + 2*pad
	block.Rules = append(block.Rules, pdfRule{X1: marginSide, X2: marginSide + contentWidth, Y: block.Height, Width: 0.4})

	return block
}
