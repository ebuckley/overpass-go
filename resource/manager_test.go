package resource

import (
	"context"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/diagnostics"
	"github.com/ebuckley/overpass-go/geometry"
	"github.com/ebuckley/overpass-go/output"
	"github.com/ebuckley/overpass-go/store"
)

func newTestManager() *Manager {
	return NewManager(Limits{}, diagnostics.NewErrorOutput(), nil)
}

func TestSwapSetPublishesResult(t *testing.T) {
	m := newTestManager()
	s := datatypes.NewSet()
	s.Nodes[1] = []datatypes.NodeSkeleton{{ID: 42}}

	m.SwapSet("_", s)

	got := m.GetSet("_")
	if got == nil || len(got.Nodes[1]) != 1 || got.Nodes[1][0].ID != 42 {
		t.Fatalf("expected published set to be readable via GetSet, got %+v", got)
	}
}

func TestGetSetUnknownNameReturnsNil(t *testing.T) {
	m := newTestManager()
	if m.GetSet("nope") != nil {
		t.Fatalf("expected nil for a name never published")
	}
}

func TestPushPopStackFrameScopesSets(t *testing.T) {
	m := newTestManager()
	s := datatypes.NewSet()
	s.Nodes[1] = []datatypes.NodeSkeleton{{ID: 1}}
	m.SwapSet("_", s)

	m.PushStackFrame()
	if m.GetSet("_") == nil {
		t.Fatalf("expected GetSet to walk outward and see the parent frame's set (Runtime_Stack_Frame::get_set recurses to parent)")
	}
	m.PopStackFrame()

	if m.GetSet("_") == nil {
		t.Fatalf("expected the outer frame's set to survive popping the inner frame")
	}
}

func TestGetSetPrefersLocalOverOuterWhenShadowed(t *testing.T) {
	m := newTestManager()
	outer := datatypes.NewSet()
	outer.Nodes[1] = []datatypes.NodeSkeleton{{ID: 1}}
	m.SwapSet("_", outer)

	m.PushStackFrame()
	inner := datatypes.NewSet()
	inner.Nodes[1] = []datatypes.NodeSkeleton{{ID: 2}}
	m.SwapSet("_", inner)

	got := m.GetSet("_")
	if got == nil || len(got.Nodes[1]) != 1 || got.Nodes[1][0].ID != 2 {
		t.Fatalf("expected the inner frame's own binding to shadow the outer one, got %+v", got)
	}
	m.PopStackFrame()

	got = m.GetSet("_")
	if got == nil || got.Nodes[1][0].ID != 1 {
		t.Fatalf("expected the outer binding to be visible again after popping the shadowing frame, got %+v", got)
	}
}

func TestPopStackFrameBelowTopLevelPanics(t *testing.T) {
	m := newTestManager()
	defer func() {
		if recover() == nil {
			t.Fatalf("expected popping the top-level frame to panic")
		}
	}()
	m.PopStackFrame()
}

func TestCopyOutwardIsNonDestructive(t *testing.T) {
	m := newTestManager()
	outer := datatypes.NewSet()
	outer.Nodes[1] = []datatypes.NodeSkeleton{{ID: 7}}
	m.SwapSet("from", outer)

	m.PushStackFrame()
	m.CopyOutward("from", "from")

	inner := m.GetSet("from")
	if inner == nil || len(inner.Nodes[1]) != 1 {
		t.Fatalf("expected CopyOutward to make the parent's set visible in the child frame under the dest name")
	}
	m.PopStackFrame()

	// The parent's own binding must be untouched by CopyOutward (unlike MoveOutward).
	got := m.GetSet("from")
	if got == nil || len(got.Nodes[1]) != 1 {
		t.Fatalf("expected CopyOutward to leave the parent's binding intact, got %+v", got)
	}
}

