// Package resource implements the Resource_Manager contract from §1.5: named
// sets scoped by a stack of frames, the small scoping-primitive vocabulary
// every control-flow statement is built from, and cooperative quota
// enforcement via HealthCheck.
package resource

import (
	"context"
	"strconv"
	"time"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/diagnostics"
	"github.com/ebuckley/overpass-go/output"
	"github.com/ebuckley/overpass-go/store"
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
	frames      []*frame
	limits      Limits
	ceiling     Limits
	startTime   time.Time
	elements    uint64
	errors      *diagnostics.ErrorOutput
	txn         store.Transaction
	context     context.Context
	derivedNext datatypes.ObjectID
	outputs     output.Handler
	// recordStatementState preserves legacy statement-test observability.
	// Prepared engine runs disable it so a parsed statement tree stays read-only.
	recordStatementState bool
}

// NewManager returns a Manager with a single top-level frame, ready to
// execute the root statement list. txn may be nil for tests that never
// touch data-fetching statements.
func NewManager(limits Limits, errs *diagnostics.ErrorOutput, txn store.Transaction) *Manager {
	return NewManagerWithContext(context.Background(), limits, errs, txn)
}

// NewManagerWithContext returns a Manager whose checkpoints also observe ctx.
// A nil context is equivalent to context.Background.
func NewManagerWithContext(ctx context.Context, limits Limits, errs *diagnostics.ErrorOutput, txn store.Transaction) *Manager {
	if ctx == nil {
		ctx = context.Background()
	}
	m := &Manager{
		frames:               []*frame{newFrame()},
		limits:               limits,
		startTime:            time.Now(),
		errors:               errs,
		context:              ctx,
		recordStatementState: true,
	}
	m.txn = store.CheckedTransaction(txn, func() { m.HealthCheck(0, 0) })
	return m
}

// Context returns the request context that controls this execution.
func (m *Manager) Context() context.Context { return m.context }

// Errors returns the ErrorOutput this Manager was constructed with, so
// statements can record runtime soft errors/remarks during Execute.
func (m *Manager) Errors() *diagnostics.ErrorOutput {
	return m.errors
}

// DispenseDerivedID returns a fresh, monotonically increasing id, used by
// `make`/`convert` (Phase 5) when no `::id` set-prop fixed an explicit id —
// the Go analogue of Global_Settings::dispense_derived_id(). Simplified:
// starts at 1 and increments by 1 per Manager instance, rather than
// replicating whatever id-space offset convention the real engine uses to
// avoid colliding with genuine element ids — nothing in this rewrite yet
// shares an id-space between derived and real elements that would need it.
func (m *Manager) DispenseDerivedID() datatypes.ObjectID {
	m.derivedNext++
	return m.derivedNext
}

// Transaction returns the data-access Transaction this Manager was
// constructed with — the Go analogue of Resource_Manager::get_transaction(),
// which Request_Context forwards data_index()/random_index() calls through
// (spec §1.6).
func (m *Manager) Transaction() store.Transaction {
	return m.txn
}

// SetOutputHandler installs the serialization destination `print` writes
// through. It is the analogue of the C++'s
// rman.get_global_settings().get_output_handler(), which osm_script.cc
// installs from the query's [out:...] setting and print.cc reads once per
// execute().
//
// It sits on Manager rather than on a Global_Settings of its own because
// this rewrite has no Parsed_Query object — statement.GlobalSettings carries
// only the ErrorOutput. A nil handler (the default, and what every test
// built before the output layer existed leaves it as) means "discard
// output": statements/print then does its counting work and writes nothing,
// which is exactly the behavior every pre-output-layer test asserts.
// It also points the ErrorOutput's runtime channel at the same handler, which
// is how a runtime remark reaches the document: the C++ Error_Output holds
// the handler and forwards each remark to display_remark as it is raised
// (see diagnostics.ErrorOutput.SetSink).
func (m *Manager) SetOutputHandler(h output.Handler) {
	if checked, ok := m.outputs.(output.CheckpointHandler); ok {
		checked.SetCheckpoint(nil)
	}
	m.outputs = h
	if checked, ok := h.(output.CheckpointHandler); ok {
		checked.SetCheckpoint(func() { m.HealthCheck(0, 0) })
	}
	if m.errors == nil {
		return
	}
	if h == nil {
		m.errors.SetSink(nil)
		return
	}
	m.errors.SetSink(h)
}

