package main

import (
	"bytes"
	"html/template"
	"net/http"
	"time"
)

// releaseSourceURL is set at build time for published releases.
var releaseSourceURL string

var licensePage = template.Must(template.ParseFS(explorer, "web/license.html"))

func licenseHandler(sourceURL string) http.HandlerFunc {
	var page bytes.Buffer
	if err := licensePage.Execute(&page, sourceURL); err != nil {
		panic(err)
	}
	return func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "license.html", time.Time{}, bytes.NewReader(page.Bytes()))
	}
}