func TestMoveOutwardClearsParentBinding(t *testing.T) {
	m := newTestManager()
	outer := datatypes.NewSet()
	outer.Nodes[1] = []datatypes.NodeSkeleton{{ID: 7}}
	m.SwapSet("into", outer)

	m.PushStackFrame()
	m.MoveOutward("into", "into")

	inner := m.GetSet("into")
	if inner == nil || len(inner.Nodes[1]) != 1 {
		t.Fatalf("expected MoveOutward to move the parent's set into the child frame")
	}
	m.PopStackFrame()

	// Popping without publishing anything else back leaves "into" empty in
	// the parent, since MoveOutward removed it from there.
	got := m.GetSet("into")
	if got != nil {
		t.Fatalf("expected MoveOutward to have cleared the parent's binding, got %+v", got)
	}
}

func TestCopyInwardThenUnionInwardPublishesToParent(t *testing.T) {
	m := newTestManager()
	outer := datatypes.NewSet()
	outer.Nodes[1] = []datatypes.NodeSkeleton{{ID: 7}}
	m.SwapSet("from", outer)

	m.PushStackFrame()
	m.CopyInward("from", "from")
	inner := m.GetSet("from")
	if inner == nil || len(inner.Nodes[1]) != 1 {
		t.Fatalf("expected CopyInward to make the parent's set visible in the parent under the same name (no-op copy here)")
	}

	result := datatypes.NewSet()
	result.Ways[1] = []datatypes.WaySkeleton{{ID: 99}}
	m.SwapSet("_", result)
	m.UnionInward("_", "into")
	m.PopStackFrame()

	published := m.GetSet("into")
	if published == nil || len(published.Ways[1]) != 1 {
		t.Fatalf("expected UnionInward to publish the child's result into the parent frame under the dest name")
	}
}

func TestUnionInwardDedupesAndReportsGrowth(t *testing.T) {
	m := newTestManager()
	outer := datatypes.NewSet()
	outer.Nodes[1] = []datatypes.NodeSkeleton{{ID: 1}, {ID: 2}}
	m.SwapSet("_", outer)

	m.PushStackFrame()
	inner := datatypes.NewSet()
	inner.Nodes[1] = []datatypes.NodeSkeleton{{ID: 2}, {ID: 3}}
	m.SwapSet("_", inner)

	grew := m.UnionInward("_", "_")
	if !grew {
		t.Fatalf("expected UnionInward to report growth (id 3 is new)")
	}

	m.PopStackFrame()
	got := m.GetSet("_")
	if len(got.Nodes[1]) != 3 {
		t.Fatalf("expected 3 deduplicated nodes after UnionInward, got %+v", got.Nodes[1])
	}
}

func TestUnionInwardReportsNoGrowthWhenNothingNew(t *testing.T) {
	m := newTestManager()
	outer := datatypes.NewSet()
	outer.Nodes[1] = []datatypes.NodeSkeleton{{ID: 1}, {ID: 2}}
	m.SwapSet("_", outer)

	m.PushStackFrame()
	inner := datatypes.NewSet()
	inner.Nodes[1] = []datatypes.NodeSkeleton{{ID: 1}}
	m.SwapSet("_", inner)

	if grew := m.UnionInward("_", "_"); grew {
		t.Fatalf("expected UnionInward to report no growth when the child's elements are already present")
	}
}

func TestSubtractFromInward(t *testing.T) {
	m := newTestManager()
	outer := datatypes.NewSet()
	outer.Nodes[1] = []datatypes.NodeSkeleton{{ID: 1}, {ID: 2}, {ID: 3}}
	m.SwapSet("into", outer)

	m.PushStackFrame()
	inner := datatypes.NewSet()
	inner.Nodes[1] = []datatypes.NodeSkeleton{{ID: 2}}
	m.SwapSet("_", inner)

	m.SubtractFromInward("_", "into")
	m.PopStackFrame()

	got := m.GetSet("into")
	if len(got.Nodes[1]) != 2 {
		t.Fatalf("expected id 2 removed from the parent's set, got %+v", got.Nodes[1])
	}
}