// OutputHandler returns the installed handler, or nil if none is.
func (m *Manager) OutputHandler() output.Handler { return m.outputs }

// SetStatementStateRecording controls legacy statement fields that expose
// execution details to direct statement tests. Prepared engine runs disable
// it: execution details then stay in their request-local Manager, not in the
// parsed statement tree.
func (m *Manager) SetStatementStateRecording(enabled bool) {
	m.recordStatementState = enabled
}

// RecordsStatementState reports whether statements may update their legacy
// execution-detail fields.
func (m *Manager) RecordsStatementState() bool { return m.recordStatementState }

// Release drops request-local references after execution. It keeps the root
// frame so callers can inspect the completed result, but discards nested
// frames, the checked transaction, and the output sink on every exit path.
func (m *Manager) Release() {
	if len(m.frames) > 1 {
		m.frames = m.frames[:1]
	}
	m.txn = nil
	m.SetOutputHandler(nil)
}

// SetLimits replaces the quota configuration in place — the Go analogue of
// Resource_Manager::set_limits, which the real engine's osm-script root
// statement (Phase 8) calls at the very start of execute() to install the
// timeout/element-limit values it parsed from its own attributes. Unlike
// most of this rewrite's statements, `osm-script` doesn't fit the usual
// "operates on an already-constructed Manager" shape cleanly, since in the
// real engine it's the thing that owns setting these limits in the first
// place; this setter is the minimal seam that lets it do so without
// restructuring how Manager is constructed. Existing elapsed time (m.elements/
// m.startTime) is left untouched — only the budget itself changes, so a
// HealthCheck call right after SetLimits is judged against the new budget
// using whatever time/space has already been spent so far.
func (m *Manager) SetLimits(limits Limits) {
	m.limits = capTo(limits, m.ceiling)
}

// SetLimitCeiling bounds every later SetLimits call, and clamps the budget in
// force now. A zero field in ceiling leaves that dimension unbounded.
//
// Divergence, designed here rather than ported: the C++ has no such seam,
// because the only caller that installs limits is the osm-script root
// statement reading its own attributes, and the query text is the only source
// of them. This rewrite is a library, so a caller can hand it a hostile query
// that names its own generous [timeout:..][maxsize:..]; without a ceiling,
// osm-script's unconditional SetLimits at the first instruction of every run
// would overwrite whatever budget the caller asked for. engine.Options.Limits
// is the one user.
func (m *Manager) SetLimitCeiling(ceiling Limits) {
	m.ceiling = ceiling
	m.limits = capTo(m.limits, ceiling)
}

// capTo returns limits with each dimension reduced to ceiling's, where
// ceiling sets one. A zero means "unlimited" on both sides, so an unlimited
// budget under a set ceiling becomes that ceiling.
func capTo(limits, ceiling Limits) Limits {
	if ceiling.Timeout > 0 && (limits.Timeout == 0 || limits.Timeout > ceiling.Timeout) {
		limits.Timeout = ceiling.Timeout
	}
	if ceiling.ElementLimit > 0 && (limits.ElementLimit == 0 || limits.ElementLimit > ceiling.ElementLimit) {
		limits.ElementLimit = ceiling.ElementLimit
	}
	return limits
}

// PushStackFrame opens a new scope, used on entry to any block-structured
// statement (union, foreach, for, if, complete, retro).
func (m *Manager) PushStackFrame() {
	m.frames = append(m.frames, newFrame())
}

// PopStackFrame closes the current scope, discarding any named sets that
// were never explicitly propagated out via UnionInward/CopyInward/
// SubtractFromInward/MoveAllInward (the primitives that write into the
// parent frame).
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

