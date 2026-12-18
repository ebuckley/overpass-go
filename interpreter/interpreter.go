// Package interpreter provides the HTTP behavior of the Overpass interpreter
// endpoint. It owns request decoding, admission, and response framing; it does
// not own a listener or the database lifecycle.
package interpreter

import (
	"context"
	"errors"
	"fmt"
	"html"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/ebuckley/overpass-go/diagnostics"
	"github.com/ebuckley/overpass-go/engine"
	"github.com/ebuckley/overpass-go/output"
	"github.com/ebuckley/overpass-go/resource"
	"github.com/ebuckley/overpass-go/store"
	"github.com/ebuckley/overpass-go/store/boltstore"
)

const maxRequestBytes = 16 << 20

// Options is operator policy for one interpreter endpoint. Zero values use
// one active query and no queue. Negative values are invalid.
type Options struct {
	// Context is cancelled when the owning server begins forced shutdown.
	// Nil uses a context that never cancels.
	Context       context.Context
	Limits        resource.Limits
	MaxConcurrent int
	MaxQueued     int
	QueueTimeout  time.Duration
	WriteIdle     time.Duration
}

// New returns the handler for one /api/interpreter mount. db remains owned by
// its caller and must stay open while the handler is in use.
func New(db *boltstore.DB, opts Options) http.Handler {
	if db == nil {
		panic("interpreter: nil database")
	}
	if opts.MaxConcurrent < 0 || opts.MaxQueued < 0 || opts.QueueTimeout < 0 || opts.WriteIdle < 0 {
		panic("interpreter: negative option")
	}
	if opts.MaxConcurrent == 0 {
		opts.MaxConcurrent = 1
	}
	if opts.Context == nil {
		opts.Context = context.Background()
	}
	return &handler{
		db:      db,
		opts:    opts,
		prepare: make(chan struct{}, opts.MaxConcurrent+opts.MaxQueued),
		execute: newGate(opts.MaxConcurrent, opts.MaxQueued, opts.QueueTimeout),
		read: func() (readTransaction, error) {
			return db.Read()
		},
		prepareQuery: func(input requestInput) *engine.PreparedQuery {
			if input.xml {
				return engine.PrepareXML(input.source)
			}
			return engine.PrepareQL(input.source)
		},
	}
}

// readTransaction is the request-local ownership seam. It permits handler
// tests to prove close behavior without making database lifecycle public.
type readTransaction interface {
	store.Transaction
	Close() error
}

type handler struct {
	db           *boltstore.DB
	opts         Options
	prepare      chan struct{}
	execute      *gate
	read         func() (readTransaction, error)
	prepareQuery func(requestInput) *engine.PreparedQuery
}

