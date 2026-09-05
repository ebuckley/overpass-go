// Package setprop ports Set_Prop_Statement (set_prop.cc/set_prop.h): a
// single "set this property on the element being built" instruction. It is
// never used standalone by an end user — it's only ever a direct child of
// `make`/`convert` (statements/make, statements/convert) — but gets its own
// package (rather than being nested under either parent) since both `make`
// and `convert` need to import it and neither is the other's parent.
//
// This is a from-scratch reinterpretation of set_prop.cc's observable
// contract (attribute validation, static-error wording, the four "modes" a
// set-prop can operate in) using this rewrite's `evaluator` sub-language
// rather than the real engine's Requested_Context/Prepare_Task_Context/
// Set_Prop_Task machinery — see PLAN.md's Phase 5 section for why that
// machinery is out of scope. Apply takes an evaluator.EvalContext (Phase 11),
// which is how a prop's evaluator reaches "the current element".
//
// Documented simplifications (deliberate, not accidental):
//
//   - ModeID (keytype="id")'s Apply silently does nothing when the attached
//     evaluator's EvalString doesn't parse as an unsigned 64-bit integer.
//     This rewrite's evaluator language has no numeric type — only strings
//     — and the real engine's numeric coercion happens inside Eval_Task,
//     which this rewrite doesn't have; there is no equivalent failure mode
//     at this layer to reproduce, so no static/runtime error is invented
//     for it either.
//   - ModeGeneric (keytype="generic") was a from-scratch design until Phase
//     18, which replaced it with the port. It is now Set_Prop_Generic_Task and
//     the generic branch of Set_Prop_Plain_Task's process(): the key set comes
//     from the "from" named set when there is one and from the current element
//     when there is not, and the *value* of each key is the attached
//     evaluator, evaluated once per key with that key in scope. See
//     applyGeneric below.
package setprop

import (
	"slices"
	"strconv"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/evaluator"
	"github.com/ebuckley/overpass-go/resource"
	"github.com/ebuckley/overpass-go/statement"
)

func init() {
	statement.Register("set-prop", New)
}

// Mode mirrors Set_Prop_Task::Mode: which of the four keytype modes a
// set-prop operates in.
type Mode int

const (
	ModeTag Mode = iota
	ModeID
	ModeGeometry
	ModeGeneric
)

// Statement is the Go port of Set_Prop_Statement.
type Statement struct {
	statement.Base
	mode  Mode
	key   string // only meaningful when mode == ModeTag
	from  string
	value evaluator.Evaluator
}

// New constructs a set-prop statement. Bad attributes are recorded as static
// errors on gs.Errors; construction always finishes normally (§1.1).
// Validation order mirrors set_prop.cc:110-154.
func New(lineNumber int, attributes map[string]string, gs *statement.GlobalSettings) statement.Statement {
	full := map[string]string{"k": "", "keytype": "tag", "from": ""}
	statement.EvalAttributesArray("set-prop", full, attributes, gs.Errors)

	s := &Statement{from: full["from"]}
	s.Init(lineNumber, gs.Errors, s)

	switch full["keytype"] {
	case "tag":
		s.mode = ModeTag
		if full["k"] == "" {
			gs.Errors.AddStaticError(`For the statement "set-prop" in mode "keytype"="tag", the attribute "k" must be nonempty.`)
		} else {
			s.key = full["k"]
		}
	case "id":
		s.mode = ModeID
	case "geometry":
		s.mode = ModeGeometry
	case "generic":
		s.mode = ModeGeneric
	default:
		gs.Errors.AddStaticError(`For the attribute "keytype" of the element "set-prop" the only allowed values are "tag", "id", "geometry", or "generic".`)
	}

	if full["from"] != "" && full["keytype"] != "generic" {
		gs.Errors.AddStaticError(`The attribute "from" of the element "set-prop" can only be set to a non-empty value if "keytype" is "generic".`)
	}

	return s
}

func (s *Statement) Name() string                   { return "set-prop" }
func (s *Statement) ResultName() string             { return "" }
func (s *Statement) Execute(rman *resource.Manager) {}

