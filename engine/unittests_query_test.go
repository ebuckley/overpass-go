// The query corpus: the cases of the C++ suite's query.test.cc, translated to
// QL. See unittests_test.go for how this corpus works and what it compares.
//
// This is the largest driver of the C++ suite, 178 cases over thirteen
// helper functions, and it is the one that exercises `query` itself: a
// key/value filter, a regular expression, a bounding box, a recursion, an
// id-query or an `around`, alone and in combination.
//
// # What every case has in common
//
// Each helper runs its query, prints the result with order="id", and then
// runs the same query a second way and prints a diagnostic only if the two
// results disagree. The second half is a self-check of the C++ engine, not a
// second result: the expected file holds the first print alone, and a correct
// engine never writes the diagnostic. Only the first query is translated.
//
// The helpers that take a `key1` with an empty `value1` mean "the key is
// present" rather than "the value is empty", which is the same distinction
// `["k"]` and `["k"="v"]` make in QL.
//
// # All 178 cases are here
//
// Phase 13c left three of them out: perform_filter_from_previous_element
// (157, 158, 159) compares a tag of the element against Evaluator_Union_Value
// over a tag of a set built earlier, and the `u()` aggregator did not exist
// until Phase 14. It does now, so the corpus is complete.
package engine_test

import (
	"fmt"
	"testing"
)

// kv is one Has_Kv_Statement with k and v. An empty v is the key-only form,
// which is what the driver passes when it wants "the key is present".
func kv(k, v string) string {
	if v == "" {
		return fmt.Sprintf("[%q]", k)
	}
	return fmt.Sprintf("[%q=%q]", k, v)
}

// kvStraight is kv with the modv="not" spelling when straight is false.
func kvStraight(k, v string, straight bool) string {
	if straight {
		return kv(k, v)
	}
	return fmt.Sprintf("[%q!=%q]", k, v)
}

// kvRegex is a Has_Kv_Statement with k and regv, and its modv="not" form.
func kvRegex(k, rx string, straight bool) string {
	if straight {
		return fmt.Sprintf("[%q~%q]", k, rx)
	}
	return fmt.Sprintf("[%q!~%q]", k, rx)
}

// kvKeyRegex is a Has_Kv_Statement with regk and regv: the key is a regular
// expression too, which QL writes with a leading "~".
func kvKeyRegex(krx, vrx string, straight bool) string {
	if straight {
		return fmt.Sprintf("[~%q~%q]", krx, vrx)
	}
	return fmt.Sprintf("[~%q!~%q]", krx, vrx)
}

// box is a Bbox_Query_Statement as a QL clause. The driver names its corners
// south, north, west, east; QL orders them south, west, north, east.
func box(south, north, west, east float64) string {
	return fmt.Sprintf("(%v,%v,%v,%v)", south, west, north, east)
}

// tagEquals is the filter the three filter helpers build by hand:
// Evaluator_Equal over Evaluator_Value(key) and Evaluator_Fixed(value).
func tagEquals(key, value string) string {
	return fmt.Sprintf("(if:t[%q]==%q)", key, value)
}

// --- perform_query: one, two or three key/value clauses --------------------

var queryTagCases = []unitCase{
	{n: 1, cc: `perform_query(node, node_key_11=node_value_2) -- a local key and value`,
		ql: `node` + kv("node_key_11", "node_value_2") + `; out;`},
	{n: 2, cc: `perform_query(node, node_key_5=node_value_5) -- a key and value almost everywhere`,
		ql: `node` + kv("node_key_5", "node_value_5") + `; out;`},
	{n: 3, cc: `perform_query(node, node_key_11) -- a key with several values`,
		ql: `node` + kv("node_key_11", "") + `; out;`},
	{n: 4, cc: `perform_query(node, node_key_15) -- a key with one value`,
		ql: `node` + kv("node_key_15", "") + `; out;`},
	{n: 5, cc: `perform_query(node, nowhere) -- a key that does not appear`,
		ql: `node` + kv("nowhere", "") + `; out;`},
	{n: 6, cc: `perform_query(node, node_key_7 + node_key_11=node_value_8)`,
		ql: `node` + kv("node_key_7", "") + kv("node_key_11", "node_value_8") + `; out;`},
	{n: 7, cc: `perform_query(node, node_key_7 + node_key_15=node_value_15)`,
		ql: `node` + kv("node_key_7", "") + kv("node_key_15", "node_value_15") + `; out;`},
	{n: 11, cc: `perform_query(node, three key/value clauses)`,
		ql: `node` + kv("node_key_5", "node_value_5") + kv("node_key_7", "node_value_0") +
			kv("node_key_15", "node_value_15") + `; out;`},

	{n: 12, cc: `perform_query(way, way_key_11=way_value_2)`,
		ql: `way` + kv("way_key_11", "way_value_2") + `; out;`},
	{n: 13, cc: `perform_query(way, way_key_5=way_value_5)`,
		ql: `way` + kv("way_key_5", "way_value_5") + `; out;`},
	{n: 14, cc: `perform_query(way, way_key_11)`,
		ql: `way` + kv("way_key_11", "") + `; out;`},
	{n: 15, cc: `perform_query(way, way_key_15)`,
		ql: `way` + kv("way_key_15", "") + `; out;`},
	{n: 16, cc: `perform_query(way, nowhere)`,
		ql: `way` + kv("nowhere", "") + `; out;`},
	{n: 17, cc: `perform_query(way, way_key_7 + way_key_11=way_value_8)`,
		ql: `way` + kv("way_key_7", "") + kv("way_key_11", "way_value_8") + `; out;`},
	{n: 18, cc: `perform_query(way, way_key_7 + way_key_15=way_value_15)`,
		ql: `way` + kv("way_key_7", "") + kv("way_key_15", "way_value_15") + `; out;`},
	{n: 19, cc: `perform_query(way, three key/value clauses)`,
		ql: `way` + kv("way_key_5", "way_value_5") + kv("way_key_7", "way_value_0") +
			kv("way_key_15", "way_value_15") + `; out;`},

	{n: 20, cc: `perform_query(relation, relation_key_11=relation_value_2)`,
		ql: `rel` + kv("relation_key_11", "relation_value_2") + `; out;`},
	{n: 21, cc: `perform_query(relation, relation_key_2/4=relation_value_1)`,
		ql: `rel` + kv("relation_key_2/4", "relation_value_1") + `; out;`},
	{n: 22, cc: `perform_query(relation, relation_key_2/4)`,
		ql: `rel` + kv("relation_key_2/4", "") + `; out;`},
	{n: 23, cc: `perform_query(relation, relation_key_5)`,
		ql: `rel` + kv("relation_key_5", "") + `; out;`},
	{n: 24, cc: `perform_query(relation, nowhere)`,
		ql: `rel` + kv("nowhere", "") + `; out;`},
	// This case also pins that relations with index zero appear in results.
	{n: 25, cc: `perform_query(relation, relation_key_2/4=relation_value_0 + relation_key_5=relation_value_5)`,
		ql: `rel` + kv("relation_key_2/4", "relation_value_0") +
			kv("relation_key_5", "relation_value_5") + `; out;`},
}

