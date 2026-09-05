// Package print ports Print_Statement (print.cc/print.h) — the `print`/`out`
// statement.
//
// Since the output package landed, this is a real serializer rather than the
// attribute-validating no-op it used to be: Execute walks the `from` set in
// the requested order and writes every element through the output.Handler
// installed on resource.Manager. With no handler installed (the default for
// every unit test that predates the output layer) it still does its work but
// writes nothing, and mode="count" still records LastCounts either way.
//
// # What is ported
//
// The mode → Output_Mode bitmask mapping, the geometry attribute's own three
// extra bits (print.cc:115-122), order=id's "collect across every
// index bucket, then sort by id" rule (collect_items_by_id, print.cc:441-459),
// the container order nodes → ways → relations → areas → deriveds, the
// limit's shared-counter semantics across all of those containers (which
// mode="count"'s single element goes through too), mode="count"'s synthetic
// Derived_Structure carrying the totals as tags (make_count_tags,
// print.cc:757-774), and the closing rman.health_check(*this)
// (print.cc:906) that an absent input set skips (print.cc:805).
//
// # Divergences, each forced by a subsystem this rewrite does not have
//
//   - order="quadtile" is accepted and behaves as order="id". Quadtile order is
//     the order of the tile index, and there is no tile index here — every
//     statement writes results under datatypes.UnindexedBucket, so a
//     bucket-ordered walk and an id-ordered walk see the same one bucket.
//     This is the same gap PLAN.md has recorded since Phase 1, now visible
//     in output rather than only in a Set.
//   - mode="count" counts areas unconditionally. The C++ gates the "areas"
//     tag and the areas term of "total" on having an area transaction
//     (print.cc:757-774); there is no area database in this rewrite, but
//     areas do live in ordinary Sets (Phase 6), so the useful reading of
//     that gate is "yes". Deriveds are *not* counted, which is not an
//     oversight but the C++ behavior preserved — make_count_tags never
//     looks at them.
//   - The FLUSH_SIZE chunking (print.cc's NODE_FLUSH_SIZE and friends) is
//     absent. It exists to bound how many elements' tags and metadata are
//     prefetched from the database at once; tags travel with the skeleton
//     here (PLAN.md Phase 3), so there is nothing to prefetch and the chunk
//     loop would change no output.
//
// # The geometry side
//
// The C++ builds one Way_Bbox_Geometry_Store and one Relation_Geometry_Store
// for the whole input set before it prints anything, and only when one of the
// GEOMETRY/BOUNDS/CENTER bits is set (Extra_Data, print.cc:214-247). This
// asks package geometry for one element's geometry at a time, for the same
// three bits and with the same s/w/n/e restriction; see that package for why
// geometry is never stored on a skeleton, and for the cost difference an
// absent tile index makes here.
//
// The s/w/n/e attributes are therefore no longer inert. They are not an
// output filter in either engine: they clip a way's *geometry*, so that a way
// which leaves the box keeps only the positions the box can see.
package print

import (
	"fmt"
	"sort"
	"strconv"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/diagnostics"
	"github.com/ebuckley/overpass-go/geometry"
	"github.com/ebuckley/overpass-go/geomstore"
	"github.com/ebuckley/overpass-go/output"
	"github.com/ebuckley/overpass-go/resource"
	"github.com/ebuckley/overpass-go/statement"
)

func init() {
	statement.Register("print", New)
}

// Counts is the per-category element count mode="count" produces. It
// predates the output layer, and is kept because it is what this rewrite's
// unit tests assert on: it is the same data `out count` now serializes, in a
// form a test can read without parsing XML. Deriveds is reported here even
// though make_count_tags does not count them — see the package doc.
type Counts struct {
	Nodes, Ways, Relations, Areas, Deriveds int
}

// Statement is the Go port of Print_Statement.
type Statement struct {
	statement.Base

	from     string
	mode     string
	geometry string
	noIDs    bool
	limit    int
	hasLimit bool
	order    string

	hasBbox                  bool
	south, north, west, east float64

	// LastCounts is set by Execute only when mode == "count"; see Counts.
	LastCounts Counts
}

var validModes = map[string]bool{
	"ids_only": true, "skeleton": true, "body": true, "tags": true, "meta": true, "count": true,
}

