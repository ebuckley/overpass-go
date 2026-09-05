package engine

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/ebuckley/overpass-go/diagnostics"
	"github.com/ebuckley/overpass-go/resource"
	"github.com/ebuckley/overpass-go/statement"
	"github.com/ebuckley/overpass-go/store"
)

type capturePanicStatement struct {
	statement.Base
	panicValue any
	manager    *resource.Manager
}

func (*capturePanicStatement) Name() string       { return "capture-panic" }
func (*capturePanicStatement) ResultName() string { return "" }
func (s *capturePanicStatement) Execute(rman *resource.Manager) {
	s.manager = rman
	panic(s.panicValue)
}

func TestRunQLReturnsCancellableContextCause(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	result, err := RunQL(`node["name"];out;`, store.NewMemTransaction(), &bytes.Buffer{}, Options{Context: ctx})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
	if err == nil || err.Error() != "Query cancelled." {
		t.Fatalf("message = %v, want Query cancelled.", err)
	}
	if result.Manager == nil || result.Manager.Transaction() != nil {
		t.Fatal("canceled run retained its checked transaction")
	}
}

func TestEngineReleasesResourcesAfterHardErrorsAndPanics(t *testing.T) {
	tests := []struct {
		name    string
		panic   any
		recover bool
	}{
		{name: "resource error", panic: diagnostics.ResourceError{Message: "limit"}},
		{name: "unexpected panic", panic: "unexpected", recover: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := &capturePanicStatement{panicValue: tc.panic}
			p := &PreparedQuery{root: s, errors: diagnostics.NewErrorOutput()}
			if tc.recover {
				defer func() {
					if recover() != tc.panic {
						t.Fatal("unexpected panic did not propagate")
					}
					if s.manager == nil || s.manager.Transaction() != nil || s.manager.OutputHandler() != nil {
						t.Fatal("panic run retained request-local resources")
					}
				}()
			}
			_, err := p.RunWithHandler(store.NewMemTransaction(), nil, Options{})
			if !tc.recover && err == nil {
				t.Fatal("resource error was not returned")
			}
			if !tc.recover && (s.manager == nil || s.manager.Transaction() != nil || s.manager.OutputHandler() != nil) {
				t.Fatal("hard-error run retained request-local resources")
			}
		})
	}
}

func TestRunQLReturnsDeadlineCause(t *testing.T) {
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	_, err := RunQL(`node["name"];out;`, store.NewMemTransaction(), &bytes.Buffer{}, Options{Context: ctx})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("error = %v, want context.DeadlineExceeded", err)
	}
	if err == nil || err.Error() != "Query timed out." {
		t.Fatalf("message = %v, want Query timed out.", err)
	}
}
