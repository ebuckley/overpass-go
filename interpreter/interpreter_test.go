package interpreter_test

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/ebuckley/overpass-go/interpreter"
	"github.com/ebuckley/overpass-go/store"
	"github.com/ebuckley/overpass-go/store/boltstore"
)

func newHandler(t *testing.T, opts interpreter.Options) http.Handler {
	t.Helper()
	in, err := os.Open("testdata/small.osm")
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	tx, err := store.LoadOSMXML(in)
	if err != nil {
		t.Fatal(err)
	}
	path := t.TempDir() + "/test.db"
	if err := boltstore.Create(path, tx, "2020-01-01T00:00:00Z"); err != nil {
		t.Fatal(err)
	}
	db, err := boltstore.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return interpreter.New(db, opts)
}

func TestRequestFormsAndFormats(t *testing.T) {
	h := newHandler(t, interpreter.Options{})
	cases := []struct {
		name, method, target, body, contentType string
		wantType                                string
	}{
		{"get", http.MethodGet, "/?data=node(1);out;", "", "", "application/osm3s+xml"},
		{"form", http.MethodPost, "/", "data=node%281%29%3Bout%3B", "application/x-www-form-urlencoded", "application/osm3s+xml"},
		{"raw-json", http.MethodPost, "/", "[out:json];node(1);out;", "text/plain", "application/json"},
		{"accept-ignored", http.MethodGet, "/?data=node%281%29%3Bout%3B", "", "application/json", "application/osm3s+xml"},
		{"raw-xml", http.MethodPost, "/", "<print/>", "application/x-www-form-urlencoded", "application/osm3s+xml"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(tc.method, tc.target, strings.NewReader(tc.body))
			r.Header.Set("Content-Type", tc.contentType)
			if tc.name == "accept-ignored" {
				r.Header.Set("Accept", "application/json")
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != http.StatusOK {
				t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
			}
			if got := w.Header().Get("Content-Type"); got != tc.wantType {
				t.Fatalf("Content-Type = %q, want %q", got, tc.wantType)
			}
		})
	}
}

func TestGETPrecedenceDuplicateDataAndBBox(t *testing.T) {
	h := newHandler(t, interpreter.Options{})
	for _, tc := range []struct {
		name, target, body, want string
	}{
		{"get-precedence", "/?data=node%282%29%3Bout%3B", "data=node%281%29%3Bout%3B", `id="2"`},
		{"duplicate-data", "/?data=node%281%29%3Bout%3B&data=node%282%29%3Bout%3B", "", `id="2"`},
		{"bbox", "/?data=node%28bbox%29%3Bout%3B&bbox=12.9%2C51.9%2C13.1%2C52.1", "", `id="1"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest(http.MethodPost, tc.target, strings.NewReader(tc.body)))
			if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), tc.want) {
				t.Fatalf("status %d, body %q", w.Code, w.Body.String())
			}
		})
	}
}

func TestErrorsCORSHeadAndOptions(t *testing.T) {
	h := newHandler(t, interpreter.Options{})
	for _, tc := range []struct {
		method, target string
		want           int
	}{
		{http.MethodGet, "/", http.StatusBadRequest},
		{http.MethodGet, "/?data=%5Bout%3Acsv%5D%3Bout%3B", http.StatusBadRequest},
		{http.MethodHead, "/?data=%5Bout%3Ajson%5D%3Bout%3B", http.StatusOK},
		{http.MethodOptions, "/", http.StatusOK},
		{http.MethodHead, "/?data=node%281%29%3Bout%3B", http.StatusOK},
		{http.MethodHead, "/?data=node%5B%3Bout%3B", http.StatusBadRequest},
	} {
		r := httptest.NewRequest(tc.method, tc.target, nil)
		r.Header.Set("Origin", "https://example.test")
		r.Header.Set("Access-Control-Request-Headers", "X-Test")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.want {
			t.Fatalf("%s status = %d, want %d", tc.method, w.Code, tc.want)
		}
		if w.Header().Get("Access-Control-Allow-Origin") != "*" {
			t.Fatal("missing CORS origin")
		}
		if w.Header().Get("Access-Control-Allow-Headers") != "X-Test" {
			t.Fatal("missing echoed CORS headers")
		}
		if tc.method == http.MethodOptions {
			if w.Header().Get("Access-Control-Allow-Methods") != "GET, POST, OPTIONS" || w.Header().Get("Content-Type") != "application/osm3s+xml" || w.Body.Len() != 0 {
				t.Fatalf("OPTIONS headers %v, body %q", w.Header(), w.Body.String())
			}
		}
		if tc.method == http.MethodHead && w.Body.Len() != 0 {
			t.Fatalf("HEAD wrote a body: %q", w.Body.String())
		}
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/?data=node%281%29%3Bout%3B", nil))
	if w.Header().Get("Access-Control-Allow-Origin") != "" || w.Header().Get("Access-Control-Allow-Headers") != "" {
		t.Fatalf("unexpected CORS headers: %v", w.Header())
	}
}

func TestBadRequestInputs(t *testing.T) {
	h := newHandler(t, interpreter.Options{})
	for _, tc := range []struct {
		name, target string
		body, want   string
	}{
		{"missing", "/", "", "Your input contains only whitespace."},
		{"whitespace", "/", "  \t", "Your input contains only whitespace."},
		{"explicit-empty-data", "/?data=", "", "parse error:"},
		{"too-large", "/", strings.Repeat("x", 16<<20+1), "Your input is too long."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest(http.MethodPost, tc.target, strings.NewReader(tc.body)))
			if w.Code != http.StatusBadRequest || w.Header().Get("Content-Type") != "text/html; charset=utf-8" || !strings.Contains(w.Body.String(), tc.want) {
				t.Fatalf("status %d, type %q, body %q", w.Code, w.Header().Get("Content-Type"), w.Body.String())
			}
		})
	}
}

func TestPreOutputValidationFailures(t *testing.T) {
	h := newHandler(t, interpreter.Options{})
	for _, tc := range []struct {
		name, target string
	}{
		{"malformed-ql", "/?data=node%5B%3Bout%3B"},
		{"malformed-xml", "/?data=%3Cosm-script%3E%3Cprint%3E"},
		{"static-xml", "/?data=%3Cosm-script+output%3D%22JSON%22%3E%3Cprint%2F%3E%3C%2Fosm-script%3E"},
		{"invalid-jsonp", "/?data=%5Bout%3Ajson%5D%3Bout%3B&jsonp=not-callback%21"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, tc.target, nil))
			if w.Code != http.StatusBadRequest || w.Header().Get("Content-Type") != "text/html; charset=utf-8" || !strings.Contains(w.Body.String(), "<p><strong") {
				t.Fatalf("status %d, type %q, body %q", w.Code, w.Header().Get("Content-Type"), w.Body.String())
			}
		})
	}
}

func TestPreparationAndQueueRejection(t *testing.T) {
	h := newHandler(t, interpreter.Options{MaxConcurrent: 1, MaxQueued: 0})
	// A malformed query completes preparation before admission and remains 400.
	r := httptest.NewRequest(http.MethodGet, "/?data=%5Bout%3Acsv%5D%3Bout%3B", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d", w.Code)
	}
}
