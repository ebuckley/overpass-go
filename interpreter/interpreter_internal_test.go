package interpreter

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ebuckley/overpass-go/engine"
	"github.com/ebuckley/overpass-go/store"
	"github.com/ebuckley/overpass-go/store/boltstore"
)

func testDB(t *testing.T) *boltstore.DB {
	t.Helper()
	in, err := os.Open("testdata/small.osm")
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	txn, err := store.LoadOSMXML(in)
	if err != nil {
		t.Fatal(err)
	}
	path := t.TempDir() + "/test.db"
	if err := boltstore.Create(path, txn, "2020-01-01T00:00:00Z"); err != nil {
		t.Fatal(err)
	}
	db, err := boltstore.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestDecodeRequestFormsAndPrecedence(t *testing.T) {
	cases := []struct {
		name, method, target, body, want string
		xml                              bool
	}{
		{"get", http.MethodGet, "/?data=node%281%29%3Bout%3B", "", "node(1);out;", false},
		{"form", http.MethodPost, "/", "data=node%281%29%3Bout%3B&jsonp=cb.name", "node(1);out;", false},
		{"raw", http.MethodPost, "/", "node(1);out;", "node(1);out;", false},
		{"xml", http.MethodPost, "/", "<query type=\"node\"><id-query ref=\"1\"/></query><print/>", "", true},
		{"xml-root", http.MethodPost, "/", "<osm-script><print/></osm-script>", "", true},
		{"get-precedence", http.MethodPost, "/?data=node%282%29%3Bout%3B", "data=node%281%29%3Bout%3B", "node(2);out;", false},
		{"duplicate-and-bbox", http.MethodGet, "/?data=ignored&data=node%28bbox%29%3Bout%3B&bbox=13%2C52%2C14%2C53", "", "node(52,13,53,14);out;", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(tc.method, tc.target, strings.NewReader(tc.body))
			got, err := decodeRequest(r)
			if err != nil {
				t.Fatal(err)
			}
			if got.xml != tc.xml || (tc.want != "" && got.source != tc.want) {
				t.Fatalf("decoded = %#v, want source %q xml %t", got, tc.want, tc.xml)
			}
			if tc.xml && !strings.HasPrefix(got.source, "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n") {
				t.Fatalf("XML source has no CGI declaration: %q", got.source)
			}
			if tc.name == "form" && got.parameters["jsonp"] != "cb.name" {
				t.Fatalf("form jsonp = %q", got.parameters["jsonp"])
			}
		})
	}
}

func TestHandlerDiagnosticsAndIgnoredParameters(t *testing.T) {
	h := New(testDB(t), Options{})
	for _, query := range []string{
		"[out:csv];out;",
		"node[;out;",
		"node(1);out;",
	} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodGet, "/?data="+url.QueryEscape(query)+"&info=yes&debug=1&redirect=no", nil)
		h.ServeHTTP(w, r)
		if query == "node(1);out;" {
			if w.Code != http.StatusOK {
				t.Fatalf("ignored parameters status = %d", w.Code)
			}
			continue
		}
		if w.Code != http.StatusBadRequest || strings.Count(w.Body.String(), "<p><strong") == 0 {
			t.Fatalf("query %q status %d body %q", query, w.Code, w.Body.String())
		}
	}
}

func TestHandlerHonorsFormJSONPAndWritesCompleteXHTMLErrors(t *testing.T) {
	h := New(testDB(t), Options{})
	r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader("data=%5Bout%3Ajson%5D%3Bnode%281%29%3Bout%3B&jsonp=callback"))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "application/json" || !strings.HasPrefix(w.Body.String(), "callback(") {
		t.Fatalf("status %d, type %q, body %q", w.Code, w.Header().Get("Content-Type"), w.Body.String())
	}

	r = httptest.NewRequest(http.MethodGet, "/?data=%5Bout%3Acsv%5D%3Bout%3B", nil)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	body := w.Body.String()
	for _, text := range []string{
		"<!DOCTYPE html PUBLIC \"-//W3C//DTD XHTML 1.0 Strict//EN\"",
		"xml:lang=\"en\" lang=\"en\"",
		"<meta http-equiv=\"content-type\" content=\"text/html; charset=utf-8\" lang=\"en\"/>",
		"<strong style=\"color:#FF0000\">Error</strong>",
		"</body>\n</html>\n",
	} {
		if !strings.Contains(body, text) {
			t.Fatalf("XHTML error lacks %q:\n%s", text, body)
		}
	}
}

