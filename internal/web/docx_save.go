package web

import (
	"log"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"

	"go-parafia/internal/docx"
	"go-parafia/internal/safefile"
)

type docxSave struct {
	Action string
	Back   string
}

func (h *handler) sendDOCX(w http.ResponseWriter, r *http.Request, file docxFile) {
	if r.Method != http.MethodPost || h.saveFile == nil {
		w.Header().Set("Content-Type", docx.ContentType)
		w.Header().Set("Content-Disposition", `attachment; filename="`+file.name+`"`)
		w.Header().Set("Cache-Control", "no-store")
		_, err := w.Write(file.data)
		if err != nil {
			log.Printf("error writing response: %v", err)
		}
		return
	}

	err := r.ParseForm()
	if err != nil {
		http.Error(w, "nieprawidłowe dane formularza", http.StatusBadRequest)
		return
	}
	back := localURL(r.PostForm.Get("back"))

	path, err := h.saveFile(file.name)
	if err != nil {
		log.Printf("error choosing the docx file: %v", err)
		serverError(w)
		return
	}
	if path == "" {
		http.Redirect(w, r, back, http.StatusSeeOther)
		return
	}
	if filepath.Ext(path) == "" {
		path += ".docx"
	}

	err = safefile.Write(path, file.data, 0o644)
	if err != nil {
		log.Printf("error saving %s: %v", path, err)
		serverError(w)
		return
	}

	http.Redirect(w, r, withSaved(back, path), http.StatusSeeOther)
}

func localURL(target string) string {
	u, err := url.Parse(target)
	if err != nil || u.Scheme != "" || u.Host != "" || !strings.HasPrefix(target, "/") || strings.HasPrefix(target, "//") || strings.HasPrefix(target, `/\`) {
		return "/"
	}

	return target
}

func withSaved(target, path string) string {
	u, err := url.Parse(target)
	if err != nil {
		return target
	}
	query := u.Query()
	query.Set("saved", path)
	u.RawQuery = query.Encode()

	return u.String()
}

func pageURL(r *http.Request) string {
	u := *r.URL
	query := u.Query()
	if !query.Has("saved") {
		return u.RequestURI()
	}
	query.Del("saved")
	u.RawQuery = query.Encode()

	return u.RequestURI()
}

func savedMessage(r *http.Request) string {
	if path := r.URL.Query().Get("saved"); path != "" {
		return "Zapisano plik: " + path
	}

	return ""
}

func newDocxSave(r *http.Request, action string) *docxSave {
	return &docxSave{Action: action, Back: pageURL(r)}
}
