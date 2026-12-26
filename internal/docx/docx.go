// Package docx writes simple Word documents: paragraphs, tables, a header and
// a footer with page numbers.
package docx

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
)

const (
	MM = 72.0 / 25.4

	ContentType = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
)

type Align int

const (
	Left Align = iota
	Center
	Right
)

type Page struct {
	Width, Height            float64
	Top, Bottom, Left, Right float64
	Header, Footer           float64
}

func (p Page) ContentWidth() float64 {
	return p.Width - p.Left - p.Right
}

type Font struct {
	Name     string
	Fallback string
	Panose   string
}

type Document struct {
	Title       string
	Font        Font
	Size        float64
	Page        Page
	Header      []Paragraph
	FirstHeader []Paragraph
	Footer      []Paragraph
	Body        []Block
}

type Block interface {
	writeBlock(b *builder)
}

type Line struct {
	Style string
	Width float64
	Space float64
	Color string
}

func Single(width float64) *Line { return &Line{Style: "single", Width: width} }

// Drawn is the width the line has in the file, rounded to an eighth of a point.
func (l *Line) Drawn() float64 {
	if l == nil {
		return 0
	}

	return float64(l.eighths()) / 8
}

func (l *Line) eighths() int {
	return max(2, min(96, int(l.Width*8+0.5)))
}
func Double(width float64) *Line { return &Line{Style: "double", Width: width} }
func Dotted(width float64) *Line { return &Line{Style: "dotted", Width: width} }

type Tab struct {
	Pos    float64
	Right  bool
	Dotted bool
}

type Run struct {
	Text      string
	Bold      bool
	Italic    bool
	SmallCaps bool
	Size      float64
	Spacing   float64
	Tab       bool
	Field     string
}

type Paragraph struct {
	Runs            []Run
	Align           Align
	Before, After   float64
	Line            float64
	Indent          float64
	IndentRight     float64
	Hanging         float64
	Tabs            []Tab
	Top, Bottom     *Line
	KeepNext        bool
	KeepLines       bool
	PageBreakBefore bool
	Size            float64
}

type Padding struct {
	Top, Bottom, Left, Right float64
}

type Borders struct {
	Top, Bottom, Left, Right, InsideH, InsideV *Line
}

type Table struct {
	Widths  []float64
	Rows    []Row
	Padding Padding
	Borders Borders
}

type Row struct {
	Cells     []Cell
	Header    bool
	CantSplit bool
}

type Cell struct {
	Paragraphs []Paragraph
	Span       int
	Borders    Borders
	Padding    *Padding
	Shade      string
}

func (p Paragraph) writeBlock(b *builder) { b.paragraph(p) }
func (t Table) writeBlock(b *builder)     { b.table(t) }

func Write(w io.Writer, doc Document) error {
	parts := []struct {
		name string
		data string
	}{
		{"[Content_Types].xml", contentTypes(doc)},
		{"_rels/.rels", packageRels},
		{"docProps/core.xml", coreProps(doc.Title)},
		{"docProps/app.xml", appProps},
		{"word/_rels/document.xml.rels", documentRels(doc)},
		{"word/document.xml", documentXML(doc)},
		{"word/styles.xml", stylesXML(doc)},
		{"word/settings.xml", settingsXML},
		{"word/fontTable.xml", fontTableXML(doc.Font)},
	}
	if len(doc.Header) > 0 || doc.FirstHeader != nil {
		parts = append(parts, struct{ name, data string }{"word/header1.xml", headerXML("hdr", doc.Header)})
	}
	if len(doc.FirstHeader) > 0 {
		parts = append(parts, struct{ name, data string }{"word/header2.xml", headerXML("hdr", doc.FirstHeader)})
	}
	if len(doc.Footer) > 0 {
		parts = append(parts, struct{ name, data string }{"word/footer1.xml", headerXML("ftr", doc.Footer)})
	}

	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	for _, part := range parts {
		f, err := z.CreateHeader(&zip.FileHeader{Name: part.name, Method: zip.Deflate, Modified: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)})
		if err != nil {
			return fmt.Errorf("adding %s: %w", part.name, err)
		}
		_, err = io.WriteString(f, part.data)
		if err != nil {
			return fmt.Errorf("writing %s: %w", part.name, err)
		}
	}
	err := z.Close()
	if err != nil {
		return fmt.Errorf("closing docx: %w", err)
	}

	_, err = buf.WriteTo(w)
	return err
}

const (
	nsW   = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"
	nsR   = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"
	xmlPI = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n"
)

