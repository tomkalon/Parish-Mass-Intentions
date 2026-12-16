package main

import "testing"

func TestSaveDialogMatchesTheFile(t *testing.T) {
	tests := []struct {
		name    string
		pattern string
		title   string
	}{
		{"intencje-kopia-2026-12-16.db", "*.db", "Eksport danych"},
		{"intencje-2025.pdf", "*.pdf", "Zapisz plik PDF"},
		{"msze-za-jan-kowalski.docx", "*.docx", "Zapisz do DOCX"},
		{"INTENCJE.DOCX", "*.docx", "Zapisz do DOCX"},
	}

	for _, tt := range tests {
		got := saveDialogFor(tt.name)
		if got.pattern != tt.pattern || got.title != tt.title || got.display == "" {
			t.Errorf("saveDialogFor(%q) = %+v, want %s, %q", tt.name, got, tt.pattern, tt.title)
		}
	}
}
