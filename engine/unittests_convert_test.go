// The convert corpus: 5 of the 15 cases of the C++ suite's convert.test.cc,
// translated to QL. See unittests_test.go for how this corpus works and what
// it compares.
//
// Each case first builds the same input by hand (prepare_value_test,
// convert.test.cc:36-64): a union of one node, one way and one relation that
// share an id, a second node, and one made derived element. The convert then
// rewrites each of those five into a derived element. The made element takes
// derived id 1, so the converted ones are 2 to 6 — which is why the expected
// files start at 2.
//
// # Why twelve of the fifteen cases are missing
//
// Their type names cannot be written in Overpass QL. The driver builds its
// statement tree in C++ and passes `type` as a string, so it uses names like
// "just-copy", "count-from-default" and "per-member"; the QL tokenizer builds
// an identifier out of a letter or underscore followed by letters, digits and
// underscores (map_ql_input.cc:391-396), so "just-copy" arrives at parse_make
// as the three tokens `just`, `-`, `copy` and the statement never forms.
// Quoting does not help: get_identifier_token (tokenizer_utils.cc:72-93)
// refuses a token that does not start with a letter or an underscore. The
// element name is what the expected file holds, so the name cannot be changed
// either. Only cases 4, 5 and 6, whose types are "into" and "rewrite", have a
// name QL can spell.
//
// This is a new kind of gap for this corpus: not a feature this rewrite is
// missing, but a statement tree the C++'s own query language cannot express.
// The C++ suite reaches it because its drivers bypass the parser.
//
// Several of the nine are blocked a second time over, and would be even with
// a spellable name: cases 7, 9 and 10 count set contents with
// Evaluator_Set_Count, the aggregator shape Phase 11f deferred; case 14 makes
// a point geometry in a "lat-lon" type; and case 15 uses the per-member
// evaluators.
//
// Phase 16b added cases 11 and 12, whose types are "geometry" and "trace" and
// which were blocked only by the geometry subsystem. They pin what the make
// corpus cannot: `convert` runs its properties once per *source* element, so
// each of them shows geom() and trace() applied to a real node, way and
// relation one at a time rather than folded together.
//
// # Case 13 is translated and left out, and the reason is not geometry
//
// It converts four *relations*, and `convert` emits one derived element per
// source element in the order the source set yields them. In the C++ that
// order is the tile index: relations 2, 6, 9 and 10 come out as 9, 6, 10, 2.
// This rewrite has no tile index (PLAN.md, Phase 1) and yields them by id, so
// the same four elements come out as 2, 6, 9, 10 and carry derived ids 1 to 4
// in that other order. Every one of the four traces is byte for byte what the
// C++ produced — only their order and therefore their ids differ. Comparing
// it would need a reduction that drops the ids and sorts the elements, which
// no case of this corpus uses and which would stop the case from checking the
// one thing the corpus is for.
//
// What cases 4 to 6 cover is the whole of the tag half: the generic copy, an
// added tag, two deleted tags, the order they come out in, and both spellings
// of `into`.
package engine_test

import (
	"fmt"
	"strings"
	"testing"
)

// prepare is prepare_value_test (convert.test.cc:36-64) as QL. ref1 is the id
// of the node, the way and the relation; ref2 is a second node, written only
// when it differs from ref1; derivedNum, when it is not empty, adds a made
// element carrying number=<derivedNum>. into is the set the union writes to.
func prepare(ref1, ref2 int, derivedNum, into string) string {
	parts := []string{
		fmt.Sprintf("node(%d)", ref1),
		fmt.Sprintf("way(%d)", ref1),
		fmt.Sprintf("rel(%d)", ref1),
	}
	if ref2 != ref1 {
		parts = append(parts, fmt.Sprintf("node(%d)", ref2))
	}
	if derivedNum != "" {
		parts = append(parts, fmt.Sprintf("make derivee number=%s", derivedNum))
	}

	union := "(" + strings.Join(parts, "; ") + ";)"
	if into != "" {
		union += "->." + into
	}
	return union + ";"
}

var convertCases = []unitCase{
	{
		n:  4,
		cc: `prepare(7, 14, 1000); convert into { set-prop keytype=generic }; print`,
		ql: prepare(7, 14, "1000", "") + ` convert into ::=::; out;`,
	}, {
		n:  5,
		cc: `prepare(7, 14, 1000); convert into into=some_set; print from=some_set`,
		ql: prepare(7, 14, "1000", "") + ` convert into ::=::->.some_set; .some_set out;`,
	}, {
		// The order of the tags is what this case pins: the generic copy
		// keeps the source's order, extra_key lands after it, and the two
		// deletions leave the rest where it was. It is why derived tags are
		// an ordered list here rather than a map.
		n: 6,
		cc: `prepare(7, 14, 1000) into some_set; convert rewrite from=some_set ` +
			`{ generic; extra_key="extra_value"; delete node_key; delete number }; print`,
		ql: prepare(7, 14, "1000", "some_set") +
			` .some_set convert rewrite ::=::, extra_key="extra_value", !node_key, !number; out;`,
	}, {
		// The geometry of each source element in turn: a node's point, a
		// way's line, a relation's compound of one component per member, and
		// the made element's, which is none at all — id 6 prints
		// self-closing.
		n:  11,
		cc: `prepare(8, 14, 1000); convert geometry ::geom=geom(); print geometry=full`,
		ql: prepare(8, 14, "1000", "") + ` convert geometry ::geom=geom(); out geom;`,
	}, {
		// trace() of one element at a time. Node 2 and node 3 each trace to
		// themselves, way 2 to its one line, and relation 2 to its members'
		// points; the made element traces to an empty compound, which prints
		// as an element with a body and nothing in it.
		n:  12,
		cc: `prepare(2, 3, 1000); convert trace ::geom=trace(geom()); print geometry=full`,
		ql: prepare(2, 3, "1000", "") + ` convert trace ::geom=trace(geom()); out geom;`,
	},
}

func TestConvertUnitCases(t *testing.T) {
	runUnitCases(t, "convert", convertCases)
}
