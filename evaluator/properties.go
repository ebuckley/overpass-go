// This file ports the element-dependent evaluators — the ones that report a
// property of "the current element" rather than combining other evaluators.
// They come from tag_value.h/.cc (id, type, version, timestamp, changeset, uid,
// user, is_tag, and the eval-prop-count family) and item_geometry.h (is_closed,
// lat, lon).
//
// Same shape difference as operators.go: C++ gives each one its own class with
// its own Eval_Task, and each family here is one struct driven by a table, with
// every C++ statement name registered against it.
//
// Which of these can say anything under this rewrite's data model is worth
// being precise about, because two of them are structurally inert:
//
//   - id, type, user, version, timestamp, is_tag, is_closed and the whole
//     count_* family read fields that exist here, and work.
//   - uid() and changeset() always return "", the same answer the C++ gives for
//     an element whose metadata was not fetched. This rewrite's skeletons carry
//     a user *name* and a timestamp but no numeric user id and no changeset id
//     (see datatypes.NodeSkeleton), so there is nothing to report. Adding those
//     two fields would be a data-model change, and would want to be done
//     together with statements/user's documented uid-matching simplification
//     rather than piecemeal — see PLAN.md's Phase 11 section.
//   - lat()/lon() read the element's *geometry* center, as the C++ does, and
//     are "NaN" when there is none. Until Phase 16b they answered only for a
//     node, because there was no geometry to read for anything else.

package evaluator

import (
	"strconv"
	"time"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/resource"
	"github.com/ebuckley/overpass-go/statement"
)

func init() {
	for name, def := range propertyDefs {
		statement.Register(name, newElementProperty(name, def))
	}
	statement.Register(isTagName, NewIsTag)
	statement.Register(propCountName, NewPropCount)
}

// ---------------------------------------------------------------------
// Zero-argument element properties
// ---------------------------------------------------------------------

// propertyDef is one entry of the C++'s Element_Function_Maker family: the QL
// function name that spells the property, and how to read it off the context.
type propertyDef struct {
	funcName string
	eval     func(rman *resource.Manager, ctx *EvalContext) string
}

// propertyDefs maps each C++ statement name to its function name and semantics.
//
// Only lat() and lon() need the Manager, because only they read a geometry,
// which is built on demand out of the store. fromElement wraps the eight that
// read the element alone.
var propertyDefs = map[string]propertyDef{
	"eval-id":        {"id", fromElement(evalID)},
	"eval-type":      {"type", fromElement(evalType)},
	"eval-version":   {"version", fromElement(evalVersion)},
	"eval-timestamp": {"timestamp", fromElement(evalTimestamp)},
	"eval-changeset": {"changeset", fromElement(evalChangeset)},
	"eval-uid":       {"uid", fromElement(evalUID)},
	"eval-user":      {"user", fromElement(evalUser)},
	"eval-is-closed": {"is_closed", fromElement(evalIsClosed)},
	"eval-lat":       {"lat", evalLat},
	"eval-lon":       {"lon", evalLon},
}

// fromElement adapts a property that reads the current element alone.
func fromElement(f func(ctx *EvalContext) string) func(*resource.Manager, *EvalContext) string {
	return func(_ *resource.Manager, ctx *EvalContext) string { return f(ctx) }
}

// ElementProperty is one zero-argument element-dependent evaluator.
type ElementProperty struct {
	statement.Base
	name string
	eval func(rman *resource.Manager, ctx *EvalContext) string
}

func newElementProperty(name string, def propertyDef) statement.Maker {
	return func(lineNumber int, attributes map[string]string, gs *statement.GlobalSettings) statement.Statement {
		statement.EvalAttributesArray(name, map[string]string{}, attributes, gs.Errors)

		p := &ElementProperty{name: name, eval: def.eval}
		p.Init(lineNumber, gs.Errors, p)
		return p
	}
}

func (p *ElementProperty) Name() string                   { return p.name }
func (p *ElementProperty) ResultName() string             { return "" }
func (p *ElementProperty) Execute(rman *resource.Manager) {}

// EvalString reads the property off ctx. With no current element every one of
// these is "" — each C++ task's no-element eval() overload returns "" (e.g.
// tag_value.h:112's Id_Eval_Task).
func (p *ElementProperty) EvalString(rman *resource.Manager, ctx *EvalContext) string {
	return p.eval(rman, ctx)
}

// evalID ports Id_Eval_Task (tag_value.h:110-131).
func evalID(ctx *EvalContext) string {
	if id, ok := ctx.ID(); ok {
		return strconv.FormatUint(uint64(id), 10)
	}
	return ""
}

// evalType ports Type_Eval_Task (tag_value.h:163-182), including that a derived
// element reports the type name make/convert gave it.
func evalType(ctx *EvalContext) string { return ctx.TypeName() }

// evalVersion ports Version_Eval_Task (tag_value.h:551-573). An area or derived
// element has no version, and reports "" like an element with no metadata.
func evalVersion(ctx *EvalContext) string {
	if v, ok := ctx.Version(); ok {
		return strconv.FormatUint(uint64(v), 10)
	}
	return ""
}