type testTransaction struct {
	store.Transaction
	err    error
	closed atomic.Int32
}

func (t *testTransaction) Close() error { t.closed.Add(1); return nil }
func (t *testTransaction) Err() error   { return t.err }

func TestHandlerClosesSelectedFormatAfterRuntimeFailure(t *testing.T) {
	h := New(testDB(t), Options{})
	for _, tc := range []struct {
		name, query, contentType, footer string
	}{
		{"xml", "[maxsize:1];node(id:1,2);out;", "application/osm3s+xml", "\n</osm>\n"},
		{"json", "[out:json][maxsize:1];node(id:1,2);out;", "application/json", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/?data="+url.QueryEscape(tc.query), nil))
			if w.Code != http.StatusOK || w.Header().Get("Content-Type") != tc.contentType || !strings.Contains(w.Body.String(), "runtime error:") {
				t.Fatalf("runtime response = %d, type %q, body %q", w.Code, w.Header().Get("Content-Type"), w.Body.String())
			}
			if tc.footer != "" && !strings.HasSuffix(w.Body.String(), tc.footer) {
				t.Fatalf("runtime XML is not closed: %q", w.Body.String())
			}
			if tc.name == "json" {
				var document map[string]any
				if err := json.Unmarshal(w.Body.Bytes(), &document); err != nil {
					t.Fatalf("runtime JSON is not closed: %v\n%s", err, w.Body.String())
				}
			}
		})
	}
}

func TestHandlerClosesSelectedFormatAfterContextEndsPostOutput(t *testing.T) {
	for _, tc := range []struct {
		name, query string
		check       func(*testing.T, []byte)
		trigger     func(context.CancelFunc) func()
	}{
		{
			name:  "cancellation",
			query: "node(1);out;",
			check: func(t *testing.T, body []byte) {
				t.Helper()
				if !bytes.HasSuffix(body, []byte("\n</osm>\n")) {
					t.Fatalf("cancelled XML is not closed: %q", body)
				}
			},
			trigger: func(cancel context.CancelFunc) func() { return cancel },
		},
		{
			name:  "deadline",
			query: "[out:json];node(1);out;",
			check: func(t *testing.T, body []byte) {
				t.Helper()
				var document map[string]any
				if err := json.Unmarshal(body, &document); err != nil {
					t.Fatalf("timed out JSON is not closed: %v\n%s", err, body)
				}
			},
			trigger: func(context.CancelFunc) func() { return func() { time.Sleep(10 * time.Millisecond) } },
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := New(testDB(t), Options{})
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Millisecond)
			defer cancel()
			w := httptest.NewRecorder()
			trigger := &triggerResponseWriter{ResponseWriter: w, onFirstWrite: tc.trigger(cancel)}
			r := httptest.NewRequest(http.MethodGet, "/?data="+url.QueryEscape(tc.query), nil).WithContext(ctx)
			h.ServeHTTP(trigger, r)
			if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "runtime error:") {
				t.Fatalf("response = %d %q", w.Code, w.Body.String())
			}
			tc.check(t, w.Body.Bytes())
		})
	}
}

type triggerResponseWriter struct {
	http.ResponseWriter
	onFirstWrite func()
	triggered    atomic.Bool
}

func (w *triggerResponseWriter) Write(p []byte) (int, error) {
	if w.triggered.CompareAndSwap(false, true) {
		w.onFirstWrite()
	}
	return w.ResponseWriter.Write(p)
}