func contentTypes(doc Document) string {
	var b strings.Builder
	b.WriteString(xmlPI)
	b.WriteString(`<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">`)
	b.WriteString(`<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>`)
	b.WriteString(`<Default Extension="xml" ContentType="application/xml"/>`)
	b.WriteString(`<Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/>`)
	b.WriteString(`<Override PartName="/word/styles.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.styles+xml"/>`)
	b.WriteString(`<Override PartName="/word/settings.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.settings+xml"/>`)
	b.WriteString(`<Override PartName="/word/fontTable.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.fontTable+xml"/>`)
	if len(doc.Header) > 0 || doc.FirstHeader != nil {
		b.WriteString(`<Override PartName="/word/header1.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.header+xml"/>`)
	}
	if len(doc.FirstHeader) > 0 {
		b.WriteString(`<Override PartName="/word/header2.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.header+xml"/>`)
	}
	if len(doc.Footer) > 0 {
		b.WriteString(`<Override PartName="/word/footer1.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.footer+xml"/>`)
	}
	b.WriteString(`<Override PartName="/docProps/core.xml" ContentType="application/vnd.openxmlformats-package.core-properties+xml"/>`)
	b.WriteString(`<Override PartName="/docProps/app.xml" ContentType="application/vnd.openxmlformats-officedocument.extended-properties+xml"/>`)
	b.WriteString(`</Types>`)

	return b.String()
}

const packageRels = xmlPI + `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
	`<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/>` +
	`<Relationship Id="rId2" Type="http://schemas.openxmlformats.org/package/2006/relationships/metadata/core-properties" Target="docProps/core.xml"/>` +
	`<Relationship Id="rId3" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/extended-properties" Target="docProps/app.xml"/>` +
	`</Relationships>`

const appProps = xmlPI + `<Properties xmlns="http://schemas.openxmlformats.org/officeDocument/2006/extended-properties"><Application>Go Parafia</Application></Properties>`

func coreProps(title string) string {
	return xmlPI + `<cp:coreProperties xmlns:cp="http://schemas.openxmlformats.org/package/2006/metadata/core-properties" xmlns:dc="http://purl.org/dc/elements/1.1/">` +
		`<dc:title>` + escape(title) + `</dc:title><dc:creator>Go Parafia</dc:creator><dc:language>pl-PL</dc:language></cp:coreProperties>`
}

func documentRels(doc Document) string {
	var b strings.Builder
	b.WriteString(xmlPI)
	b.WriteString(`<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">`)
	b.WriteString(`<Relationship Id="rIdStyles" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles" Target="styles.xml"/>`)
	b.WriteString(`<Relationship Id="rIdSettings" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/settings" Target="settings.xml"/>`)
	b.WriteString(`<Relationship Id="rIdFonts" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/fontTable" Target="fontTable.xml"/>`)
	if len(doc.Header) > 0 || doc.FirstHeader != nil {
		b.WriteString(`<Relationship Id="rIdHeader" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/header" Target="header1.xml"/>`)
	}
	if len(doc.FirstHeader) > 0 {
		b.WriteString(`<Relationship Id="rIdFirstHeader" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/header" Target="header2.xml"/>`)
	}
	if len(doc.Footer) > 0 {
		b.WriteString(`<Relationship Id="rIdFooter" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/footer" Target="footer1.xml"/>`)
	}
	b.WriteString(`</Relationships>`)

	return b.String()
}

func documentXML(doc Document) string {
	b := &builder{}
	b.WriteString(xmlPI)
	b.WriteString(`<w:document xmlns:w="` + nsW + `" xmlns:r="` + nsR + `"><w:body>`)
	for _, block := range doc.Body {
		block.writeBlock(b)
	}
	b.section(doc)
	b.WriteString(`</w:body></w:document>`)

	return b.String()
}

func headerXML(tag string, paragraphs []Paragraph) string {
	b := &builder{}
	b.WriteString(xmlPI)
	b.WriteString(`<w:` + tag + ` xmlns:w="` + nsW + `" xmlns:r="` + nsR + `">`)
	if len(paragraphs) == 0 {
		paragraphs = []Paragraph{{}}
	}
	for _, p := range paragraphs {
		b.paragraph(p)
	}
	b.WriteString(`</w:` + tag + `>`)

	return b.String()
}