// outputModes maps the mode attribute onto Output_Mode bitmasks, exactly as
// print.cc:73-96 does. The values are the statement's own spellings
// ("ids_only", "skeleton"), which is what an XML query writes; ql/script.go's
// parseOutput translates its modifier words into them ("out ids" ->
// mode="ids_only"), the same translation map_ql_parser.cc:742-755 does. Until
// Phase 17 this rewrite kept the QL spellings here instead, which nothing
// could tell apart while QL was the only front-end.
var outputModes = map[string]output.Mode{
	"ids_only": output.ModeID,
	"skeleton": output.ModeID | output.ModeCoords | output.ModeNDs | output.ModeMembers,
	"tags":     output.ModeID | output.ModeTags,
	"body": output.ModeID | output.ModeCoords | output.ModeNDs | output.ModeMembers |
		output.ModeTags,
	"meta": output.ModeID | output.ModeCoords | output.ModeNDs | output.ModeMembers |
		output.ModeTags | output.ModeVersion | output.ModeMeta,
	"count": output.ModeID | output.ModeCount,
}

// geometryModes maps the `geometry` attribute onto the extra bits it adds
// (print.cc:115-122). "full" — what `out geom` spells — sets GEOMETRY *and*
// BOUNDS, which is why a way printed with it carries a <bounds> element as
// well as its per-nd coordinates.
var geometryModes = map[string]output.Mode{
	"skeleton": 0,
	"full":     output.ModeGeometry | output.ModeBounds,
	"bounds":   output.ModeBounds,
	"center":   output.ModeCenter,
}

// New constructs a print statement. Bad attributes are recorded as static
// errors on gs.Errors; construction always finishes normally (§1.1).
func New(lineNumber int, attributes map[string]string, gs *statement.GlobalSettings) statement.Statement {
	full := map[string]string{
		"from":     "_",
		"ids":      "yes",
		"mode":     "body",
		"geometry": "skeleton",
		"limit":    "",
		"order":    "id",
		"s":        "",
		"w":        "",
		"n":        "",
		"e":        "",
	}
	statement.EvalAttributesArray("print", full, attributes, gs.Errors)

	s := &Statement{from: full["from"]}
	s.Init(lineNumber, gs.Errors, s)

	// The message is print.cc:94-96 verbatim, the double space before
	// "count" and the trailing "or "meta"" included.
	if !validModes[full["mode"]] {
		gs.Errors.AddStaticError(`For the attribute "mode" of the element "print" the only allowed values are "ids_only", "skeleton", "body", "tags",  "count", or "meta".`)
	}
	s.mode = full["mode"]

	// The message is print.cc:126-127 verbatim, the serial comma before
	// "or" included.
	if _, ok := geometryModes[full["geometry"]]; !ok {
		gs.Errors.AddStaticError(`For the attribute "geometry" of the element "print" the only allowed values are "skeleton", "full", "bounds", or "center".`)
	}
	s.geometry = full["geometry"]

	// ids="no" clears the ID bit rather than selecting a mode of its own
	// (print.cc:127-136), which is why `out ids skel;` and `out skel noids;`
	// are different things.
	switch full["ids"] {
	case "yes":
	case "no":
		s.noIDs = true
	default:
		gs.Errors.AddStaticError(`For the attribute "ids" of the element "print" the only allowed values are "yes" or "no".`)
	}

	if full["limit"] != "" {
		n, err := strconv.Atoi(full["limit"])
		if err != nil || n < 0 {
			gs.Errors.AddStaticError(`For the attribute "limit" of the element "print" the value must be a non-negative integer.`)
		} else {
			s.limit, s.hasLimit = n, true
		}
	}

	if full["order"] != "id" && full["order"] != "quadtile" {
		gs.Errors.AddStaticError(`For the attribute "order" of the element "print" the only allowed values are "id" or "quadtile".`)
	}
	s.order = full["order"]

	sStr, wStr, nStr, eStr := full["s"], full["w"], full["n"], full["e"]
	if sStr != "" || wStr != "" || nStr != "" || eStr != "" {
		south, southOK := parseRange("s", sStr, -90, 90, gs.Errors)
		west, westOK := parseRange("w", wStr, -180, 180, gs.Errors)
		north, northOK := parseRange("n", nStr, -90, 90, gs.Errors)
		east, eastOK := parseRange("e", eStr, -180, 180, gs.Errors)
		s.south, s.west, s.north, s.east = south, west, north, east
		s.hasBbox = southOK && westOK && northOK && eastOK
	}

	return s
}

