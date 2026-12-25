//go:build !desktop

package main

import (
	"log"
	"net/http"
	"os"
	"time"

	"go-parafia/internal/backup"
)

func prepareDataDir() (string, error) {
	return os.Getwd()
}

func run(router http.Handler, _ string, _ *backup.Backups) error {
	server := &http.Server{
		Addr:              "127.0.0.1:8080",
		Handler:           localOnly(router),
		ReadHeaderTimeout: 5 * time.Second,
	}

	log.Println("Go Parafia: http://localhost:8080")

	return server.ListenAndServe()
}

func saveFileDialog() func(string) (string, error) {
	return nil
}

func chooseDirDialog() func(string) (string, error) {
	return nil
}

func programPath() string {
	return ""
}

func restartProgram() func(string) error {
	return nil
}

func waitForPreviousVersion() {}

func fullScreenWindow() func() {
	return nil
}

func logFile(string) string {
	return ""
}

func fatal(message string, err error) {
	log.Fatalf("%s %v", message, err)
}
