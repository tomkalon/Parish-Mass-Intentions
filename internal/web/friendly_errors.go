package web

import (
	"bytes"
	"html/template"
	"log"
	"net/http"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"
)

var problemTemplate = template.Must(template.ParseFS(templateFS, "templates/problem.html"))

type problemView struct {
	Message string
	BackURL string
}

type problemWriter struct {
	http.ResponseWriter
	status  int
	caught  bool
	message bytes.Buffer
}

func (w *problemWriter) WriteHeader(status int) {
	if status >= http.StatusBadRequest && strings.HasPrefix(w.Header().Get("Content-Type"), "text/plain") {
		w.status, w.caught = status, true
		return
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *problemWriter) Write(b []byte) (int, error) {
	if w.caught {
		return w.message.Write(b)
	}

	return w.ResponseWriter.Write(b)
}

// friendlyErrors turns the one-line plain text errors of the pages into a
// page with the message and a way back, as the desktop window has no Back
// button.
func friendlyErrors(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pw := &problemWriter{ResponseWriter: w}
		next.ServeHTTP(pw, r)
		if !pw.caught {
			return
		}

		var page bytes.Buffer
		err := problemTemplate.Execute(&page, problemView{Message: sentence(pw.message.String(), pw.status), BackURL: backURL(r)})
		if err != nil {
			log.Printf("error rendering the problem page: %v", err)
		}
		header := w.Header()
		header.Set("Content-Type", "text/html; charset=utf-8")
		header.Del("Content-Length")
		w.WriteHeader(pw.status)
		_, err = page.WriteTo(w)
		if err != nil {
			log.Printf("error writing response: %v", err)
		}
	})
}

func sentence(message string, status int) string {
	message = strings.TrimSpace(message)
	switch {
	case status == http.StatusNotFound && (message == "" || message == "404 page not found"):
		return "Nie ma takiej strony."
	case message == "":
		return "Tej czynności nie udało się wykonać."
	}

	first, size := utf8.DecodeRuneInString(message)
	message = string(unicode.ToUpper(first)) + message[size:]
	if !strings.HasSuffix(message, ".") && !strings.HasSuffix(message, "?") && !strings.HasSuffix(message, "!") {
		message += "."
	}

	return message
}

func backURL(r *http.Request) string {
	referer, err := url.Parse(r.Header.Get("Referer"))
	if err != nil || referer.Path == "" || r.Method == http.MethodGet && referer.RequestURI() == r.URL.RequestURI() {
		return "/start"
	}
	if referer.Host != "" && referer.Host != r.Host {
		return "/start"
	}

	return localTarget(referer.RequestURI())
}
