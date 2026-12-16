package web

import (
	"bytes"
	"fmt"
	"strconv"
	"time"

	"go-parafia/internal/docx"
	"go-parafia/internal/fonts"
)

const (
	builtinDocxFallback = "Times New Roman"
	builtinDocxPanose   = "02020603050405020304"
	docxRuleSlack       = 0.5
)

type docxFile struct {
	name string
	data []byte
}

func newDocxMeasurer(look pdfLook) (*gopdfMeasurer, pdfLook, error) {
	pdf, err := newPDFDocument(look.faces)
	if err != nil && look.faces.Regular != nil {
		look.faces, look.family = fonts.Faces{}, ""
		pdf, err = newPDFDocument(look.faces)
	}
	if err != nil {
		return nil, look, err
	}

	return &gopdfMeasurer{pdf: pdf, scale: look.scale}, look, nil
}

func docxFont(look pdfLook) docx.Font {
	if look.faces.Regular != nil && look.family != "" {
		return docx.Font{Name: look.family}
	}

	return docx.Font{Name: builtinFontName, Fallback: builtinDocxFallback, Panose: builtinDocxPanose}
}

func buildDOCX(name, title string, look pdfLook, build func(m textMeasurer) docx.Document) (docxFile, error) {
	m, look, err := newDocxMeasurer(look)
	if err != nil {
		return docxFile{}, err
	}

	doc := build(m)
	if m.err != nil {
		return docxFile{}, fmt.Errorf("measuring text: %w", m.err)
	}
	doc.Title = title
	doc.Font = docxFont(look)
	doc.Size = 11 * m.textScale()

	var buf bytes.Buffer
	err = docx.Write(&buf, doc)
	if err != nil {
		return docxFile{}, err
	}

	return docxFile{name: name, data: buf.Bytes()}, nil
}

func a4Page() docx.Page {
	return docx.Page{Width: pageWidth, Height: pageHeight, Top: marginTop, Bottom: marginBottom, Left: marginSide, Right: marginSide, Header: 5 * mm, Footer: 3.5 * mm}
}

func text(s string) docx.Run {
	return docx.Run{Text: s}
}

func tab() docx.Run {
	return docx.Run{Tab: true}
}

func centeredLine(s string, size, line float64, run docx.Run) docx.Paragraph {
	run.Text, run.Size = s, size
	return docx.Paragraph{Runs: []docx.Run{run}, Align: docx.Center, Line: size * line, Size: size}
}

func runFont(run docx.Run) pdfFont {
	switch {
	case run.Bold:
		return fontBold
	case run.Italic:
		return fontItalic
	default:
		return fontRegular
	}
}

func fitLine(s string, size, line, width float64, run docx.Run, m textMeasurer) docx.Paragraph {
	p := centeredLine(s, size, line, run)
	textWidth := m.width(s, runFont(run), size, run.Spacing) + run.Spacing + 1
	if textWidth > width {
		shrink := width / textWidth
		p.Runs[0].Size, p.Runs[0].Spacing, p.Size = size*shrink, run.Spacing*shrink, size*shrink
	}

	return p
}

func wrappedLines(s string, size, line, width float64, run docx.Run, m textMeasurer) []docx.Paragraph {
	var lines []docx.Paragraph
	for _, text := range wrapText(s, width, width, func(t string) float64 { return m.width(t, runFont(run), size, 0) }) {
		lines = append(lines, fitLine(text, size, line, width, run, m))
	}

	return lines
}

func spacer(height float64) docx.Paragraph {
	return docx.Paragraph{Line: max(height, 0.05), Size: 1}
}

func padInside(p docx.Padding, b docx.Borders) *docx.Padding {
	p.Top = max(p.Top-b.Top.Drawn(), 0)
	p.Bottom = max(p.Bottom-b.Bottom.Drawn(), 0)

	return &p
}

func pageNumbers(prefix string, size float64) []docx.Paragraph {
	return []docx.Paragraph{{
		Align: docx.Center,
		Size:  size,
		Line:  size * 1.4,
		Runs:  []docx.Run{text(prefix + "str. "), {Field: "PAGE"}, text(" z "), {Field: "NUMPAGES"}},
	}}
}