// parseRange copies statements/bboxquery's parseRange validation shape
// (empty is a static "must be set" error, otherwise must parse as a float
// within [min,max]) — not imported, because bboxquery does not export it.
func parseRange(attrName, value string, min, max float64, errs *diagnostics.ErrorOutput) (float64, bool) {
	if value == "" {
		errs.AddStaticError(fmt.Sprintf("print: attribute %q must be set together with the other of s/w/n/e.", attrName))
		return 0, false
	}
	v, err := strconv.ParseFloat(value, 64)
	if err != nil || v < min || v > max {
		errs.AddStaticError(fmt.Sprintf("print: attribute %q must be a number in [%v,%v].", attrName, min, max))
		return 0, false
	}
	return v, true
}

func (s *Statement) Name() string       { return "print" }
func (s *Statement) ResultName() string { return "" }

// Execute ports Print_Statement::execute's non-diff path (print.cc:777-908).
func (s *Statement) Execute(rman *resource.Manager) {
	set := rman.GetSet(s.from)

	if s.mode == "count" {
		// The C++ counts an absent input set as an empty one rather than
		// bailing (print.cc:800), so a count is always printed.
		counted := set
		if counted == nil {
			counted = datatypes.NewSet()
		}
		counts := Counts{
			Nodes:     countIndexed(counted.Nodes),
			Ways:      countIndexed(counted.Ways),
			Relations: countIndexed(counted.Relations),
			Areas:     countIndexed(counted.Areas),
			Deriveds:  countIndexed(counted.Deriveds),
		}
		// LastCounts is a legacy test accessor. A prepared query can run more
		// than once, so its execution keeps this mutable detail off the parsed
		// statement tree.
		if rman.RecordsStatementState() {
			s.LastCounts = counts
		}
		s.printCount(rman, counts)
	} else {
		if set == nil {
			// print.cc:805 returns here, before the health_check that ends
			// execute(). An absent input set thus costs no quota, and this
			// early return keeps that.
			return
		}
		s.printSet(rman, set)
	}

	// print.cc:906 ends execute() with rman.health_check(*this). `out` is
	// usually the last statement of a query, and its loop over a large set
	// can be long, so this is where the C++ tests the quota one more time.
	rman.HealthCheck(0, 0)
}

// outputMode is the Output_Mode bitmask this statement's attributes add up
// to: the mode value's own mask, less the ID bit when ids="no".
func (s *Statement) outputMode() output.Mode {
	mode := outputModes[s.mode] | geometryModes[s.geometry]
	if s.noIDs {
		mode &^= output.ModeID
	}
	return mode
}

// geometryDetail reads back off the mode which geometry the builders should
// make, in the order Geometry_From_Quad_Coords::make_way_geom tests the bits
// (geometry_from_quad_coords.cc:56-58): GEOMETRY wins over BOUNDS, which wins
// over CENTER.
func geometryDetail(mode output.Mode) geomstore.Detail {
	switch {
	case mode.Has(output.ModeGeometry):
		return geomstore.DetailFull
	case mode.Has(output.ModeBounds):
		return geomstore.DetailBounds
	case mode.Has(output.ModeCenter):
		return geomstore.DetailCenter
	}
	return geomstore.DetailNone
}

// clipBbox is the s/w/n/e restriction as the geometry builders want it, or
// nil when the query gave none. The C++ passes four doubles that default to
// south=1, north=0 — a box whose north is south of its south, which every
// matches_bbox reads as "off" (print.cc:55).
func (s *Statement) clipBbox() *geometry.Bbox {
	if !s.hasBbox {
		return nil
	}
	return &geometry.Bbox{South: s.south, West: s.west, North: s.north, East: s.east}
}

// printCount emits mode="count"'s synthetic element: one Derived_Structure
// of type "count" and id 0, whose tags are the totals, printed with TAGS
// forced into the mode (print.cc:796-806).
//
// The C++ puts that element into count_set.deriveds and then prints it
// through the same limited container walk as every other element, so `limit`
// applies to it too and `out count 0;` prints nothing. overLimit here is what
// keeps that. LastCounts is recorded before this point either way — it is
// this rewrite's own accessor, and no C++ behavior depends on it.
func (s *Statement) printCount(rman *resource.Manager, c Counts) {
	h := rman.OutputHandler()
	if h == nil {
		return
	}
	count := 0
	if s.overLimit(&count) {
		return
	}
	mode := s.outputMode() | output.ModeTags
	rman.HealthCheck(0, 0)
	h.PrintDerived("count", 0, geometry.Null(), []output.Tag{
		{K: "nodes", V: strconv.Itoa(c.Nodes)},
		{K: "ways", V: strconv.Itoa(c.Ways)},
		{K: "relations", V: strconv.Itoa(c.Relations)},
		{K: "areas", V: strconv.Itoa(c.Areas)},
		{K: "total", V: strconv.Itoa(c.Nodes + c.Ways + c.Relations + c.Areas)},
	}, mode)
}

