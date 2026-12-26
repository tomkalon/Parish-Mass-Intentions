package web

import (
	"time"

	"go-parafia/internal/docx"
)

type printDesign string

const (
	designLines   printDesign = ""
	designBars    printDesign = "bars"
	designStripes printDesign = "stripes"

	designInset   = 10 * px
	dayLine       = 2 * px
	hairlineGray  = 0.69
	barGray       = 0.91
	stripeGray    = 0.94
	hairlineColor = "B0B0B0"
	barColor      = "E8E8E8"
	stripeColor   = "F0F0F0"
)

type printDesignOption struct {
	Value    string
	Name     string
	Hint     string
	Selected bool
}

func parsePrintDesign(value string) printDesign {
	switch design := printDesign(value); design {
	case designBars, designStripes:
		return design
	default:
		return designLines
	}
}

func printDesignOptions(current string) []printDesignOption {
	options := []printDesignOption{
		{Value: string(designLines), Name: "Linie", Hint: "Mocna linia nad każdym dniem, cienka pod datą i świętem."},
		{Value: string(designBars), Name: "Szare paski", Hint: "Dzień, data i święto na szarym pasku, tytuł po lewej."},
		{Value: string(designStripes), Name: "Dni na przemian", Hint: "Jak „Linie”, a co drugi dzień ma lekkie szare tło."},
	}
	for i := range options {
		options[i].Selected = options[i].Value == string(parsePrintDesign(current))
	}

	return options
}

func (d printedDay) shaded() bool {
	day := d.date.Weekday()

	return d.design == designStripes && (day == time.Tuesday || day == time.Thursday || day == time.Saturday)
}

// dayPads are the spaces inside a printed day, the same on the PDF and in the DOCX.
type dayPads struct {
	inset, headTop, headBottom, massesTop, massesBottom float64
}

func (d printedDay) pads(style pdfStyle, k float64) dayPads {
	switch d.design {
	case designBars:
		return dayPads{inset: designInset * k, headTop: 4 * px * k, headBottom: 4 * px * k, massesTop: 0.6 * style.padTop, massesBottom: 1.5 * style.padBottom}
	case designStripes:
		return dayPads{inset: designInset * k, headTop: 0.55 * style.padTop, headBottom: 3 * px * k, massesTop: 0.55 * style.padTop, massesBottom: 0.9 * style.padBottom}
	default:
		return dayPads{headTop: 0.55 * style.padTop, headBottom: 3 * px * k, massesTop: 0.55 * style.padTop, massesBottom: 1.4 * style.padBottom}
	}
}

func layoutDay(day printedDay, style pdfStyle, m textMeasurer) pdfBlock {
	var block pdfBlock
	pads := day.pads(style, m.textScale())
	x, width := marginSide+pads.inset, contentWidth-2*pads.inset

	top := 0.0
	if day.design != designBars {
		block.Rules = append(block.Rules, pdfRule{X1: marginSide, X2: marginSide + contentWidth, Y: dayLine / 2, Width: dayLine})
		top = dayLine
	}
	top += pads.headTop
	top += layoutDayHeading(&block, day, x, width, top, m) + pads.headBottom
	if day.design == designBars {
		block.Fills = append(block.Fills, pdfFill{X: marginSide, Width: contentWidth, Height: top, Gray: barGray})
	} else {
		block.Rules = append(block.Rules, pdfRule{X1: x, X2: x + width, Y: top + px/2, Width: px, Gray: hairlineGray})
		top += px
	}

	top += pads.massesTop
	top += layoutMasses(&block, day.masses, x, width, top, style, m)
	block.Height = top + pads.massesBottom

	if day.shaded() {
		block.Fills = append(block.Fills, pdfFill{X: marginSide, Width: contentWidth, Height: block.Height, Gray: stripeGray})
	}
	if day.design == designStripes && day.last {
		block.Rules = append(block.Rules, pdfRule{X1: marginSide, X2: marginSide + contentWidth, Y: block.Height + dayLine/2, Width: dayLine})
		block.Height += dayLine
	}

	return block
}

type headerLine struct {
	text string
	font pdfFont
}

// barsHeader is the header of the grey bars design: the title on the left and the parish on the right,
// or above the title when there is no room next to it.
type barsHeader struct {
	titleSize, rangeSize, parishSize float64
	parish                           []headerLine
	parishWidth                      float64
	stacked                          bool
}