func weekDOCX(view weekView, opts pdfOptions, name string) (docxFile, error) {
	days, rangeText := weekDays(view, opts)

	return buildDOCX(name, "Intencje mszy świętych – "+rangeText, opts.look, func(m textMeasurer) docx.Document {
		return docx.Document{Page: a4Page(), Body: weekBlocks(view, days, rangeText, false, m)}
	})
}

func yearDOCX(year int, weeks []weekView, opts pdfOptions) (docxFile, error) {
	name := "intencje-" + strconv.Itoa(year) + ".docx"
	title := fmt.Sprintf("Intencje mszy świętych – rok %d", year)

	return buildDOCX(name, title, opts.look, func(m textMeasurer) docx.Document {
		k := m.textScale()
		doc := docx.Document{Page: a4Page(), Footer: pageNumbers(title+" · ", yearFootSize*k)}
		for _, view := range weeks {
			days := yearDays(year, view, opts)
			if days == nil {
				continue
			}
			rangeText := rangeInWords(days[0].date, days[len(days)-1].date)
			doc.Body = append(doc.Body, weekBlocks(view, days, rangeText, len(doc.Body) > 0, m)...)
		}
		if len(doc.Body) == 0 {
			size := 14.0 * k
			doc.Body = append(doc.Body, fitLine(fmt.Sprintf("Brak intencji w roku %d.", year), size, 1.3, contentWidth, docx.Run{Italic: true}, m))
		}

		return doc
	})
}

func weekBlocks(view weekView, days []printedDay, rangeText string, newPage bool, m textMeasurer) []docx.Block {
	k := m.textScale()
	header := layoutHeaderRange(view, rangeText, m)
	style := pickStyle(header, days, m)

	var blocks []docx.Block
	add := func(p docx.Paragraph) {
		p.KeepNext = true
		if len(blocks) == 0 {
			p.PageBreakBefore = newPage
		}
		blocks = append(blocks, p)
	}
	if view.ParishName != "" {
		add(fitLine(view.ParishName, 13*px*k, 1.3, contentWidth, docx.Run{Italic: true}, m))
	}
	if view.Address != "" {
		add(fitLine(view.Address, 11*px*k, 1.3, contentWidth, docx.Run{}, m))
	}
	if len(blocks) > 0 {
		last := blocks[len(blocks)-1].(docx.Paragraph)
		last.After = 6 * px * k
		blocks[len(blocks)-1] = last
	}
	titleSize := 11 * px * k
	add(fitLine("INTENCJE MSZY ŚWIĘTYCH", titleSize, 1.3, contentWidth, docx.Run{Bold: true, Spacing: 0.32 * titleSize}, m))
	rangeLine := fitLine(rangeText, 26*px*k, 1.2, contentWidth, docx.Run{}, m)
	rangeLine.Bottom = &docx.Line{Style: "double", Width: px, Space: 12 * px * k}
	rangeLine.After = 4 * px
	add(rangeLine)

	for i, table := range dayTables(days, style, m) {
		if i > 0 {
			blocks = append(blocks, spacer(0))
		}
		blocks = append(blocks, table)
	}

	return blocks
}

func dayTables(days []printedDay, style pdfStyle, m textMeasurer) []docx.Table {
	k := m.textScale()
	left := style.dayColumn + 14*px*k
	right := contentWidth - left

	tables := make([]docx.Table, 0, len(days))
	for _, day := range days {
		table := docx.Table{
			Widths:  []float64{left, right},
			Padding: docx.Padding{Top: style.padTop, Bottom: style.padBottom},
		}
		row := docx.Row{CantSplit: true, Cells: []docx.Cell{
			{Paragraphs: dayNameParagraphs(day.date, k)},
			{Paragraphs: massParagraphs(day, right, style, k)},
		}}
		if day.ruleBelow {
			for i := range row.Cells {
				row.Cells[i].Borders.Bottom = docx.Single(0.75 * px)
				row.Cells[i].Padding = padInside(table.Padding, row.Cells[i].Borders)
			}
		}
		table.Rows = []docx.Row{row}
		tables = append(tables, table)
	}

	return tables
}

