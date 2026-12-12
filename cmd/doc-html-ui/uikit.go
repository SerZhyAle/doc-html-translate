package main

import (
	"embed"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

// The vendored Sza.UiKit.Web 0.1.0 assets (D2HTML-0184, PAGE-STYLE 3.15) are embedded into the
// GUI executable and served read-only under /uikit/ with no directory listing and no external
// requests. Never edit files inside cmd/doc-html-ui/uikit/ by hand.

//go:embed all:uikit
var uikitFiles embed.FS

var uikitTypes = map[string]string{
	".css":  "text/css; charset=utf-8",
	".js":   "text/javascript; charset=utf-8",
	".mjs":  "text/javascript; charset=utf-8",
	".json": "application/json; charset=utf-8",
	".txt":  "text/plain; charset=utf-8",
	".md":   "text/markdown; charset=utf-8",
}

// newUIKitHandler serves the embedded Sza.UiKit.Web files under /uikit/ (GET/HEAD only, no
// directory listing, strict content-type and origin headers matching newHelpHandler).
func newUIKitHandler(files fs.FS) http.Handler {
	sub, err := fs.Sub(files, "uikit")
	if err != nil {
		panic("uikit: " + err.Error())
	}
	server := http.StripPrefix("/uikit/", http.FileServerFS(noListing{sub}))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		h := w.Header()
		if ct, ok := uikitTypes[strings.ToLower(path.Ext(r.URL.Path))]; ok {
			h.Set("Content-Type", ct)
		}
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Content-Security-Policy", helpCSP)
		h.Set("Cache-Control", "no-cache")
		server.ServeHTTP(w, r)
	})
}