func (w *triggerResponseWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func TestHandlerTransactionLifecycleAndPreFooterError(t *testing.T) {
	db := testDB(t)
	h := New(db, Options{}).(*handler)
	tx := &testTransaction{Transaction: store.NewMemTransaction(), err: errors.New("corrupt value")}
	var reads atomic.Int32
	h.read = func() (readTransaction, error) {
		reads.Add(1)
		return tx, nil
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/?data=out%3B", nil))
	if reads.Load() != 1 || tx.closed.Load() != 1 {
		t.Fatalf("reads %d, closes %d, want one each", reads.Load(), tx.closed.Load())
	}
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "runtime error: corrupt value") || !strings.HasSuffix(w.Body.String(), "\n</osm>\n") {
		t.Fatalf("post-output corruption response = %d %q", w.Code, w.Body.String())
	}
}

func TestHandlerTransactionStartAndWriteFailuresCloseResources(t *testing.T) {
	db := testDB(t)
	h := New(db, Options{}).(*handler)
	h.read = func() (readTransaction, error) { return nil, errors.New("database down") }
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/?data=out%3B", nil))
	if w.Code != http.StatusInternalServerError || !strings.Contains(w.Body.String(), "Could not start a database read transaction.") {
		t.Fatalf("start failure = %d %q", w.Code, w.Body.String())
	}

	tx := &testTransaction{Transaction: store.NewMemTransaction()}
	h.read = func() (readTransaction, error) { return tx, nil }
	fail := &failingResponseWriter{header: make(http.Header)}
	h.ServeHTTP(fail, httptest.NewRequest(http.MethodGet, "/?data=out%3B", nil))
	if tx.closed.Load() != 1 || fail.status != http.StatusOK {
		t.Fatalf("write failure closes %d, status %d", tx.closed.Load(), fail.status)
	}
}

type failingResponseWriter struct {
	header http.Header
	status int
}

func (w *failingResponseWriter) Header() http.Header       { return w.header }
func (w *failingResponseWriter) WriteHeader(status int)    { w.status = status }
func (w *failingResponseWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestHandlerPreparationGateRejectsConcurrentPreparation(t *testing.T) {
	h := New(testDB(t), Options{MaxConcurrent: 1, MaxQueued: 0}).(*handler)
	started := make(chan struct{})
	release := make(chan struct{})
	h.prepareQuery = func(input requestInput) *engine.PreparedQuery {
		close(started)
		<-release
		return engine.PrepareQL(input.source)
	}
	firstDone := make(chan struct{})
	go func() {
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/?data=out%3B", nil))
		close(firstDone)
	}()
	<-started
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/?data=out%3B", nil))
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("preparation saturation status = %d, want %d", w.Code, http.StatusTooManyRequests)
	}
	close(release)
	<-firstDone
}

func TestHandlerAdmissionClassifications(t *testing.T) {
	db := testDB(t)
	for _, tc := range []struct {
		name string
		opts Options
		want int
	}{
		{"full", Options{MaxConcurrent: 1, MaxQueued: 0}, http.StatusTooManyRequests},
		{"wait", Options{MaxConcurrent: 1, MaxQueued: 1, QueueTimeout: time.Millisecond}, http.StatusGatewayTimeout},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := New(db, tc.opts).(*handler)
			if got := h.execute.acquire(t.Context()); got != admissionAcquired {
				t.Fatalf("occupy gate = %v", got)
			}
			defer h.execute.release()
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/?data=out%3B", nil))
			if w.Code != tc.want || !strings.Contains(w.Body.String(), "The server is too busy") {
				t.Fatalf("status %d, body %q", w.Code, w.Body.String())
			}
		})
	}
}