// --- perform_query_with_bbox ----------------------------------------------

var queryBboxCases = []unitCase{
	{n: 8, cc: `perform_query_with_bbox(node, node_key_11=node_value_2, s51 n51.2 w7 e8)`,
		ql: `node` + kv("node_key_11", "node_value_2") + box(51.0, 51.2, 7.0, 8.0) + `; out;`},
	{n: 9, cc: `perform_query_with_bbox(node, node_key_5=node_value_5, s-10 n-1 w-15 e-3)`,
		ql: `node` + kv("node_key_5", "node_value_5") + box(-10.0, -1.0, -15.0, -3.0) + `; out;`},
	{n: 10, cc: `perform_query_with_bbox(node, node_key_7, s-10 n-1 w-15 e-3)`,
		ql: `node` + kv("node_key_7", "") + box(-10.0, -1.0, -15.0, -3.0) + `; out;`},
	{n: 28, cc: `perform_query_with_bbox(way, way_key_5=way_value_5, s12.5 n35 w-15 e45) -- diagonal ways`,
		ql: `way` + kv("way_key_5", "way_value_5") + box(12.5, 35.0, -15.0, 45.0) + `; out;`},
	{n: 29, cc: `perform_query_with_bbox(way, way_key_5=way_value_5, s57.5 n80 w75 e105) -- axis-parallel ways`,
		ql: `way` + kv("way_key_5", "way_value_5") + box(57.5, 80.0, 75.0, 105.0) + `; out;`},
	{n: 30, cc: `perform_query_with_bbox(relation, relation_key_2/4, s12.5 n35 w-15 e45)`,
		ql: `rel` + kv("relation_key_2/4", "") + box(12.5, 35.0, -15.0, 45.0) + `; out;`},
	{n: 31, cc: `perform_query_with_bbox(relation, relation_key_2/4, s57.5 n80 w75 e105)`,
		ql: `rel` + kv("relation_key_2/4", "") + box(57.5, 80.0, 75.0, 105.0) + `; out;`},
}

// --- perform_regex_query and perform_key_regex_query ----------------------

var queryRegexCases = []unitCase{
	{n: 32, cc: `perform_regex_query(node, node_key_11 ~ ^node_value_2$)`,
		ql: `node` + kvRegex("node_key_11", "^node_value_2$", true) + `; out;`},
	{n: 33, cc: `perform_regex_query(node, node_key_11 ~ ^node_.?alue_2$)`,
		ql: `node` + kvRegex("node_key_11", "^node_.?alue_2$", true) + `; out;`},
	{n: 34, cc: `perform_regex_query(relation, two regular expressions)`,
		ql: `rel` + kvRegex("relation_key_2/4", "^relation_.*_0$", true) +
			kvRegex("relation_key_5", "^relation_.*_5$", true) + `; out;`},
	{n: 35, cc: `perform_regex_query(relation, a key/value pair and a regular expression)`,
		ql: `rel` + kv("relation_key_2/4", "relation_value_0") +
			kvRegex("relation_key_5", "^relation_.*_5$", true) + `; out;`},
	{n: 36, cc: `perform_regex_query(way, a key and a regular expression)`,
		ql: `way` + kv("way_key_7", "") + kvRegex("way_key_11", "^way_.*_8$", true) + `; out;`},

	{n: 45, cc: `perform_regex_query(relation, has-k-not-v)`,
		ql: `rel` + kvStraight("relation_key_7", "relation_value_2", false) + `; out;`},
	{n: 46, cc: `perform_regex_query(node, has-k-not-v guarded by a has-kv)`,
		ql: `node` + kv("node_key", "node_few") +
			kvStraight("node_key_7", "node_value_0", false) + `; out;`},
	{n: 47, cc: `perform_regex_query(relation, two has-k-not-v)`,
		ql: `rel` + kvStraight("relation_key_7", "relation_value_0", false) +
			kvStraight("relation_key_7", "relation_value_2", false) + `; out;`},
	{n: 48, cc: `perform_regex_query(relation, has-k-not-reg-v)`,
		ql: `rel` + kvRegex("relation_key_7", "^relation_value_2$", false) + `; out;`},
	{n: 49, cc: `perform_regex_query(node, has-k-not-reg-v guarded by a has-kv)`,
		ql: `node` + kv("node_key", "node_few") +
			kvRegex("node_key_7", "^node_value_0$", false) + `; out;`},
	{n: 50, cc: `perform_regex_query(relation, two has-k-not-reg-v)`,
		ql: `rel` + kvRegex("relation_key_7", "^relation_value_0$", false) +
			kvRegex("relation_key_7", "^relation_value_2$", false) + `; out;`},

	{n: 139, cc: `perform_key_regex_query(node, one regular expression on keys)`,
		ql: `node` + kvKeyRegex("^node_key_11$", "^node_value_..$", true) + `; out;`},
	{n: 140, cc: `perform_key_regex_query(node, two regular expressions on keys)`,
		ql: `node` + kvKeyRegex("^node_key_11$", "^node_value_..$", true) +
			kvKeyRegex("^node_key_5", "^node", true) + `; out;`},
	{n: 141, cc: `perform_key_regex_query(way, a key/value pair and one key regex)`,
		ql: `way` + kv("way_key_2/4", "way_value_0") +
			kvKeyRegex("^way_key_11$", "^way_value_..$", true) + `; out;`},
	{n: 142, cc: `perform_key_regex_query(way, a key/value pair and two key regexes)`,
		ql: `way` + kv("way_key_2/4", "way_value_0") +
			kvKeyRegex("^way_key_11$", "^way_value_..$", true) +
			kvKeyRegex("^way_key_5", "^way", true) + `; out;`},
	{n: 143, cc: `perform_key_regex_query(way, a key and one key regex)`,
		ql: `way` + kv("way_key_2/4", "") +
			kvKeyRegex("^way_key_11$", "^way_value_..$", true) + `; out;`},
	{n: 144, cc: `perform_key_regex_query(way, a key and two key regexes)`,
		ql: `way` + kv("way_key_2/4", "") +
			kvKeyRegex("^way_key_11$", "^way_value_..$", true) +
			kvKeyRegex("^way_key_5", "^way", true) + `; out;`},
}

