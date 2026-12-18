// Command overpass-server opens one existing read-only database, serves the
// explorer and /api/interpreter, and handles staged shutdown.
//
// It does not inspect queries, alter answers, ingest, migrate, repair, or
// reload data. The interpreter package owns HTTP request behavior, and engine
// owns query preparation, execution, and output.
package main

import (
	"bytes"
	"context"
	"embed"
	"errors"
	"flag"
	"fmt"
	"html/template"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/ebuckley/overpass-go/interpreter"
	"github.com/ebuckley/overpass-go/resource"
	"github.com/ebuckley/overpass-go/store/boltstore"
)

type config struct {
	data, listen, tiles                  string
	maxQueryTime                         time.Duration
	maxQuerySize                         uint64
	maxConcurrent, maxQueued             int
	queueTimeout, writeIdle              time.Duration
	readHeaderTimeout, readTimeout, idle time.Duration
	gracefulDrain, cancelDrain           time.Duration
}

func defaultConfig() config {
	return config{
		tiles:  "https://tile.openstreetmap.org",
		listen: "127.0.0.1:8080", maxQueryTime: 3 * time.Minute,
		maxQuerySize: 536870912, maxConcurrent: 2, maxQueued: 8,
		queueTimeout: 30 * time.Second, writeIdle: 30 * time.Second,
		readHeaderTimeout: 5 * time.Second, readTimeout: 30 * time.Second,
		idle: time.Minute, gracefulDrain: 30 * time.Second, cancelDrain: 5 * time.Second,
	}
}

func parseFlags(args []string) (config, error) {
	c := defaultConfig()
	fs := flag.NewFlagSet("overpass-server", flag.ContinueOnError)
	fs.StringVar(&c.data, "data", "", "existing overpass-go database (required)")
	fs.StringVar(&c.listen, "listen", c.listen, "HTTP listen address")
	fs.StringVar(&c.tiles, "tiles", c.tiles, "OSM-compatible raster tile base URL or local for offline maps")
	fs.DurationVar(&c.maxQueryTime, "max-query-time", c.maxQueryTime, "query execution time ceiling")
	fs.Uint64Var(&c.maxQuerySize, "max-query-size", c.maxQuerySize, "query retained-element ceiling")
	fs.IntVar(&c.maxConcurrent, "max-concurrent", c.maxConcurrent, "active queries")
	fs.IntVar(&c.maxQueued, "max-queued", c.maxQueued, "prepared queries waiting for execution")
	fs.DurationVar(&c.queueTimeout, "queue-timeout", c.queueTimeout, "maximum execution queue wait")
	fs.DurationVar(&c.writeIdle, "write-idle-timeout", c.writeIdle, "maximum response write idle time")
	fs.DurationVar(&c.readHeaderTimeout, "read-header-timeout", c.readHeaderTimeout, "maximum request header read time")
	fs.DurationVar(&c.readTimeout, "read-timeout", c.readTimeout, "maximum request read time")
	fs.DurationVar(&c.idle, "idle-timeout", c.idle, "maximum keep-alive idle time")
	fs.DurationVar(&c.gracefulDrain, "graceful-drain", c.gracefulDrain, "shutdown completion drain")
	fs.DurationVar(&c.cancelDrain, "cancel-drain", c.cancelDrain, "shutdown cancellation drain")
	if err := fs.Parse(args); err != nil {
		return config{}, err
	}
	if fs.NArg() != 0 {
		return config{}, fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	if c.data == "" {
		return config{}, errors.New("-data is required")
	}
	if c.listen == "" {
		return config{}, errors.New("-listen must not be empty")
	}
	if c.maxQueryTime < 0 || c.maxConcurrent < 0 || c.maxQueued < 0 ||
		c.queueTimeout < 0 || c.writeIdle < 0 || c.readHeaderTimeout < 0 || c.readTimeout < 0 ||
		c.idle < 0 || c.gracefulDrain < 0 || c.cancelDrain < 0 {
		return config{}, errors.New("counts and durations must not be negative")
	}
	return c, nil
}

func main() {
	c, err := parseFlags(os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, "overpass-server:", err)
		os.Exit(2)
	}
	signals := make(chan os.Signal, 2)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(signals)
	if err := run(c, signals); err != nil {
		fmt.Fprintln(os.Stderr, "overpass-server:", err)
		os.Exit(1)
	}
}

// run owns the database and listener lifetimes. A nil signal channel serves
// until the HTTP server stops by another means.
func run(c config, signals <-chan os.Signal) error {
	return runWithDatabase(c, signals, nil)
}

