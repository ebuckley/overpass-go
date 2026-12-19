package main

import (
	"bytes"
	"html/template"
	"net/http"
	"time"

	"github.com/ebuckley/overpass-go"
	"github.com/yuin/goldmark"
)

var changelogPage = webPage("changelog.html")

func changelogHandler() http.HandlerFunc {
	var content bytes.Buffer
	if err := goldmark.Convert([]byte(overpassgo.Changelog), &content); err != nil {
		panic(err)
	}
	var page bytes.Buffer
	// Goldmark's default renderer filters raw HTML and dangerous URLs.
	if err := changelogPage.Execute(&page, template.HTML(content.String())); err != nil {
		panic(err)
	}
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		http.ServeContent(w, r, "changelog.html", time.Time{}, bytes.NewReader(page.Bytes()))
	}
}
