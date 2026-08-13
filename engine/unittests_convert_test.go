// The convert corpus: 3 of the 15 cases of the C++ suite's convert.test.cc,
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
// Several of the twelve are blocked a second time over, and would be even
// with a spellable name: cases 7, 9 and 10 count set contents with
// Evaluator_Set_Count, the aggregator shape Phase 11f deferred; cases 11 to
// 13 build geometry (Evaluator_Geometry, Evaluator_Trace) and print it with
// `out geom`; case 14 makes a point geometry in its second half; and case 15
// uses the per-member evaluators. What cases 4 to 6 do cover is the whole of
// the tag half: the generic copy, an added tag, two deleted tags, the order
// they come out in, and both spellings of `into`.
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
	},
}

func TestConvertUnitCases(t *testing.T) {
	runUnitCases(t, "convert", convertCases)
}
