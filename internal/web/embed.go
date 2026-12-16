// Package web embeds the /admin management console.
package web

import (
	"bytes"
	"embed"
	"io/fs"
	"net/http"
	"strings"
)

//go:embed static
var files embed.FS

// Handler serves the embedded admin SPA for /admin/* page paths and static
// assets for /admin/assets/*.
func Handler() http.Handler {
	assets, err := fs.Sub(files, "static/assets")
	if err != nil {
		panic(err)
	}
	assetServer := http.StripPrefix("/admin/assets/", http.FileServer(http.FS(assets)))
	index, _ := files.ReadFile("static/index.html")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/admin/assets/") {
			w.Header().Set("Cache-Control", "no-store")
			assetServer.ServeHTTP(w, r)
			return
		}
		// SPA routes: /admin, /admin/, /admin/setup, /admin/login, ...
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
		_, _ = bytes.NewReader(index).WriteTo(w)
	})
}