// --- perform_multi_query_with_bbox ----------------------------------------
//
// The helper takes a bitmask that says which of its three key/value pairs use
// a regular expression on the value (0x1, 0x2, 0x4) and which on the key
// (0x10, 0x20, 0x40), plus one `straight` flag that applies to the second and
// third pair together. The translations below spell out the result rather
// than repeating the bitmask.

var queryMultiBboxCases = []unitCase{
	// south = 30 + 9.9/40, north = 30 + 10.1/40: a strip one pattern row high.
	{n: 118, cc: `perform_multi_query_with_bbox(node, node_key_5 + node_key_7, strip)`,
		ql: `node` + kv("node_key_5", "") + kv("node_key_7", "") +
			box(30.2475, 30.2525, -120.0, -60.0) + `; out;`},
	{n: 119, cc: `perform_multi_query_with_bbox(node, node_key_7 twice, strip)`,
		ql: `node` + kv("node_key_7", "") + kv("node_key_7", "") +
			box(30.2475, 30.2525, -120.0, -60.0) + `; out;`},
	{n: 120, cc: `perform_multi_query_with_bbox(node, node_key_7 + node_key_5, strip)`,
		ql: `node` + kv("node_key_7", "") + kv("node_key_5", "") +
			box(30.2475, 30.2525, -120.0, -60.0) + `; out;`},
	{n: 121, cc: `perform_multi_query_with_bbox(node, node_key_7 + node_key_5 ~ ".", strip)`,
		ql: `node` + kv("node_key_7", "") + kvRegex("node_key_5", ".", true) +
			box(30.2475, 30.2525, -120.0, -60.0) + `; out;`},
	{n: 122, cc: `perform_multi_query_with_bbox(node, node_key_7 + node_key_7 != node_value_0, strip)`,
		ql: `node` + kv("node_key_7", "") + kvStraight("node_key_7", "node_value_0", false) +
			box(30.2475, 30.2525, -120.0, -60.0) + `; out;`},
	{n: 123, cc: `perform_multi_query_with_bbox(node, node_key_7 + node_key_7 !~ node_value_0, strip)`,
		ql: `node` + kv("node_key_7", "") + kvRegex("node_key_7", "node_value_0", false) +
			box(30.2475, 30.2525, -120.0, -60.0) + `; out;`},
	{n: 124, cc: `perform_multi_query_with_bbox(node, node_key_7 + node_key_11 !~ node_value, strip)`,
		ql: `node` + kv("node_key_7", "") + kvRegex("node_key_11", "node_value", false) +
			box(30.2475, 30.2525, -120.0, -60.0) + `; out;`},
	{n: 125, cc: `perform_multi_query_with_bbox(node, node_key_7 + node_key_7 ~ value_0, strip)`,
		ql: `node` + kv("node_key_7", "") + kvRegex("node_key_7", "value_0", true) +
			box(30.2475, 30.2525, -120.0, -60.0) + `; out;`},
	{n: 126, cc: `perform_multi_query_with_bbox(node, node_key_7 ~ node_....._0 + node_key_7 ~ value_, strip)`,
		ql: `node` + kvRegex("node_key_7", "node_....._0", true) +
			kvRegex("node_key_7", "value_", true) +
			box(30.2475, 30.2525, -120.0, -60.0) + `; out;`},

	{n: 145, cc: `perform_multi_query_with_bbox(node, one key regex, box 51..51.5 x 7..8)`,
		ql: `node` + kvKeyRegex("^node_key_11$", "^node_value_..$", true) +
			box(51, 51.5, 7, 8) + `; out;`},
	{n: 146, cc: `perform_multi_query_with_bbox(node, two key regexes, box)`,
		ql: `node` + kvKeyRegex("^node_key_11$", "^node_value_..$", true) +
			kvKeyRegex("^node_key_5", "^node", true) + box(51, 51.5, 7, 8) + `; out;`},
	{n: 147, cc: `perform_multi_query_with_bbox(way, a key/value pair and one key regex, box)`,
		ql: `way` + kv("way_key_2/4", "way_value_0") +
			kvKeyRegex("^way_key_11$", "^way_value_..$", true) + box(51, 51.5, 7, 8) + `; out;`},
	{n: 148, cc: `perform_multi_query_with_bbox(way, a key/value pair and two key regexes, box)`,
		ql: `way` + kv("way_key_2/4", "way_value_0") +
			kvKeyRegex("^way_key_11$", "^way_value_..$", true) +
			kvKeyRegex("^way_key_5", "^way", true) + box(51, 51.5, 7, 8) + `; out;`},
	{n: 149, cc: `perform_multi_query_with_bbox(way, a key and one key regex, box)`,
		ql: `way` + kv("way_key_2/4", "") +
			kvKeyRegex("^way_key_11$", "^way_value_..$", true) + box(51, 51.5, 7, 8) + `; out;`},
	{n: 150, cc: `perform_multi_query_with_bbox(way, a key and two key regexes, box)`,
		ql: `way` + kv("way_key_2/4", "") +
			kvKeyRegex("^way_key_11$", "^way_value_..$", true) +
			kvKeyRegex("^way_key_5", "^way", true) + box(51, 51.5, 7, 8) + `; out;`},
}