// AddStatement mirrors set_prop.cc:157-166: the first Evaluator child
// attaches as the value; a second is a static error; a non-Evaluator child is
// rejected with substatement_error's wording (statement.SubstatementError).
func (s *Statement) AddStatement(child statement.Statement, text string) {
	ev, ok := child.(evaluator.Evaluator)
	if !ok {
		s.Errors.AddStaticError(statement.SubstatementError(s.Name(), child.Name()))
		return
	}
	if s.value != nil {
		s.Errors.AddStaticError(`set-prop must have exactly one evaluator substatement.`)
		return
	}
	s.value = ev
}

// Key is Set_Prop_Task::get_key: the explicit key string, and whether
// keytype was "tag" with a non-empty key (the closest analogue of C++'s
// get_key() returning non-null — a "tag"-mode set-prop whose required "k"
// attribute was missing already recorded a static error at construction and
// never got a key, so it must not be reported as key-bearing here; doing so
// would misroute it into the key-collision check instead of falling through
// like every other incomplete/erroring set-prop, and would let an
// empty-string key leak into Apply's ModeTag branch).
func (s *Statement) Key() (string, bool) {
	return s.key, s.mode == ModeTag && s.key != ""
}

// Mode is Set_Prop_Task::get_mode.
func (s *Statement) Mode() Mode { return s.mode }

// From is the "from" attribute (only meaningful in ModeGeneric).
func (s *Statement) From() string { return s.from }

// HasValue is Set_Prop_Task::has_value: whether an evaluator child was
// attached. false is only meaningful in ModeTag — a set-prop with
// keytype="tag" and no attached evaluator means "delete this key from the
// result if present" (set_prop.cc's "!key" delete form).
func (s *Statement) HasValue() bool { return s.value != nil }

// Apply is the processing step make/convert calls per set-prop, once per
// derived element being built. result is the element under construction and
// idSet says whether an earlier prop already fixed its id — the pair
// Set_Prop_Task::process takes (`Derived_Structure& result, bool& id_set`).
// declaredKeys is the set of keys explicitly claimed by sibling tag-mode
// set-props (make/convert's declared_keys computation).
//
// ctx is the source element this prop is being evaluated against, and is what
// gives a prop's evaluator access to "the current element": `convert` passes
// one per source element, and `make`, which has no source element, passes nil.
func (s *Statement) Apply(rman *resource.Manager, ctx *evaluator.EvalContext, result *datatypes.Derived, idSet *bool, declaredKeys map[string]bool) {
	into := &result.Tags
	switch s.mode {
	case ModeTag:
		if s.key == "" {
			// A "tag"-mode set-prop with no key already has a static error
			// recorded at construction (see New) and never reaches real
			// query execution in practice; guarded here too so a direct
			// Execute call in a test can't leak an empty-string tag key.
			return
		}
		if s.value != nil {
			into.Set(s.key, s.value.EvalString(rman, ctx))
		} else {
			into.Delete(s.key)
		}

	case ModeID:
		if s.value == nil || *idSet {
			// First-wins, matching Set_Prop_Plain_Task::process's
			// `if (!id_set)` guard — make/convert's AddStatement already
			// enforces at most one ModeID set-prop per statically-valid
			// query, but a second one is still appended despite the error
			// (see make.go/convert.go's AddStatement), so Apply must not
			// let it silently overwrite the first evaluator's id.
			return
		}
		parsed, err := strconv.ParseUint(s.value.EvalString(rman, ctx), 10, 64)
		if err == nil {
			result.ID = datatypes.ObjectID(parsed)
			*idSet = true
		}

	case ModeGeometry:
		// Set_Prop_Geometry_Task::process (set_prop.cc:517-587): whatever
		// the child evaluates to becomes the element's geometry, and a child
		// with no geometry valuation at all leaves the field alone — which
		// is the C++'s null Eval_Geometry_Task, never handed to
		// acquire_geometry.
		ge, ok := s.value.(evaluator.GeometryEvaluator)
		if !ok {
			return
		}
		if geom, ok := ge.EvalGeometry(rman, ctx); ok {
			result.Geom = geom
		}

	case ModeGeneric:
		s.applyGeneric(rman, ctx, into, declaredKeys)
	}
}

