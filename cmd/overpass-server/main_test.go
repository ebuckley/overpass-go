package main

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"go.etcd.io/bbolt"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/store"
	"github.com/ebuckley/overpass-go/store/boltstore"
)

func makeDB(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "data.db")
	if err := boltstore.Create(path, store.NewMemTransaction(), ""); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestParseFlagsDefaultsAndValidation(t *testing.T) {
	defaults := defaultConfig()
	if defaults.listen != "127.0.0.1:8080" || defaults.maxQueryTime != 3*time.Minute ||
		defaults.maxQuerySize != 536870912 || defaults.maxConcurrent != 2 || defaults.maxQueued != 8 ||
		defaults.queueTimeout != 30*time.Second || defaults.writeIdle != 30*time.Second ||
		defaults.readHeaderTimeout != 5*time.Second || defaults.readTimeout != 30*time.Second ||
		defaults.idle != time.Minute || defaults.gracefulDrain != 30*time.Second || defaults.cancelDrain != 5*time.Second {
		t.Fatalf("defaults = %#v", defaults)
	}
	for _, args := range [][]string{{}, {"-data", "x", "-listen="}, {"-data", "x", "-max-concurrent=-1"}, {"-data", "x", "-graceful-drain=-1s"}} {
		if _, err := parseFlags(args); err == nil {
			t.Fatalf("parseFlags(%q) succeeded", args)
		}
	}
	got, err := parseFlags([]string{"-data", "x", "-max-queued=0", "-queue-timeout=0", "-max-query-time=0", "-write-idle-timeout=0"})
	if err != nil || got.maxQueued != 0 || got.queueTimeout != 0 || got.maxQueryTime != 0 || got.writeIdle != 0 {
		t.Fatalf("zero rules = %#v, %v", got, err)
	}
}

