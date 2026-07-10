package resource

import (
	"testing"
	"time"

	"overpass-go/datatypes"
	"overpass-go/diagnostics"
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
	time.Sleep(2 * time.Millisecond)

	defer func() {
		r := recover()
		if r == nil {
			t.Fatalf("expected HealthCheck to panic once timeout is exceeded")
		}
		if _, ok := r.(diagnostics.ResourceError); !ok {
			t.Fatalf("expected a diagnostics.ResourceError, got %T", r)
		}
	}()
	m.HealthCheck(0, 0)
}

func TestHealthCheckPanicsOnElementLimit(t *testing.T) {
	m := NewManager(Limits{ElementLimit: 10}, diagnostics.NewErrorOutput(), nil)

	m.HealthCheck(0, 5) // under budget, must not panic

	defer func() {
		r := recover()
		if r == nil {
			t.Fatalf("expected HealthCheck to panic once element limit is exceeded")
		}
		if _, ok := r.(diagnostics.ResourceError); !ok {
			t.Fatalf("expected a diagnostics.ResourceError, got %T", r)
		}
	}()
	m.HealthCheck(0, 10)
}

func TestHealthCheckUnlimitedNeverPanics(t *testing.T) {
	m := newTestManager()
	m.HealthCheck(time.Hour, 1<<40)
}
