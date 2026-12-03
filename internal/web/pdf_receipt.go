package web

import (
	"io"
	"strings"
	"time"

	"github.com/signintech/gopdf"
)

var receiptPageSize = &gopdf.Rect{W: gopdf.PageSizeA5.H, H: gopdf.PageSizeA5.W}

const (
	receiptLabel      = 110.0
	receiptSize       = 14.0
	receiptLineHeight = 1.4
	receiptRowGap     = 8.0
)

type receiptView struct {
	ParishName string
	Address    string
	Lines      []receiptLine
}

type receiptLine struct {
	Label  string
	Value  string
	Italic bool
}

func longDate(day time.Time) string {
	return dateInWords(day) + " " + day.Format("2006") + " r."
}

func massInWords(at time.Time) string {
	return strings.ToLower(weekdayNames[at.Weekday()]) + ", " + longDate(at) + ", godz. " + clockLabel(at)
}

func writeReceiptPDF(w io.Writer, view receiptView) error {
	return writePDF(w, "Potwierdzenie przyjęcia intencji mszalnej", receiptPageSize, func(m textMeasurer) []pdfPage {
		return []pdfPage{layoutReceipt(view, m)}
	})
}

func layoutReceipt(view receiptView, m textMeasurer) pdfPage {
	var page pdfPage
	y := 18 * mm

	if view.ParishName != "" {
		size := 16.0
		for _, text := range wrapText(view.ParishName, contentWidth, contentWidth, func(s string) float64 { return m.width(s, fontItalic, size, 0) }) {
			page.Runs = append(page.Runs, centered(text, fontItalic, size, 0, y+baseline(size, 1.3), m))
			y += size * 1.3
		}
	}
	if view.Address != "" {
		size := 11.0
		page.Runs = append(page.Runs, centered(view.Address, fontRegular, size, 0, y+baseline(size, 1.3), m))
		y += size * 1.3
	}
	y += 14

	titleSize := 12.0
	page.Runs = append(page.Runs, centered("POTWIERDZENIE PRZYJĘCIA INTENCJI MSZALNEJ", fontBold, titleSize, 0.3*titleSize, y+baseline(titleSize, 1.3), m))
	y += titleSize*1.3 + 10
	page.Rules = append(page.Rules, pdfRule{X1: marginSide + contentWidth/3, X2: marginSide + 2*contentWidth/3, Y: y, Width: 0.6})
	y += 18

	line := receiptSize * receiptLineHeight
	labelWidth := receiptLabel
	for _, row := range view.Lines {
		labelWidth = max(labelWidth, m.width(row.Label, fontBold, receiptSize, 0)+16)
	}
	valueX := marginSide + labelWidth
	valueWidth := marginSide + contentWidth - valueX

	wrapped := make([][]string, len(view.Lines))
	rowsHeight := 0.0
	for i, row := range view.Lines {
		font := fontRegular
		if row.Italic {
			font = fontItalic
		}
		wrapped[i] = wrapText(row.Value, valueWidth, valueWidth, func(s string) float64 { return m.width(s, font, receiptSize, 0) })
		rowsHeight += float64(len(wrapped[i]))*line + receiptRowGap
	}

	signArea := receiptPageSize.H - 22*mm - 30
	if free := signArea - y - rowsHeight; free > 0 {
		y += free / 3
	}

	for i, row := range view.Lines {
		font := fontRegular
		if row.Italic {
			font = fontItalic
		}
		if row.Label != "" {
			page.Runs = append(page.Runs, pdfRun{X: marginSide, Baseline: y + baseline(receiptSize, receiptLineHeight), Font: fontBold, Size: receiptSize, Text: row.Label})
		}
		for j, text := range wrapped[i] {
			page.Runs = append(page.Runs, pdfRun{X: valueX, Baseline: y + baseline(receiptSize, receiptLineHeight) + float64(j)*line, Font: font, Size: receiptSize, Text: text})
		}
		y += float64(len(wrapped[i]))*line + receiptRowGap
	}

	signY := max(y+30, receiptPageSize.H-22*mm)
	signLeft := marginSide + contentWidth - 70*mm
	page.Rules = append(page.Rules, pdfRule{X1: signLeft, X2: marginSide + contentWidth, Y: signY, Width: 0.7, Dotted: true})
	noteSize := 9.5
	page.Runs = append(page.Runs, centeredIn("pieczęć i podpis", fontItalic, noteSize, 0, signY+4+baseline(noteSize, 1.3), signLeft, 70*mm, m))

	return page
}