// evalTimestamp ports Timestamp_Eval_Task (tag_value.h:607-629). The C++ format
// is its own Timestamp::str(); this uses RFC3339 in UTC, which is the same
// yyyy-mm-ddThh:mm:ssZ shape, and is the substitution statements/newer,
// statements/changed and statements/retro already made for that grammar.
//
// An unset timestamp (0, per datatypes.NodeSkeleton) reports "", the same as an
// element with no metadata record.
func evalTimestamp(ctx *EvalContext) string {
	if ts, ok := ctx.Timestamp(); ok {
		return time.Unix(ts, 0).UTC().Format(time.RFC3339)
	}
	return ""
}

// evalChangeset is always "": see the file doc comment.
func evalChangeset(ctx *EvalContext) string { return "" }

// evalUID is always "": see the file doc comment.
func evalUID(ctx *EvalContext) string { return "" }

// evalUser ports User_Eval_Task (tag_value.h:775-797).
func evalUser(ctx *EvalContext) string { return ctx.User() }

// evalIsClosed ports Is_Closed_Eval_Task (item_geometry.h:51-71): a way is
// closed when its first and last node reference are the same, and every other
// element type answers the literal string "NaW" — "not a way", preserved
// verbatim. Note that "NaW" is a non-empty non-numeric string and therefore
// *truthy*, so `(if: is_closed())` keeps every node and relation it sees.
func evalIsClosed(ctx *EvalContext) string {
	if !ctx.HasElement() {
		return ""
	}
	if ctx.Way == nil {
		return "NaW"
	}
	nds := ctx.Way.NodeRefs
	return boolResult(len(nds) > 0 && nds[0] == nds[len(nds)-1])
}

// evalLat ports Lat_Eval_Task (item_geometry.h:250-286) and evalLon its
// longitude twin: the center of the element's geometry to seven fixed
// decimals, or "NaN" when the element has no geometry with a center.
//
// Since Phase 16b that is a way's and a relation's bounding-box center as well
// as a node's own coordinate, and a derived element's geometry when it has
// one. Before it, only a node answered.
func evalLat(rman *resource.Manager, ctx *EvalContext) string { return evalCenter(rman, ctx, true) }

func evalLon(rman *resource.Manager, ctx *EvalContext) string { return evalCenter(rman, ctx, false) }

func evalCenter(rman *resource.Manager, ctx *EvalContext, wantLat bool) string {
	if !ctx.HasElement() {
		return ""
	}
	p, ok := ElementGeometry(ctx, rman.Transaction()).Center()
	if !ok {
		return "NaN"
	}
	if wantLat {
		return strconv.FormatFloat(p.Lat, 'f', 7, 64)
	}
	return strconv.FormatFloat(p.Lon, 'f', 7, 64)
}

// ---------------------------------------------------------------------
// is_tag("key") — tag_value.h:343-400
// ---------------------------------------------------------------------

const isTagName = "eval-is-tag"

// IsTag ports Evaluator_Is_Tag: "1" when the current element carries the key at
// all, regardless of its value, and "0" otherwise. This is what distinguishes a
// present-but-empty tag from an absent one, which `t["k"]` cannot.
type IsTag struct {
	statement.Base
	k string
}

// NewIsTag constructs an eval-is-tag evaluator. Attribute: k (default "").
func NewIsTag(lineNumber int, attributes map[string]string, gs *statement.GlobalSettings) statement.Statement {
	full := map[string]string{"k": ""}
	statement.EvalAttributesArray(isTagName, full, attributes, gs.Errors)

	s := &IsTag{k: full["k"]}
	s.Init(lineNumber, gs.Errors, s)
	return s
}

func (s *IsTag) Name() string                   { return isTagName }
func (s *IsTag) ResultName() string             { return "" }
func (s *IsTag) Execute(rman *resource.Manager) {}

// EvalString ports Is_Tag_Eval_Task via exists_value (tag_value.cc:267-280).
// Note that with no current element the answer is "0", not "" — exists_value is
// reached with a null tag list and returns "0" — but the no-element overload
// (tag_value.h:321) returns "". Both are falsy.
func (s *IsTag) EvalString(rman *resource.Manager, ctx *EvalContext) string {
	if !ctx.HasElement() {
		return ""
	}
	_, present := ctx.Tags()[s.k]
	return boolResult(present)
}

// ---------------------------------------------------------------------
// count_*() — the eval-prop-count family, tag_value.h:860-935
// ---------------------------------------------------------------------

const propCountName = "eval-prop-count"

// countMode is Evaluator_Properties_Count::Objects.
type countMode int

const (
	countNothing countMode = iota
	countTags
	countMembers
	countDistinctMembers
	countByRole
	countDistinctByRole
)

// PropCount ports Evaluator_Properties_Count: one statement covering all five
// count_* function names, distinguished by its "type" attribute.
type PropCount struct {
	statement.Base
	mode        countMode
	role        string
	membersType string // "all" | "node" | "way" | "relation"
}