func newBarsHeader(view weekView, rangeText string, m textMeasurer) barsHeader {
	k := m.textScale()
	h := barsHeader{titleSize: 11 * px * k, rangeSize: 24 * px * k, parishSize: 12 * px * k}
	rangeWidth := m.width(rangeText, fontBold, h.rangeSize, 0)
	if rangeWidth > contentWidth {
		h.rangeSize *= contentWidth / rangeWidth
		rangeWidth = contentWidth
	}

	wrap := func(width float64) bool {
		h.parish, h.parishWidth = nil, width
		fits := true
		for _, line := range []headerLine{{view.ParishName, fontItalic}, {view.Address, fontRegular}} {
			if line.text == "" {
				continue
			}
			measure := func(text string) float64 { return m.width(text, line.font, h.parishSize, 0) }
			for _, text := range wrapText(line.text, width, width, measure) {
				fits = fits && measure(text) <= width
				h.parish = append(h.parish, headerLine{text, line.font})
			}
		}

		return fits && len(h.parish) <= 4
	}
	left := max(rangeWidth, m.width(printTitle, fontBold, h.titleSize, 0.2*h.titleSize))
	if !wrap(contentWidth - left - 24*px*k) {
		h.stacked = true
		wrap(contentWidth)
	}

	return h
}

func (h barsHeader) titleHeight() float64  { return h.titleSize*1.3 + h.rangeSize*1.2 }
func (h barsHeader) parishHeight() float64 { return float64(len(h.parish)) * h.parishSize * 1.3 }

func layoutHeaderRange(view weekView, rangeText string, design printDesign, m textMeasurer) pdfBlock {
	if design == designBars {
		return layoutBarsHeader(view, rangeText, m)
	}

	var block pdfBlock
	y := 0.0
	k := m.textScale()

	if view.ParishName != "" {
		size := 13 * px * k
		block.Runs = append(block.Runs, centered(view.ParishName, fontItalic, size, 0, y+baseline(size, 1.3), m))
		y += size * 1.3
	}
	if view.Address != "" {
		size := 11 * px * k
		block.Runs = append(block.Runs, centered(view.Address, fontRegular, size, 0, y+baseline(size, 1.3), m))
		y += size * 1.3
	}
	if y > 0 {
		y += 6 * px * k
	}

	rangeSize := 26 * px * k
	block.Runs = append(block.Runs, centered(rangeText, fontRegular, rangeSize, 0, y+baseline(rangeSize, 1.2), m))
	y += rangeSize * 1.2

	titleSize := 11 * px * k
	block.Runs = append(block.Runs, centered(printTitle, fontBold, titleSize, 0.32*titleSize, y+baseline(titleSize, 1.3), m))
	block.Height = y + titleSize*1.3 + 12*px*k

	return block
}

const printTitle = "INTENCJE MSZY ŚWIĘTYCH"

func layoutBarsHeader(view weekView, rangeText string, m textMeasurer) pdfBlock {
	var block pdfBlock
	k := m.textScale()
	h := newBarsHeader(view, rangeText, m)

	height, titleTop := max(h.titleHeight(), h.parishHeight()), 0.0
	parishTop := height - h.parishHeight()
	if h.stacked {
		parishTop, titleTop = 0, h.parishHeight()+6*px*k
		height = titleTop + h.titleHeight()
	} else {
		titleTop = height - h.titleHeight()
	}

	for i, line := range h.parish {
		x := marginSide
		if !h.stacked {
			x += contentWidth - m.width(line.text, line.font, h.parishSize, 0)
		}
		block.Runs = append(block.Runs, pdfRun{X: x, Baseline: parishTop + float64(i)*h.parishSize*1.3 + baseline(h.parishSize, 1.3), Font: line.font, Size: h.parishSize, Text: line.text})
	}
	block.Runs = append(block.Runs,
		pdfRun{X: marginSide, Baseline: titleTop + baseline(h.titleSize, 1.3), Font: fontBold, Size: h.titleSize, Spacing: 0.2 * h.titleSize, Text: printTitle},
		pdfRun{X: marginSide, Baseline: titleTop + h.titleSize*1.3 + baseline(h.rangeSize, 1.2), Font: fontBold, Size: h.rangeSize, Text: rangeText},
	)

	y := height + 8*px*k
	block.Rules = append(block.Rules, pdfRule{X1: marginSide, X2: marginSide + contentWidth, Y: y + 1.5*px, Width: 3 * px})
	block.Height = y + 3*px + 12*px*k

	return block
}

