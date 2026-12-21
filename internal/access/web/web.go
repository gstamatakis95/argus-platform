// Package web serves the access screens (plain ES modules embedded in the binary) at /access/ and the sign-in
// settings they read from /access/config.json.
package web

import (
	"embed"
	"encoding/json"
	"io/fs"
	"net/http"
)

//go:embed static
var static embed.FS

// Config is what the browser needs to sign in.
type Config struct {
	Issuer       string `json:"issuer"`
	AuthorizeURL string `json:"authorizeUrl"`
	TokenURL     string `json:"tokenUrl"`
	LogoutURL    string `json:"logoutUrl"`
	ClientID     string `json:"clientId"`
	RedirectURI  string `json:"redirectUri"`
	Scope        string `json:"scope"`
	Stub         bool   `json:"stub"`
	Env          string `json:"env"`
}

// Handler serves the screens and their configuration under /access/.
func Handler(cfg Config) http.Handler {
	sub, _ := fs.Sub(static, "static")
	files := http.StripPrefix("/access/", http.FileServerFS(sub))
	mux := http.NewServeMux()
	mux.HandleFunc("GET /access/config.json", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(cfg)
	})
	mux.HandleFunc("GET /access/", func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data: https:; "+
			"connect-src 'self' https:; style-src 'self' 'unsafe-inline'; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		files.ServeHTTP(w, r)
	})
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/access/", http.StatusFound)
	})
	return mux
}