func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodHead {
		w = noBodyResponseWriter{ResponseWriter: w}
	}
	h.setCORS(w, r)
	if r.Method == http.MethodOptions {
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		w.Header().Set("Content-Type", output.FormatXML.ContentType())
		w.Header().Set("Content-Length", "0")
		w.WriteHeader(http.StatusOK)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodPost && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, POST, HEAD, OPTIONS")
		h.writeError(w, http.StatusMethodNotAllowed, "encoding error: Unsupported HTTP method.")
		return
	}
	if !h.takePreparation() {
		h.writeError(w, http.StatusTooManyRequests, "runtime error: The server is too busy to accept this request.")
		return
	}
	input, decodeErr := decodeRequest(r)
	var prepared *engine.PreparedQuery
	if decodeErr == nil {
		prepared = h.prepareQuery(input)
	}
	h.releasePreparation()
	if decodeErr != nil {
		h.writeError(w, http.StatusBadRequest, "encoding error: "+decodeErr.Error())
		return
	}

	errs := prepared.Errors()
	if errs.HasStaticError() {
		h.writeDiagnostics(w, http.StatusBadRequest, errs)
		return
	}
	format := prepared.OutputFormat()
	cfg, err := format.Configure(output.HandlerOptions{JSONP: input.parameters["jsonp"]})
	if err != nil {
		h.writeError(w, http.StatusBadRequest, "encoding error: "+err.Error())
		return
	}
	_ = cfg // PreparedQuery configures the selected handler from Options.

	if r.Method == http.MethodHead {
		w.Header().Set("Content-Type", format.ContentType())
		w.WriteHeader(http.StatusOK)
		return
	}

	executionContext, stopExecution := h.executionContext(r.Context())
	defer stopExecution()
	admission := h.execute.acquire(executionContext)
	if admission == admissionRejected {
		h.writeError(w, http.StatusTooManyRequests, "runtime error: The server is too busy to accept this request.")
		return
	}
	if admission == admissionTimedOut {
		h.writeError(w, http.StatusGatewayTimeout, "runtime error: The server is too busy to accept this request.")
		return
	}
	if admission == admissionCancelled {
		if h.opts.Context.Err() != nil {
			h.writeError(w, http.StatusServiceUnavailable, "runtime error: The server is shutting down.")
		}
		return
	}
	defer h.execute.release()

	tx, err := h.read()
	if err != nil {
		log.Printf("interpreter: database read transaction failed: %v", err)
		h.writeError(w, http.StatusInternalServerError, "runtime error: Could not start a database read transaction.")
		return
	}
	defer tx.Close()

	w.Header().Set("Content-Type", format.ContentType())
	w.WriteHeader(http.StatusOK)
	ctx, cancel := context.WithCancel(executionContext)
	defer cancel()
	writer := &responseWriter{w: w, response: w, cancel: cancel, idle: h.opts.WriteIdle}
	_, runErr := prepared.Run(tx, writer, engine.Options{
		Context: ctx, Timestamp: h.db.OSMBase(), Attribution: h.db.Attribution(),
		Limits: h.opts.Limits, JSONP: input.parameters["jsonp"],
	})
	if runErr != nil || writer.err != nil {
		// Output can already be partial. The selected document cannot safely be
		// replaced with an XHTML error at this point.
		cancel()
	}
}

// executionContext stops a request for either client cancellation or process
// shutdown. The request context remains the parent so client disconnects keep
// their ordinary no-second-response behavior while queued.
func (h *handler) executionContext(request context.Context) (context.Context, func()) {
	ctx, cancel := context.WithCancelCause(request)
	stop := context.AfterFunc(h.opts.Context, func() { cancel(context.Cause(h.opts.Context)) })
	return ctx, func() {
		stop()
		cancel(nil)
	}
}

func (h *handler) takePreparation() bool {
	select {
	case h.prepare <- struct{}{}:
		return true
	default:
		return false
	}
}
func (h *handler) releasePreparation() { <-h.prepare }

// setCORS ports the conditional CORS headers from frontend/web_output.cc:136-149,
// 163-176. The request-header echo is intentionally independent of Origin.
func (h *handler) setCORS(w http.ResponseWriter, r *http.Request) {
	if headers := r.Header.Get("Access-Control-Request-Headers"); headers != "" {
		w.Header().Set("Access-Control-Allow-Headers", headers)
	}
	if r.Header.Get("Origin") != "" {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Max-Age", "600")
	}
}

func (h *handler) writeDiagnostics(w http.ResponseWriter, status int, errs *diagnostics.ErrorOutput) {
	var messages []string
	for _, msg := range errs.EncodingErrors() {
		messages = append(messages, "encoding error: "+msg)
	}
	for _, msg := range errs.ParseErrors() {
		messages = append(messages, "parse error: "+msg)
	}
	for _, msg := range errs.StaticErrors() {
		messages = append(messages, "static error: "+msg)
	}
	h.writeErrors(w, status, messages)
}

