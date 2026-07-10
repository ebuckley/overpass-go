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
	if m.GetSet("_") != nil {
		t.Fatalf("expected a fresh frame to not see the parent's sets without an explicit CopyInward")
	}
	m.PopStackFrame()

	if m.GetSet("_") == nil {
		t.Fatalf("expected the outer frame's set to survive popping the inner frame")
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

func TestCopyInwardThenMoveOutward(t *testing.T) {
	m := newTestManager()
	outer := datatypes.NewSet()
	outer.Nodes[1] = []datatypes.NodeSkeleton{{ID: 7}}
	m.SwapSet("from", outer)

	m.PushStackFrame()
	m.CopyInward("from")
	inner := m.GetSet("from")
	if inner == nil || len(inner.Nodes[1]) != 1 {
		t.Fatalf("expected CopyInward to make the parent's set visible in the child frame")
	}

	result := datatypes.NewSet()
	result.Ways[1] = []datatypes.WaySkeleton{{ID: 99}}
	m.SwapSet("into", result)
	m.MoveOutward("into")
	m.PopStackFrame()

	published := m.GetSet("into")
	if published == nil || len(published.Ways[1]) != 1 {
		t.Fatalf("expected MoveOutward to publish the child's result into the parent frame")
	}
}

func TestUnionInwardDedupes(t *testing.T) {
	m := newTestManager()
	outer := datatypes.NewSet()
	outer.Nodes[1] = []datatypes.NodeSkeleton{{ID: 1}, {ID: 2}}
	m.SwapSet("_", outer)

	m.PushStackFrame()
	inner := datatypes.NewSet()
	inner.Nodes[1] = []datatypes.NodeSkeleton{{ID: 2}, {ID: 3}}
	m.SwapSet("_", inner)

	m.UnionInward("_")

	got := m.GetSet("_")
	if len(got.Nodes[1]) != 3 {
		t.Fatalf("expected 3 deduplicated nodes after UnionInward, got %+v", got.Nodes[1])
	}
}

func TestSubtractFromInward(t *testing.T) {
	m := newTestManager()
	outer := datatypes.NewSet()
	outer.Nodes[1] = []datatypes.NodeSkeleton{{ID: 2}}
	m.SwapSet("_", outer)

	m.PushStackFrame()
	inner := datatypes.NewSet()
	inner.Nodes[1] = []datatypes.NodeSkeleton{{ID: 1}, {ID: 2}, {ID: 3}}
	m.SwapSet("_", inner)

	m.SubtractFromInward("_")

	got := m.GetSet("_")
	if len(got.Nodes[1]) != 2 {
		t.Fatalf("expected id 2 removed, got %+v", got.Nodes[1])
	}
}

func TestMoveAllInwardExceptList(t *testing.T) {
	m := newTestManager()
	a := datatypes.NewSet()
	a.Nodes[1] = []datatypes.NodeSkeleton{{ID: 1}}
	m.SwapSet("a", a)
	b := datatypes.NewSet()
	b.Nodes[1] = []datatypes.NodeSkeleton{{ID: 2}}
	m.SwapSet("b", b)

	m.PushStackFrame()
	m.MoveAllInward("b")

	if m.GetSet("a") == nil {
		t.Fatalf("expected set 'a' to be moved into the child frame")
	}
	if m.GetSet("b") != nil {
		t.Fatalf("expected set 'b' to be excluded from MoveAllInward")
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
