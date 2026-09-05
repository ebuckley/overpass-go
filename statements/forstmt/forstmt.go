// Package forstmt ports For_Statement (for.cc/for.h): the
// `for.from->.into(<Evaluator>){...}` block statement that runs its
// substatements once per *distinct value* of an evaluator over its input set,
// with each iteration's group of elements bound under `into`.
//
// Named forstmt, not for, since `for` is a Go keyword and cannot name a
// package — the same reason statements/ifelse is not called if.
//
// Contrast statements/foreach, which runs once per *element*. `for` is the
// grouping form: `for (t["amenity"]) {...}` runs the body once per distinct
// amenity value, with all elements sharing that value bound together.
//
// Documented divergence, and it is the one thing to know about this port: the
// C++ additionally publishes the group's key as a per-set runtime value
// (for.cc:255's `rman.set_value(get_result_name(), "val", it->first)`), which a
// query body reads back as `.into.val`. That is not ported, because the
// runtime-value evaluators and the `.`-rooted QL form that spells them do not
// exist in this rewrite (see ql/value.go's doc comment). So the grouping itself
// is faithful — the right elements are grouped, and the body runs once per
// group, in sorted key order — but the body cannot yet ask *which* group it is
// in. Adding it means a per-set key-value store on resource.Manager plus a
// runtime-value evaluator; see PLAN.md's Phase 11 section.
package forstmt

import (
	"slices"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/evaluator"
	"github.com/ebuckley/overpass-go/resource"
	"github.com/ebuckley/overpass-go/statement"
)

func init() {
	statement.Register("for", New)
}

// Statement is the Go port of For_Statement.
type Statement struct {
	statement.Base
	from, into    string
	evaluator     evaluator.Evaluator
	substatements []statement.Statement
}

// New constructs a for statement. Bad attributes are recorded as static errors
// on gs.Errors; construction always finishes normally (§1.1).
func New(lineNumber int, attributes map[string]string, gs *statement.GlobalSettings) statement.Statement {
	full := map[string]string{"from": "_", "into": "_"}
	statement.EvalAttributesArray("for", full, attributes, gs.Errors)

	s := &Statement{from: full["from"], into: full["into"]}
	s.Init(lineNumber, gs.Errors, s)
	return s
}

func (s *Statement) Name() string       { return "for" }
func (s *Statement) ResultName() string { return s.into }

// AddStatement ports For_Statement::add_statement (for.cc:52-68): the first
// child must be an evaluator and becomes the grouping expression; after that a
// "newer" child is rejected and everything else is appended.
//
// Two details from the C++ are load-bearing. A first child that is not an
// evaluator is dropped, and `evaluator` stays unset — so the *next* child is
// offered the same slot and can produce the same error again. And the non-first
// branch is guarded by `else if (statement)`, so a nil child there is silently
// ignored.
func (s *Statement) AddStatement(child statement.Statement, text string) {
	if s.evaluator == nil {
		ev, ok := child.(evaluator.Evaluator)
		if !ok {
			// Reached with a nil child as well: parse_for calls add_statement
			// unconditionally, even when its condition failed to parse
			// (map_ql_parser.cc:549), and a dynamic_cast of that null pointer
			// lands here the same way.
			s.Errors.AddStaticError("A For statement must have an Evaluator as first sub-statement.")
			return
		}
		s.evaluator = ev
		return
	}

	if child == nil {
		return
	}
	if child.Name() == "newer" {
		s.Errors.AddStaticError(`"newer" can appear only inside "query" statements.`)
		return
	}
	s.substatements = append(s.substatements, child)
}

