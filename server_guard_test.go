//go:build !desktop

package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestLocalOnly(t *testing.T) {
	handler := localOnly(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	tests := []struct {
		host, origin string
		want         int
	}{
		{"localhost:8080", "http://localhost:8080", http.StatusNoContent},
		{"127.0.0.1:8080", "", http.StatusNoContent},
		{"localhost:8080", "https://evil.example", http.StatusForbidden},
		{"evil.example:8080", "http://evil.example:8080", http.StatusForbidden},
	}
	for _, tt := range tests {
		req := httptest.NewRequest(http.MethodPost, "/settings/wipe", nil)
		req.Host = tt.host
		if tt.origin != "" {
			req.Header.Set("Origin", tt.origin)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != tt.want {
			t.Errorf("host %q, origin %q: %d, want %d", tt.host, tt.origin, rec.Code, tt.want)
		}
	}
}