func stylesXML(doc Document) string {
	size := doc.Size
	if size <= 0 {
		size = 11
	}
	font := fontAttrs(doc.Font.Name)

	return xmlPI + `<w:styles xmlns:w="` + nsW + `">` +
		`<w:docDefaults><w:rPrDefault><w:rPr><w:rFonts ` + font + `/>` +
		`<w:sz w:val="` + halfPoints(size) + `"/><w:szCs w:val="` + halfPoints(size) + `"/><w:lang w:val="pl-PL" w:eastAsia="pl-PL" w:bidi="ar-SA"/></w:rPr></w:rPrDefault>` +
		`<w:pPrDefault><w:pPr><w:spacing w:before="0" w:after="0" w:line="240" w:lineRule="auto"/></w:pPr></w:pPrDefault></w:docDefaults>` +
		`<w:style w:type="paragraph" w:default="1" w:styleId="Normal"><w:name w:val="Normal"/><w:qFormat/></w:style>` +
		`<w:style w:type="character" w:default="1" w:styleId="DefaultParagraphFont"><w:name w:val="Default Paragraph Font"/><w:uiPriority w:val="1"/><w:semiHidden/><w:unhideWhenUsed/></w:style>` +
		`<w:style w:type="table" w:default="1" w:styleId="TableNormal"><w:name w:val="Normal Table"/><w:uiPriority w:val="99"/><w:semiHidden/><w:unhideWhenUsed/>` +
		`<w:tblPr><w:tblInd w:w="0" w:type="dxa"/><w:tblCellMar><w:top w:w="0" w:type="dxa"/><w:left w:w="108" w:type="dxa"/><w:bottom w:w="0" w:type="dxa"/><w:right w:w="108" w:type="dxa"/></w:tblCellMar></w:tblPr></w:style>` +
		`<w:style w:type="paragraph" w:styleId="Header"><w:name w:val="header"/><w:basedOn w:val="Normal"/></w:style>` +
		`<w:style w:type="paragraph" w:styleId="Footer"><w:name w:val="footer"/><w:basedOn w:val="Normal"/></w:style>` +
		`</w:styles>`
}

const settingsXML = xmlPI + `<w:settings xmlns:w="` + nsW + `">` +
	`<w:defaultTabStop w:val="708"/><w:hyphenationZone w:val="425"/><w:characterSpacingControl w:val="doNotCompress"/>` +
	`<w:compat><w:compatSetting w:name="compatibilityMode" w:uri="http://schemas.microsoft.com/office/word" w:val="15"/></w:compat>` +
	`</w:settings>`

func fontTableXML(font Font) string {
	var b strings.Builder
	b.WriteString(xmlPI)
	b.WriteString(`<w:fonts xmlns:w="` + nsW + `">`)
	b.WriteString(`<w:font w:name="` + escape(font.Name) + `">`)
	if font.Fallback != "" && font.Fallback != font.Name {
		b.WriteString(`<w:altName w:val="` + escape(font.Fallback) + `"/>`)
	}
	if font.Panose != "" {
		b.WriteString(`<w:panose1 w:val="` + font.Panose + `"/>`)
	}
	b.WriteString(`<w:charset w:val="EE"/><w:family w:val="roman"/><w:pitch w:val="variable"/></w:font>`)
	if font.Fallback != "" && font.Fallback != font.Name {
		b.WriteString(`<w:font w:name="` + escape(font.Fallback) + `"><w:charset w:val="EE"/><w:family w:val="roman"/><w:pitch w:val="variable"/></w:font>`)
	}
	b.WriteString(`</w:fonts>`)

	return b.String()
}

type builder struct {
	strings.Builder
}

func (b *builder) section(doc Document) {
	page := doc.Page
	b.WriteString(`<w:sectPr>`)
	if len(doc.Header) > 0 || doc.FirstHeader != nil {
		b.WriteString(`<w:headerReference w:type="default" r:id="rIdHeader"/>`)
	}
	if len(doc.FirstHeader) > 0 {
		b.WriteString(`<w:headerReference w:type="first" r:id="rIdFirstHeader"/>`)
	}
	if len(doc.Footer) > 0 {
		b.WriteString(`<w:footerReference w:type="default" r:id="rIdFooter"/>`)
		if doc.FirstHeader != nil {
			b.WriteString(`<w:footerReference w:type="first" r:id="rIdFooter"/>`)
		}
	}
	b.WriteString(`<w:pgSz w:w="` + twips(page.Width) + `" w:h="` + twips(page.Height) + `"`)
	if page.Width > page.Height {
		b.WriteString(` w:orient="landscape"`)
	}
	b.WriteString(`/>`)
	b.WriteString(`<w:pgMar w:top="` + twips(page.Top) + `" w:right="` + twips(page.Right) + `" w:bottom="` + twips(page.Bottom) + `" w:left="` + twips(page.Left) +
		`" w:header="` + twips(page.Header) + `" w:footer="` + twips(page.Footer) + `" w:gutter="0"/>`)
	if doc.FirstHeader != nil {
		b.WriteString(`<w:titlePg/>`)
	}
	b.WriteString(`</w:sectPr>`)
}

