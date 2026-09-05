// Package synth makes a country-sized element source with no download and
// no network: it fills a store.Sink with elements which match the measured
// shape of a real OSM extract.
//
// It exists so that the cost of a country-sized store can be measured. The
// New Zealand extract from Geofabrik is 402 MB and 60,684,387 elements, it
// changes every week, and downloading it in a test is neither reproducible
// nor polite. A generator reaches the same scale from a seed.
//
// # The shape it copies
//
// The proportions are the measured ones of the 2026-08-27 New Zealand
// build, counted over all 7,588 data blocks and not sampled:
//
//	nodes          55,977,205
//	ways            4,657,659
//	relations          49,523
//	total          60,684,387
//
// 7.5 % of nodes carry tags, 3.4 tags each. A way has 13.6 node references
// and 3.2 tags. Country() is that scale; Scaled() is the same mix at any
// other size, and Country() is written as a call of Scaled(), so that the
// 200,000-node baseline and the country come out of one piece of code and
// not out of two which can drift.
//
// # The locality caveat, which decides how a number is read
//
// A synthetic store has uniform-random ids and coordinates. Real OSM data
// does not: elements which are near each other were usually made at the same
// time, so they have nearby ids, and the ways of one region name nodes which
// are also near each other in id order. Every read path in store/boltstore
// is a B+tree, and a B+tree rewards exactly that locality.
//
// So a measurement over this generator is *pessimistic*. A good number here
// is a lower bound on the real thing, and a bad number here is not
// automatically a real failure. Whoever quotes a number from this package
// must quote this paragraph with it.
//
// # What it holds
//
// One element. The generator is a loop over a store.Sink, and it keeps no
// list of what it made: a node's coordinates and a way's node references
// both come from the seeded generator, not from a table of what went before.
// That is the whole point of it — a generator which held its own output
// would have the fault of MemTransaction, which is what the streaming writer
// exists to avoid.
package synth

import (
	"math/rand"
	"strconv"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/store"
)

// The measured counts of the New Zealand extract. Country is these three.
const (
	NZNodes     = 55_977_205
	NZWays      = 4_657_659
	NZRelations = 49_523
)

// The measured mix of the extract. See the package doc comment.
//
// Every share below is a count out of 1000, and every "low/high" pair is a
// measured average spread over the two whole numbers around it: a share of
// 400 between 3 and 4 gives an average of 3.4. The share is a named constant
// beside its pair, and never a literal inside randomTags, because one
// literal shared by two averages is how the way mix was wrong before.
const (
	// taggedNodeShare is the fraction of nodes which carry tags: 7.5 %.
	taggedNodeShare = 75

	// A tagged node carries 3.4 tags.
	tagsPerNodeLow       = 3
	tagsPerNodeHigh      = 4
	tagsPerNodeHighShare = 400

	// A way has 13.6 node references and 3.2 tags.
	refsPerWayLow       = 13
	refsPerWayHigh      = 14
	refsPerWayHighShare = 600
	tagsPerWayLow       = 3
	tagsPerWayHigh      = 4
	tagsPerWayHighShare = 200

	// membersPerRelation and the relation tag mix are this rewrite's own
	// choice and not measured figures: the extract's relation membership
	// was not counted, and 49,523 relations are 0.08 % of the elements, so
	// the numbers change nothing which is measured.
	//
	// membersPerRelation is not free of consequence, though. It is what
	// sizes the rel_by_member index, and boltstore.Writer's documented
	// memory ceiling quotes "about 0.5 M relation members" for the country,
	// which is this constant times NZRelations. Whoever changes it moves
	// that ceiling, and must say so there.
	membersPerRelation = 10

	tagsPerRelationLow       = 1
	tagsPerRelationHigh      = 2
	tagsPerRelationHighShare = 400
)

// Source is one generator: a mix of elements and a seed.
//
// Two Sources with the same fields make the same elements, so that two runs
// of a measurement read the same store.
type Source struct {
	Nodes     int
	Ways      int
	Relations int
	Seed      int64
}

// Country is the Source of the size of New Zealand.
//
// It is Scaled at the country's own node count, and not a second literal:
// the proportion Scaled divides by is the country's, so scaling the country
// gives the country back exactly. One piece of code makes both sizes.
func Country(seed int64) Source { return Scaled(NZNodes, seed) }