func TestMoveAllInwardExceptList(t *testing.T) {
	m := newTestManager()
	m.PushStackFrame()
	a := datatypes.NewSet()
	a.Nodes[1] = []datatypes.NodeSkeleton{{ID: 1}}
	m.SwapSet("a", a)
	b := datatypes.NewSet()
	b.Nodes[1] = []datatypes.NodeSkeleton{{ID: 2}}
	m.SwapSet("b", b)

	m.MoveAllInward("b")
	m.PopStackFrame()

	if m.GetSet("a") == nil {
		t.Fatalf("expected set 'a' to be moved into the parent frame")
	}
	if m.GetSet("b") != nil {
		t.Fatalf("expected set 'b' to be excluded from MoveAllInward and discarded with the popped frame")
	}
}

func TestHealthCheckPanicsOnTimeout(t *testing.T) {
	m := NewManager(Limits{Timeout: 1 * time.Nanosecond}, diagnostics.NewErrorOutput(), nil)

	defer func() {
		r := recover()
		err, ok := r.(diagnostics.ResourceError)
		if !ok {
			t.Fatalf("panic = %T, want diagnostics.ResourceError", r)
		}
		if err.Message != `Query timed out in "resource_manager" at line 0 after 1 seconds.` {
			t.Fatalf("timeout text = %q", err.Message)
		}
	}()
	m.HealthCheck(time.Second, 0)
}

func TestHealthCheckPanicsOnElementLimit(t *testing.T) {
	m := NewManager(Limits{ElementLimit: 10}, diagnostics.NewErrorOutput(), nil)

	m.HealthCheck(0, 5) // under budget, must not panic

	defer func() {
		r := recover()
		err, ok := r.(diagnostics.ResourceError)
		if !ok {
			t.Fatalf("panic = %T, want diagnostics.ResourceError", r)
		}
		if err.Message != `Query ran out of memory in "resource_manager" at line 0. It would need at least 15 elements to continue.` {
			t.Fatalf("memory text = %q", err.Message)
		}
	}()
	m.HealthCheck(0, 10)
}

func TestHealthCheckUnlimitedNeverPanics(t *testing.T) {
	m := newTestManager()
	m.HealthCheck(time.Hour, 1<<40)
}

// --- the output handler and the limit ceiling -----------------------------

// fakeHandler is an output.Handler that records only what these tests ask
// about. The serialized bytes are not this package's subject — output and
// statements/print test those.
type fakeHandler struct{ remarks, errors []string }

func (h *fakeHandler) WriteHeader(timestamp, areaTimestamp string)                                  {}
func (h *fakeHandler) WriteFooter()                                                                 {}
func (h *fakeHandler) DisplayRemark(text string)                                                    { h.remarks = append(h.remarks, text) }
func (h *fakeHandler) DisplayError(text string)                                                     { h.errors = append(h.errors, text) }
func (h *fakeHandler) PrintNode(datatypes.NodeSkeleton, []output.Tag, output.Mode)                  {}
func (h *fakeHandler) PrintWay(datatypes.WaySkeleton, geometry.Geometry, []output.Tag, output.Mode) {}
func (h *fakeHandler) PrintRelation(datatypes.RelationSkeleton, geometry.Geometry, []output.Tag, output.Mode) {
}
func (h *fakeHandler) PrintDerived(string, datatypes.ObjectID, geometry.Geometry, []output.Tag, output.Mode) {
}
func (h *fakeHandler) Err() error { return nil }

// TestSetOutputHandlerWiresTheRuntimeDiagnosticSink pins that installing a
// handler is also what makes a runtime remark reach the document, the way the
// C++ Error_Output holds the handler and forwards to display_remark.
func TestSetOutputHandlerWiresTheRuntimeDiagnosticSink(t *testing.T) {
	errs := diagnostics.NewErrorOutput()
	m := NewManager(Limits{}, errs, nil)
	h := &fakeHandler{}
	m.SetOutputHandler(h)

	errs.RuntimeRemark("make-area: ways could not be chained")
	if len(h.remarks) != 1 {
		t.Fatalf("expected the remark to reach the handler, got %v", h.remarks)
	}

	m.SetOutputHandler(nil)
	errs.RuntimeRemark("after removal")
	if len(h.remarks) != 1 {
		t.Errorf("a removed handler must receive nothing more, got %v", h.remarks)
	}
}