func (b *builder) paragraph(p Paragraph) {
	b.WriteString(`<w:p><w:pPr>`)
	if p.KeepNext {
		b.WriteString(`<w:keepNext/>`)
	}
	if p.KeepLines {
		b.WriteString(`<w:keepLines/>`)
	}
	if p.PageBreakBefore {
		b.WriteString(`<w:pageBreakBefore/>`)
	}
	if p.Top != nil || p.Bottom != nil {
		b.WriteString(`<w:pBdr>`)
		b.border("top", p.Top)
		b.border("bottom", p.Bottom)
		b.WriteString(`</w:pBdr>`)
	}
	if len(p.Tabs) > 0 {
		b.WriteString(`<w:tabs>`)
		for _, tab := range p.Tabs {
			kind := "left"
			if tab.Right {
				kind = "right"
			}
			b.WriteString(`<w:tab w:val="` + kind + `"`)
			if tab.Dotted {
				b.WriteString(` w:leader="dot"`)
			}
			b.WriteString(` w:pos="` + twips(tab.Pos) + `"/>`)
		}
		b.WriteString(`</w:tabs>`)
	}
	b.WriteString(`<w:spacing w:before="` + twips(p.Before) + `" w:after="` + twips(p.After) + `"`)
	if p.Line > 0 {
		b.WriteString(` w:line="` + twips(p.Line) + `" w:lineRule="exact"`)
	}
	b.WriteString(`/>`)
	if p.Indent != 0 || p.IndentRight != 0 || p.Hanging != 0 {
		b.WriteString(`<w:ind w:left="` + twips(p.Indent) + `" w:right="` + twips(p.IndentRight) + `"`)
		if p.Hanging > 0 {
			b.WriteString(` w:hanging="` + twips(p.Hanging) + `"`)
		}
		b.WriteString(`/>`)
	}
	switch p.Align {
	case Center:
		b.WriteString(`<w:jc w:val="center"/>`)
	case Right:
		b.WriteString(`<w:jc w:val="right"/>`)
	}
	if p.Size > 0 {
		b.WriteString(`<w:rPr><w:sz w:val="` + halfPoints(p.Size) + `"/><w:szCs w:val="` + halfPoints(p.Size) + `"/></w:rPr>`)
	}
	b.WriteString(`</w:pPr>`)
	for _, run := range p.Runs {
		b.run(run, p.Size)
	}
	b.WriteString(`</w:p>`)
}

func (b *builder) run(r Run, size float64) {
	if r.Size > 0 {
		size = r.Size
	}
	props := ""
	if r.Bold {
		props += `<w:b/><w:bCs/>`
	}
	if r.Italic {
		props += `<w:i/><w:iCs/>`
	}
	if r.SmallCaps {
		props += `<w:smallCaps/>`
	}
	if r.Spacing != 0 {
		props += `<w:spacing w:val="` + twips(r.Spacing) + `"/>`
	}
	if size > 0 {
		props += `<w:sz w:val="` + halfPoints(size) + `"/><w:szCs w:val="` + halfPoints(size) + `"/>`
	}
	if props != "" {
		props = `<w:rPr>` + props + `</w:rPr>`
	}

	switch {
	case r.Field != "":
		b.WriteString(`<w:r>` + props + `<w:fldChar w:fldCharType="begin"/></w:r>`)
		b.WriteString(`<w:r>` + props + `<w:instrText xml:space="preserve"> ` + escape(r.Field) + ` </w:instrText></w:r>`)
		b.WriteString(`<w:r>` + props + `<w:fldChar w:fldCharType="separate"/></w:r>`)
		b.WriteString(`<w:r>` + props + `<w:t>1</w:t></w:r>`)
		b.WriteString(`<w:r>` + props + `<w:fldChar w:fldCharType="end"/></w:r>`)
	case r.Tab:
		b.WriteString(`<w:r>` + props + `<w:tab/></w:r>`)
	default:
		b.WriteString(`<w:r>` + props + `<w:t xml:space="preserve">` + escape(r.Text) + `</w:t></w:r>`)
	}
}