// GetSet reads a named set, searching the current frame and then every
// enclosing frame outward to the root, mirroring
// Runtime_Stack_Frame::get_set's recursive parent walk (§1.5) — a name
// bound in an outer scope stays visible from inside a nested block unless
// shadowed by a same-named set in an inner frame. It returns nil if no set
// of that name has been published anywhere on the stack.
func (m *Manager) GetSet(name string) *datatypes.Set {
	for i := len(m.frames) - 1; i >= 0; i-- {
		if set, ok := m.frames[i].sets[name]; ok {
			return set
		}
	}
	return nil
}

// getLocal reads a named set from the current frame only, without walking
// outward — the "found directly here" half of the two-step lookup several
// C++ primitives use (check the current frame's own map first, only fall
// back to an outward walk if absent there).
func (m *Manager) getLocal(name string) (*datatypes.Set, bool) {
	set, ok := m.top().sets[name]
	return set, ok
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

// Six scoping primitives, corrected 2026-07-11 to match the direction and
// two-name signature of the real C++ Runtime_Stack_Frame methods (verified
// against resource_manager.cc and every real call site in union.cc,
// difference.cc, complete.cc) — an earlier pass had all six backwards
// (current->parent instead of parent->current) and collapsed each to a
// single shared name, which cannot express real call sites like
// `copy_inward((*it)->get_result_name(), get_result_name())` where the
// source name (a substatement's own `into`) and the destination name (the
// enclosing statement's own `into`) legitimately differ.
//
// Simplification kept from the earlier pass: these six primitives resolve
// their outward-facing operand against the *immediate* parent frame only,
// not the full ancestor chain C++'s move_outward/copy_outward technically
// reach through (via Runtime_Stack_Frame::get_set's full recursion). Every
// control-flow statement in the engine pushes exactly one frame per block,
// so a lookup starting at the immediate parent is what every real call site
// needs; only a pathological multiply-nested-with-an-unshadowed-name case
// would ever require reaching past it, and none of the statements this
// rewrite ports do. GetSet itself (used for ordinary named-input lookups,
// not these six primitives) does walk the full chain, matching C++ exactly.

// CopyOutward reads outerName from the parent frame (or treats it as empty
// if unset) and writes a copy into the current frame under innerName,
// leaving the parent's copy untouched — Runtime_Stack_Frame::copy_outward.
func (m *Manager) CopyOutward(outerName, innerName string) {
	set, ok := m.parent().sets[outerName]
	if !ok {
		set = datatypes.NewSet()
	}
	dup := datatypes.NewSet()
	dup.Swap(datatypes.Union(set, datatypes.NewSet()))
	m.top().sets[innerName] = dup
}

// MoveOutward moves (rather than copies) outerName from the parent frame
// into the current frame under innerName, clearing it from the parent —
// Runtime_Stack_Frame::move_outward. Used to seed a block's working
// accumulator from whatever the enclosing scope already had bound to that
// name, while simultaneously clearing the parent's binding so a subsequent
// UnionInward/CopyInward back into the parent starts from empty.
func (m *Manager) MoveOutward(outerName, innerName string) {
	set, ok := m.parent().sets[outerName]
	if !ok {
		set = datatypes.NewSet()
	}
	m.top().sets[innerName] = set
	delete(m.parent().sets, outerName)
}

// CopyInward copies localName — read from the current frame directly if
// present there, else from GetSet's outward walk — into the parent frame
// under outerName, overwriting whatever the parent had bound there —
// Runtime_Stack_Frame::copy_inward.
func (m *Manager) CopyInward(localName, outerName string) {
	set, ok := m.getLocal(localName)
	if !ok {
		if found := m.GetSet(localName); found != nil {
			set = found
			ok = true
		}
	}
	if !ok || set == nil {
		set = datatypes.NewSet()
	}
	dup := datatypes.Union(set, datatypes.NewSet())
	m.parent().sets[outerName] = dup
}

// UnionInward unions localName (current frame first, then GetSet's outward
// walk) into the parent frame's outerName set in place, and reports whether
// any element not already present in the parent's set was added —
// Runtime_Stack_Frame::union_inward, whose bool return value `complete`'s
// fixed-point loop uses to detect convergence.
func (m *Manager) UnionInward(localName, outerName string) bool {
	source := m.GetSet(localName)
	if source == nil {
		return false
	}
	target, ok := m.parent().sets[outerName]
	if !ok || target == nil {
		target = datatypes.NewSet()
	}
	before := countElements(target)
	merged := datatypes.Union(target, source)
	m.parent().sets[outerName] = merged
	return countElements(merged) > before
}

// countElements sums the length of every container in a Set, used only to
// detect whether UnionInward actually grew the parent's accumulator.
func countElements(s *datatypes.Set) int {
	n := 0
	for _, v := range s.Nodes {
		n += len(v)
	}
	for _, v := range s.Ways {
		n += len(v)
	}
	for _, v := range s.Relations {
		n += len(v)
	}
	for _, v := range s.AtticNodes {
		n += len(v)
	}
	for _, v := range s.AtticWays {
		n += len(v)
	}
	for _, v := range s.AtticRelations {
		n += len(v)
	}
	for _, v := range s.Areas {
		n += len(v)
	}
	for _, v := range s.Deriveds {
		n += len(v)
	}
	return n
}

// SubtractFromInward removes every element of localName (current frame
// first, then GetSet's outward walk) from the parent frame's outerName set,
// in place — Runtime_Stack_Frame::substract_from_inward.
func (m *Manager) SubtractFromInward(localName, outerName string) {
	source := m.GetSet(localName)
	if source == nil {
		return
	}
	target, ok := m.parent().sets[outerName]
	if !ok || target == nil {
		target = datatypes.NewSet()
	}
	m.parent().sets[outerName] = datatypes.Subtract(target, source)
}

// MoveAllInward moves every named set bound directly in the current frame
// (not the parent's) up into the parent frame, except those listed in
// except — Runtime_Stack_Frame::move_all_inward[_except]. Used when leaving
// a block whose substatements may have published to arbitrary named sets
// that must become visible in the enclosing scope, while the block's own
// declared result (already merged into the parent by UnionInward/
// CopyInward/SubtractFromInward under its own name) is excluded to avoid
// clobbering that already-correct value with the block's raw working copy.
func (m *Manager) MoveAllInward(except ...string) {
	skip := make(map[string]bool, len(except))
	for _, n := range except {
		skip[n] = true
	}
	for name, set := range m.top().sets {
		if skip[name] {
			continue
		}
		m.parent().sets[name] = set
		delete(m.top().sets, name)
	}
}

// HealthCheckEvery checks at the first iteration and every 256 iterations.
// Nested CPU loops use it when a store scan cannot provide their checkpoint.
func (m *Manager) HealthCheckEvery(iteration uint64) {
	if iteration%256 == 0 {
		m.HealthCheck(0, 0)
	}
}

// HealthCheck enforces the cooperative quota. A cancelled request context
// wins over the query timeout and element limit. Its quota error framing ports
// dispatch/web_query.cc:171-180. It panics with a hard error, recovered only
// at the top-level driver.
func (m *Manager) HealthCheck(extraTime time.Duration, extraSpace uint64) {
	if err := m.context.Err(); err != nil {
		panic(diagnostics.CancellationError{Cause: err})
	}
	elapsed := time.Since(m.startTime) + extraTime
	if m.limits.Timeout > 0 && elapsed > m.limits.Timeout {
		panic(diagnostics.ResourceError{Message: "Query timed out in \"resource_manager\" at line 0 after " +
			strconv.FormatInt(int64(elapsed.Seconds()), 10) + " seconds."})
	}
	if m.limits.ElementLimit > 0 && m.elements+extraSpace > m.limits.ElementLimit {
		panic(diagnostics.ResourceError{Message: "Query ran out of memory in \"resource_manager\" at line 0. It would need at least " +
			strconv.FormatUint(m.elements+extraSpace, 10) + " elements to continue."})
	}
	m.elements += extraSpace
}
