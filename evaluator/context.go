// This file ports Element_With_Context (evaluator.h:35-51): "the element an
// evaluator is currently being evaluated against."

package evaluator

import "github.com/ebuckley/overpass-go/datatypes"

// EvalContext is this rewrite's stand-in for Element_With_Context< Object >.
//
// The C++ struct carries five pointers — object, tags, geometry, meta,
// user_name — because a Set there holds bare skeletons and the other four are
// fetched separately at filter time (Tag_Store, Meta_Collector,
// Way_Geometry_Store, and a user-id-to-name map). In this rewrite tags and
// metadata are fields of the skeleton itself and travel with the set (see
// datatypes.WaySkeleton's doc comment, and PLAN.md's Phase 3 note on that
// difference), so the whole struct collapses to "which element, under which
// Index".
//
// The geometry pointer has no field here either, but for a different reason:
// a geometry is built on demand rather than fetched in advance, so what the
// C++ keeps as a prefetched pointer this rewrite computes when an evaluator
// asks. ElementGeometry (geometry.go) is that computation, and it needs the
// store.Transaction as well as the context, which is why it is a function
// beside EvalContext rather than a method on it.
//
// A nil *EvalContext means "no current element". That is the state `if` and
// `retro` evaluate in, and it matches if.cc:67 / retro.cc:62, which call
// Eval_Task::eval(0) — the overload that ignores element data. Every accessor
// below is nil-receiver-safe so that an evaluator can read the context
// unconditionally, the way the C++ eval() overloads fall back to the
// no-element form (evaluator.h:227-257).
//
// One thing the C++ context has that this one deliberately does not: an
// attic/current distinction. C++ has separate Attic< Node_Skeleton >
// overloads throughout; this rewrite's store holds only the current version of
// an element (PLAN.md Phase 7), and no evaluator ported here reads a version
// history, so an attic element would occupy the same Node field as a current
// one.
//
// # The iterated key, which the C++ passes beside the context
//
// Every C++ eval() takes a `const std::string* key` beside the element. It
// names the tag key a generic set-prop is at that moment iterating, and
// exactly one evaluator reads it — Evaluator_Generic (tag_value.h:403-423).
// Phase 18 added it as the Key field below rather than as a second parameter
// of EvalString, because the C++ threads it through *every* evaluator without
// exception: it is a parameter of get_string_task, so each evaluator hands it
// to its children when it builds them, and it therefore behaves exactly like
// the element does — ambient state that flows to the leaves.
//
// Key is independent of the element. A context with a key and no element is
// the state make's generic set-prop evaluates in (set_prop.cc:434-438 calls
// `rhs->eval(&key)`, the no-element overload), and every accessor below
// answers for it the way it answers for a nil receiver. HasElement is the
// predicate to use for "is there a current element", not `ctx != nil`.
//
// The member position, the C++'s other extra eval() parameter, is *not* here.
// It has a different propagation rule — see MemberEvaluator in permember.go.
type EvalContext struct {
	// Index is the spatial bucket the element was found under. Always
	// datatypes.UnindexedBucket in practice — there is no tile index.
	Index datatypes.Index

	// At most one of these is non-nil, which names both the element and its
	// type. This replaces the C++'s eight per-type eval() overloads with one
	// struct, since Go has no overload resolution to dispatch on. All of them
	// nil means "no current element", which a context that carries only a Key
	// is.
	Node     *datatypes.NodeSkeleton
	Way      *datatypes.WaySkeleton
	Relation *datatypes.RelationSkeleton
	Area     *datatypes.Area
	Derived  *datatypes.Derived

	// Key is the C++'s `const std::string* key`: the tag key a generic
	// set-prop is iterating, or nil when none is. See the type doc comment.
	Key *string
}

// NodeContext returns an EvalContext for a node.
func NodeContext(index datatypes.Index, n *datatypes.NodeSkeleton) *EvalContext {
	return &EvalContext{Index: index, Node: n}
}

// WayContext returns an EvalContext for a way.
func WayContext(index datatypes.Index, w *datatypes.WaySkeleton) *EvalContext {
	return &EvalContext{Index: index, Way: w}
}

// RelationContext returns an EvalContext for a relation.
func RelationContext(index datatypes.Index, r *datatypes.RelationSkeleton) *EvalContext {
	return &EvalContext{Index: index, Relation: r}
}