// writeError ports the pre-payload XHTML framing from basic_formats.cc:32-75
// and web_output.cc:224-240,296-305. Errors are escaped before output starts.
func (h *handler) writeError(w http.ResponseWriter, status int, message string) {
	h.writeErrors(w, status, []string{message})
}

func (h *handler) writeErrors(w http.ResponseWriter, status int, messages []string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	// Error documents can contain parser diagnostics from a large request.
	// Stream each part so they do not bypass the response write-idle policy.
	writer := &responseWriter{w: w, response: w, cancel: func() {}, idle: h.opts.WriteIdle}
	write := func(text string) bool {
		_, err := io.WriteString(writer, text)
		return err == nil
	}
	if !write("<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n" +
		"<!DOCTYPE html PUBLIC \"-//W3C//DTD XHTML 1.0 Strict//EN\"\n" +
		"    \"http://www.w3.org/TR/xhtml1/DTD/xhtml1-strict.dtd\">\n" +
		"<html xmlns=\"http://www.w3.org/1999/xhtml\" xml:lang=\"en\" lang=\"en\">\n" +
		"<head>\n  <meta http-equiv=\"content-type\" content=\"text/html; charset=utf-8\" lang=\"en\"/>\n" +
		"  <title>OSM3S Response</title>\n</head>\n<body>\n\n") {
		return
	}
	for _, message := range messages {
		if !write("<p><strong style=\"color:#FF0000\">Error</strong>: ") ||
			!write(html.EscapeString(message)) || !write(" </p>\n") {
			return
		}
	}
	write("\n</body>\n</html>\n")
}

// responseWriter refreshes the per-write idle deadline required by ticket 004.
// Payload writes follow frontend/web_output.cc:153-180, which writes selected
// output directly and has no connection write-deadline seam. The deadline is
// Go server policy that bounds a blocked response write.
type responseWriter struct {
	w        io.Writer
	response http.ResponseWriter
	cancel   context.CancelFunc
	idle     time.Duration
	err      error
}

func (w *responseWriter) Write(p []byte) (int, error) {
	if w.err != nil {
		return 0, w.err
	}
	controller := http.NewResponseController(w.response)
	if w.idle > 0 {
		// C++ writes payload bytes directly (web_output.cc:153-180). This Go
		// server policy refreshes an idle deadline around every write and flush.
		_ = controller.SetWriteDeadline(time.Now().Add(w.idle))
		defer func() { _ = controller.SetWriteDeadline(time.Time{}) }()
	}
	n, err := w.w.Write(p)
	if err == nil {
		// Flush while the deadline remains active. This prevents a buffered
		// response from holding an execution permit after Write returns.
		err = controller.Flush()
		if errors.Is(err, http.ErrNotSupported) {
			err = nil
		}
	}
	if err != nil {
		w.err = err
		w.cancel()
		log.Printf("interpreter: response write failed: %v", err)
		return n, err
	}
	return n, nil
}

// requestInput is one decoded request. parameters are retained because JSONP
// can arrive in either a GET query string or a form body.
// noBodyResponseWriter preserves HEAD status and headers while discarding all
// payload bytes. This includes pre-output XHTML errors.
type noBodyResponseWriter struct{ http.ResponseWriter }

func (w noBodyResponseWriter) Write(p []byte) (int, error) { return len(p), nil }