// TestLimitCeilingCapsALaterSetLimits pins the seam engine.Options.Limits
// needs: osm-script calls SetLimits at the first instruction of every run, so
// without a ceiling a caller-imposed budget would never survive.
func TestLimitCeilingCapsALaterSetLimits(t *testing.T) {
	m := NewManager(Limits{}, diagnostics.NewErrorOutput(), nil)
	m.SetLimitCeiling(Limits{Timeout: time.Second, ElementLimit: 10})

	// A query asking for more than the ceiling is cut down to it.
	m.SetLimits(Limits{Timeout: time.Hour, ElementLimit: 1000})
	if m.limits.Timeout != time.Second || m.limits.ElementLimit != 10 {
		t.Errorf("expected the ceiling to hold, got %+v", m.limits)
	}

	// A query asking for less keeps its own, smaller budget.
	m.SetLimits(Limits{Timeout: time.Millisecond, ElementLimit: 2})
	if m.limits.Timeout != time.Millisecond || m.limits.ElementLimit != 2 {
		t.Errorf("expected the lower query budget to hold, got %+v", m.limits)
	}

	// An unlimited query budget becomes the ceiling rather than unlimited.
	m.SetLimits(Limits{})
	if m.limits.Timeout != time.Second || m.limits.ElementLimit != 10 {
		t.Errorf("expected unlimited to be capped to the ceiling, got %+v", m.limits)
	}
}

// TestNoCeilingLeavesSetLimitsAlone keeps the default behavior: with no
// ceiling installed, a query's own settings header wins outright, as in the
// C++.
func TestNoCeilingLeavesSetLimitsAlone(t *testing.T) {
	m := newTestManager()
	m.SetLimits(Limits{Timeout: time.Hour, ElementLimit: 1000})
	if m.limits.Timeout != time.Hour || m.limits.ElementLimit != 1000 {
		t.Errorf("got %+v", m.limits)
	}
}

func TestHealthCheckCancellationPrecedesLimits(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	m := NewManagerWithContext(ctx, Limits{Timeout: time.Nanosecond, ElementLimit: 1}, diagnostics.NewErrorOutput(), nil)
	defer func() {
		got := recover()
		err, ok := got.(diagnostics.CancellationError)
		if !ok {
			t.Fatalf("panic = %T, want CancellationError", got)
		}
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancellation cause was not preserved: %v", err)
		}
	}()
	m.HealthCheck(0, 2)
}

func TestCheckedScanStopsAtTheNextElement(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	tx := store.NewMemTransaction()
	for i := 0; i < 300; i++ {
		tx.PutNode(datatypes.NodeSkeleton{ID: datatypes.ObjectID(i + 1)})
	}
	m := NewManagerWithContext(ctx, Limits{}, diagnostics.NewErrorOutput(), tx)
	seen := 0
	defer func() {
		if _, ok := recover().(diagnostics.CancellationError); !ok {
			t.Fatalf("scan did not stop with CancellationError")
		}
		if seen != 1 {
			t.Fatalf("scan yielded %d elements after cancellation, want 1", seen)
		}
	}()
	for range m.Transaction().Nodes(store.All()) {
		seen++
		cancel()
	}
}

func TestReleaseKeepsRootResultAndDropsRequestReferences(t *testing.T) {
	m := NewManager(Limits{}, diagnostics.NewErrorOutput(), store.NewMemTransaction())
	m.SwapSet("_", datatypes.NewSet())
	m.PushStackFrame()
	m.SetOutputHandler(output.NewXML(io.Discard))
	m.Release()
	if m.Transaction() != nil || m.OutputHandler() != nil {
		t.Fatal("release retained a request-local reference")
	}
	if m.GetSet("_") == nil {
		t.Fatal("release lost the completed root result")
	}
}