// Execute ports For_Statement::execute (for.cc:180-265): swap the current
// s.into binding out, push a frame, pick the base set the same way foreach
// does, group every element of it by the evaluator's valuation, then run the
// body once per group.
//
// Groups run in sorted key order, because the C++ collects them into a
// std::map< std::string, Set > and iterates that. It is worth being explicit
// about since it is the only ordering guarantee the statement offers.
func (s *Statement) Execute(rman *resource.Manager) {
	// No evaluator means no grouping expression, and for.cc:182-183 returns
	// before touching any set — so s.into keeps whatever it was bound to.
	if s.evaluator == nil {
		return
	}

	baseResultSet := datatypes.NewSet()
	rman.SwapSet(s.into, baseResultSet)

	rman.PushStackFrame()

	var base *datatypes.Set
	if s.from == s.into {
		base = baseResultSet
	} else {
		base = rman.GetSet(s.from)
		if base == nil {
			base = baseResultSet
		}
	}

	groups := map[string]*datatypes.Set{}

	groupContainer(rman, s.evaluator, base.Nodes, evaluator.NodeContext, groups, func(set *datatypes.Set, idx datatypes.Index, elem datatypes.NodeSkeleton) {
		set.Nodes[idx] = append(set.Nodes[idx], elem)
	})
	groupContainer(rman, s.evaluator, base.AtticNodes, evaluator.NodeContext, groups, func(set *datatypes.Set, idx datatypes.Index, elem datatypes.NodeSkeleton) {
		set.AtticNodes[idx] = append(set.AtticNodes[idx], elem)
	})
	groupContainer(rman, s.evaluator, base.Ways, evaluator.WayContext, groups, func(set *datatypes.Set, idx datatypes.Index, elem datatypes.WaySkeleton) {
		set.Ways[idx] = append(set.Ways[idx], elem)
	})
	groupContainer(rman, s.evaluator, base.AtticWays, evaluator.WayContext, groups, func(set *datatypes.Set, idx datatypes.Index, elem datatypes.WaySkeleton) {
		set.AtticWays[idx] = append(set.AtticWays[idx], elem)
	})
	groupContainer(rman, s.evaluator, base.Relations, evaluator.RelationContext, groups, func(set *datatypes.Set, idx datatypes.Index, elem datatypes.RelationSkeleton) {
		set.Relations[idx] = append(set.Relations[idx], elem)
	})
	groupContainer(rman, s.evaluator, base.AtticRelations, evaluator.RelationContext, groups, func(set *datatypes.Set, idx datatypes.Index, elem datatypes.RelationSkeleton) {
		set.AtticRelations[idx] = append(set.AtticRelations[idx], elem)
	})
	groupContainer(rman, s.evaluator, base.Areas, evaluator.AreaContext, groups, func(set *datatypes.Set, idx datatypes.Index, elem datatypes.Area) {
		set.Areas[idx] = append(set.Areas[idx], elem)
	})
	groupContainer(rman, s.evaluator, base.Deriveds, evaluator.DerivedContext, groups, func(set *datatypes.Set, idx datatypes.Index, elem datatypes.Derived) {
		set.Deriveds[idx] = append(set.Deriveds[idx], elem)
	})

	keys := make([]string, 0, len(groups))
	for key := range groups {
		keys = append(keys, key)
	}
	slices.Sort(keys)

	for _, key := range keys {
		// count_loop's stand-in, matching what statements/foreach does per
		// iteration. This is also where the C++ sets the group key as the
		// result set's "val" runtime value — see the package doc comment.
		rman.HealthCheck(0, 1)

		rman.SwapSet(s.into, groups[key])

		for _, child := range s.substatements {
			child.Execute(rman)
		}
	}

	rman.MoveAllInward(s.into)
	rman.PopStackFrame()

	rman.HealthCheck(0, 0)
}

// groupContainer ports collect_for_targets_by_string (for.cc:70-87) for one
// container: evaluate the grouping expression against each element and append
// the element to that valuation's group, under its original Index. Containers
// are walked in Index-sorted order, matching the C++'s std::map iteration and
// the pattern statements/foreach uses.
//
// Not ported: collect_for_targets_by_container (for.cc:89-108), the variant
// driven by a container-valued evaluator such as keys(), which groups one
// element into several groups at once. No container-valued evaluator exists
// here — Evaluator has only a string form.
func groupContainer[T any](
	rman *resource.Manager,
	ev evaluator.Evaluator,
	source map[datatypes.Index][]T,
	contextOf func(datatypes.Index, *T) *evaluator.EvalContext,
	groups map[string]*datatypes.Set,
	addTo func(set *datatypes.Set, idx datatypes.Index, elem T),
) {
	indices := make([]datatypes.Index, 0, len(source))
	for idx := range source {
		indices = append(indices, idx)
	}
	slices.Sort(indices)

	for _, idx := range indices {
		elems := source[idx]
		for i := range elems {
			valuation := ev.EvalString(rman, contextOf(idx, &elems[i]))

			group, ok := groups[valuation]
			if !ok {
				group = datatypes.NewSet()
				groups[valuation] = group
			}
			addTo(group, idx, elems[i])
		}
	}
}