// --- the filter helpers ---------------------------------------------------

var queryFilterCases = []unitCase{
	{n: 151, cc: `perform_filter_with_bbox(node, filter node_key_5==node_value_5, s12.5 n35 w-15 e45)`,
		ql: `node` + box(12.5, 35.0, -15.0, 45.0) + tagEquals("node_key_5", "node_value_5") + `; out;`},
	{n: 152, cc: `perform_filter_with_bbox(way, filter way_key_5==way_value_5, s12.5 n35 w-15 e45)`,
		ql: `way` + box(12.5, 35.0, -15.0, 45.0) + tagEquals("way_key_5", "way_value_5") + `; out;`},
	{n: 153, cc: `perform_filter_with_bbox(relation, filter relation_key_2/4==relation_value_0, s12.5 n35 w-15 e45)`,
		ql: `rel` + box(12.5, 35.0, -15.0, 45.0) +
			tagEquals("relation_key_2/4", "relation_value_0") + `; out;`},
	{n: 154, cc: `perform_filter_with_key(node, node_key + filter node_key_5==node_value_5)`,
		ql: `node` + kv("node_key", "") + tagEquals("node_key_5", "node_value_5") + `; out;`},
	{n: 155, cc: `perform_filter_with_key(way, way_key + filter way_key_5==way_value_5)`,
		ql: `way` + kv("way_key", "") + tagEquals("way_key_5", "way_value_5") + `; out;`},
	{n: 156, cc: `perform_filter_with_key(relation, relation_key_2/4 + filter relation_key_5==relation_value_5)`,
		ql: `rel` + kv("relation_key_2/4", "") +
			tagEquals("relation_key_5", "relation_value_5") + `; out;`},
	// The C++ sets a time and space limit on this one to exercise chunked
	// processing. The limit changes how the C++ walks the data, not what it
	// finds, so the translation is the query alone.
	{n: 170, cc: `perform_filter_with_bbox(node, filter node_key_15==node_value_15, the whole world, with limits)`,
		ql: `node` + box(-90.0, 90.0, -120.0, 105.0) +
			tagEquals("node_key_15", "node_value_15") + `; out;`},
}

// perform_filter_from_previous_element (query.test.cc:725-813) builds the one
// filter that reads a set instead of the element: an id-query puts one element
// in "_", and the query then keeps every element whose key1 tag equals the
// key2 tag of *that* element. `u()` is what reduces the set to one value.
var queryPreviousElementCases = []unitCase{
	{n: 157, cc: `id-query node 14; query node { has-kv node_key_11 + filter u(t[node_key_7]) == t[node_key_11] }`,
		ql: `node(14); node` + kv("node_key_11", "") +
			`(if: u(t["node_key_7"]) == t["node_key_11"]); out;`},
	{n: 158, cc: `id-query way 14; query way { has-kv way_key_11 + filter u(t[way_key_7]) == t[way_key_11] }`,
		ql: `way(14); way` + kv("way_key_11", "") +
			`(if: u(t["way_key_7"]) == t["way_key_11"]); out;`},
	{n: 159, cc: `id-query relation 14; query relation { has-kv relation_key_11 + filter u(t[relation_key_7]) == t[relation_key_11] }`,
		ql: `rel(14); rel` + kv("relation_key_11", "") +
			`(if: u(t["relation_key_7"]) == t["relation_key_11"]); out;`},
}

func TestQueryUnitCases(t *testing.T) {
	var cases []unitCase
	cases = append(cases, queryTagCases...)
	cases = append(cases, queryBboxCases...)
	cases = append(cases, queryRegexCases...)
	cases = append(cases, queryMultiBboxCases...)
	cases = append(cases, queryFilterCases...)
	cases = append(cases, queryPreviousElementCases...)
	cases = append(cases, queryRecurseCases...)
	cases = append(cases, queryRoleRecurseCases...)
	cases = append(cases, queryIDCases...)
	cases = append(cases, queryCntLinkCases...)
	cases = append(cases, queryAroundCases...)
	runUnitCases(t, "query", cases)
}

// --- perform_query_with_recurse -------------------------------------------
//
// The helper builds an input set with an id-query, then runs one query that
// holds a recurse criterion, optionally a key/value clause, optionally a
// bounding box, and optionally a second recurse from a second input set. The
// C++ chooses the input ids from the recurse type; they are written out here,
// computed with pattern_size = 40 and node_id_offset = 0:
//
//	way-node            way (size-1)*size/2 = 780, second way 779
//	relation-node       relation 11, second relation 1
//	relation-way        relation 6, second relation 6
//	relation-relation   relation 9, second relation 10
//	relation-nwr/nw/wr/nr, down   relation 10
//	down-rel            relation 9
//	node-way            nodes size*size-4 .. size*size-1 = 1596..1599,
//	                    second nodes 1554..1557
//	node-relation       nodes size..size+2 = 40..42, second node 1600
//	way-relation        way 1, second way 2
//	relation-backwards  relation 1, second relation 2
//	up, up-rel          node 2 and way size*size/2-1 = 799
//
// A south or north above 90 is the driver's "no bounding box" marker.
//
// The id-queries with lower/upper have no QL form, as Phase 13a's difference
// cases already found, so their ids are enumerated.

