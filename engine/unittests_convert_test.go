// The convert corpus: 13 of the 15 cases of the C++ suite's convert.test.cc.
// See unittests_test.go for how this corpus works and what it compares.
//
// Most cases first build the same input by hand (prepare_value_test,
// convert.test.cc:36-64): a union of one node, one way and one relation that
// share an id, a second node, and one made derived element. The convert then
// rewrites each of those five into a derived element. The made element takes
// derived id 1, so the converted ones are 2 to 6 — which is why those expected
// files start at 2.
//
// Phase 13b translated 3 cases and Phase 16b 2 more: every one whose type name
// Overpass QL can spell. Phase 17 added 8, because the XML front-end can spell
// the rest — "just-copy", "count-from-default", "is-tag" and "lat-lon" are
// attribute values there, and are not QL identifiers (a hyphen ends one;
// map_ql_input.cc:391-396). The 5 earlier cases are left in QL, since a
// translation that already agrees with the C++ gains nothing from being
// rewritten.
//
// # keytype="generic" has no child evaluator here
//
// Every C++ generic set-prop carries an Evaluator_Generic child, and each of
// these cases writes `<set-prop keytype="generic"/>` with none. This rewrite's
// generic mode is a from-scratch design that copies the source element's tags
// itself (see statements/setprop's package doc), so the child would have
// nothing to do. What the C++ evaluator adds is the ability to compute the
// *value* of each copied key — which is what make's own generic-key cases
// need, and why those four are the only cases of either driver this rewrite
// cannot answer (see unittests_make_test.go).
//
// # The two cases that are not here
//
// Case 15 uses the per-member evaluators (per_member, per_vertex, pos, role,
// mtype, ref). They need the member-position context evaluator.EvalContext
// deliberately omits, and no amount of front-end reaches them; see the
// evaluator package doc.
//
// Case 13 is translated and left out, and the reason is not the evaluators.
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

// prepareXML is the same prepare_value_test written in XML. Its `into` rule is
// the driver's own and is not make.test.cc's: the attribute is written unless
// the set is the default one.
func prepareXML(from string, ref1, ref2 int, derivedNum string) string {
	parts := []string{idQuery("node", ref1), idQuery("way", ref1), idQuery("relation", ref1)}
	if ref1 != ref2 {
		parts = append(parts, idQuery("node", ref2))
	}
	if derivedNum != "" {
		parts = append(parts, mk("derivee", prop("number", fixed(derivedNum))))
	}

	into := ""
	if from != "_" {
		into = attr("into", from)
	}
	return el("union", into, parts...)
}

// convertStmt is Convert_Statement with a type, an optional source set and an
// optional target set.
func convertStmt(typ, from, into string, children ...string) string {
	return el("convert", attrList(attr("type", typ), fromAttr(from, true), intoAttr(into)), children...)
}

// justCopyTest is just_copy_test (convert.test.cc:83-99): one generic set-prop
// and nothing else, which copies every tag of every source element.
func justCopyTest(typ, from string, ref1, ref2 int, derivedNum string) string {
	return prepareXML(from, ref1, ref2, derivedNum) +
		convertStmt(typ, from, "", genericProp("", ev("eval-generic"))) + out
}

// convertCountTest is count_test (convert.test.cc:149-256): twelve counts of
// one source element at a time — three that count the *set* and nine that
// count the element's own tags and members.
func convertCountTest(typ string, ref int) string {
	prepare := el("union", "", idQuery("node", ref), idQuery("way", ref), idQuery("relation", ref))

	setCount := func(what string) string {
		return el("eval-set-count", attr("type", what))
	}
	propCount := func(attrs ...string) string {
		return el("eval-prop-count", attrList(attrs...))
	}

	return prepare + convertStmt(typ, "", "",
		prop("nodes", setCount("nodes")),
		prop("ways", setCount("ways")),
		prop("relations", setCount("relations")),
		prop("tags", propCount(attr("type", "tags"))),
		prop("members", propCount(attr("type", "members"))),
		prop("distinct_members", propCount(attr("type", "distinct_members"))),
		prop("by_role", propCount(attr("type", "by_role"), attr("role", "one"))),
		prop("distinct_by_role", propCount(attr("type", "distinct_by_role"), attr("role", "one"))),
		prop("members_with_type", propCount(attr("type", "members"), attr("members_type", "nodes"))),
		prop("distinct_members_with_type",
			propCount(attr("type", "distinct_members"), attr("members_type", "nodes"))),
		prop("by_role_with_type",
			propCount(attr("type", "by_role"), attr("role", "one"), attr("members_type", "nodes"))),
		prop("distinct_by_role_with_type",
			propCount(attr("type", "distinct_by_role"), attr("role", "one"), attr("members_type", "nodes"))),
	) + out
}