// Scaled is the Source of the same mix at nodes nodes. It is what makes the
// 200,000-node baseline and the country come out of one piece of code.
//
// The way and relation counts are the country's, in proportion, so that a
// small store has the same shape as a big one and a measurement at the two
// sizes compares like with like.
func Scaled(nodes int, seed int64) Source {
	if nodes < 1 {
		nodes = 1
	}
	ways := int(int64(nodes) * NZWays / NZNodes)
	rels := int(int64(nodes) * NZRelations / NZNodes)
	if ways < 1 {
		ways = 1
	}
	if rels < 1 {
		rels = 1
	}
	return Source{Nodes: nodes, Ways: ways, Relations: rels, Seed: seed}
}

// Total is how many elements Fill writes.
func (s Source) Total() int { return s.Nodes + s.Ways + s.Relations }

// Fill writes the whole source into sink, one element at a time, in
// ascending id order within each type. It holds one element.
//
// Ids are 1 to Nodes, 1 to Ways and 1 to Relations, each in its own type's
// space, which is what an OSM file gives too.
func (s Source) Fill(sink store.Sink) {
	rng := rand.New(rand.NewSource(s.Seed))

	for i := 1; i <= s.Nodes; i++ {
		n := datatypes.NodeSkeleton{
			ID: datatypes.ObjectID(i),
			// Uniform over the world, which is the pessimistic choice
			// the package doc comment explains.
			Lat:       rng.Float64()*180 - 90,
			Lon:       rng.Float64()*360 - 180,
			Version:   1,
			Timestamp: 1_700_000_000 + int64(i%1_000_000),
		}
		if rng.Intn(1000) < taggedNodeShare {
			n.Tags = randomTags(rng, tagsPerNodeLow, tagsPerNodeHigh, tagsPerNodeHighShare)
		}
		sink.PutNode(n)
	}

	for i := 1; i <= s.Ways; i++ {
		count := refsPerWayLow
		if rng.Intn(1000) < refsPerWayHighShare {
			count = refsPerWayHigh
		}
		refs := make([]datatypes.ObjectID, 0, count)
		for k := 0; k < count; k++ {
			refs = append(refs, datatypes.ObjectID(rng.Intn(s.Nodes)+1))
		}
		sink.PutWay(datatypes.WaySkeleton{
			ID:        datatypes.ObjectID(i),
			NodeRefs:  refs,
			Tags:      randomTags(rng, tagsPerWayLow, tagsPerWayHigh, tagsPerWayHighShare),
			Version:   1,
			Timestamp: 1_700_000_000 + int64(i%1_000_000),
		})
	}

	for i := 1; i <= s.Relations; i++ {
		members := make([]datatypes.RelationMember, 0, membersPerRelation)
		for k := 0; k < membersPerRelation; k++ {
			switch k % 3 {
			case 0:
				members = append(members, datatypes.RelationMember{
					Type: "node", Ref: datatypes.ObjectID(rng.Intn(s.Nodes) + 1), Role: "via"})
			case 1:
				members = append(members, datatypes.RelationMember{
					Type: "way", Ref: datatypes.ObjectID(rng.Intn(s.Ways) + 1), Role: "outer"})
			default:
				members = append(members, datatypes.RelationMember{
					Type: "relation", Ref: datatypes.ObjectID(rng.Intn(s.Relations) + 1), Role: ""})
			}
		}
		sink.PutRelation(datatypes.RelationSkeleton{
			ID:        datatypes.ObjectID(i),
			Members:   members,
			Tags:      randomTags(rng, tagsPerRelationLow, tagsPerRelationHigh, tagsPerRelationHighShare),
			Version:   1,
			Timestamp: 1_700_000_000 + int64(i%1_000_000),
		})
	}
}

// tagKeys and tagValues are a small vocabulary, so that a generated store
// answers a tag query with a useful number of elements instead of none. The
// keys are the ones an Overpass query usually asks for.
var (
	tagKeys   = []string{"name", "amenity", "highway", "building", "surface", "operator"}
	tagValues = []string{"cafe", "residential", "yes", "asphalt", "Wellington", "school"}
)

// randomTags makes low or high tags, taking high with probability
// highShare out of 1000, so that the average over many elements is the
// measured fraction.
//
// The share is the caller's, because the three kinds of element do not
// share one: a node averages 3.4 tags and a way 3.2, which are the same
// pair of whole numbers and two different probabilities.
func randomTags(rng *rand.Rand, low, high, highShare int) map[string]string {
	count := low
	if high > low && rng.Intn(1000) < highShare {
		count = high
	}
	tags := make(map[string]string, count)
	for k := 0; k < count; k++ {
		key := tagKeys[rng.Intn(len(tagKeys))]
		if _, taken := tags[key]; taken {
			// A repeated key would give fewer tags than asked for, so
			// it is made distinct rather than dropped.
			key += strconv.Itoa(k)
		}
		tags[key] = tagValues[rng.Intn(len(tagValues))]
	}
	return tags
}