func TestRunFailsBeforeListenForInvalidDatabase(t *testing.T) {
	c := defaultConfig()
	c.data = filepath.Join(t.TempDir(), "missing.db")
	c.listen = "127.0.0.1:0"
	if err := run(c, nil); err == nil {
		t.Fatal("missing database started")
	}

	path := filepath.Join(t.TempDir(), "old.db")
	db, err := bbolt.Open(path, 0o600, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Update(func(tx *bbolt.Tx) error {
		meta, err := tx.CreateBucket([]byte("meta"))
		if err != nil {
			return err
		}
		return meta.Put([]byte("format_version"), []byte{1})
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	c.data = path
	if err := run(c, nil); err == nil {
		t.Fatal("old database started")
	}
}

func TestRunClosesDatabaseWhenBindFails(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	c := defaultConfig()
	c.data, c.listen = makeDB(t), listener.Addr().String()
	var opened *boltstore.DB
	if err := runWithDatabase(c, nil, func(db *boltstore.DB) { opened = db }); err == nil {
		t.Fatal("bind failure did not fail")
	}
	if opened == nil {
		t.Fatal("run did not open the database")
	}
	if _, err := opened.Read(); err == nil {
		t.Fatal("run did not close the database after bind failure")
	}
}

func TestRunKeepsOneDatabaseAfterPathReplacement(t *testing.T) {
	path := makeDB(t)
	port, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := port.Addr().String()
	if err := port.Close(); err != nil {
		t.Fatal(err)
	}
	c := defaultConfig()
	c.data, c.listen, c.gracefulDrain, c.cancelDrain = path, address, time.Second, time.Second
	signals := make(chan os.Signal, 2)
	done := make(chan error, 1)
	go func() { done <- run(c, signals) }()
	url := "http://" + address + "/api/interpreter?data=node%3Bout%3B"
	var first string
	for until := time.Now().Add(time.Second); ; {
		response, err := http.Get(url)
		if err == nil {
			bytes, readErr := io.ReadAll(response.Body)
			response.Body.Close()
			if readErr != nil {
				t.Fatal(readErr)
			}
			first = string(bytes)
			break
		}
		if time.Now().After(until) {
			t.Fatalf("server did not start: %v", err)
		}
		time.Sleep(time.Millisecond)
	}
	newPath := filepath.Join(filepath.Dir(path), "replacement.db")
	txn := store.NewMemTransaction()
	txn.PutNode(datatypes.NodeSkeleton{ID: 1})
	if err := boltstore.Create(newPath, txn, ""); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(newPath, path); err != nil {
		t.Fatal(err)
	}
	response, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	second, err := io.ReadAll(response.Body)
	response.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if string(second) != first || string(second) == "" {
		t.Fatalf("database reload changed response:\nfirst %q\nsecond %q", first, second)
	}
	signals <- os.Interrupt
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("server did not exit after graceful shutdown")
	}
}

func TestHTTPServerUsesNetworkDeadlinesWithoutWriteDeadline(t *testing.T) {
	path := makeDB(t)
	db, err := boltstore.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	c := defaultConfig()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv := newHTTPServer(db, c, ctx)
	if srv.ReadHeaderTimeout != 5*time.Second || srv.ReadTimeout != 30*time.Second || srv.IdleTimeout != time.Minute || srv.WriteTimeout != 0 {
		t.Fatalf("server deadlines = header %s read %s idle %s write %s", srv.ReadHeaderTimeout, srv.ReadTimeout, srv.IdleTimeout, srv.WriteTimeout)
	}
	w := httptest.NewRecorder()
	srv.Handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/not-an-endpoint", nil))
	if w.Code != http.StatusNotFound {
		t.Fatalf("unmounted endpoint status = %d", w.Code)
	}
}

func TestReadTimeoutClosesSlowRequestBody(t *testing.T) {
	path := makeDB(t)
	db, err := boltstore.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	c := defaultConfig()
	c.readTimeout = 20 * time.Millisecond
	srv := newHTTPServer(db, c, context.Background())
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go srv.Serve(listener)
	t.Cleanup(func() { _ = srv.Close() })

	conn, err := net.Dial("tcp", listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_, err = io.WriteString(conn, "POST /api/interpreter HTTP/1.1\r\nHost: test\r\nContent-Length: 100\r\n\r\ndata=node")
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * c.readTimeout)
	if err := conn.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	var response []byte
	var one [1]byte
	for {
		n, readErr := conn.Read(one[:])
		response = append(response, one[:n]...)
		if readErr == nil {
			continue
		}
		if errors.Is(readErr, os.ErrDeadlineExceeded) {
			t.Fatalf("slow request body remained open after ReadTimeout: %q", response)
		}
		break
	}
}

func TestReadHeaderAndIdleDeadlinesCloseSlowConnections(t *testing.T) {
	for _, tc := range []struct {
		name, request string
		configure     func(*http.Server)
	}{
		{"header", "GET / HTTP/1.1\r\n", func(s *http.Server) { s.ReadHeaderTimeout = 20 * time.Millisecond }},
		{"idle", "GET / HTTP/1.1\r\nHost: example\r\n\r\n", func(s *http.Server) { s.IdleTimeout = 20 * time.Millisecond }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) })}
			tc.configure(srv)
			go srv.Serve(listener)
			t.Cleanup(func() { _ = srv.Close() })
			conn, err := net.Dial("tcp", listener.Addr().String())
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			if _, err := conn.Write([]byte(tc.request)); err != nil {
				t.Fatal(err)
			}
			if tc.name == "idle" {
				response, err := http.ReadResponse(bufio.NewReader(conn), nil)
				if err != nil {
					t.Fatal(err)
				}
				if err := response.Body.Close(); err != nil {
					t.Fatal(err)
				}
			}
			if err := conn.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
				t.Fatal(err)
			}
			var one [1]byte
			if _, err := conn.Read(one[:]); err == nil {
				t.Fatal("slow connection remained open")
			}
		})
	}
}