func dayNameParagraphs(date time.Time, k float64) []docx.Paragraph {
	nameSize := dayNameSize * k
	name := docx.Run{Text: weekdayNames[date.Weekday()], Bold: true, Size: nameSize}
	if date.Weekday() == time.Sunday {
		name.SmallCaps = true
		name.Spacing = 0.06 * nameSize
	}
	dateSize := dayDateSize * k

	return []docx.Paragraph{
		{Runs: []docx.Run{name}, Line: nameSize * 1.25, Size: nameSize},
		{Runs: []docx.Run{{Text: dateInWords(date), Size: dateSize}}, Line: dateSize * 1.3, Size: dateSize},
	}
}

func massParagraphs(day printedDay, width float64, style pdfStyle, k float64) []docx.Paragraph {
	size := style.textSize
	line := size * style.lineHeight
	var list []docx.Paragraph

	if day.feast != "" {
		feastSize := 12.5 * px * k
		list = append(list, docx.Paragraph{
			Runs:  []docx.Run{{Text: day.feast, Italic: true, Size: feastSize}},
			Line:  feastSize * 1.3,
			Size:  feastSize,
			After: 4 * px * k,
		})
	}
	if len(day.masses) == 0 {
		return append(list, docx.Paragraph{Runs: []docx.Run{{Text: "— brak intencji —", Italic: true}}, Line: line, Size: size})
	}

	timeWidth := max(style.timeColumn, 46*px)
	textX := timeWidth + 8*px*k
	numberWidth := 20 * px * k
	end := width - docxRuleSlack

	for i, mass := range day.masses {
		start := textX
		if mass.numbered {
			start += numberWidth
		}
		for n, intention := range mass.intentions {
			p := docx.Paragraph{Line: line, Size: size, Indent: start, Hanging: start, KeepLines: true}
			if i > 0 && n == 0 {
				p.Before = 4 * px * k
			}
			if n > 0 && intention.outside && !mass.intentions[n-1].outside {
				p.Before += groupGap * k
			}

			if n == 0 && mass.time == "" {
				p.Tabs = append(p.Tabs, docx.Tab{Pos: 8 * px * k}, docx.Tab{Pos: timeWidth, Right: true, Dotted: true})
				p.Runs = append(p.Runs, tab(), tab())
			} else {
				p.Tabs = append(p.Tabs, docx.Tab{Pos: timeWidth, Right: true})
				p.Runs = append(p.Runs, tab())
				if n == 0 {
					p.Runs = append(p.Runs, docx.Run{Text: mass.time, Bold: true})
				}
			}
			if mass.numbered {
				p.Tabs = append(p.Tabs, docx.Tab{Pos: textX})
				p.Runs = append(p.Runs, tab())
				if intention.number > 0 && !intention.blank {
					p.Runs = append(p.Runs, text(strconv.Itoa(intention.number)+"."))
				}
			}
			p.Tabs = append(p.Tabs, docx.Tab{Pos: start})
			p.Runs = append(p.Runs, tab())

			if intention.blank {
				p.Line = line * blankLineScale
				p.Tabs = append(p.Tabs, docx.Tab{Pos: end, Right: true, Dotted: true})
				p.Runs = append(p.Runs, tab())
				list = append(list, p)
				continue
			}

			p.Runs = append(p.Runs, intentionRuns(intention, 12.5*px*k)...)
			list = append(list, p)
		}
	}

	return list
}

func intentionRuns(intention printedIntention, prefixSize float64) []docx.Run {
	var runs []docx.Run
	if intention.outside {
		runs = append(runs, docx.Run{Text: "poza parafią · ", SmallCaps: true, Size: prefixSize, Spacing: 0.04 * prefixSize})
	}

	return append(runs, text(intention.content))
}