func TestHandlerShutdownAndForcedWriteReleaseTransactionAndPermit(t *testing.T) {
	shutdown, cancel := context.WithCancel(context.Background())
	defer cancel()
	h := New(testDB(t), Options{Context: shutdown, MaxConcurrent: 1}).(*handler)
	tx := &testTransaction{Transaction: store.NewMemTransaction()}
	h.read = func() (readTransaction, error) { return tx, nil }
	started := make(chan struct{})
	release := make(chan struct{})
	writer := &shutdownResponseWriter{header: make(http.Header), started: started, release: release}
	done := make(chan struct{})
	go func() {
		h.ServeHTTP(writer, httptest.NewRequest(http.MethodGet, "/?data=out%3B", nil))
		close(done)
	}()
	<-started
	cancel()
	close(release)
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("cancelled handler did not exit after forced write release")
	}
	if tx.closed.Load() != 1 {
		t.Fatalf("transaction closes = %d, want 1", tx.closed.Load())
	}
	if got := h.execute.acquire(t.Context()); got != admissionAcquired {
		t.Fatalf("execution permit was not released: %v", got)
	}
	h.execute.release()
}

type shutdownResponseWriter struct {
	header  http.Header
	started chan struct{}
	release chan struct{}
	once    atomic.Bool
}

func (w *shutdownResponseWriter) Header() http.Header { return w.header }
func (w *shutdownResponseWriter) WriteHeader(int)     {}
func (w *shutdownResponseWriter) Write([]byte) (int, error) {
	if w.once.CompareAndSwap(false, true) {
		close(w.started)
	}
	<-w.release
	return 0, io.ErrClosedPipe
}

func TestHandlerShutdownCancelsQueuedRequestWithoutTransaction(t *testing.T) {
	shutdown, cancel := context.WithCancel(context.Background())
	defer cancel()
	h := New(testDB(t), Options{Context: shutdown, MaxConcurrent: 1, MaxQueued: 1}).(*handler)
	if got := h.execute.acquire(t.Context()); got != admissionAcquired {
		t.Fatalf("occupy gate = %v", got)
	}
	defer h.execute.release()
	var reads atomic.Int32
	h.read = func() (readTransaction, error) {
		reads.Add(1)
		return nil, errors.New("must not read")
	}
	cancel()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/?data=out%3B", nil))
	if w.Code != http.StatusServiceUnavailable || reads.Load() != 0 {
		t.Fatalf("shutdown status %d, reads %d", w.Code, reads.Load())
	}
}

func TestGateRejectsAndTimesOut(t *testing.T) {
	g := newGate(1, 1, 15*time.Millisecond)
	if got := g.acquire(t.Context()); got != admissionAcquired {
		t.Fatalf("first admission = %v", got)
	}
	if got := g.acquire(t.Context()); got != admissionTimedOut {
		t.Fatalf("queued admission = %v, want timeout", got)
	}
	if got := g.acquire(t.Context()); got != admissionTimedOut {
		t.Fatalf("released queue capacity must time out, got %v", got)
	}
	g.release()

	g = newGate(1, 1, 0)
	if g.acquire(t.Context()) != admissionAcquired {
		t.Fatal("first admission failed")
	}
	waiting := make(chan admission, 1)
	go func() { waiting <- g.acquire(t.Context()) }()
	for deadline := time.Now().Add(time.Second); ; {
		g.mu.Lock()
		queued := g.queued
		g.mu.Unlock()
		if queued == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("request did not enter queue")
		}
		time.Sleep(time.Millisecond)
	}
	if got := g.acquire(t.Context()); got != admissionRejected {
		t.Fatalf("full queue admission = %v, want rejection", got)
	}
	g.release()
	if got := <-waiting; got != admissionAcquired {
		t.Fatalf("queued request = %v", got)
	}
	g.release()
}

func TestHandlerStreamsWithoutWholeResponseBuffering(t *testing.T) {
	h := New(testDB(t), Options{})
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/?data=node%281%29%3Bout%3B", nil))
	if w.Code != http.StatusOK || !bytes.HasSuffix(w.Body.Bytes(), []byte("\n</osm>\n")) {
		t.Fatalf("response = %d %q", w.Code, w.Body.String())
	}
}