// recurseQuery writes the query of one recurse case: the criterion, then the
// optional key/value clause, then the optional box, then the optional second
// criterion reading set elem2.
func recurseQuery(queryType, criterion, tags, bbox string, double bool) string {
	q := queryType + "(" + criterion + ")" + tags + bbox
	if double {
		q += "(" + criterion + ".elem2)"
	}
	return q + "; out;"
}

var queryRecurseCases = []unitCase{
	// way-node: the nodes of a way.
	{n: 51, cc: `id-query way 780; query node { recurse way-node }`,
		ql: `way(780); ` + recurseQuery("node", "w", "", "", false)},
	{n: 52, cc: `... + has-kv node_key_5=node_value_5`,
		ql: `way(780); ` + recurseQuery("node", "w", kv("node_key_5", "node_value_5"), "", false)},
	{n: 53, cc: `... + bbox s51.5 n52 w7.5 e8`,
		ql: `way(780); ` + recurseQuery("node", "w", "", box(51.5, 52.0, 7.5, 8.0), false)},
	{n: 54, cc: `... + has-kv + bbox`,
		ql: `way(780); ` + recurseQuery("node", "w", kv("node_key_5", "node_value_5"), box(51.5, 52.0, 7.5, 8.0), false)},
	{n: 55, cc: `... + a second way-node recurse from way 779`,
		ql: `way(780); way(779)->.elem2; ` + recurseQuery("node", "w", "", "", true)},

	// relation-node: the node members of a relation.
	{n: 56, cc: `id-query relation 11; query node { recurse relation-node }`,
		ql: `rel(11); ` + recurseQuery("node", "r", "", "", false)},
	{n: 57, cc: `... + has-kv node_key_5=node_value_5`,
		ql: `rel(11); ` + recurseQuery("node", "r", kv("node_key_5", "node_value_5"), "", false)},
	{n: 58, cc: `... + bbox s51.5 n52 w7.5 e8`,
		ql: `rel(11); ` + recurseQuery("node", "r", "", box(51.5, 52.0, 7.5, 8.0), false)},
	{n: 59, cc: `... + has-kv + bbox`,
		ql: `rel(11); ` + recurseQuery("node", "r", kv("node_key_5", "node_value_5"), box(51.5, 52.0, 7.5, 8.0), false)},
	{n: 60, cc: `... + a second relation-node recurse from relation 1`,
		ql: `rel(11); rel(1)->.elem2; ` + recurseQuery("node", "r", "", "", true)},

	// relation-way: the way members of a relation.
	{n: 61, cc: `id-query relation 6; query way { recurse relation-way }`,
		ql: `rel(6); ` + recurseQuery("way", "r", "", "", false)},
	{n: 62, cc: `... + has-kv way_key_2/4=way_value_1`,
		ql: `rel(6); ` + recurseQuery("way", "r", kv("way_key_2/4", "way_value_1"), "", false)},
	{n: 63, cc: `... + bbox s51 n51+2/size w7 e7.5`,
		ql: `rel(6); ` + recurseQuery("way", "r", "", box(51.0, 51.05, 7.0, 7.5), false)},
	{n: 64, cc: `... + has-kv + bbox`,
		ql: `rel(6); ` + recurseQuery("way", "r", kv("way_key_2/4", "way_value_1"), box(51.0, 51.05, 7.0, 7.5), false)},
	{n: 65, cc: `... + a second relation-way recurse from relation 6`,
		ql: `rel(6); rel(6)->.elem2; ` + recurseQuery("way", "r", "", "", true)},

	// relation-relation: the relation members of a relation.
	{n: 66, cc: `id-query relation 9; query relation { recurse relation-relation }`,
		ql: `rel(9); ` + recurseQuery("rel", "r", "", "", false)},
	{n: 67, cc: `... + has-kv relation_key_2/4=relation_value_0`,
		ql: `rel(9); ` + recurseQuery("rel", "r", kv("relation_key_2/4", "relation_value_0"), "", false)},
	{n: 68, cc: `... + bbox s51.75 n52 w7 e8`,
		ql: `rel(9); ` + recurseQuery("rel", "r", "", box(51.75, 52.0, 7.0, 8.0), false)},
	{n: 69, cc: `... + has-kv + bbox`,
		ql: `rel(9); ` + recurseQuery("rel", "r", kv("relation_key_2/4", "relation_value_0"), box(51.75, 52.0, 7.0, 8.0), false)},
	{n: 70, cc: `... + a second relation-relation recurse from relation 10`,
		ql: `rel(9); rel(10)->.elem2; ` + recurseQuery("rel", "r", "", "", true)},

	// node-way: the ways that use a node.
	{n: 71, cc: `id-query nodes 1596-1599; query way { recurse node-way }`,
		ql: `node(id:1596,1597,1598,1599); ` + recurseQuery("way", "bn", "", "", false)},
	{n: 72, cc: `... + has-kv way_key_2/4=way_value_0`,
		ql: `node(id:1596,1597,1598,1599); ` + recurseQuery("way", "bn", kv("way_key_2/4", "way_value_0"), "", false)},
	{n: 73, cc: `... + bbox s51 n51.5 w8-3/size e8`,
		ql: `node(id:1596,1597,1598,1599); ` + recurseQuery("way", "bn", "", box(51.0, 51.5, 7.925, 8.0), false)},
	{n: 74, cc: `... + has-kv + bbox`,
		ql: `node(id:1596,1597,1598,1599); ` + recurseQuery("way", "bn", kv("way_key_2/4", "way_value_0"), box(51.0, 51.5, 7.925, 8.0), false)},
	{n: 75, cc: `... + a second node-way recurse from nodes 1554-1557`,
		ql: `node(id:1596,1597,1598,1599); node(id:1554,1555,1556,1557)->.elem2; ` +
			recurseQuery("way", "bn", "", "", true)},

	// node-relation: the relations that use a node.
	{n: 76, cc: `id-query nodes 40-42; query relation { recurse node-relation }`,
		ql: `node(id:40,41,42); ` + recurseQuery("rel", "bn", "", "", false)},
	{n: 77, cc: `... + has-kv relation_key_2/4=relation_value_0`,
		ql: `node(id:40,41,42); ` + recurseQuery("rel", "bn", kv("relation_key_2/4", "relation_value_0"), "", false)},
	{n: 78, cc: `... + bbox s51 n51+1/size w8-1/size e8`,
		ql: `node(id:40,41,42); ` + recurseQuery("rel", "bn", "", box(51.0, 51.025, 7.975, 8.0), false)},
	{n: 79, cc: `... + has-kv + bbox s52-1/size n52 w8-1/size e8`,
		ql: `node(id:40,41,42); ` + recurseQuery("rel", "bn", kv("relation_key_2/4", "relation_value_0"), box(51.975, 52.0, 7.975, 8.0), false)},
	{n: 80, cc: `... + a second node-relation recurse from node 1600`,
		ql: `node(id:40,41,42); node(1600)->.elem2; ` + recurseQuery("rel", "bn", "", "", true)},

	// way-relation: the relations that use a way.
	{n: 81, cc: `id-query way 1; query relation { recurse way-relation }`,
		ql: `way(1); ` + recurseQuery("rel", "bw", "", "", false)},
	{n: 82, cc: `... + has-kv relation_key_5=relation_value_5`,
		ql: `way(1); ` + recurseQuery("rel", "bw", kv("relation_key_5", "relation_value_5"), "", false)},
	{n: 83, cc: `... + bbox s51 n51+2/size w7 e7+1/size`,
		ql: `way(1); ` + recurseQuery("rel", "bw", "", box(51.0, 51.05, 7.0, 7.025), false)},
	{n: 84, cc: `... + has-kv + bbox`,
		ql: `way(1); ` + recurseQuery("rel", "bw", kv("relation_key_5", "relation_value_5"), box(51.0, 51.05, 7.0, 7.025), false)},
	{n: 85, cc: `... + a second way-relation recurse from way 2`,
		ql: `way(1); way(2)->.elem2; ` + recurseQuery("rel", "bw", "", "", true)},

	// relation-backwards: the relations that use a relation.
	{n: 86, cc: `id-query relation 1; query relation { recurse relation-backwards }`,
		ql: `rel(1); ` + recurseQuery("rel", "br", "", "", false)},
	{n: 87, cc: `... + has-kv relation_key_2/4=relation_value_0`,
		ql: `rel(1); ` + recurseQuery("rel", "br", kv("relation_key_2/4", "relation_value_0"), "", false)},
	{n: 88, cc: `... + bbox s51 n51+1/size w7 e7+1/size`,
		ql: `rel(1); ` + recurseQuery("rel", "br", "", box(51.0, 51.025, 7.0, 7.025), false)},
	{n: 89, cc: `... + has-kv + bbox`,
		ql: `rel(1); ` + recurseQuery("rel", "br", kv("relation_key_2/4", "relation_value_0"), box(51.0, 51.025, 7.0, 7.025), false)},
	{n: 90, cc: `... + a second relation-backwards recurse from relation 2`,
		ql: `rel(1); rel(2)->.elem2; ` + recurseQuery("rel", "br", "", "", true)},

	// down, down-rel, up, up-rel: the four recursion operators, written
	// inside a criterion clause rather than as bare statements.
	{n: 106, cc: `id-query relation 10; query node { recurse down }`,
		ql: `rel(10); ` + recurseQuery("node", ">", "", "", false)},
	{n: 107, cc: `id-query relation 10; query way { recurse down }`,
		ql: `rel(10); ` + recurseQuery("way", ">", "", "", false)},
	{n: 108, cc: `id-query relation 10; query relation { recurse down }`,
		ql: `rel(10); ` + recurseQuery("rel", ">", "", "", false)},
	{n: 109, cc: `id-query relation 9; query node { recurse down-rel }`,
		ql: `rel(9); ` + recurseQuery("node", ">>", "", "", false)},
	{n: 110, cc: `id-query relation 9; query way { recurse down-rel }`,
		ql: `rel(9); ` + recurseQuery("way", ">>", "", "", false)},
	{n: 111, cc: `id-query relation 9; query relation { recurse down-rel }`,
		ql: `rel(9); ` + recurseQuery("rel", ">>", "", "", false)},
	{n: 112, cc: `union{ node 2; way 799 }; query node { recurse up }`,
		ql: `(node(2); way(799);); ` + recurseQuery("node", "<", "", "", false)},
	{n: 113, cc: `union{ node 2; way 799 }; query way { recurse up }`,
		ql: `(node(2); way(799);); ` + recurseQuery("way", "<", "", "", false)},
	{n: 114, cc: `union{ node 2; way 799 }; query relation { recurse up }`,
		ql: `(node(2); way(799);); ` + recurseQuery("rel", "<", "", "", false)},
	{n: 115, cc: `union{ node 2; way 799 }; query node { recurse up-rel }`,
		ql: `(node(2); way(799);); ` + recurseQuery("node", "<<", "", "", false)},
	{n: 116, cc: `union{ node 2; way 799 }; query way { recurse up-rel }`,
		ql: `(node(2); way(799);); ` + recurseQuery("way", "<<", "", "", false)},
	{n: 117, cc: `union{ node 2; way 799 }; query relation { recurse up-rel }`,
		ql: `(node(2); way(799);); ` + recurseQuery("rel", "<<", "", "", false)},

	// The four combined element types, each reading the members of relation 10.
	{n: 160, cc: `id-query relation 10; query nwr { recurse relation-nwr }`,
		ql: `rel(10); ` + recurseQuery("nwr", "r", "", "", false)},
	{n: 163, cc: `id-query relation 10; query nw { recurse relation-nw }`,
		ql: `rel(10); ` + recurseQuery("nw", "r", "", "", false)},
	{n: 165, cc: `id-query relation 10; query wr { recurse relation-wr }`,
		ql: `rel(10); ` + recurseQuery("wr", "r", "", "", false)},
	{n: 167, cc: `id-query relation 10; query nr { recurse relation-nr }`,
		ql: `rel(10); ` + recurseQuery("nr", "r", "", "", false)},
}

