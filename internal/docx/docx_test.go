package docx

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"io"
	"strings"
	"testing"
)

func unpack(t *testing.T, doc Document) map[string]string {
	t.Helper()

	var buf bytes.Buffer
	if err := Write(&buf, doc); err != nil {
		t.Fatalf("Write: %v", err)
	}
	z, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatalf("not a zip: %v", err)
	}

	parts := make(map[string]string)
	for _, f := range z.File {
		if strings.HasSuffix(f.Name, "/") {
			t.Errorf("folder entry %q: Word refuses such files in some places", f.Name)
		}
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(r)
		if err != nil {
			t.Fatalf("reading %s: %v", f.Name, err)
		}
		parts[f.Name] = string(data)

		decoder := xml.NewDecoder(bytes.NewReader(data))
		for {
			_, err := decoder.Token()
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatalf("%s is not well-formed XML: %v", f.Name, err)
			}
		}
	}

	return parts
}

func simple() Document {
	return Document{
		Title: "Intencje & <test>",
		Font:  Font{Name: "Liberation Serif", Fallback: "Times New Roman", Panose: "02020603050405020304"},
		Size:  11,
		Page:  Page{Width: 595, Height: 842, Top: 34, Bottom: 28, Left: 42.5, Right: 42.5, Header: 14, Footer: 10},
		Body:  []Block{Paragraph{Runs: []Run{{Text: "Za parafian"}}}},
	}
}

func TestMinimalDocumentHasEveryPart(t *testing.T) {
	parts := unpack(t, simple())

	for _, name := range []string{"[Content_Types].xml", "_rels/.rels", "docProps/core.xml", "docProps/app.xml", "word/_rels/document.xml.rels", "word/document.xml", "word/styles.xml", "word/settings.xml", "word/fontTable.xml"} {
		if _, ok := parts[name]; !ok {
			t.Errorf("no %s", name)
		}
	}
	for _, name := range []string{"word/header1.xml", "word/header2.xml", "word/footer1.xml"} {
		if _, ok := parts[name]; ok {
			t.Errorf("%s written for a document without headers and footers", name)
		}
	}

	if !strings.Contains(parts["docProps/core.xml"], "<dc:title>Intencje &amp; &lt;test&gt;</dc:title>") {
		t.Errorf("title not escaped: %s", parts["docProps/core.xml"])
	}
	if !strings.Contains(parts["word/styles.xml"], `<w:rFonts w:ascii="Liberation Serif"`) || !strings.Contains(parts["word/styles.xml"], `<w:lang w:val="pl-PL"`) {
		t.Errorf("styles without the font or Polish language: %s", parts["word/styles.xml"])
	}
	if !strings.Contains(parts["word/fontTable.xml"], `<w:altName w:val="Times New Roman"/><w:panose1 w:val="02020603050405020304"/>`) {
		t.Errorf("font table without the fallback: %s", parts["word/fontTable.xml"])
	}
	document := parts["word/document.xml"]
	for _, want := range []string{
		`<w:t xml:space="preserve">Za parafian</w:t>`,
		`<w:pgSz w:w="11900" w:h="16840"/>`,
		`<w:pgMar w:top="680" w:right="850" w:bottom="560" w:left="850" w:header="280" w:footer="200" w:gutter="0"/>`,
	} {
		if !strings.Contains(document, want) {
			t.Errorf("document has no %s:\n%s", want, document)
		}
	}
}

func TestLandscapeHeadersAndPageNumbers(t *testing.T) {
	doc := simple()
	doc.Page.Width, doc.Page.Height = 842, 595
	doc.FirstHeader = []Paragraph{{}}
	doc.Header = []Paragraph{{Runs: []Run{{Text: "ciąg dalszy", Italic: true}}}}
	doc.Footer = []Paragraph{{Align: Center, Size: 8, Runs: []Run{{Text: "str. "}, {Field: "PAGE"}, {Text: " z "}, {Field: "NUMPAGES"}}}}

	parts := unpack(t, doc)
	document := parts["word/document.xml"]
	for _, want := range []string{
		`<w:headerReference w:type="default" r:id="rIdHeader"/>`,
		`<w:headerReference w:type="first" r:id="rIdFirstHeader"/>`,
		`<w:footerReference w:type="default" r:id="rIdFooter"/>`,
		`<w:footerReference w:type="first" r:id="rIdFooter"/>`,
		`w:orient="landscape"`,
		`<w:titlePg/>`,
	} {
		if !strings.Contains(document, want) {
			t.Errorf("document has no %s", want)
		}
	}
	footer := parts["word/footer1.xml"]
	for _, want := range []string{`<w:instrText xml:space="preserve"> PAGE </w:instrText>`, `<w:instrText xml:space="preserve"> NUMPAGES </w:instrText>`, `<w:fldChar w:fldCharType="separate"/>`, `<w:sz w:val="16"/>`} {
		if !strings.Contains(footer, want) {
			t.Errorf("footer has no %s:\n%s", want, footer)
		}
	}
	if !strings.Contains(parts["word/header1.xml"], "ciąg dalszy") {
		t.Error("running header lost its text")
	}
	for _, part := range []string{"word/header1.xml", "word/header2.xml", "word/footer1.xml"} {
		if !strings.Contains(parts["[Content_Types].xml"], `PartName="/`+part+`"`) || !strings.Contains(parts["word/_rels/document.xml.rels"], `Target="`+strings.TrimPrefix(part, "word/")+`"`) {
			t.Errorf("%s is not registered", part)
		}
	}
}

