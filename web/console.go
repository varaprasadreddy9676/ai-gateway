package web

import (
	"embed"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

//go:embed all:dist
var assets embed.FS

func Handler() http.Handler {
	static, err := fs.Sub(assets, "dist")
	if err != nil {
		panic(err)
	}
	files := http.FileServer(http.FS(static))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/console/")
		if name == "" || name == "." {
			name = "index.html"
		}
		name = path.Clean(name)
		if strings.HasPrefix(name, "../") {
			http.NotFound(w, r)
			return
		}
		if _, err := fs.Stat(static, name); err != nil {
			name = "index.html"
		}
		if name == "index.html" {
			// Serve the page directly: http.FileServer redirects /index.html to ./, which loops.
			http.ServeFileFS(w, r, static, name)
			return
		}
		r.URL.Path = "/" + name
		files.ServeHTTP(w, r)
	})
}