// printSet walks the five containers in the C++'s order, sharing one element
// counter across all of them so that `limit` caps the whole output rather
// than each container separately (print.cc:821-843, where every by-id call
// takes element_count by reference).
func (s *Statement) printSet(rman *resource.Manager, set *datatypes.Set) {
	h := rman.OutputHandler()
	if h == nil {
		return
	}
	mode := s.outputMode()
	detail, clip, txn := geometryDetail(mode), s.clipBbox(), rman.Transaction()
	count := 0

	for _, n := range byID(rman, set.Nodes, func(n datatypes.NodeSkeleton) datatypes.ObjectID { return n.ID }) {
		if s.overLimit(&count) {
			return
		}
		rman.HealthCheck(0, 0)
		h.PrintNode(n, output.SortedTags(n.Tags), mode)
	}
	for _, w := range byID(rman, set.Ways, func(w datatypes.WaySkeleton) datatypes.ObjectID { return w.ID }) {
		if s.overLimit(&count) {
			return
		}
		rman.HealthCheck(0, 0)
		h.PrintWay(w, geomstore.ForWay(w, txn, clip, detail), output.SortedTags(w.Tags), mode)
	}
	for _, r := range byID(rman, set.Relations, func(r datatypes.RelationSkeleton) datatypes.ObjectID { return r.ID }) {
		if s.overLimit(&count) {
			return
		}
		rman.HealthCheck(0, 0)
		h.PrintRelation(r, geomstore.ForRelation(r, txn, clip, detail), output.SortedTags(r.Tags), mode)
	}
	// print.cc routes areas through the same Derived_Skeleton printer under
	// the fixed type name "area" (print.cc:318-323).
	for _, a := range byID(rman, set.Areas, func(a datatypes.Area) datatypes.ObjectID { return a.ID }) {
		if s.overLimit(&count) {
			return
		}
		rman.HealthCheck(0, 0)
		h.PrintDerived("area", a.ID, geometry.Null(), output.SortedTags(a.Tags), mode)
	}
	for _, d := range byID(rman, set.Deriveds, func(d datatypes.Derived) datatypes.ObjectID { return d.ID }) {
		if s.overLimit(&count) {
			return
		}
		rman.HealthCheck(0, 0)
		h.PrintDerived(d.Type, d.ID, d.Geom, output.OrderedTags(d.Tags), mode)
	}
}

// overLimit ports the `if (++element_count > limit) return;` guard every
// printing loop in print.cc opens with. An absent limit attribute means
// unlimited (the C++ default is uint32's maximum), which is why an explicit
// limit of 0 has to stay distinguishable from no limit at all.
func (s *Statement) overLimit(count *int) bool {
	*count++
	return s.hasLimit && *count > s.limit
}

// byID flattens an Index-keyed container into one id-sorted slice, porting
// collect_items_by_id (print.cc:441-459). Sorting by id alone is what makes
// the output order independent of how elements were distributed across index
// buckets — which matters here even though every bucket is currently
// datatypes.UnindexedBucket, because Go map iteration order is random and
// the C++'s std::map order is not.
func byID[T any](rman *resource.Manager, m map[datatypes.Index][]T, id func(T) datatypes.ObjectID) []T {
	var all []T
	var steps uint64
	for _, elems := range m {
		for _, elem := range elems {
			rman.HealthCheckEvery(steps)
			steps++
			all = append(all, elem)
		}
	}
	sort.SliceStable(all, func(i, j int) bool {
		rman.HealthCheckEvery(steps)
		steps++
		return id(all[i]) < id(all[j])
	})
	return all
}

func countIndexed[T any](m map[datatypes.Index][]T) int {
	n := 0
	for _, v := range m {
		n += len(v)
	}
	return n
}