func TestParagraphAndTableFormatting(t *testing.T) {
	doc := simple()
	doc.Body = []Block{
		Paragraph{
			Runs:            []Run{{Tab: true}, {Text: "18:00", Bold: true}, {Tab: true}, {Text: "poza parafią · ", SmallCaps: true, Spacing: 0.5, Size: 9.4}, {Text: "+ Jan"}},
			Line:            14.2,
			Before:          3,
			Indent:          40,
			Hanging:         40,
			Tabs:            []Tab{{Pos: 30, Right: true}, {Pos: 40}, {Pos: 300, Right: true, Dotted: true}},
			Bottom:          Double(0.75),
			KeepNext:        true,
			PageBreakBefore: true,
			Align:           Center,
		},
		Table{
			Widths:  []float64{50, 100},
			Padding: Padding{Top: 5, Bottom: 5},
			Borders: Borders{Left: Single(0.4), InsideV: Single(0.4)},
			Rows: []Row{
				{Header: true, CantSplit: true, Cells: []Cell{{Span: 2, Borders: Borders{Bottom: Single(0.8)}, Paragraphs: []Paragraph{{Runs: []Run{{Text: "Lp."}}}}}}},
				{Cells: []Cell{{Padding: &Padding{Bottom: 4.6}}, {}}},
			},
		},
	}

	document := unpack(t, doc)["word/document.xml"]
	for _, want := range []string{
		`<w:keepNext/><w:pageBreakBefore/><w:pBdr><w:bottom w:val="double" w:sz="6" w:space="0" w:color="000000"/></w:pBdr>`,
		`<w:tab w:val="right" w:pos="600"/><w:tab w:val="left" w:pos="800"/><w:tab w:val="right" w:leader="dot" w:pos="6000"/>`,
		`<w:spacing w:before="60" w:after="0" w:line="284" w:lineRule="exact"/>`,
		`<w:ind w:left="800" w:right="0" w:hanging="800"/>`,
		`<w:jc w:val="center"/>`,
		`<w:rPr><w:b/><w:bCs/></w:rPr><w:t xml:space="preserve">18:00</w:t>`,
		`<w:rPr><w:smallCaps/><w:spacing w:val="10"/><w:sz w:val="18"/><w:szCs w:val="18"/></w:rPr>`,
		`<w:tblW w:w="3000" w:type="dxa"/>`,
		`<w:tblBorders><w:left w:val="single" w:sz="3" w:space="0" w:color="000000"/><w:insideV w:val="single" w:sz="3" w:space="0" w:color="000000"/></w:tblBorders>`,
		`<w:tblLayout w:type="fixed"/>`,
		`<w:gridCol w:w="1000"/><w:gridCol w:w="2000"/>`,
		`<w:trPr><w:cantSplit/><w:tblHeader/></w:trPr>`,
		`<w:tcW w:w="3000" w:type="dxa"/><w:gridSpan w:val="2"/><w:tcBorders><w:bottom w:val="single" w:sz="6"`,
		`<w:tcMar><w:top w:w="0" w:type="dxa"/><w:left w:w="0" w:type="dxa"/><w:bottom w:w="92" w:type="dxa"/><w:right w:w="0" w:type="dxa"/></w:tcMar>`,
	} {
		if !strings.Contains(document, want) {
			t.Errorf("document has no %s", want)
		}
	}
	if strings.Count(document, "<w:tc>") != 3 || strings.Count(document, "<w:p>") != 4 {
		t.Errorf("cells %d, paragraphs %d; want 3 cells and an empty paragraph in each empty cell", strings.Count(document, "<w:tc>"), strings.Count(document, "<w:p>"))
	}
}

func TestSizesNeverGrow(t *testing.T) {
	for pt, want := range map[float64]string{10.125: "20", 10.875: "21", 9.75: "19", 10.5: "21", 12: "24", 0.2: "2"} {
		if got := halfPoints(pt); got != want {
			t.Errorf("halfPoints(%v) = %s, want %s", pt, got, want)
		}
	}
	if got := Single(0.4).Drawn(); got != 0.375 {
		t.Errorf("0.4 pt line is drawn as %v pt, want 0.375", got)
	}
	if got := (*Line)(nil).Drawn(); got != 0 {
		t.Errorf("no line drawn as %v", got)
	}
}

func TestSpecialCharactersAreEscaped(t *testing.T) {
	doc := simple()
	doc.Font.Name = `Font "A" & B`
	doc.Body = []Block{Paragraph{Runs: []Run{{Text: `+ Jan & Anna <Kowalscy> "od dzieci"`}}}}

	parts := unpack(t, doc)
	if !strings.Contains(parts["word/document.xml"], `+ Jan &amp; Anna &lt;Kowalscy&gt; &#34;od dzieci&#34;`) {
		t.Errorf("text not escaped: %s", parts["word/document.xml"])
	}
	if !strings.Contains(parts["word/fontTable.xml"], `w:name="Font &#34;A&#34; &amp; B"`) {
		t.Errorf("font name not escaped: %s", parts["word/fontTable.xml"])
	}
}
