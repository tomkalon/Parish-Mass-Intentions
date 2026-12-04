package web

import (
	"log"
	"net/http"
	"slices"

	"go-parafia/internal/settings"
)

// The blue theme is app.css itself; the others are small files that override its colours.
const (
	themeBlue    = ""
	themeClassic = "classic"
	themeNight   = "night"
)

type themeOption struct {
	Value   string
	Name    string
	Current bool
}

var themeNames = []themeOption{
	{Value: themeBlue, Name: "Niebieski"},
	{Value: themeClassic, Name: "Klasyczny"},
	{Value: themeNight, Name: "Nocny"},
}

func knownTheme(value string) bool {
	return slices.ContainsFunc(themeNames, func(t themeOption) bool { return t.Value == value })
}

func themeOptions(current string) []themeOption {
	options := slices.Clone(themeNames)
	for i := range options {
		options[i].Current = options[i].Value == current
	}

	return options
}

func (h *handler) themeCSS(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/css; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")

	css := []byte("/* Niebieski: kolory z app.css. */\n")
	setting, err := settings.Load(h.db)
	if err != nil {
		log.Printf("error loading the theme: %v", err)
	}
	if err == nil && setting.Theme != themeBlue && knownTheme(setting.Theme) {
		file, err := staticFS.ReadFile("static/themes/" + setting.Theme + ".css")
		if err != nil {
			log.Printf("error reading theme %s: %v", setting.Theme, err)
		} else {
			css = file
		}
	}

	if _, err := w.Write(css); err != nil {
		log.Printf("error writing theme %s: %v", setting.Theme, err)
	}
}

func (h *handler) saveTheme(w http.ResponseWriter, r *http.Request) {
	err := r.ParseForm()
	if err != nil {
		http.Error(w, "nieprawidłowe dane formularza", http.StatusBadRequest)
		return
	}
	theme := r.PostForm.Get("theme")
	if !knownTheme(theme) {
		http.Error(w, "nieznany motyw", http.StatusBadRequest)
		return
	}

	err = settings.SaveTheme(h.db, theme)
	if err != nil {
		log.Printf("error saving the theme: %v", err)
		serverError(w)
		return
	}

	target := "/"
	if week := normalizeWeek(r.PostForm.Get("week")); week != "" {
		target = "/?week=" + week
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
}
