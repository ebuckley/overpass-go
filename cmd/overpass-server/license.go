package main

import (
	"bytes"
	"net/http"
	"time"
)

// releaseSourceURL is set at build time for published releases.
var releaseSourceURL string

var licensePage = webPage("license.html")

func licenseHandler(sourceURL string) http.HandlerFunc {
	var page bytes.Buffer
	if err := licensePage.Execute(&page, sourceURL); err != nil {
		panic(err)
	}
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		http.ServeContent(w, r, "license.html", time.Time{}, bytes.NewReader(page.Bytes()))
	}
}
