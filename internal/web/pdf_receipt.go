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
	receiptMinScale   = 0.7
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

func writeReceiptPDF(w io.Writer, view receiptView, look pdfLook) error {
	return writePDF(w, "Potwierdzenie przyjęcia intencji mszalnej", receiptPageSize, look, func(m textMeasurer) []pdfPage {
		return []pdfPage{layoutReceipt(view, m)}
	})
}

type receiptGeometry struct {
	scale      float64
	labelWidth float64
	ruleY      float64
	rowsTop    float64
	rowsBottom float64
	signY      float64
	bottom     float64
}

func layoutReceipt(view receiptView, m textMeasurer) pdfPage {
	page, _ := fitReceipt(view, m)

	return page
}

func fitReceipt(view receiptView, m textMeasurer) (pdfPage, receiptGeometry) {
	k := m.textScale()
	for {
		page, geometry := layoutReceiptAt(view, k, m)
		if geometry.bottom <= receiptPageSize.H-8*mm || k <= receiptMinScale {
			return page, geometry
		}
		k = max(k-0.05, receiptMinScale)
	}
}

func layoutReceiptAt(view receiptView, k float64, m textMeasurer) (pdfPage, receiptGeometry) {
	geometry := receiptGeometry{scale: k}
	var page pdfPage
	y := 18 * mm
	textSize := receiptSize * k

	if view.ParishName != "" {
		size := 16.0 * k
		for _, text := range wrapText(view.ParishName, contentWidth, contentWidth, func(s string) float64 { return m.width(s, fontItalic, size, 0) }) {
			page.Runs = append(page.Runs, centered(text, fontItalic, size, 0, y+baseline(size, 1.3), m))
			y += size * 1.3
		}
	}
	if view.Address != "" {
		size := 11.0 * k
		page.Runs = append(page.Runs, centered(view.Address, fontRegular, size, 0, y+baseline(size, 1.3), m))
		y += size * 1.3
	}
	y += 14 * k

	titleSize := 12.0 * k
	page.Runs = append(page.Runs, centered("POTWIERDZENIE PRZYJĘCIA INTENCJI MSZALNEJ", fontBold, titleSize, 0.3*titleSize, y+baseline(titleSize, 1.3), m))
	y += titleSize*1.3 + 10*k
	page.Rules = append(page.Rules, pdfRule{X1: marginSide + contentWidth/3, X2: marginSide + 2*contentWidth/3, Y: y, Width: 0.6})
	geometry.ruleY = y
	y += 18 * k

	line := textSize * receiptLineHeight
	labelWidth := receiptLabel * k
	for _, row := range view.Lines {
		labelWidth = max(labelWidth, m.width(row.Label, fontBold, textSize, 0)+16*k)
	}
	labelWidth = min(labelWidth, contentWidth/2)
	geometry.labelWidth = labelWidth
	valueX := marginSide + labelWidth
	valueWidth := marginSide + contentWidth - valueX

	wrapped := make([][]string, len(view.Lines))
	rowsHeight := 0.0
	for i, row := range view.Lines {
		font := fontRegular
		if row.Italic {
			font = fontItalic
		}
		wrapped[i] = wrapText(row.Value, valueWidth, valueWidth, func(s string) float64 { return m.width(s, font, textSize, 0) })
		rowsHeight += float64(len(wrapped[i]))*line + receiptRowGap*k
	}

	signArea := receiptPageSize.H - 22*mm - 30
	if free := signArea - y - rowsHeight; free > 0 {
		y += free / 3
	}
	geometry.rowsTop = y

	for i, row := range view.Lines {
		font := fontRegular
		if row.Italic {
			font = fontItalic
		}
		if row.Label != "" {
			page.Runs = append(page.Runs, pdfRun{X: marginSide, Baseline: y + baseline(textSize, receiptLineHeight), Font: fontBold, Size: textSize, Text: row.Label})
		}
		for j, text := range wrapped[i] {
			page.Runs = append(page.Runs, pdfRun{X: valueX, Baseline: y + baseline(textSize, receiptLineHeight) + float64(j)*line, Font: font, Size: textSize, Text: text})
		}
		y += float64(len(wrapped[i]))*line + receiptRowGap*k
	}

	geometry.rowsBottom = y
	signY := max(y+30, receiptPageSize.H-22*mm)
	geometry.signY = signY
	signLeft := marginSide + contentWidth - 70*mm
	page.Rules = append(page.Rules, pdfRule{X1: signLeft, X2: marginSide + contentWidth, Y: signY, Width: 0.7, Dotted: true})
	noteSize := 9.5 * k
	page.Runs = append(page.Runs, centeredIn("pieczęć i podpis", fontItalic, noteSize, 0, signY+4+baseline(noteSize, 1.3), signLeft, 70*mm, m))

	geometry.bottom = signY + 4 + noteSize*1.3

	return page, geometry
}