// NewPropCount constructs an eval-prop-count evaluator. Attributes: type
// (required, one of tags/members/distinct_members/by_role/distinct_by_role),
// role, members_type (default "all"). Validation and error text follow
// tag_value.cc:576-630.
func NewPropCount(lineNumber int, attributes map[string]string, gs *statement.GlobalSettings) statement.Statement {
	full := map[string]string{"type": "", "role": "", "members_type": "all"}
	statement.EvalAttributesArray(propCountName, full, attributes, gs.Errors)

	s := &PropCount{role: full["role"], membersType: full["members_type"]}
	s.Init(lineNumber, gs.Errors, s)

	switch full["type"] {
	case "tags":
		s.mode = countTags
	case "members":
		s.mode = countMembers
	case "distinct_members":
		s.mode = countDistinctMembers
	case "by_role":
		s.mode = countByRole
	case "distinct_by_role":
		s.mode = countDistinctByRole
	default:
		gs.Errors.AddStaticError(`For the attribute "type" of the element "eval-prop-count"` +
			` the only allowed values are "tags", "members", "distinct_members",` +
			` "by_role", or "distinct_by_role" strings.`)
	}

	// members_type maps onto datatypes.RelationMember.Type, whose values are
	// the singular "node"/"way"/"relation"; the C++ attribute takes the plural.
	switch full["members_type"] {
	case "all":
		s.membersType = "all"
	case "nodes":
		s.membersType = "node"
	case "ways":
		s.membersType = "way"
	case "relations", "rels":
		// "rels" is accepted as an alias, tag_value.cc:611.
		s.membersType = "relation"
	default:
		gs.Errors.AddStaticError(`For the attribute "members_type" of the element "eval-prop-count"` +
			` the only allowed values are "all", "nodes", "ways", or "relations" strings.`)
	}

	return s
}

func (s *PropCount) Name() string                   { return propCountName }
func (s *PropCount) ResultName() string             { return "" }
func (s *PropCount) Execute(rman *resource.Manager) {}

// EvalString ports Prop_Count_Eval_Task's per-type overloads (tag_value.cc:
// 640-790). Every combination that does not apply to the element at hand is
// "0", never "" — a node has no members, and a way's members are its node
// references, which have neither a role nor a type, so every by_role and
// members_type-restricted count over a way is 0.
func (s *PropCount) EvalString(rman *resource.Manager, ctx *EvalContext) string {
	if !ctx.HasElement() {
		return ""
	}

	if s.mode == countTags {
		return strconv.Itoa(len(ctx.Tags()))
	}

	switch {
	case ctx.Way != nil:
		return s.countWayMembers(ctx.Way)
	case ctx.Relation != nil:
		return s.countRelationMembers(ctx.Relation)
	}
	return "0"
}

// countWayMembers ports the Way_Skeleton overload (tag_value.cc:662-680): a
// way's members are its node references, counted only for the unrestricted
// members/distinct_members modes.
func (s *PropCount) countWayMembers(w *datatypes.WaySkeleton) string {
	if s.membersType != "all" {
		return "0"
	}
	switch s.mode {
	case countMembers:
		return strconv.Itoa(len(w.NodeRefs))
	case countDistinctMembers:
		seen := map[datatypes.ObjectID]bool{}
		for _, ref := range w.NodeRefs {
			seen[ref] = true
		}
		return strconv.Itoa(len(seen))
	}
	return "0"
}

// countRelationMembers ports the Relation_Skeleton overload (tag_value.cc:
// 733-777), including matches_criterion's rules (700-723): members_type filters
// by member type, and the by_role modes additionally require the role to match.
//
// One divergence worth naming: the C++ dedupes with std::unique after sorting by
// (type, ref) only, so its notion of "distinct" is whatever Relation_Entry's own
// equality compares. This dedupes by (type, ref), which is what the sort implies
// and what "distinct members" means.
func (s *PropCount) countRelationMembers(r *datatypes.RelationSkeleton) string {
	matches := func(m datatypes.RelationMember) bool {
		if s.membersType != "all" && m.Type != s.membersType {
			return false
		}
		if (s.mode == countByRole || s.mode == countDistinctByRole) && m.Role != s.role {
			return false
		}
		return true
	}

	switch s.mode {
	case countMembers, countByRole:
		if s.mode == countMembers && s.membersType == "all" {
			return strconv.Itoa(len(r.Members))
		}
		count := 0
		for _, m := range r.Members {
			if matches(m) {
				count++
			}
		}
		return strconv.Itoa(count)

	case countDistinctMembers, countDistinctByRole:
		type key struct {
			typ string
			ref datatypes.ObjectID
		}
		seen := map[key]bool{}
		for _, m := range r.Members {
			if !matches(m) {
				continue
			}
			seen[key{m.Type, m.Ref}] = true
		}
		return strconv.Itoa(len(seen))
	}
	return "0"
}
