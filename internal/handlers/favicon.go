package handlers

import (
	_ "embed"
	"net/http"
)

// favicon is the documentation pages icon, built into the binary.
//
//go:embed assets/favicon.png
var favicon []byte

// Favicon serves GET /favicon.ico and GET /favicon.png.
func Favicon(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "public, max-age=86400")
	_, _ = w.Write(favicon)
}
