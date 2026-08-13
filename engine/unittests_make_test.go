// The make corpus: 3 of the 133 cases of the C++ suite's make.test.cc,
// translated to QL. See unittests_test.go for how this corpus works and what
// it compares.
//
// # Why 130 cases are missing, and why that is not this rewrite's doing
//
// The same rule that cut the convert corpus down to three cases cuts this one
// down to three: the type name is the element name in the output, and almost
// every case here uses a name Overpass QL cannot spell. The driver names its
// cases after what they test — "with-tags", "test-and", "test-less-equal",
// "min-value", "id-and-type", "count-from-default", "make-polygon" — and the
// QL tokenizer builds an identifier out of a letter or underscore followed by
// letters, digits and underscores (map_ql_input.cc:391-396). A hyphen ends
// the token, and get_identifier_token (tokenizer_utils.cc:72-93) refuses a
// quoted one, so `make test-and` never forms a statement. The expected file
// holds the element name, so renaming the type is not open either.
//
// Of the 133 cases, exactly 24 have a name QL can spell, and 21 of those are
// the geometry cases ("hull", "trace", "center", "geometry"), which need the
// geometry subsystem this rewrite does not have. The three that are left are
// here.
//
// What is lost is smaller than 130 cases sounds. The bulk of the corpus is
// the operator table — and, three levels down, each of those cases is one
// Evaluator_Fixed pair fed to one operator, which is what
// ql/operators_test.go and the evaluator package's own tests already pin
// against the same C++ sources. The corpus would have compared them against
// the C++'s own output rather than against a reading of its source, which is
// worth something, but it is not new coverage of new behavior.
package engine_test

import "testing"

var makeCases = []unitCase{
	{
		n:  1,
		cc: `make type=one into=_ -- no properties at all; print`,
		ql: `make one; out;`,
	}, {
		// Case 2 differs from case 1 only in the type name: the C++ pins that
		// the element name comes from the attribute and nothing else.
		n:  2,
		cc: `make type=two into=_; print`,
		ql: `make two; out;`,
	}, {
		n:  3,
		cc: `make type=into_target into=target; print from=target`,
		ql: `make into_target->.target; .target out;`,
	},
}

func TestMakeUnitCases(t *testing.T) {
	runUnitCases(t, "make", makeCases)
}
