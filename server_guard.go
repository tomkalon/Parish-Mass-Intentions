//go:build !desktop

package main

import (
	"net"
	"net/http"
)

// localOnly protects the browser version of the program from other web pages
// open on the same computer: they can neither post its forms nor read its data
// through a domain pointed at 127.0.0.1.
func localOnly(next http.Handler) http.Handler {
	guarded := http.NewCrossOriginProtection().Handler(next)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, err := net.SplitHostPort(r.Host)
		if err != nil {
			host = r.Host
		}
		if ip := net.ParseIP(host); host != "localhost" && (ip == nil || !ip.IsLoopback()) {
			http.Error(w, "nieznany adres programu", http.StatusForbidden)
			return
		}

		guarded.ServeHTTP(w, r)
	})
}
