package main

import (
	"path/filepath"
	"strings"
)

type saveDialog struct {
	title   string
	display string
	pattern string
}

func saveDialogFor(name string) saveDialog {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".pdf":
		return saveDialog{title: "Zapisz plik PDF", display: "Dokument PDF (*.pdf)", pattern: "*.pdf"}
	case ".docx":
		return saveDialog{title: "Zapisz do DOCX", display: "Dokument Word (*.docx)", pattern: "*.docx"}
	default:
		return saveDialog{title: "Eksport danych", display: "Kopia danych Go Parafia (*.db)", pattern: "*.db"}
	}
}
