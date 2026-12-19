package main

import (
	"crypto/sha256"
	"fmt"
	"html/template"
	"io/fs"
	"net/http"
	"strings"
)

// Use one directory for the whole module tree. Relative imports inherit the
// version even when only a dependency changes.
var assetVersion = webVersion(explorer)

func webVersion(files fs.FS) string {
	entries, err := fs.ReadDir(files, "web")
	if err != nil {
		panic(err)
	}
	h := sha256.New()
	for _, entry := range entries {
		name := entry.Name()
		if !isAsset(name) {
			continue
		}
		data, err := fs.ReadFile(files, "web/"+name)
		if err != nil {
			panic(err)
		}
		fmt.Fprintf(h, "%s\x00%d\x00", name, len(data))
		h.Write(data)
	}
	return fmt.Sprintf("%x", h.Sum(nil)[:16])
}

func isAsset(name string) bool {
	return strings.HasSuffix(name, ".js") || strings.HasSuffix(name, ".css")
}

func webPage(name string) *template.Template {
	page := template.New(name).Funcs(template.FuncMap{
		"assetVersion": func() string { return assetVersion },
	})
	return template.Must(page.ParseFS(explorer, "web/"+name))
}

func serveAsset(w http.ResponseWriter, r *http.Request) {
	version, name := r.PathValue("version"), r.PathValue("file")
	w.Header().Set("Cache-Control", "no-store")
	if !isAsset(name) || (version != "" && version != assetVersion) {
		http.NotFound(w, r)
		return
	}
	if version != "" {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	}
	http.ServeFileFS(w, r, explorer, "web/"+name)
}