// runWithDatabase has a test seam for retaining a real transaction through
// shutdown. Production callers use run and do not install a hook.
func runWithDatabase(c config, signals <-chan os.Signal, opened func(*boltstore.DB)) error {
	db, err := boltstore.Open(c.data)
	if err != nil {
		return err
	}
	if opened != nil {
		opened(db)
	}
	listener, err := net.Listen("tcp", c.listen)
	if err != nil {
		_ = db.Close()
		return err
	}

	shutdownContext, cancelShutdown := context.WithCancelCause(context.Background())
	defer cancelShutdown(nil)
	srv := newHTTPServer(db, c, shutdownContext)
	serveDone := make(chan error, 1)
	go func() { serveDone <- srv.Serve(listener) }()

	forced := false
	if signals == nil {
		err = <-serveDone
	} else {
		select {
		case err = <-serveDone:
		case <-signals:
			err, forced = drain(srv, cancelShutdown, c, signals, serveDone)
		}
	}
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		return closeAfterShutdown(db, forced, err)
	}
	return closeAfterShutdown(db, forced, nil)
}

// closeAfterShutdown waits for DB.Close after ordinary and cooperative
// shutdown. Only a forced connection close can leave a non-cooperative read
// transaction for process exit to reclaim.
func closeAfterShutdown(db interface{ Close() error }, forced bool, runErr error) error {
	if forced {
		go func() { _ = db.Close() }()
		return runErr
	}
	if err := db.Close(); err != nil && runErr == nil {
		return err
	}
	return runErr
}

//go:embed web
var explorer embed.FS

var explorerPage = template.Must(template.ParseFS(explorer, "web/index.html"))

func explorerHandler(attribution, tiles string) http.HandlerFunc {
	// The importer records Overture provenance in the database attribution.
	// Mixed imports also credit OSM for bus routes.
	source := "OpenStreetMap"
	if strings.HasPrefix(attribution, "Data from Overture Maps Foundation") {
		source = "Overture"
	}
	var page bytes.Buffer
	if err := explorerPage.Execute(&page, struct{ Source, Tiles string }{source, strings.TrimRight(tiles, "/")}); err != nil {
		panic(err)
	}
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
		http.ServeContent(w, r, "index.html", time.Time{}, bytes.NewReader(page.Bytes()))
	}
}

func newHTTPServer(db *boltstore.DB, c config, shutdownContext context.Context) *http.Server {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", explorerHandler(db.Attribution(), c.tiles))
	mux.HandleFunc("GET /changelog", changelogHandler())
	mux.HandleFunc("GET /license", licenseHandler(releaseSourceURL))
	mux.HandleFunc("GET /llms.txt", func(w http.ResponseWriter, r *http.Request) {
		http.ServeFileFS(w, r, explorer, "web/llms.txt")
	})
	mux.HandleFunc("GET /assets/{file}", func(w http.ResponseWriter, r *http.Request) {
		http.ServeFileFS(w, r, explorer, "web/"+r.PathValue("file"))
	})
	mux.Handle("/api/interpreter", interpreter.New(db, interpreter.Options{
		Context:       shutdownContext,
		Limits:        resource.Limits{Timeout: c.maxQueryTime, ElementLimit: c.maxQuerySize},
		MaxConcurrent: c.maxConcurrent, MaxQueued: c.maxQueued, QueueTimeout: c.queueTimeout,
		WriteIdle: c.writeIdle,
	}))
	return &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: c.readHeaderTimeout,
		ReadTimeout:       c.readTimeout,
		IdleTimeout:       c.idle,
		// WriteTimeout is intentionally unset. WriteIdle is refreshed by the
		// interpreter for each write, so it is not a total response deadline.
	}
}

var errServerShutdown = errors.New("server shutdown")

func drain(srv *http.Server, cancel context.CancelCauseFunc, c config, signals <-chan os.Signal, serveDone <-chan error) (error, bool) {
	shutdownDone := make(chan error, 1)
	go func() { shutdownDone <- srv.Shutdown(context.Background()) }()

	grace := time.NewTimer(c.gracefulDrain)
	defer grace.Stop()
	select {
	case err := <-shutdownDone:
		return err, false
	case <-signals:
		return forceClose(srv, cancel, serveDone), true
	case <-grace.C:
	}

	cancel(errServerShutdown)
	cancelTimer := time.NewTimer(c.cancelDrain)
	defer cancelTimer.Stop()
	select {
	case err := <-shutdownDone:
		return err, false
	case <-signals:
		return forceClose(srv, cancel, serveDone), true
	case <-cancelTimer.C:
		return forceClose(srv, cancel, serveDone), true
	}
}

// forceClose cancels queries and closes network connections without another
// drain period. Waiting for Serve confirms listener shutdown, not handlers
// that failed to cooperate with cancellation.
func forceClose(srv *http.Server, cancel context.CancelCauseFunc, serveDone <-chan error) error {
	cancel(errServerShutdown)
	closeErr := srv.Close()
	serveErr := <-serveDone
	if closeErr != nil {
		return closeErr
	}
	return serveErr
}