// --- perform_query_with_role_recurse --------------------------------------
//
// The same shape as the recurse cases, with a role on the recursion and no
// box: an id-query builds the input, and one query recurses out of it. The
// C++ picks both the input id and the query's element type from the recurse
// type.

var queryRoleRecurseCases = []unitCase{
	{n: 133, cc: `id-query relation 1; query node { recurse relation-node role=one }`,
		ql: `rel(1); node(r:"one"); out;`},
	{n: 134, cc: `id-query relation 7; query way { recurse relation-way role=two }`,
		ql: `rel(7); way(r:"two"); out;`},
	{n: 135, cc: `id-query relation 9; query relation { recurse relation-relation role=one }`,
		ql: `rel(9); rel(r:"one"); out;`},
	{n: 136, cc: `id-query nodes 1-4; query relation { recurse node-relation role=zero }`,
		ql: `node(id:1,2,3,4); rel(bn:"zero"); out;`},
	{n: 137, cc: `id-query way 1; query relation { recurse way-relation role=two }`,
		ql: `way(1); rel(bw:"two"); out;`},
	{n: 138, cc: `id-query relation 3; query relation { recurse relation-backwards role=one }`,
		ql: `rel(3); rel(br:"one"); out;`},
	{n: 161, cc: `id-query relation 10; query nwr { recurse relation-nwr role=two }`,
		ql: `rel(10); nwr(r:"two"); out;`},
	{n: 162, cc: `id-query relation 10; query nwr { recurse relation-nwr role=three }`,
		ql: `rel(10); nwr(r:"three"); out;`},
	{n: 164, cc: `id-query relation 10; query nw { recurse relation-nw role=two }`,
		ql: `rel(10); nw(r:"two"); out;`},
	{n: 166, cc: `id-query relation 10; query wr { recurse relation-wr role=three }`,
		ql: `rel(10); wr(r:"three"); out;`},
	{n: 168, cc: `id-query relation 10; query nr { recurse relation-nr role=one }`,
		ql: `rel(10); nr(r:"one"); out;`},
	{n: 169, cc: `id-query relation 10; query nr { recurse relation-nr role=zero }`,
		ql: `rel(10); nr(r:"zero"); out;`},
}

