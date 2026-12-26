package web

import (
	"html/template"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"go-parafia/internal/settings"
)

const builtinFontName = "Liberation Serif"

type printFontView struct {
	Back      string
	Fonts     []fontOption
	Scales    []searchOption
	IsDefault bool
	Problem   string

	HasAddress  bool
	ShowAddress bool
	HasSingle   bool
	Single      bool
}

type fontOption struct {
	Value    string
	Label    string
	Style    template.CSS
	Selected bool
}

func (h *handler) printLook(setting settings.Setting) (pdfLook, string) {
	look := pdfLook{scale: float64(setting.PrintPercent()) / 100, design: parsePrintDesign(setting.PrintDesign), single: setting.PrintSingleNumber}
	if setting.PrintFont == "" || setting.PrintFont == builtinFontName {
		return look, ""
	}

	family, ok := h.fonts.Find(setting.PrintFont)
	if !ok {
		return look, "Czcionki „" + setting.PrintFont + "” nie ma na tym komputerze – wydruk używa domyślnej."
	}

	faces, err := family.Load()
	if err == nil {
		_, err = newPDFDocument(faces)
	}
	if err != nil {
		log.Printf("error loading print font %q: %v", setting.PrintFont, err)
		return look, "Czcionki „" + setting.PrintFont + "” nie da się użyć w PDF – wydruk używa domyślnej."
	}
	look.faces = faces
	look.family = family.Name

	return look, ""
}

func (h *handler) loadPrintLook() pdfLook {
	setting, err := settings.Load(h.db)
	if err != nil {
		log.Printf("error loading settings: %v", err)
	}
	look, _ := h.printLook(setting)

	return look
}

func (h *handler) printFontBar(r *http.Request) printFontView {
	setting, err := settings.Load(h.db)
	if err != nil {
		log.Printf("error loading settings: %v", err)
	}
	_, problem := h.printLook(setting)

	view := printFontView{
		Back:      pageURL(r),
		IsDefault: (setting.PrintFont == "" || setting.PrintFont == builtinFontName) && setting.PrintPercent() == settings.DefaultPrintScale,
		Problem:   problem,

		HasAddress:  setting.Address != "",
		ShowAddress: setting.PrintedAddress() != "",
		Single:      setting.PrintSingleNumber,

		Fonts: []fontOption{{Label: builtinFontName + " (domyślna)", Selected: setting.PrintFont == "" || setting.PrintFont == builtinFontName}},
	}

	found := false
	for _, family := range h.fonts.Families() {
		if family.Name == builtinFontName {
			continue
		}
		selected := family.Name == setting.PrintFont
		found = found || selected
		view.Fonts = append(view.Fonts, fontOption{Value: family.Name, Label: family.Name, Style: fontStyle(family.Name), Selected: selected})
	}
	if setting.PrintFont != "" && !found {
		view.Fonts = append(view.Fonts, fontOption{Value: setting.PrintFont, Label: setting.PrintFont + " – brak na tym komputerze", Selected: true})
	}

	for _, percent := range settings.PrintScales {
		label := strconv.Itoa(percent) + "%"
		view.Scales = append(view.Scales, searchOption{Value: strconv.Itoa(percent), Label: label, Selected: percent == setting.PrintPercent()})
	}

	return view
}

func fontStyle(name string) template.CSS {
	for _, r := range name {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != ' ' && r != '-' {
			return ""
		}
	}

	return template.CSS(`font-family: "` + name + `", serif`)
}

func (h *handler) savePrintFont(w http.ResponseWriter, r *http.Request) {
	err := r.ParseForm()
	if err != nil {
		http.Error(w, "nieprawidłowe dane formularza", http.StatusBadRequest)
		return
	}

	font := r.PostForm.Get("font")
	scale, _ := strconv.Atoi(r.PostForm.Get("scale"))
	if r.PostForm.Has("reset") {
		font, scale = "", settings.DefaultPrintScale
	}
	if font == builtinFontName {
		font = ""
	}

	if font != "" {
		if _, ok := h.fonts.Find(font); !ok {
			setting, err := settings.Load(h.db)
			if err != nil || setting.PrintFont != font {
				http.Error(w, "nieznana czcionka", http.StatusBadRequest)
				return
			}
		}
	}

	err = settings.SavePrintLook(h.db, font, scale)
	if err != nil {
		log.Printf("error saving the print font: %v", err)
		serverError(w)
		return
	}

	if address := r.PostForm["address"]; len(address) > 0 {
		err = settings.SavePrintAddressHidden(h.db, !slices.Contains(address, "1"))
		if err != nil {
			log.Printf("error saving the print address choice: %v", err)
			serverError(w)
			return
		}
	}

	if single := r.PostForm["single"]; len(single) > 0 {
		err = settings.SavePrintSingleNumber(h.db, slices.Contains(single, "1"))
		if err != nil {
			log.Printf("error saving the choice of numbering single intentions: %v", err)
			serverError(w)
			return
		}
	}

	http.Redirect(w, r, localTarget(r.PostForm.Get("back")), http.StatusSeeOther)
}

func localTarget(back string) string {
	u, err := url.Parse(back)
	if err != nil || u.Scheme != "" || u.Host != "" || !strings.HasPrefix(back, "/") || strings.HasPrefix(back, "//") || strings.Contains(back, `\`) {
		return "/"
	}

	return back
}
