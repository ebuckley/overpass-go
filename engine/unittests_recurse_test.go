// The recurse corpus: the 36 cases of the C++ suite's recurse driver,
// src/overpass_api/statements/recurse.test.cc, translated to QL. See
// unittests_test.go for how this corpus works and what it compares.
//
// # The two things a reader must know to check a translation
//
// The driver takes the pattern size as an argument and computes its ids from
// it. Every id below is that arithmetic with pattern_size = 40, the size the
// dataset was generated with, done here so the case reads as the query it is.
// The C++ expression is quoted next to each computed id.
//
// Several cases build their input Set by hand, out of more than one id query,
// with a swap_set dance that reads as if it drops the first result but does
// not: `perform_id_query(rman, ...)` then `Set total; rman.swap_set("_", total)`
// moves the result *into* total, and the second swap puts the accumulated
// total back. Those cases are a union of ids here, which is what they amount
// to. Case 1 is the same shape with a loop, and case 5 with a nested loop.
package engine_test

import (
	"strconv"
	"strings"
	"testing"
)

const patternSize = 40

var recurseCases = []unitCase{
	{
		n:  1,
		cc: `ways 1..pattern_size/2, one id query each, unioned; recurse type="way-node"`,
		ql: `way(id:` + idRange(1, patternSize/2) + `); node(w); out;`,
	}, {
		// The two way ids are the last way of the "small ways" block and the
		// first of the "large ways" block.
		n:  2,
		cc: `ways 2*(size/2+1)*(size/2-1)+size/2+size*(size/2-1)+1 and size*(size/2-1)+1; recurse type="way-node"`,
		ql: `way(id:761,1579); node(w); out;`,
	}, {
		n:  3,
		cc: `node 1; recurse type="node-way" -- a node that no way uses`,
		ql: `node(1); way(bn); out;`,
	}, {
		n:  4,
		cc: `node size*size+size*3/2+2 = 1662; recurse type="node-way" -- a node of a long way`,
		ql: `node(1662); way(bn); out;`,
	}, {
		// The driver runs size/2 id queries of size/2 ids each and unions
		// them: the nodes of a square block, without a bbox statement.
		n:  5,
		cc: `nodes size*i+j for i in 0..size/2-1, j in 1..size/2 (400 ids); recurse type="node-way"`,
		ql: `node(id:` + nodeBlockIDs() + `); way(bn); out;`,
	}, {
		n:  6,
		cc: `relations 2 and 3; recurse type="relation-node"`,
		ql: `rel(id:2,3); node(r); out;`,
	}, {
		n:  7,
		cc: `node 2; recurse type="node-relation"`,
		ql: `node(2); rel(bn); out;`,
	}, {
		n:  8,
		cc: `relation 8; recurse type="relation-way"`,
		ql: `rel(8); way(r); out;`,
	}, {
		n:  9,
		cc: `way 1; recurse type="way-relation"`,
		ql: `way(1); rel(bw); out;`,
	}, {
		n:  10,
		cc: `relation 10; recurse type="relation-relation"`,
		ql: `rel(10); rel(r); out;`,
	}, {
		n:  11,
		cc: `relation 2; recurse type="relation-backwards"`,
		ql: `rel(2); rel(br); out;`,
	}, {
		n:  12,
		cc: `relation 1; recurse type="down"`,
		ql: `rel(1); >; out;`,
	}, {
		n:  13,
		cc: `relation 6; recurse type="down"`,
		ql: `rel(6); >; out;`,
	}, {
		n:  14,
		cc: `relation 9 (a relation that has itself in its member chain); recurse type="down-rel"`,
		ql: `rel(9); >>; out;`,
	}, {
		n:  15,
		cc: `relation 10 (members of every type); recurse type="down-rel"`,
		ql: `rel(10); >>; out;`,
	}, {
		n:  16,
		cc: `node size+2 = 42; recurse type="up"`,
		ql: `node(42); <; out;`,
	}, {
		n:  17,
		cc: `way 1; recurse type="up"`,
		ql: `way(1); <; out;`,
	}, {
		n:  18,
		cc: `node 2; recurse type="up-rel"`,
		ql: `node(2); <<; out;`,
	}, {
		n:  19,
		cc: `way 2; recurse type="up-rel"`,
		ql: `way(2); <<; out;`,
	}, {
		n:  20,
		cc: `relation 1; recurse type="up-rel"`,
		ql: `rel(1); <<; out;`,
	}, {
		n:  21,
		cc: `way 1; recurse type="down"`,
		ql: `way(1); >; out;`,
	}, {
		n:  22,
		cc: `way 1; recurse type="down-rel"`,
		ql: `way(1); >>; out;`,
	}, {
		n:  23,
		cc: `relation 1; recurse type="relation-node" role="one"`,
		ql: `rel(1); node(r:"one"); out;`,
	}, {
		n:  24,
		cc: `nodes 1 and 4; recurse type="node-relation" role="zero"`,
		ql: `node(id:1,4); rel(bn:"zero"); out;`,
	}, {
		n:  25,
		cc: `relation 7; recurse type="relation-way" role="two"`,
		ql: `rel(7); way(r:"two"); out;`,
	}, {
		n:  26,
		cc: `way 1; recurse type="way-relation" role="two"`,
		ql: `way(1); rel(bw:"two"); out;`,
	}, {
		n:  27,
		cc: `relation 9; recurse type="relation-relation" role="one"`,
		ql: `rel(9); rel(r:"one"); out;`,
	}, {
		n:  28,
		cc: `relations 1 and 3; recurse type="relation-backwards" role="one"`,
		ql: `rel(id:1,3); rel(br:"one"); out;`,
	}, {
		// way_cnt keeps the nodes that between lower and upper of the input's
		// ways use. 381 is size/2*(size/2-1)+1, the first way of the second
		// block.
		n:  29,
		cc: `ways 1, 2, 3, 381; recurse type="way-count" lower="1" upper="4"`,
		ql: `way(id:1,2,3,381); node(way_cnt:1-4); out;`,
	}, {
		n:  30,
		cc: `ways 1, 2, 3, 381; recurse type="way-count" lower="2" upper="2"`,
		ql: `way(id:1,2,3,381); node(way_cnt:2-2); out;`,
	}, {
		n:  31,
		cc: `ways 1, 2, 3, 381; recurse type="way-count" lower="4" upper="4"`,
		ql: `way(id:1,2,3,381); node(way_cnt:4-4); out;`,
	}, {
		// way_link counts the ways that touch a node, an end of a way
		// counting once and an inner position counting twice.
		n:  32,
		cc: `ways 1, 2, 3, 381; recurse type="way-link" lower="1" upper="4"`,
		ql: `way(id:1,2,3,381); node(way_link:1-4); out;`,
	}, {
		n:  33,
		cc: `ways 1, 2, 3, 381; recurse type="way-link" lower="2" upper="2"`,
		ql: `way(id:1,2,3,381); node(way_link:2-2); out;`,
	}, {
		// 761/762 are size*(size/2-1)+1 and +2, 780/781 are
		// size/2*(size-1) and +1: two pairs of long ways.
		n:  34,
		cc: `ways 761, 762, 780, 781; recurse type="way-link" lower="1" upper="1"`,
		ql: `way(id:761,762,780,781); node(way_link:1-1); out;`,
	}, {
		n:  35,
		cc: `ways 761, 762, 780, 781; recurse type="way-link" lower="2" upper="2"`,
		ql: `way(id:761,762,780,781); node(way_link:2-2); out;`,
	}, {
		n:  36,
		cc: `ways 761, 762, 780, 781; recurse type="way-link" lower="3" upper="65536"`,
		ql: `way(id:761,762,780,781); node(way_link:3-65536); out;`,
	},
}

func TestRecurseUnitCases(t *testing.T) {
	runUnitCases(t, "recurse", recurseCases)
}

// idRange writes the ids from lo to hi as a QL id list.
func idRange(lo, hi int) string {
	ids := make([]string, 0, hi-lo+1)
	for i := lo; i <= hi; i++ {
		ids = append(ids, strconv.Itoa(i))
	}
	return strings.Join(ids, ",")
}

// nodeBlockIDs writes case 5's 400 node ids: the square block that the
// driver's nested loop collects, `size*i + j` for i below size/2 and j from 1
// to size/2.
func nodeBlockIDs() string {
	var ids []string
	for i := 0; i < patternSize/2; i++ {
		for j := 1; j <= patternSize/2; j++ {
			ids = append(ids, strconv.Itoa(patternSize*i+j))
		}
	}
	return strings.Join(ids, ",")
}