// Unwrap lets ResponseController reach a wrapped server writer.
func (w noBodyResponseWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

type requestInput struct {
	source     string
	xml        bool
	parameters map[string]string
}

// decodeRequest ports user_interface.cc:127-245's GET-over-body and raw-body
// fallback rules. Request media types are deliberately not used.
func decodeRequest(r *http.Request) (requestInput, error) {
	raw := r.URL.RawQuery
	if strings.TrimSpace(raw) == "" && r.Method != http.MethodGet && r.Body != nil {
		body, err := io.ReadAll(io.LimitReader(r.Body, maxRequestBytes+1))
		if err != nil {
			return requestInput{}, fmt.Errorf("Your input is too long.")
		}
		raw = string(body)
	}
	if len(raw) > maxRequestBytes {
		return requestInput{}, fmt.Errorf("Your input is too long.")
	}
	if raw == "" {
		// CGI input lines end in a newline. Thus an empty POST reaches the
		// whitespace diagnostic in user_interface.cc:172-185.
		if r.Method != http.MethodGet {
			return requestInput{}, fmt.Errorf("Your input contains only whitespace.")
		}
		return requestInput{}, fmt.Errorf("Your input is empty.")
	}
	if strings.TrimSpace(raw) == "" {
		return requestInput{}, fmt.Errorf("Your input contains only whitespace.")
	}
	trimmed := strings.TrimSpace(raw)
	if strings.HasPrefix(trimmed, "<") {
		return xmlRequest(trimmed), nil
	}
	params := decodeParameters(raw)
	src := params["data"]
	if src == "" {
		src = raw
	}
	if strings.TrimSpace(src) == "" {
		return requestInput{}, fmt.Errorf("Your input contains only whitespace.")
	}
	if strings.HasPrefix(strings.TrimSpace(src), "<") {
		input := xmlRequest(strings.TrimSpace(src))
		input.parameters = params
		return input, nil
	}
	if bbox := params["bbox"]; bbox != "" {
		parts := strings.Split(bbox, ",")
		if len(parts) == 4 {
			replacement := strings.Join([]string{parts[1], parts[0], parts[3], parts[2]}, ",")
			src = strings.ReplaceAll(src, "(bbox)", "("+replacement+")")
			src = strings.Replace(src, "[bbox]", "[bbox:"+replacement+"]", 1)
		}
	}
	return requestInput{source: src, parameters: params}, nil
}

// xmlRequest ports user_interface.cc:37-105's XML convenience wrapper.
func xmlRequest(source string) requestInput {
	if strings.HasPrefix(source, "<?") {
		return requestInput{source: source, xml: true}
	}
	if strings.Contains(source, "<osm-script") {
		return requestInput{source: "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n" + source, xml: true}
	}
	return requestInput{source: "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<osm-script>\n" + source + "\n</osm-script>\n", xml: true}
}

func decodeParameters(raw string) map[string]string {
	params := make(map[string]string)
	for _, item := range strings.Split(raw, "&") {
		key, value, ok := strings.Cut(item, "=")
		if !ok {
			continue
		}
		if decoded, err := url.QueryUnescape(value); err == nil {
			params[key] = decoded
		}
	}
	return params
}

type admission uint8

const (
	admissionAcquired admission = iota
	admissionRejected
	admissionTimedOut
	admissionCancelled
)

type gate struct {
	permits   chan struct{}
	maxQueued int
	timeout   time.Duration
	mu        sync.Mutex
	queued    int
}

func newGate(active, queued int, timeout time.Duration) *gate {
	g := &gate{permits: make(chan struct{}, active), maxQueued: queued, timeout: timeout}
	for range active {
		g.permits <- struct{}{}
	}
	return g
}
func (g *gate) acquire(ctx context.Context) admission {
	select {
	case <-g.permits:
		return admissionAcquired
	default:
	}
	g.mu.Lock()
	if g.queued >= g.maxQueued {
		g.mu.Unlock()
		return admissionRejected
	}
	g.queued++
	g.mu.Unlock()
	defer func() { g.mu.Lock(); g.queued--; g.mu.Unlock() }()
	if g.timeout == 0 {
		select {
		case <-g.permits:
			return admissionAcquired
		case <-ctx.Done():
			return admissionCancelled
		}
	}
	timer := time.NewTimer(g.timeout)
	defer timer.Stop()
	select {
	case <-g.permits:
		return admissionAcquired
	case <-timer.C:
		return admissionTimedOut
	case <-ctx.Done():
		return admissionCancelled
	}
}
func (g *gate) release() { g.permits <- struct{}{} }
