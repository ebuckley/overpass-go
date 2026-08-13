// This file ports Element_With_Context (evaluator.h:35-51): "the element an
// evaluator is currently being evaluated against."

package evaluator

import "overpass-go/datatypes"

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
// Two things the C++ context has that this one deliberately does not:
//
//   - No attic/current distinction. C++ has separate Attic< Node_Skeleton >
//     overloads throughout; this rewrite's store holds only the current
//     version of an element (PLAN.md Phase 7), and no evaluator ported here
//     reads a version history, so an attic element would occupy the same
//     Node field as a current one.
//   - No member position. The C++ Eval_Task has four extra
//     eval(pos, data, key) overloads driving the per_member/per_vertex
//     evaluators, which this rewrite does not port.
type EvalContext struct {
	// Index is the spatial bucket the element was found under. Always
	// datatypes.UnindexedBucket in practice — there is no tile index.
	Index datatypes.Index

	// Exactly one of these is non-nil, which names both the element and its
	// type. This replaces the C++'s eight per-type eval() overloads with one
	// struct, since Go has no overload resolution to dispatch on.
	Node     *datatypes.NodeSkeleton
	Way      *datatypes.WaySkeleton
	Relation *datatypes.RelationSkeleton
	Area     *datatypes.Area
	Derived  *datatypes.Derived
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