func (b *builder) border(side string, line *Line) {
	if line == nil {
		return
	}
	color := line.Color
	if color == "" {
		color = "000000"
	}
	b.WriteString(`<w:` + side + ` w:val="` + line.Style + `" w:sz="` + strconv.Itoa(line.eighths()) + `" w:space="` + strconv.Itoa(int(line.Space+0.5)) + `" w:color="` + color + `"/>`)
}

func (b *builder) borders(tag string, br Borders, table bool) {
	if br == (Borders{}) {
		return
	}
	b.WriteString(`<w:` + tag + `>`)
	b.border("top", br.Top)
	b.border("left", br.Left)
	b.border("bottom", br.Bottom)
	b.border("right", br.Right)
	if table {
		b.border("insideH", br.InsideH)
		b.border("insideV", br.InsideV)
	}
	b.WriteString(`</w:` + tag + `>`)
}

func (b *builder) padding(tag string, p Padding) {
	b.WriteString(`<w:` + tag + `><w:top w:w="` + twips(p.Top) + `" w:type="dxa"/><w:left w:w="` + twips(p.Left) + `" w:type="dxa"/>` +
		`<w:bottom w:w="` + twips(p.Bottom) + `" w:type="dxa"/><w:right w:w="` + twips(p.Right) + `" w:type="dxa"/></w:` + tag + `>`)
}

func (b *builder) table(t Table) {
	total := 0.0
	for _, width := range t.Widths {
		total += width
	}

	b.WriteString(`<w:tbl><w:tblPr><w:tblW w:w="` + twips(total) + `" w:type="dxa"/><w:tblInd w:w="0" w:type="dxa"/>`)
	b.borders("tblBorders", t.Borders, true)
	b.WriteString(`<w:tblLayout w:type="fixed"/>`)
	b.padding("tblCellMar", t.Padding)
	b.WriteString(`<w:tblLook w:val="0000" w:firstRow="0" w:lastRow="0" w:firstColumn="0" w:lastColumn="0" w:noHBand="1" w:noVBand="1"/></w:tblPr>`)
	b.WriteString(`<w:tblGrid>`)
	for _, width := range t.Widths {
		b.WriteString(`<w:gridCol w:w="` + twips(width) + `"/>`)
	}
	b.WriteString(`</w:tblGrid>`)

	for _, row := range t.Rows {
		b.WriteString(`<w:tr>`)
		if row.Header || row.CantSplit {
			b.WriteString(`<w:trPr>`)
			if row.CantSplit {
				b.WriteString(`<w:cantSplit/>`)
			}
			if row.Header {
				b.WriteString(`<w:tblHeader/>`)
			}
			b.WriteString(`</w:trPr>`)
		}
		column := 0
		for _, cell := range row.Cells {
			span := max(cell.Span, 1)
			width := 0.0
			for i := column; i < column+span && i < len(t.Widths); i++ {
				width += t.Widths[i]
			}
			column += span

			b.WriteString(`<w:tc><w:tcPr><w:tcW w:w="` + twips(width) + `" w:type="dxa"/>`)
			if span > 1 {
				b.WriteString(`<w:gridSpan w:val="` + strconv.Itoa(span) + `"/>`)
			}
			b.borders("tcBorders", cell.Borders, false)
			if cell.Shade != "" {
				b.WriteString(`<w:shd w:val="clear" w:color="auto" w:fill="` + cell.Shade + `"/>`)
			}
			if cell.Padding != nil {
				b.padding("tcMar", *cell.Padding)
			}
			b.WriteString(`</w:tcPr>`)
			paragraphs := cell.Paragraphs
			if len(paragraphs) == 0 {
				paragraphs = []Paragraph{{}}
			}
			for _, p := range paragraphs {
				b.paragraph(p)
			}
			b.WriteString(`</w:tc>`)
		}
		b.WriteString(`</w:tr>`)
	}
	b.WriteString(`</w:tbl>`)
}

func fontAttrs(name string) string {
	n := escape(name)
	return `w:ascii="` + n + `" w:hAnsi="` + n + `" w:eastAsia="` + n + `" w:cs="` + n + `"`
}

func twips(pt float64) string {
	return strconv.Itoa(int(pt*20 + 0.5))
}

func halfPoints(pt float64) string {
	return strconv.Itoa(max(2, int(pt*2+0.01)))
}

func escape(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s))

	return b.String()
}