// isTagTest is is_tag_test (convert.test.cc:259-286): is_tag() for four keys,
// each of which exists on exactly one of the five source elements.
func isTagTest(typ string) string {
	isTag := func(key string) string { return el("eval-is-tag", attr("k", key)) }
	return prepareXML("_", 7, 14, "1000") +
		convertStmt(typ, "", "",
			prop("node_key", isTag("node_key")),
			prop("way_key", isTag("way_key")),
			prop("relation_key", isTag("relation_key")),
			prop("number", isTag("number")),
		) + out
}

// latLonTest is lat_lon_test (convert.test.cc:289-330): lat() and lon() of
// every source element, then the same again over a made element that carries
// an explicit point. The make writes into the default set, so the second
// convert sees that one element and nothing else — and it takes derived id 7,
// which is why the second answer is id 8.
func latLonTest(typ string) string {
	latLon := func() string {
		return convertStmt(typ, "", "",
			prop("lat", ev("eval-lat")),
			prop("lon", ev("eval-lon")),
		) + out
	}
	return prepareXML("_", 7, 14, "1000") + latLon() +
		mk("derivee", geomProp(ev("eval-point", fixed("-15.0"), fixed("5.55")))) +
		latLon()
}

// perMemberTest is per_member_test (convert.test.cc:337-407): four tags, each
// one per_member or per_vertex aggregation over the source element's members.
//
// The three concatenations are left-nested "+" chains in the driver, which is
// what the parentheses below spell out: `pos() + ":" + ref()` is
// `(pos() + ":") + ref()`, and the "full" one nests four deep.
func perMemberTest(typ string) string {
	plus := func(children ...string) string { return ev("eval-plus", children...) }
	perMember := func(child string) string { return ev("eval-per-member", child) }

	posRef := plus(plus(ev("eval-pos"), fixed(":")), ev("eval-ref"))

	return prepareXML("_", 10, 10, "1000") +
		convertStmt(typ, "", "",
			prop("ref", perMember(ev("eval-ref"))),
			prop("refpos", perMember(posRef)),
			prop("full", perMember(plus(
				plus(plus(plus(ev("eval-membertype"), fixed(",")), ev("eval-ref")), fixed(",")),
				ev("eval-role")))),
			prop("vertexrefpos", ev("eval-per-vertex", posRef)),
		) + out
}

var convertCases = []unitCase{
	{
		n:   1,
		cc:  `prepare(7, 14, 1000); convert just-copy { set-prop keytype=generic }; print`,
		xml: justCopyTest("just-copy", "_", 7, 14, "1000"),
	}, {
		// ref 0 finds nothing and no made element is added either, so the
		// convert has no source element and the document is empty.
		n:   2,
		cc:  `prepare(0, 0, ""); convert just-copy { set-prop keytype=generic }; print`,
		xml: justCopyTest("just-copy", "_", 0, 0, ""),
	}, {
		n:   3,
		cc:  `prepare(7, 14, 1000) into some_set; convert just-copy from=some_set; print`,
		xml: justCopyTest("just-copy", "some_set", 7, 14, "1000"),
	}, {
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
		// The counts are of one element at a time, which is what tells this
		// case apart from make's: three of the twelve count the whole set and
		// answer the same for every element, and the other nine count that
		// element's own tags and members.
		n:   7,
		cc:  `count_test(type=count-from-default, from=_, ref=1)`,
		xml: convertCountTest("count-from-default", 1),
	}, {
		n:   8,
		cc:  `is_tag_test(type=is-tag)`,
		xml: isTagTest("is-tag"),
	}, {
		n:   9,
		cc:  `count_test(type=count-from-default, from=_, ref=2)`,
		xml: convertCountTest("count-from-default", 2),
	}, {
		// Relation 10 is the one with roles on its members, so this is the
		// case where by_role and distinct_by_role are not 0.
		n:   10,
		cc:  `count_test(type=count-from-default, from=_, ref=10)`,
		xml: convertCountTest("count-from-default", 10),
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
	}, {
		// The center of every element, and of the made point: lat() and lon()
		// read the geometry's center, so a way answers with the middle of its
		// bounding box and the tagless made element with NaN.
		n:   14,
		cc:  `lat_lon_test(type=lat-lon)`,
		xml: latLonTest("lat-lon"),
	}, {
		// The per-member evaluators over one node, one way, one relation and
		// one made element. The node and the made element have no members and
		// answer "" four times; the way answers once per node reference, with
		// mtype() "node" and role() "" for each; and relation 10, whose
		// members carry roles, is the one that exercises all three at once.
		// Every vertexrefpos is "" — per_vertex needs more than two node
		// references and way 10 has exactly two.
		n:   15,
		cc:  `per_member_test(type=per-member)`,
		xml: perMemberTest("per-member"),
	},
}

func TestConvertUnitCases(t *testing.T) {
	runUnitCases(t, "convert", convertCases)
}
