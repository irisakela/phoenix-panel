// Package webui embeds the built React frontend (web/dist is copied into
// dist/ by `make build`) so Phoenix ships as a single binary.
package webui

import (
	"bytes"
	"embed"
	"encoding/json"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

//go:embed all:dist
var files embed.FS

// Head returns extra tags for index.html's <head> (the panel's theme), or "".
type Head func(r *http.Request) string

// Handler serves the single page app. Unknown paths fall back to index.html
// so client-side routes work on reload. head, when set, adds tags to the
// page's <head>.
func Handler(head Head) http.Handler {
	dist, _ := fs.Sub(files, "dist")
	if _, err := fs.Stat(dist, "index.html"); err != nil {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte("The Phoenix frontend has not been built. Run `make build`, or use `npm run dev` in web/ during development.\n"))
		})
	}
	fileServer := http.FileServerFS(dist)
	index, _ := fs.ReadFile(dist, "index.html")
	serveIndex := func(w http.ResponseWriter, r *http.Request) {
		page := index
		if head != nil {
			if extra := head(r); extra != "" {
				page = bytes.Replace(index, []byte("</head>"), []byte(extra+"</head>"), 1)
			}
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		if r.Method != http.MethodHead {
			_, _ = w.Write(page)
		}
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if name == "" || name == "index.html" {
			serveIndex(w, r)
			return
		}
		if _, err := fs.Stat(dist, name); err != nil {
			// Client-side route: hand it to the SPA.
			serveIndex(w, r)
			return
		}
		if strings.HasPrefix(name, "assets/") {
			// Vite fingerprints asset names, so they can be cached forever.
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		fileServer.ServeHTTP(w, r)
	})
}

// IsFile reports whether path names a file of the built frontend (assets,
// favicon...), which are served without a session.
func IsFile(p string) bool {
	dist, err := fs.Sub(files, "dist")
	if err != nil {
		return false
	}
	name := strings.TrimPrefix(path.Clean(p), "/")
	if name == "" || name == "index.html" {
		return false
	}
	st, err := fs.Stat(dist, name)
	return err == nil && !st.IsDir()
}

// Languages returns the language codes the built frontend has translations
// for (dist/languages.json, written by the Vite build), or nil.
func Languages() []string {
	b, err := files.ReadFile("dist/languages.json")
	if err != nil {
		return nil
	}
	var codes []string
	if json.Unmarshal(b, &codes) != nil {
		return nil
	}
	return codes
}
