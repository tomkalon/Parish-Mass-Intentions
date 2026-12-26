package web

import (
	"log"
	"strings"
	"unicode"

	"go-parafia/internal/funeral"
	"go-parafia/internal/settings"
)

// Every bold word is wrapped on its own, so that lines can be broken between words.
const (
	boldOn  = '\x02'
	boldOff = '\x03'
)

type boldPart struct {
	text string
	bold bool
}

func (h *handler) boldNames() map[int]string {
	setting, err := settings.Load(h.db)
	if err != nil {
		log.Printf("error loading settings: %v", err)
	}
	if !setting.PrintNamesBold {
		return nil
	}

	names, err := funeral.Names(h.db)
	if err != nil {
		log.Printf("error loading names of the deceased: %v", err)
	}

	return names
}

func boldContent(intention intentionView, names map[int]string) string {
	printed := printedContent(intention)
	flags := intention.Bold
	if flags == nil {
		flags = funeral.BoldFirstName(intention.Content, names[intention.DeceasedID])
	}
	if flags == nil {
		return printed
	}

	before, _, found := strings.Cut(printed, intention.Content)
	if !found {
		return printed
	}

	return markBold(printed, append(make([]bool, len([]rune(before))), flags...))
}

func markBold(text string, flags []bool) string {
	var b strings.Builder
	open := false
	for i, r := range []rune(text) {
		if r == boldOn || r == boldOff {
			continue
		}
		bold := i < len(flags) && flags[i] && (r == '\u00a0' || !unicode.IsSpace(r))
		if bold != open {
			if bold {
				b.WriteRune(boldOn)
			} else {
				b.WriteRune(boldOff)
			}
			open = bold
		}
		b.WriteRune(r)
	}
	if open {
		b.WriteRune(boldOff)
	}

	return b.String()
}

func boldParts(text string) []boldPart {
	var parts []boldPart
	bold := false
	for text != "" {
		end := strings.IndexAny(text, string(boldOn)+string(boldOff))
		if end < 0 {
			return append(parts, boldPart{text, bold})
		}
		if end > 0 {
			parts = append(parts, boldPart{text[:end], bold})
		}
		bold = rune(text[end]) == boldOn
		text = text[end+1:]
	}

	return parts
}

func (p boldPart) font() pdfFont {
	if p.bold {
		return fontBold
	}

	return fontRegular
}