func funeralDOCX(view funeralListView, look pdfLook, name string) (docxFile, error) {
	title := "Msze święte za " + view.Name

	return buildDOCX(name, title, look, func(m textMeasurer) docx.Document {
		k := m.textScale()
		doc := docx.Document{
			Page:        a4Page(),
			FirstHeader: []docx.Paragraph{spacer(0)},
			Header:      []docx.Paragraph{{Runs: []docx.Run{{Text: title + " – ciąg dalszy", Italic: true}}, Size: 8.5 * k, Line: 8.5 * k * 1.4, After: 4 * k}},
		}
		doc.Page.Footer = marginBottom
		if len(layoutFuneralList(view, m)) > 1 {
			doc.Footer = pageNumbers("", funeralFootSize*k)
		}

		add := func(p docx.Paragraph) {
			p.KeepNext = true
			doc.Body = append(doc.Body, p)
		}
		if view.ParishName != "" {
			for _, p := range wrappedLines(view.ParishName, 12*k, 1.3, contentWidth, docx.Run{Italic: true}, m) {
				add(p)
			}
		}
		if view.Address != "" {
			add(fitLine(view.Address, 9*k, 1.3, contentWidth, docx.Run{}, m))
		}
		titleSize := 9.5 * k
		heading := fitLine("MSZE ŚWIĘTE ZAMÓWIONE ZA ZMARŁEGO", titleSize, 1.3, contentWidth, docx.Run{Bold: true, Spacing: 0.3 * titleSize}, m)
		heading.Before, heading.After = 10*k, 4*k
		add(heading)
		for _, p := range wrappedLines(view.Name, 18*k, 1.25, contentWidth, docx.Run{Bold: true}, m) {
			add(p)
		}
		sub := fitLine(view.Sub, 11*k, 1.3, contentWidth, docx.Run{Italic: true}, m)
		sub.After = 14 * k
		add(sub)

		doc.Body = append(doc.Body, funeralTable(view, m))
		summarySize := funeralTextSize * k
		doc.Body = append(doc.Body, docx.Paragraph{
			Runs:   []docx.Run{{Text: view.Summary(), Bold: true}},
			Size:   summarySize,
			Line:   summarySize * 1.4,
			Before: 8 * k,
		})

		return doc
	})
}

func funeralTable(view funeralListView, m textMeasurer) docx.Table {
	k := m.textScale()
	columns := view.columns(m)
	pad := funeralPad * k
	table := docx.Table{Padding: docx.Padding{Top: pad, Bottom: pad, Left: pad, Right: pad}}
	for _, column := range columns {
		table.Widths = append(table.Widths, column.width)
	}

	headSize := funeralHeadSize * k
	head := docx.Row{Header: true, CantSplit: true}
	for _, column := range columns {
		borders := docx.Borders{Top: docx.Single(0.8), Bottom: docx.Single(0.8)}
		head.Cells = append(head.Cells, docx.Cell{
			Paragraphs: []docx.Paragraph{tableCell(column.title, column.right, headSize, funeralLine, docx.Run{Bold: true})},
			Borders:    borders,
			Padding:    padInside(table.Padding, borders),
		})
	}
	table.Rows = append(table.Rows, head)

	size := funeralTextSize * k
	for i, row := range view.Rows {
		var when []docx.Paragraph
		if row.When != "" {
			when = append(when, tableCell(row.When, false, size, funeralLine, docx.Run{}))
		}
		if row.Note != "" {
			when = append(when, tableCell(row.Note, false, size, funeralLine, docx.Run{Italic: true}))
		}
		cells := []docx.Cell{
			{Paragraphs: []docx.Paragraph{tableCell(strconv.Itoa(i+1)+".", true, size, funeralLine, docx.Run{})}},
			{Paragraphs: when},
			{Paragraphs: []docx.Paragraph{tableCell(row.OrderedBy, false, size, funeralLine, docx.Run{})}},
		}
		if len(columns) > 3 {
			cells = append(cells, docx.Cell{Paragraphs: []docx.Paragraph{tableCell(row.Amount, true, size, funeralLine, docx.Run{})}})
		}
		for j := range cells {
			cells[j].Borders.Bottom = docx.Single(0.4)
			cells[j].Padding = padInside(table.Padding, cells[j].Borders)
		}
		table.Rows = append(table.Rows, docx.Row{CantSplit: true, Cells: cells})
	}

	return table
}