// --- perform_query_with_id_query and perform_query_with_two_ids_query -----
//
// One query holding an id-query for ids 1 to 10, optionally a key/value
// clause, optionally a box, and optionally a second id-query for ids 9 to 12.
// The lower/upper form has no QL spelling, so both are enumerated.

const idsOneToTen = `(id:1,2,3,4,5,6,7,8,9,10)`
const idsNineToTwelve = `(id:9,10,11,12)`

var queryIDCases = []unitCase{
	{n: 91, cc: `query node { id-query 1..10 }`, ql: `node` + idsOneToTen + `; out;`},
	{n: 92, cc: `... + has-kv node_key_5=node_value_5`,
		ql: `node` + idsOneToTen + kv("node_key_5", "node_value_5") + `; out;`},
	{n: 93, cc: `... + bbox s51 n51.5 w7 e7+5/size`,
		ql: `node` + idsOneToTen + box(51.0, 51.5, 7.0, 7.125) + `; out;`},
	{n: 94, cc: `... + has-kv + bbox`,
		ql: `node` + idsOneToTen + kv("node_key_5", "node_value_5") + box(51.0, 51.5, 7.0, 7.125) + `; out;`},
	{n: 95, cc: `... + a second id-query 9..12`,
		ql: `node` + idsOneToTen + idsNineToTwelve + `; out;`},

	{n: 96, cc: `query way { id-query 1..10 }`, ql: `way` + idsOneToTen + `; out;`},
	{n: 97, cc: `... + has-kv way_key_5=way_value_5`,
		ql: `way` + idsOneToTen + kv("way_key_5", "way_value_5") + `; out;`},
	{n: 98, cc: `... + bbox s51 n51.5 w7 e7+5/size`,
		ql: `way` + idsOneToTen + box(51.0, 51.5, 7.0, 7.125) + `; out;`},
	{n: 99, cc: `... + has-kv + bbox`,
		ql: `way` + idsOneToTen + kv("way_key_5", "way_value_5") + box(51.0, 51.5, 7.0, 7.125) + `; out;`},
	{n: 100, cc: `... + a second id-query 9..12`,
		ql: `way` + idsOneToTen + idsNineToTwelve + `; out;`},

	{n: 101, cc: `query relation { id-query 1..10 }`, ql: `rel` + idsOneToTen + `; out;`},
	{n: 102, cc: `... + has-kv relation_key_5=relation_value_5`,
		ql: `rel` + idsOneToTen + kv("relation_key_5", "relation_value_5") + `; out;`},
	{n: 103, cc: `... + bbox s51 n51.5 w7 e7+6/size`,
		ql: `rel` + idsOneToTen + box(51.0, 51.5, 7.0, 7.15) + `; out;`},
	{n: 104, cc: `... + has-kv + bbox`,
		ql: `rel` + idsOneToTen + kv("relation_key_5", "relation_value_5") + box(51.0, 51.5, 7.0, 7.15) + `; out;`},
	{n: 105, cc: `... + a second id-query 9..12`,
		ql: `rel` + idsOneToTen + idsNineToTwelve + `; out;`},

	// ref and ref_1 are both 10 with a node offset of 0, so the id-query
	// holds the single id 10 and the combined type does the rest.
	{n: 171, cc: `query nwr { id-query ref=10 ref_1=10 }`, ql: `nwr(id:10); out;`},
	{n: 172, cc: `query nw { id-query ref=10 ref_1=10 }`, ql: `nw(id:10); out;`},
	{n: 173, cc: `query wr { id-query ref=10 ref_1=10 }`, ql: `wr(id:10); out;`},
	{n: 174, cc: `query nr { id-query ref=10 ref_1=10 }`, ql: `nr(id:10); out;`},
}