type deadlineResponseWriter struct {
	header    http.Header
	deadlines []time.Time
	flushes   int
}

func (w *deadlineResponseWriter) Header() http.Header         { return w.header }
func (w *deadlineResponseWriter) WriteHeader(int)             {}
func (w *deadlineResponseWriter) Write(p []byte) (int, error) { return len(p), nil }
func (w *deadlineResponseWriter) Flush()                      { w.flushes++ }
func (w *deadlineResponseWriter) SetWriteDeadline(t time.Time) error {
	w.deadlines = append(w.deadlines, t)
	return nil
}

func TestResponseWriterRefreshesWriteIdleDeadline(t *testing.T) {
	idle := 20 * time.Millisecond
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writer := &responseWriter{w: w, response: w, cancel: func() {}, idle: idle}
		for range 3 {
			if _, err := writer.Write([]byte("x")); err != nil {
				t.Errorf("write response progress: %v", err)
				return
			}
			time.Sleep(2 * idle)
		}
	})}
	go func() { _ = srv.Serve(listener) }()
	t.Cleanup(func() { _ = srv.Close() })

	conn, err := net.Dial("tcp", listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := io.WriteString(conn, "GET / HTTP/1.1\r\nHost: test\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	response, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	first := time.Now()
	for range 3 {
		var progress [1]byte
		if _, err := io.ReadFull(response.Body, progress[:]); err != nil || progress[0] != 'x' {
			t.Fatalf("response progress: byte %q, error %v", progress, err)
		}
	}
	if elapsed := time.Since(first); elapsed <= 2*idle {
		t.Fatalf("response did not progress across idle periods: %s", elapsed)
	}
}

func TestErrorDocumentFlushesWithWriteIdleDeadline(t *testing.T) {
	response := &deadlineResponseWriter{header: make(http.Header)}
	h := &handler{opts: Options{WriteIdle: time.Second}}
	h.writeError(response, http.StatusBadRequest, "encoding error: test")
	if response.flushes == 0 || len(response.deadlines) == 0 {
		t.Fatalf("error response did not flush with a deadline: flushes %d deadlines %#v", response.flushes, response.deadlines)
	}
	if len(response.deadlines)%2 != 0 {
		t.Fatalf("deadlines = %#v, want active/clear pairs", response.deadlines)
	}
	for i := 0; i < len(response.deadlines); i += 2 {
		if response.deadlines[i].IsZero() || !response.deadlines[i+1].IsZero() {
			t.Fatalf("deadlines = %#v, want active/clear pairs", response.deadlines)
		}
	}
}

type blockedResponseWriter struct {
	header   http.Header
	released chan struct{}
	once     atomic.Bool
}

func (w *blockedResponseWriter) Header() http.Header { return w.header }
func (w *blockedResponseWriter) WriteHeader(int)     {}
func (w *blockedResponseWriter) Write([]byte) (int, error) {
	<-w.released
	return 0, io.ErrClosedPipe
}
func (w *blockedResponseWriter) SetWriteDeadline(deadline time.Time) error {
	if !deadline.IsZero() && w.once.CompareAndSwap(false, true) {
		time.AfterFunc(time.Until(deadline), func() { close(w.released) })
	}
	return nil
}

func TestResponseWriterWriteIdleDeadlineReleasesBlockedOutput(t *testing.T) {
	response := &blockedResponseWriter{header: make(http.Header), released: make(chan struct{})}
	cancelled := make(chan struct{})
	writer := &responseWriter{
		w: response, response: response, idle: 10 * time.Millisecond,
		cancel: func() { close(cancelled) },
	}
	started := time.Now()
	if _, err := writer.Write([]byte("payload")); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("write error = %v, want closed pipe", err)
	}
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Fatalf("blocked output was not released: %s", elapsed)
	}
	select {
	case <-cancelled:
	case <-time.After(time.Second):
		t.Fatal("write failure did not cancel execution")
	}
}