func tableCell(s string, right bool, size, line float64, run docx.Run) docx.Paragraph {
	run.Text = s
	p := docx.Paragraph{Runs: []docx.Run{run}, Size: size, Line: size * line}
	if right {
		p.Align = docx.Right
	}

	return p
}

func registerDOCX(view registerView, look pdfLook, name string) (docxFile, error) {
	title := "Księga intencji mszalnych – " + view.Period

	return buildDOCX(name, title, look, func(m textMeasurer) docx.Document {
		k := m.textScale()
		running := title
		if view.ParishName != "" {
			running += " · " + view.ParishName
		}
		doc := docx.Document{
			Page: docx.Page{
				Width: registerWidth, Height: registerHeight,
				Top: registerTop, Bottom: registerBottom, Left: registerSide, Right: registerSide,
				Header: 4 * mm, Footer: registerBottom,
			},
			FirstHeader: []docx.Paragraph{spacer(0)},
			Header:      []docx.Paragraph{{Runs: []docx.Run{{Text: running, Italic: true}}, Size: 8.5 * k, Line: 8.5 * k * 1.4, After: 4 * k}},
			Footer:      pageNumbers("", registerFootSize*k),
		}

		add := func(p docx.Paragraph) {
			p.KeepNext = true
			doc.Body = append(doc.Body, p)
		}
		if view.ParishName != "" {
			add(fitLine(view.ParishName, 10.5*k, 1.3, registerContent, docx.Run{Italic: true}, m))
		}
		if view.Address != "" {
			add(fitLine(view.Address, 8.5*k, 1.3, registerContent, docx.Run{}, m))
		}
		titleSize := 9 * k
		heading := fitLine("KSIĘGA INTENCJI MSZALNYCH", titleSize, 1.3, registerContent, docx.Run{Bold: true, Spacing: 0.32 * titleSize}, m)
		if len(doc.Body) > 0 {
			heading.Before = 4 * k
		}
		add(heading)
		period := fitLine(view.Period, 16*k, 1.2, registerContent, docx.Run{}, m)
		period.After = 8 * k
		add(period)

		doc.Body = append(doc.Body, registerTable(view, m))
		size := registerTextSize * k
		doc.Body = append(doc.Body, docx.Paragraph{
			Runs:   []docx.Run{{Text: view.Summary(), Bold: true}},
			Size:   size,
			Line:   size * 1.4,
			Before: 8 * k,
		})

		return doc
	})
}

func registerTable(view registerView, m textMeasurer) docx.Table {
	k := m.textScale()
	layout := newRegisterLayout(view, m)
	pad := registerPad * k
	thin := docx.Single(0.4)
	table := docx.Table{
		Widths:  layout.widths,
		Padding: docx.Padding{Top: pad, Bottom: pad, Left: pad, Right: pad},
		Borders: docx.Borders{Left: thin, Right: thin, InsideV: thin},
	}

	headSize := registerHeadSize * k
	head := docx.Row{Header: true, CantSplit: true}
	headBorders := docx.Borders{Top: docx.Single(0.8), Bottom: docx.Single(0.8)}
	for _, column := range registerColumns {
		head.Cells = append(head.Cells, docx.Cell{
			Paragraphs: []docx.Paragraph{tableCell(column.title, column.right, headSize, registerLine, docx.Run{Bold: true})},
			Borders:    headBorders,
			Padding:    padInside(table.Padding, headBorders),
		})
	}
	table.Rows = append(table.Rows, head)

	size := registerTextSize * k
	rowBorders := docx.Borders{Bottom: thin}
	rowPadding := padInside(table.Padding, rowBorders)
	for _, row := range view.Rows {
		content := docx.Paragraph{Size: size, Line: size * registerLine, Runs: intentionRuns(printedIntention{content: row.Content, outside: row.Outside}, 12.5*px*k)}
		cells := []docx.Cell{
			{Paragraphs: []docx.Paragraph{tableCell(strconv.Itoa(row.Number)+".", true, size, registerLine, docx.Run{})}},
			{Paragraphs: []docx.Paragraph{tableCell(row.Accepted, false, size, registerLine, docx.Run{})}},
			{Paragraphs: []docx.Paragraph{tableCell(row.Mass, false, size, registerLine, docx.Run{})}},
			{Paragraphs: []docx.Paragraph{content}},
			{Paragraphs: []docx.Paragraph{tableCell(row.Amount, true, size, registerLine, docx.Run{Italic: row.InSeries})}},
			{Paragraphs: []docx.Paragraph{tableCell("", false, size, registerLine, docx.Run{})}},
		}
		for i := range cells {
			cells[i].Borders, cells[i].Padding = rowBorders, rowPadding
		}
		table.Rows = append(table.Rows, docx.Row{CantSplit: true, Cells: cells})
	}

	return table
}