// AreaContext returns an EvalContext for an area.
func AreaContext(index datatypes.Index, a *datatypes.Area) *EvalContext {
	return &EvalContext{Index: index, Area: a}
}

// DerivedContext returns an EvalContext for a derived element.
func DerivedContext(index datatypes.Index, d *datatypes.Derived) *EvalContext {
	return &EvalContext{Index: index, Derived: d}
}

// HasElement reports whether there is a current element to read. It is false
// for a nil receiver and for a context that carries only a Key, which are the
// two states the C++ answers with its no-element eval(key) overload.
func (c *EvalContext) HasElement() bool {
	return c != nil && (c.Node != nil || c.Way != nil || c.Relation != nil ||
		c.Area != nil || c.Derived != nil)
}

// WithKey returns a copy of c carrying key as the iterated tag key. A nil
// receiver gives a context with the key and no element, which is what make's
// generic set-prop evaluates its value in (set_prop.cc:434-438).
func (c *EvalContext) WithKey(key *string) *EvalContext {
	var copied EvalContext
	if c != nil {
		copied = *c
	}
	copied.Key = key
	return &copied
}

// TypeName is the element's OSM type name, and is "" when there is no current
// element. A derived element reports its own Type field, which is what `make`
// wrote there, matching the C++ Derived_Structure carrying its type name
// rather than having a fixed one.
func (c *EvalContext) TypeName() string {
	switch {
	case c == nil:
		return ""
	case c.Node != nil:
		return "node"
	case c.Way != nil:
		return "way"
	case c.Relation != nil:
		return "relation"
	case c.Area != nil:
		return "area"
	case c.Derived != nil:
		return c.Derived.Type
	}
	return ""
}

// Tags is the current element's tag map, or nil when there is no current
// element. The returned map must not be modified — it is the element's own.
func (c *EvalContext) Tags() map[string]string {
	switch {
	case c == nil:
		return nil
	case c.Node != nil:
		return c.Node.Tags
	case c.Way != nil:
		return c.Way.Tags
	case c.Relation != nil:
		return c.Relation.Tags
	case c.Area != nil:
		return c.Area.Tags
	case c.Derived != nil:
		return c.Derived.Tags.Map()
	}
	return nil
}

// TagList is Tags in the order the output shows them: the written order for a
// derived element, whose tags have no other order, and sorted by key for
// every other element, which is the order the database yields them in.
func (c *EvalContext) TagList() datatypes.TagList {
	if c != nil && c.Derived != nil {
		return c.Derived.Tags
	}
	return datatypes.NewTagList(c.Tags())
}

// ID is the current element's id, and ok is false when there is no current
// element.
func (c *EvalContext) ID() (id datatypes.ObjectID, ok bool) {
	switch {
	case c == nil:
		return 0, false
	case c.Node != nil:
		return c.Node.ID, true
	case c.Way != nil:
		return c.Way.ID, true
	case c.Relation != nil:
		return c.Relation.ID, true
	case c.Area != nil:
		return c.Area.ID, true
	case c.Derived != nil:
		return c.Derived.ID, true
	}
	return 0, false
}

// Version is the current element's version, and ok is false when there is no
// current element or the element type carries no version (areas and derived
// elements do not).
func (c *EvalContext) Version() (version uint32, ok bool) {
	switch {
	case c == nil:
		return 0, false
	case c.Node != nil:
		return c.Node.Version, true
	case c.Way != nil:
		return c.Way.Version, true
	case c.Relation != nil:
		return c.Relation.Version, true
	}
	return 0, false
}

// User is the current element's last-editor name, "" when unknown or when the
// element type carries no metadata.
func (c *EvalContext) User() string {
	switch {
	case c == nil:
		return ""
	case c.Node != nil:
		return c.Node.User
	case c.Way != nil:
		return c.Way.User
	case c.Relation != nil:
		return c.Relation.User
	}
	return ""
}

// Timestamp is the current element's edit time as Unix seconds, and ok is
// false when there is no current element, the element type carries no
// metadata, or the timestamp is unset (0 — see datatypes.NodeSkeleton).
func (c *EvalContext) Timestamp() (unix int64, ok bool) {
	var ts int64
	switch {
	case c == nil:
		return 0, false
	case c.Node != nil:
		ts = c.Node.Timestamp
	case c.Way != nil:
		ts = c.Way.Timestamp
	case c.Relation != nil:
		ts = c.Relation.Timestamp
	default:
		return 0, false
	}
	return ts, ts != 0
}
