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
//   - ModeGeneric (keytype="generic")'s Apply is a deliberately simplified,
//     NOT-a-port design: it resolves a source element — From()'s named set if
//     set, else Apply's EvalContext, else the caller-supplied "current
//     element" set name — and copies every one of that element's tags not
//     already claimed by a sibling tag-mode set-prop (the declaredKeys
//     parameter, computed by the make/convert caller from its full child
//     list). Resolving a named set to an element uses the same sorted-index
//     nodes-then-ways-then-relations rule evaluator.TagValue uses (that
//     helper is unexported inside package evaluator, so it is reimplemented
//     here — a few lines — rather than plumbed across packages).
package setprop

import (
	"slices"
	"strconv"

	"overpass-go/datatypes"
	"overpass-go/evaluator"
	"overpass-go/resource"
	"overpass-go/statement"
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
// currentElementSetName is the older, named-set-based spelling of the same
// idea, kept only as ModeGeneric's fallback (see that branch).
func (s *Statement) Apply(rman *resource.Manager, ctx *evaluator.EvalContext, currentElementSetName string, result *datatypes.Derived, idSet *bool, declaredKeys map[string]bool) {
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
		// An explicit "from" names a different set to copy tags out of, and
		// wins over the current element; that is the only thing the attribute
		// is for. With no "from", the tags come from the current element —
		// preferring ctx, and falling back to the named-set stand-in for a
		// caller that has no context to give (see the package doc comment).
		var tags datatypes.TagList
		switch {
		case s.from != "":
			tags = datatypes.NewTagList(firstElementTags(rman, s.from))
		case ctx != nil:
			tags = ctx.TagList()
		default:
			tags = datatypes.NewTagList(firstElementTags(rman, currentElementSetName))
		}

		for _, t := range tags {
			if !declaredKeys[t.K] {
				into.Set(t.K, t.V)
			}
		}
	}
}

// firstElementTags reads the named set and returns the Tags map of its first
// element, visiting nodes then ways then relations, each in sorted-index
// order — the same rule evaluator.TagValue implements, reimplemented here
// since that helper is unexported inside package evaluator (see package doc
// comment). Returns nil if name is "" , the set doesn't exist, or the set has
// no nodes/ways/relations at all.
func firstElementTags(rman *resource.Manager, name string) map[string]string {
	if name == "" {
		return nil
	}
	set := rman.GetSet(name)
	if set == nil {
		return nil
	}

	if tags, ok := firstTags(set.Nodes, func(n datatypes.NodeSkeleton) map[string]string { return n.Tags }); ok {
		return tags
	}
	if tags, ok := firstTags(set.Ways, func(w datatypes.WaySkeleton) map[string]string { return w.Tags }); ok {
		return tags
	}
	if tags, ok := firstTags(set.Relations, func(r datatypes.RelationSkeleton) map[string]string { return r.Tags }); ok {
		return tags
	}
	return nil
}

// firstTags returns the Tags map of the first element of m, visiting m's
// indices in sorted order and taking the first element of the first
// non-empty index's slice. ok is false only when m has no elements at all.
func firstTags[T any](m map[datatypes.Index][]T, tagsOf func(T) map[string]string) (map[string]string, bool) {
	indices := make([]datatypes.Index, 0, len(m))
	for idx := range m {
		indices = append(indices, idx)
	}
	slices.Sort(indices)

	for _, idx := range indices {
		if elems := m[idx]; len(elems) > 0 {
			return tagsOf(elems[0]), true
		}
	}
	return nil, false
}