// applyGeneric ports the two shapes generic mode has in the C++, which differ
// in *where the keys come from* and agree in everything else.
//
//   - With a "from" it is Set_Prop_Generic_Task (set_prop.cc:283-311 and
//     428-449): the keys are every key carried by any element of that named
//     set, minus the ones a sibling tag-mode set-prop claimed. This is the
//     shape `make` needs, and the reason it needs it is that a make has no
//     source element of its own, so without a set there would be no keys at
//     all.
//   - Without one it is the generic branch of Set_Prop_Plain_Task's process
//     (set_prop.cc:341-361): the keys are the current element's own. This is
//     the shape `convert` needs.
//
// In both, each key is written with the value the attached evaluator gives
// when that key is in scope — evaluator.EvalContext's Key. With `::` as that
// evaluator the value is the element's own tag, which is the plain tag copy
// every convert case does; with `set(::)` it is the set-wide value of the key,
// which is what make's generic-key cases ask for.
//
// The keys are sorted in both shapes: the C++ collects into a
// std::set< std::string > in the first and calls std::sort in the second.
//
// A prop with no evaluator child writes nothing. The C++ guards that only in
// the second shape (`if (!rhs) return;`) and would dereference a null task in
// the first; the guard covers both here, since a Go nil call is a panic rather
// than the crash a statically-invalid query never reaches anyway.
func (s *Statement) applyGeneric(rman *resource.Manager, ctx *evaluator.EvalContext, into *datatypes.TagList, declaredKeys map[string]bool) {
	if s.value == nil {
		return
	}

	var keys []string
	if s.from != "" {
		keys = setKeys(rman.GetSet(s.from))
	} else {
		keys = make([]string, 0, len(ctx.Tags()))
		for k := range ctx.Tags() {
			keys = append(keys, k)
		}
		slices.Sort(keys)
	}

	for _, key := range keys {
		if declaredKeys[key] {
			continue
		}
		into.Set(key, s.value.EvalString(rman, ctx.WithKey(&key)))
	}
}

// setKeys is the eval_elems pair of set_prop.cc:225-281: every tag key of
// every element of the set, deduplicated and sorted. A set that does not exist
// has none, which is the C++'s null input_set.
func setKeys(set *datatypes.Set) []string {
	if set == nil {
		return nil
	}

	seen := map[string]bool{}
	collect := func(tags map[string]string) {
		for k := range tags {
			seen[k] = true
		}
	}
	// The container order does not matter — the keys are sorted below — but
	// it is the C++'s own, attic containers included (PLAN.md Phase 7).
	collectKeys(set.Nodes, collect, func(n datatypes.NodeSkeleton) map[string]string { return n.Tags })
	collectKeys(set.AtticNodes, collect, func(n datatypes.NodeSkeleton) map[string]string { return n.Tags })
	collectKeys(set.Ways, collect, func(w datatypes.WaySkeleton) map[string]string { return w.Tags })
	collectKeys(set.AtticWays, collect, func(w datatypes.WaySkeleton) map[string]string { return w.Tags })
	collectKeys(set.Relations, collect, func(r datatypes.RelationSkeleton) map[string]string { return r.Tags })
	collectKeys(set.AtticRelations, collect, func(r datatypes.RelationSkeleton) map[string]string { return r.Tags })
	collectKeys(set.Areas, collect, func(a datatypes.Area) map[string]string { return a.Tags })
	collectKeys(set.Deriveds, collect, func(d datatypes.Derived) map[string]string { return d.Tags.Map() })

	keys := make([]string, 0, len(seen))
	for k := range seen {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// collectKeys hands the tag map of every element of one container to collect.
func collectKeys[T any](elems map[datatypes.Index][]T, collect func(map[string]string), tagsOf func(T) map[string]string) {
	for _, bucket := range elems {
		for _, elem := range bucket {
			collect(tagsOf(elem))
		}
	}
}
