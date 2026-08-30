package engine

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"overpass-go/store"
)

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
