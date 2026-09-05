package engine

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/diagnostics"
	"github.com/ebuckley/overpass-go/output"
	"github.com/ebuckley/overpass-go/resource"
	"github.com/ebuckley/overpass-go/statement"
	"github.com/ebuckley/overpass-go/store"
)

type corruptTransaction struct {
	store.Transaction
	err error
}

func (t corruptTransaction) Err() error { return t.err }

func transactionWithCorruption(err error) store.Transaction {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1})
	return corruptTransaction{Transaction: tx, err: err}
}

func TestTransactionCorruptionBecomesAClosedSelectedDocument(t *testing.T) {
	decodeErr := errors.New("corrupt node record")
	for _, tc := range []struct {
		name  string
		query string
		check func(*testing.T, string)
	}{
		{
			name:  "XML",
			query: `node(1); out ids;`,
			check: func(t *testing.T, got string) {
				t.Helper()
				if !strings.Contains(got, `<remark> runtime error: corrupt node record </remark>`) {
					t.Fatalf("missing runtime error remark: %q", got)
				}
				if !strings.HasSuffix(got, "\n</osm>\n") {
					t.Fatalf("XML footer was not written: %q", got)
				}
			},
		},
		{
			name:  "JSON",
			query: `[out:json]; node(1); out ids;`,
			check: func(t *testing.T, got string) {
				t.Helper()
				var document map[string]any
				if err := json.Unmarshal([]byte(got), &document); err != nil {
					t.Fatalf("JSON document does not close: %v\n%s", err, got)
				}
				if document["remark"] != "runtime error: corrupt node record" {
					t.Fatalf("remark = %#v, want runtime error framing", document["remark"])
				}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out strings.Builder
			_, err := RunQL(tc.query, transactionWithCorruption(decodeErr), &out, Options{})
			if !errors.Is(err, decodeErr) {
				t.Fatalf("error = %v, want corruption error", err)
			}
			tc.check(t, out.String())
		})
	}
}

func TestQuotaFailuresUseSelectedDocumentRemarks(t *testing.T) {
	for _, tc := range []struct {
		name   string
		query  string
		opts   Options
		remark string
	}{
		{
			name:   "XML memory",
			query:  `[maxsize:1]; node(id:1,2); out ids;`,
			remark: `runtime error: Query ran out of memory in "resource_manager" at line 0. It would need at least 2 elements to continue.`,
		},
		{
			name:   "JSON timeout",
			query:  `[out:json]; node(1); out ids;`,
			opts:   Options{Limits: resource.Limits{Timeout: time.Nanosecond}},
			remark: `runtime error: Query timed out in "resource_manager" at line 0 after `,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			txn := store.NewMemTransaction()
			txn.PutNode(datatypes.NodeSkeleton{ID: 1})
			txn.PutNode(datatypes.NodeSkeleton{ID: 2})
			var out strings.Builder
			_, err := RunQL(tc.query, txn, &out, tc.opts)
			if err == nil {
				t.Fatal("expected quota error")
			}
			if strings.HasPrefix(tc.name, "XML") {
				if !strings.Contains(out.String(), tc.remark) {
					t.Fatalf("selected document lacks C++-style quota remark: %q", out.String())
				}
				if !strings.HasSuffix(out.String(), "\n</osm>\n") {
					t.Fatalf("XML footer was not written: %q", out.String())
				}
				return
			}
			var document map[string]any
			if err := json.Unmarshal([]byte(out.String()), &document); err != nil {
				t.Fatalf("JSON footer was not written: %v\n%s", err, out.String())
			}
			if remark, _ := document["remark"].(string); !strings.Contains(remark, tc.remark) {
				t.Fatalf("selected document lacks C++-style quota remark: %#v", document["remark"])
			}
		})
	}
}

func TestExecutionErrorPrecedesTransactionCorruption(t *testing.T) {
	decodeErr := errors.New("corrupt node record")
	queryErr := "query failure"
	root := &panicStatement{value: diagnostics.ResourceError{Message: queryErr}}
	prepared := &PreparedQuery{root: root, errors: diagnostics.NewErrorOutput()}
	var out strings.Builder
	_, err := prepared.RunWithHandler(transactionWithCorruption(decodeErr), output.NewXML(&out), Options{})
	if err == nil || err.Error() != queryErr {
		t.Fatalf("error = %v, want execution error %q", err, queryErr)
	}
	if strings.Contains(out.String(), decodeErr.Error()) {
		t.Fatalf("transaction error replaced execution error: %q", out.String())
	}
	if !strings.Contains(out.String(), "runtime error: "+queryErr) {
		t.Fatalf("caught execution error lacks runtime framing: %q", out.String())
	}
}

func TestUnserializedExecutionErrorKeepsItsErrorText(t *testing.T) {
	queryErr := "query failure"
	prepared := &PreparedQuery{
		root:   &panicStatement{value: diagnostics.ResourceError{Message: queryErr}},
		errors: diagnostics.NewErrorOutput(),
	}
	_, err := prepared.RunWithHandler(store.NewMemTransaction(), nil, Options{})
	if err == nil || err.Error() != queryErr {
		t.Fatalf("error = %v, want unframed execution error %q", err, queryErr)
	}
}

type panicStatement struct {
	statement.Base
	value any
}

func (*panicStatement) Name() string       { return "panic" }
func (*panicStatement) ResultName() string { return "" }
func (s *panicStatement) Execute(*resource.Manager) {
	panic(s.value)
}

type writeError struct{}

func (writeError) Write([]byte) (int, error) { return 0, errors.New("write failed") }

func TestTransactionCorruptionPrecedesWriteError(t *testing.T) {
	decodeErr := errors.New("corrupt node record")
	_, err := RunQL(`node(1); out ids;`, transactionWithCorruption(decodeErr), writeError{}, Options{})
	if !errors.Is(err, decodeErr) {
		t.Fatalf("error = %v, want transaction error", err)
	}
}