// --- perform_recurse_cnt_link ---------------------------------------------
//
// way-count and way-link both ask "how many ways use this node", with
// lower=upper=2 here. The input is two ways, size*(size/2-1)+1 = 761 and
// size/2*(size-1) = 780. The bypass_get_data flag decides where the
// candidates come from: with it the query reads a set the bbox filled first,
// without it the query holds the bbox itself.

var queryCntLinkCases = []unitCase{
	{n: 175, cc: `id-query ways 761,780; query node { recurse way-count 2..2; bbox s50 n52 w6 e9 }`,
		ql: `way(id:761,780); node(way_cnt:2)` + box(50, 52, 6, 9) + `; out;`},
	{n: 176, cc: `id-query ways 761,780; bbox into nn; query node { item nn; recurse way-count 2..2 }`,
		ql: `way(id:761,780); node` + box(51.5, 51.55, 7.5, 7.55) + `->.nn; node.nn(way_cnt:2); out;`},
	{n: 177, cc: `id-query ways 761,780; query node { recurse way-link 2..2; bbox s50 n52 w6 e9 }`,
		ql: `way(id:761,780); node(way_link:2)` + box(50, 52, 6, 9) + `; out;`},
	{n: 178, cc: `id-query ways 761,780; bbox into nn; query node { item nn; recurse way-link 2..2 }`,
		ql: `way(id:761,780); node` + box(51.5, 51.55, 7.5, 7.55) + `->.nn; node.nn(way_link:2); out;`},
}

// --- perform_query_with_around --------------------------------------------
//
// Two helpers of the same name. The first (cases 26-27 and 37-44) builds an
// input set with an id-query and lets `around` read the coordinates from it;
// the second (cases 127-132) gives `around` a fixed lat/lon and no input set.
// Both pick the radius, and the first also the input id, from the pair of
// element types involved, so that the circle cuts the test pattern at a
// known place.
//
// The radii below are the C++'s own strings. It writes them with a plain
// `ostringstream <<`, which is six significant digits, and this corpus has to
// use exactly what it wrote — a radius is a threshold, and a sixth digit can
// move an element across it. With pattern_size = 40 the base value
// (120/size)/360*40e6*cos(-10/90*acos(0)) is 328269.25, and the factors are:
//
//	0.1 -> "32826.9"   0.5 -> "164135"   1.2 -> "393923"   0.9 -> "295442"
//
// The node-to-node pairs use "200.1", and the way/relation-to-way pairs "1".
// The one radius without the cosine factor, (120/size)/360*40e6*1.1, is
// "366667". The fixed coordinates of the second helper come from
// std::to_string, which is six decimal places.

var queryAroundCases = []unitCase{
	{n: 26, cc: `id-query node 3201; query node { has-k node_key_11; around radius=200.1 }`,
		ql: `node(3201); node` + kv("node_key_11", "") + `(around:200.1); out;`},
	{n: 27, cc: `id-query node 3201; query node { has-kv node_key_7=node_value_1; around radius=200.1 }`,
		ql: `node(3201); node` + kv("node_key_7", "node_value_1") + `(around:200.1); out;`},

	{n: 37, cc: `id-query node 1639; query way { around radius=32826.9 } -- ways from nodes`,
		ql: `node(1639); way(around:32826.9); out;`},
	{n: 38, cc: `id-query node 1680; query way { around radius=164135 } -- the same with a wider circle`,
		ql: `node(1680); way(around:164135); out;`},
	{n: 39, cc: `id-query node 1602; query relation { around radius=393923 } -- relations by node membership`,
		ql: `node(1602); rel(around:393923); out;`},
	{n: 40, cc: `id-query node 1661; query relation { around radius=295442 } -- relations by way membership`,
		ql: `node(1661); rel(around:295442); out;`},
	{n: 41, cc: `id-query way 819; query node { around radius=366667 }`,
		ql: `way(819); node(around:366667); out;`},
	{n: 42, cc: `id-query way 1597; query way { around radius=1 }`,
		ql: `way(1597); way(around:1); out;`},
	{n: 43, cc: `id-query relation 16; query node { around radius=366667 }`,
		ql: `rel(16); node(around:366667); out;`},
	{n: 44, cc: `id-query relation 17; query way { around radius=1 }`,
		ql: `rel(17); way(around:1); out;`},

	{n: 127, cc: `query node { has-k node_key_11; around radius=200.1 lat=47.9025 lon=-0.195 }`,
		ql: `node` + kv("node_key_11", "") + `(around:200.1,47.902500,-0.195000); out;`},
	{n: 128, cc: `query node { has-kv node_key_7=node_value_1; around radius=200.1 lat=47.9025 lon=-0.195 }`,
		ql: `node` + kv("node_key_7", "node_value_1") + `(around:200.1,47.902500,-0.195000); out;`},
	{n: 129, cc: `query way { around radius=32826.9 lat=-8.875 lon=100.5 }`,
		ql: `way(around:32826.9,-8.875000,100.500000); out;`},
	{n: 130, cc: `query way { around radius=164135 lat=-6.625 lon=103.5 }`,
		ql: `way(around:164135,-6.625000,103.500000); out;`},
	{n: 131, cc: `query relation { around radius=393923 lat=-8.875 lon=-10.5 }`,
		ql: `rel(around:393923,-8.875000,-10.500000); out;`},
	{n: 132, cc: `query relation { around radius=295442 lat=-8.875 lon=46.5 }`,
		ql: `rel(around:295442,-8.875000,46.500000); out;`},
}