func headerBlocks(view weekView, rangeText string, design printDesign, newPage bool, m textMeasurer) []docx.Block {
	k := m.textScale()
	if design == designBars {
		return barsHeaderBlocks(view, rangeText, newPage, m)
	}

	var lines []docx.Paragraph
	if view.ParishName != "" {
		lines = append(lines, fitLine(view.ParishName, 13*px*k, 1.3, contentWidth, docx.Run{Italic: true}, m))
	}
	if view.Address != "" {
		lines = append(lines, fitLine(view.Address, 11*px*k, 1.3, contentWidth, docx.Run{}, m))
	}
	if len(lines) > 0 {
		lines[len(lines)-1].After = 6 * px * k
	}
	titleSize := 11 * px * k
	lines = append(lines,
		fitLine(rangeText, 26*px*k, 1.2, contentWidth, docx.Run{}, m),
		fitLine(printTitle, titleSize, 1.3, contentWidth, docx.Run{Bold: true, Spacing: 0.32 * titleSize}, m),
	)
	lines[len(lines)-1].After = 12 * px * k

	return headerParagraphs(lines, newPage)
}

func headerParagraphs(lines []docx.Paragraph, newPage bool) []docx.Block {
	blocks := make([]docx.Block, 0, len(lines))
	for i, p := range lines {
		p.KeepNext = true
		p.PageBreakBefore = newPage && i == 0
		blocks = append(blocks, p)
	}

	return blocks
}

func barsHeaderBlocks(view weekView, rangeText string, newPage bool, m textMeasurer) []docx.Block {
	k := m.textScale()
	h := newBarsHeader(view, rangeText, m)
	thick := docx.Single(3 * px)

	title := []docx.Paragraph{
		{Runs: []docx.Run{{Text: printTitle, Bold: true, Spacing: 0.2 * h.titleSize}}, Size: h.titleSize, Line: h.titleSize * 1.3},
		{Runs: []docx.Run{{Text: rangeText, Bold: true}}, Size: h.rangeSize, Line: h.rangeSize * 1.2},
	}
	var parish []docx.Paragraph
	for _, line := range h.parish {
		p := docx.Paragraph{Runs: []docx.Run{{Text: line.text, Italic: line.font == fontItalic}}, Size: h.parishSize, Line: h.parishSize * 1.3}
		if !h.stacked {
			p.Align = docx.Right
		}
		parish = append(parish, p)
	}

	if h.stacked || len(parish) == 0 {
		if len(parish) > 0 {
			parish[len(parish)-1].After = 6 * px * k
		}
		lines := append(parish, title...)
		thick.Space = 8 * px * k
		lines[len(lines)-1].Bottom = thick
		lines[len(lines)-1].After = 12 * px * k

		return headerParagraphs(lines, newPage)
	}

	height := max(h.titleHeight(), h.parishHeight())
	title[0].Before = height - h.titleHeight()
	parish[0].Before = height - h.parishHeight()
	borders := docx.Borders{Bottom: thick}

	start := spacer(0)
	start.PageBreakBefore = newPage
	start.KeepNext = true

	return []docx.Block{start, docx.Table{
		Widths:  []float64{contentWidth - h.parishWidth, h.parishWidth},
		Padding: docx.Padding{Bottom: 8 * px * k},
		Rows: []docx.Row{{CantSplit: true, Cells: []docx.Cell{
			{Paragraphs: title, Borders: borders},
			{Paragraphs: parish, Borders: borders},
		}}},
	}, spacer(12 * px * k)}
}

func dayTables(days []printedDay, style pdfStyle, m textMeasurer) []docx.Table {
	tables := make([]docx.Table, 0, len(days))
	for _, day := range days {
		tables = append(tables, dayTable(day, style, m))
	}

	return tables
}

func dayTable(day printedDay, style pdfStyle, m textMeasurer) docx.Table {
	pads := day.pads(style, m.textScale())
	heading := docx.Cell{
		Paragraphs: []docx.Paragraph{dayHeadingParagraph(day, m)},
		Padding:    &docx.Padding{Top: pads.headTop, Bottom: pads.headBottom, Left: pads.inset, Right: pads.inset},
	}
	masses := docx.Cell{
		Paragraphs: massParagraphs(day, contentWidth-2*pads.inset, style, m),
		Padding:    &docx.Padding{Top: pads.massesTop, Bottom: pads.massesBottom, Left: pads.inset, Right: pads.inset},
	}

	if day.design == designBars {
		heading.Shade = barColor
	} else {
		heading.Borders.Top = docx.Single(dayLine)
		heading.Borders.Bottom = &docx.Line{Style: "single", Width: px, Color: hairlineColor}
	}
	if day.shaded() {
		heading.Shade, masses.Shade = stripeColor, stripeColor
	}
	if day.design == designStripes && day.last {
		masses.Borders.Bottom = docx.Single(dayLine)
	}

	return docx.Table{
		Widths: []float64{contentWidth},
		Rows: []docx.Row{
			{CantSplit: true, Cells: []docx.Cell{heading}},
			{CantSplit: true, Cells: []docx.Cell{masses}},
		},
	}
}
