package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/ebuckley/overpass-go/store/boltstore"
)

func TestWebVersion(t *testing.T) {
	files := fstest.MapFS{
		"web/app.js":    {Data: []byte("import './tabs.js'")},
		"web/tabs.js":   {Data: []byte("export const tabs = []")},
		"web/style.css": {Data: []byte("body{}")},
	}
	version := webVersion(files)
	if version == "" || version != webVersion(files) {
		t.Fatal("expected a stable asset version")
	}
	for name, file := range files {
		file.Data = append(file.Data, ' ')
		if version == webVersion(files) {
			t.Errorf("change to %s did not invalidate the asset directory", name)
		}
		file.Data = file.Data[:len(file.Data)-1]
	}
}

func TestExplorerAssetCaching(t *testing.T) {
	db, err := boltstore.Open(makeDB(t))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	handler := newHTTPServer(db, defaultConfig(), t.Context()).Handler
	get := func(path string, status int, cache string) string {
		t.Helper()
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != status || w.Header().Get("Cache-Control") != cache {
			t.Errorf("%s: got %d, Cache-Control %q", path, w.Code, w.Header().Get("Cache-Control"))
		}
		return w.Body.String()
	}
	base := "/assets/" + assetVersion + "/"
	for _, path := range []string{"/", "/changelog", "/license"} {
		body := get(path, 200, "no-store")
		if !strings.Contains(body, `href="`+base+`style.css"`) {
			t.Errorf("%s: expected versioned stylesheet", path)
		}
		if path == "/" && !strings.Contains(body, `src="`+base+`app.js"`) {
			t.Error("expected versioned entry module")
		}
	}
	for _, name := range []string{"style.css", "app.js", "tabs.js", "attributes.js", "map.js", "tiles.js"} {
		body := get(base+name, 200, "public, max-age=31536000, immutable")
		if body == "" || body != get("/assets/"+name, 200, "no-store") {
			t.Errorf("unexpected asset contents for %s", name)
		}
	}
	get("/assets/old/app.js", 404, "no-store")
	get(base+"index.html", 404, "no-store")
}