func receiptDOCX(view receiptView, look pdfLook, name string) (docxFile, error) {
	return buildDOCX(name, "Potwierdzenie przyjęcia intencji mszalnej", look, func(m textMeasurer) docx.Document {
		_, g := fitReceipt(view, m)
		k := g.scale
		doc := docx.Document{Page: docx.Page{
			Width: receiptPageSize.W, Height: receiptPageSize.H,
			Top: 18 * mm, Bottom: 5 * mm, Left: marginSide, Right: receiptPageSize.W - marginSide - contentWidth,
			Header: 5 * mm, Footer: 3 * mm,
		}}

		y := 18 * mm
		if view.ParishName != "" {
			size := 16 * k
			lines := wrappedLines(view.ParishName, size, 1.3, contentWidth, docx.Run{Italic: true}, m)
			for _, p := range lines {
				doc.Body = append(doc.Body, p)
			}
			y += float64(len(lines)) * size * 1.3
		}
		if view.Address != "" {
			size := 11 * k
			doc.Body = append(doc.Body, fitLine(view.Address, size, 1.3, contentWidth, docx.Run{}, m))
			y += size * 1.3
		}
		titleSize := 12 * k
		heading := fitLine("POTWIERDZENIE PRZYJĘCIA INTENCJI MSZALNEJ", titleSize, 1.3, contentWidth, docx.Run{Bold: true, Spacing: 0.3 * titleSize}, m)
		heading.Before = 14 * k
		doc.Body = append(doc.Body, heading)
		y += 14*k + titleSize*1.3

		rule := spacer(g.ruleY - y)
		rule.Indent, rule.IndentRight = contentWidth/3, contentWidth/3
		rule.Bottom = docx.Single(0.6)
		doc.Body = append(doc.Body, rule, spacer(g.rowsTop-g.ruleY))

		size := receiptSize * k
		table := docx.Table{Widths: []float64{g.labelWidth, contentWidth - g.labelWidth}}
		for _, row := range view.Lines {
			label := tableCell(row.Label, false, size, receiptLineHeight, docx.Run{Bold: true})
			value := tableCell(row.Value, false, size, receiptLineHeight, docx.Run{Italic: row.Italic})
			label.After, value.After = receiptRowGap*k, receiptRowGap*k
			table.Rows = append(table.Rows, docx.Row{CantSplit: true, Cells: []docx.Cell{{Paragraphs: []docx.Paragraph{label}}, {Paragraphs: []docx.Paragraph{value}}}})
		}
		doc.Body = append(doc.Body, table)

		sign := spacer(1)
		sign.Indent = contentWidth - 70*mm
		sign.Bottom = docx.Dotted(0.7)
		note := fitLine("pieczęć i podpis", 9.5*k, 1.3, 70*mm, docx.Run{Italic: true}, m)
		note.Indent, note.Before = contentWidth-70*mm, 4
		doc.Footer = []docx.Paragraph{sign, note}
		doc.Page.Footer = receiptPageSize.H - g.bottom

		return doc
	})
}