func TestSecondSignalClosesConnectionAndWaitsForHandler(t *testing.T) {
	started := make(chan struct{})
	exited := make(chan struct{})
	srv := &http.Server{Handler: http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
		close(exited)
	})}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	serveDone := make(chan error, 1)
	go func() { serveDone <- srv.Serve(listener) }()
	conn, err := net.Dial("tcp", listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := io.WriteString(conn, "GET / HTTP/1.1\r\nHost: test\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	<-started
	_, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	signals := make(chan os.Signal, 1)
	signals <- os.Interrupt
	start := time.Now()
	if err, _ := drain(srv, cancel, config{gracefulDrain: time.Second, cancelDrain: time.Second}, signals, serveDone); err != nil && !errors.Is(err, http.ErrServerClosed) {
		t.Fatal(err)
	}
	if elapsed := time.Since(start); elapsed > 100*time.Millisecond {
		t.Fatalf("second signal close took %s", elapsed)
	}
	select {
	case <-exited:
	case <-time.After(time.Second):
		t.Fatal("handler did not exit after forced connection close")
	}
	if err := conn.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	var one [1]byte
	if _, err := conn.Read(one[:]); err == nil {
		t.Fatal("second signal did not close the active connection")
	}
}

func TestRunWaitsForDatabaseCloseAfterCooperativeShutdown(t *testing.T) {
	port, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := port.Addr().String()
	if err := port.Close(); err != nil {
		t.Fatal(err)
	}
	c := defaultConfig()
	c.data, c.listen = makeDB(t), address

	transactions := make(chan *boltstore.Tx, 1)
	signals := make(chan os.Signal, 1)
	done := make(chan error, 1)
	go func() {
		done <- runWithDatabase(c, signals, func(db *boltstore.DB) {
			tx, openErr := db.Read()
			if openErr != nil {
				t.Errorf("opening held transaction: %v", openErr)
				return
			}
			transactions <- tx
		})
	}()
	var tx *boltstore.Tx
	select {
	case tx = <-transactions:
	case <-time.After(time.Second):
		t.Fatal("server did not open the held transaction")
	}
	signals <- os.Interrupt
	select {
	case err := <-done:
		t.Fatalf("run exited before its transaction closed: %v", err)
	case <-time.After(30 * time.Millisecond):
	}
	if err := tx.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("run did not finish after transaction close")
	}
}

type blockingCloser struct {
	started chan struct{}
	release chan struct{}
}

func (c blockingCloser) Close() error {
	close(c.started)
	<-c.release
	return nil
}

func TestForcedCloseDoesNotWaitForDatabaseClose(t *testing.T) {
	closer := blockingCloser{started: make(chan struct{}), release: make(chan struct{})}
	start := time.Now()
	if err := closeAfterShutdown(closer, true, nil); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(start); elapsed > 100*time.Millisecond {
		t.Fatalf("forced database cleanup took %s", elapsed)
	}
	select {
	case <-closer.started:
	case <-time.After(time.Second):
		t.Fatal("forced database cleanup did not start")
	}
	close(closer.release)
}

func TestDrainGracefulAndForcedCloseAreBounded(t *testing.T) {
	for _, tc := range []struct {
		name    string
		release bool
		second  bool
	}{{"graceful", true, false}, {"second-signal", false, true}, {"forced", false, false}} {
		t.Run(tc.name, func(t *testing.T) {
			started := make(chan struct{})
			release := make(chan struct{})
			srv := &http.Server{Handler: http.HandlerFunc(func(http.ResponseWriter, *http.Request) { close(started); <-release })}
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			serveDone := make(chan error, 1)
			go func() { serveDone <- srv.Serve(listener) }()
			go func() { _, _ = http.Get("http://" + listener.Addr().String()) }()
			<-started
			if tc.release {
				close(release)
			}
			shutdown, cancel := context.WithCancelCause(context.Background())
			defer cancel(nil)
			signals := make(chan os.Signal, 1)
			if tc.second {
				signals <- os.Interrupt
			}
			grace := 15 * time.Millisecond
			if tc.second {
				grace = time.Second
			}
			start := time.Now()
			err, _ = drain(srv, cancel, config{gracefulDrain: grace, cancelDrain: 10 * time.Millisecond}, signals, serveDone)
			if err != nil && !errors.Is(err, http.ErrServerClosed) {
				t.Fatal(err)
			}
			if !tc.release && time.Since(start) > time.Second {
				t.Fatal("forced drain was not bounded")
			}
			if tc.second && time.Since(start) > 100*time.Millisecond {
				t.Fatal("second signal did not skip graceful drain")
			}
			if shutdown.Err() == nil && !tc.release {
				t.Fatal("forced drain did not cancel queries")
			}
			if !tc.release {
				close(release)
			}
		})
	}
}
