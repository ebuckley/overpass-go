// Package resource implements the Resource_Manager contract from §1.5: named
// sets scoped by a stack of frames, the small scoping-primitive vocabulary
// every control-flow statement is built from, and cooperative quota
// enforcement via HealthCheck.
package resource

import (
	"strconv"
	"time"

	"overpass-go/datatypes"
	"overpass-go/diagnostics"
	"overpass-go/store"
)

// Limits mirrors the quota configuration parsed from <osm-script
// timeout=".." element-limit="..">. A zero value means "unlimited" for that
// dimension.
type Limits struct {
	Timeout      time.Duration
	ElementLimit uint64
}

// frame is one Runtime_Stack_Frame: the named sets visible in one lexical
// scope (top-level, or one nested block statement).
type frame struct {
	sets map[string]*datatypes.Set
}

func newFrame() *frame {
	return &frame{sets: make(map[string]*datatypes.Set)}
}

// Manager is the Resource_Manager every statement reads/writes through.
type Manager struct {
	frames    []*frame
	limits    Limits
	startTime time.Time
	elements  uint64
	errors    *diagnostics.ErrorOutput
	txn       store.Transaction
}

// NewManager returns a Manager with a single top-level frame, ready to
// execute the root statement list. txn may be nil for tests that never
// touch data-fetching statements.
func NewManager(limits Limits, errs *diagnostics.ErrorOutput, txn store.Transaction) *Manager {
	return &Manager{
		frames:    []*frame{newFrame()},
		limits:    limits,
		startTime: time.Now(),
		errors:    errs,
		txn:       txn,
	}
}

// Errors returns the ErrorOutput this Manager was constructed with, so
// statements can record runtime soft errors/remarks during Execute.
func (m *Manager) Errors() *diagnostics.ErrorOutput {
	return m.errors
}

// Transaction returns the data-access Transaction this Manager was
// constructed with — the Go analogue of Resource_Manager::get_transaction(),
// which Request_Context forwards data_index()/random_index() calls through
// (spec §1.6).
func (m *Manager) Transaction() store.Transaction {
	return m.txn
}

// PushStackFrame opens a new scope, used on entry to any block-structured
// statement (union, foreach, for, if, complete, retro).
func (m *Manager) PushStackFrame() {
	m.frames = append(m.frames, newFrame())
}

// PopStackFrame closes the current scope, discarding any named sets that
// were never explicitly propagated out via CopyOutward/MoveOutward.
func (m *Manager) PopStackFrame() {
	if len(m.frames) == 1 {
		panic("PopStackFrame: no frame to pop below the top-level frame")
	}
	m.frames = m.frames[:len(m.frames)-1]
}

func (m *Manager) top() *frame {
	return m.frames[len(m.frames)-1]
}

func (m *Manager) parent() *frame {
	if len(m.frames) < 2 {
		panic("scoping primitive used with no parent frame")
	}
	return m.frames[len(m.frames)-2]
}

// GetSet reads a named set from the current frame. It returns nil if no set
// of that name has been published in this scope, mirroring get_set's
// const Set* (nullable) return.
func (m *Manager) GetSet(name string) *datatypes.Set {
	return m.top().sets[name]
}

// SwapSet publishes a result into the current frame: the named set is
// swapped in place, matching swap_set — there is no mutable
// get-a-reference-and-mutate-in-place accessor.
func (m *Manager) SwapSet(name string, set *datatypes.Set) {
	existing, ok := m.top().sets[name]
	if !ok {
		m.top().sets[name] = set
		return
	}
	existing.Swap(set)
}

// CopyOutward copies the current frame's named set into the parent frame
// under the same name, leaving the current frame's copy untouched.
func (m *Manager) CopyOutward(name string) {
	set := m.top().sets[name]
	if set == nil {
		set = datatypes.NewSet()
	}
	dup := datatypes.NewSet()
	dup.Swap(datatypes.Union(set, datatypes.NewSet()))
	m.parent().sets[name] = dup
}

// MoveOutward moves (rather than copies) the current frame's named set into
// the parent frame, clearing it from the current frame.
func (m *Manager) MoveOutward(name string) {
	set := m.top().sets[name]
	if set == nil {
		set = datatypes.NewSet()
	}
	m.parent().sets[name] = set
	delete(m.top().sets, name)
}

// CopyInward copies the parent frame's named set into the current frame,
// overwriting whatever the current frame had under that name.
func (m *Manager) CopyInward(name string) {
	set := m.parent().sets[name]
	if set == nil {
		set = datatypes.NewSet()
	}
	dup := datatypes.Union(set, datatypes.NewSet())
	m.top().sets[name] = dup
}

// UnionInward unions the parent frame's named set into the current frame's
// named set (index,id-deduplicated), used by statements that fold an outer
// set into an inner accumulator.
func (m *Manager) UnionInward(name string) {
	inner := m.top().sets[name]
	if inner == nil {
		inner = datatypes.NewSet()
	}
	outer := m.parent().sets[name]
	if outer == nil {
		outer = datatypes.NewSet()
	}
	m.top().sets[name] = datatypes.Union(inner, outer)
}

// SubtractFromInward removes every element present in the parent frame's
// named set from the current frame's named set.
func (m *Manager) SubtractFromInward(name string) {
	inner := m.top().sets[name]
	if inner == nil {
		inner = datatypes.NewSet()
	}
	outer := m.parent().sets[name]
	if outer == nil {
		outer = datatypes.NewSet()
	}
	m.top().sets[name] = datatypes.Subtract(inner, outer)
}

// MoveAllInward moves every named set from the parent frame into the current
// frame except those listed in except, used when entering a block that
// should see the whole enclosing scope verbatim (e.g. `union`'s body).
func (m *Manager) MoveAllInward(except ...string) {
	skip := make(map[string]bool, len(except))
	for _, n := range except {
		skip[n] = true
	}
	p := m.parent()
	for name, set := range p.sets {
		if skip[name] {
			continue
		}
		m.top().sets[name] = set
		delete(p.sets, name)
	}
}

// HealthCheck enforces the cooperative quota: statements looping over
// potentially-large data must call this at the same granularity the C++
// engine does, or the timeout/element-limit quota stops working. It panics
// with a diagnostics.ResourceError (not a Go error return) when the budget
// is exceeded, to be recovered only at the top-level driver.
func (m *Manager) HealthCheck(extraTime time.Duration, extraSpace uint64) {
	if m.limits.Timeout > 0 && time.Since(m.startTime)+extraTime > m.limits.Timeout {
		panic(diagnostics.ResourceError{Message: "Query timed out in \"resource_manager\" at timeout using " +
			time.Since(m.startTime).String() + " of allowed " + m.limits.Timeout.String() + "."})
	}
	if m.limits.ElementLimit > 0 && m.elements+extraSpace > m.limits.ElementLimit {
		panic(diagnostics.ResourceError{Message: "Query ran out of memory in \"resource_manager\" using about " +
			strconv.FormatUint(m.elements+extraSpace, 10) + " elements of allowed " +
			strconv.FormatUint(m.limits.ElementLimit, 10) + "."})
	}
	m.elements += extraSpace
}
