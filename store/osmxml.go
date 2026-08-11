package store

import (
	"encoding/xml"
	"io"
	"strconv"
	"time"

	"overpass-go/datatypes"
)

// LoadOSMXML reads an OSM XML file (the `<osm><node/><way/><relation/></osm>`
// interchange format) into a MemTransaction.
//
// This is a *data* loader, not a query front-end: the XML query front-end
// (`<osm-script><query>...`) remains out of scope, as PLAN.md's Phase 10
// states. What this exists for is fixture data — in particular the output of
// the C++ suite's own generate_test_file, which is what makes it possible to
// run a query here and against the C++ engine over identical input and
// compare the two documents.
//
// It reads what this rewrite's data model can hold and ignores the rest: an
// element's id, coordinates, tags, node references, members, and the
// version/timestamp/user metadata Phase 7 added. Notably ignored are `uid`
// and `changeset` (there is nowhere to put them — see output's package doc)
// and `visible`/`action` (no version history).
func LoadOSMXML(r io.Reader) (*MemTransaction, error) {
	tx := NewMemTransaction()
	dec := xml.NewDecoder(r)

	for {
		tok, err := dec.Token()
		if err == io.EOF {
			return tx, nil
		}
		if err != nil {
			return nil, err
		}

		start, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}

		switch start.Name.Local {
		case "node":
			var n xmlNode
			if err := dec.DecodeElement(&n, &start); err != nil {
				return nil, err
			}
			skel := datatypes.NodeSkeleton{ID: datatypes.ObjectID(n.ID), Lat: n.Lat, Lon: n.Lon,
				Tags: tagMap(n.Tags)}
			applyMeta(&skel.Version, &skel.Timestamp, &skel.User, n.Version, n.Timestamp, n.User)
			tx.PutNode(skel)

		case "way":
			var w xmlWay
			if err := dec.DecodeElement(&w, &start); err != nil {
				return nil, err
			}
			skel := datatypes.WaySkeleton{ID: datatypes.ObjectID(w.ID), Tags: tagMap(w.Tags)}
			for _, nd := range w.Nds {
				skel.NodeRefs = append(skel.NodeRefs, datatypes.ObjectID(nd.Ref))
			}
			applyMeta(&skel.Version, &skel.Timestamp, &skel.User, w.Version, w.Timestamp, w.User)
			tx.PutWay(skel)

		case "relation":
			var rel xmlRelation
			if err := dec.DecodeElement(&rel, &start); err != nil {
				return nil, err
			}
			skel := datatypes.RelationSkeleton{ID: datatypes.ObjectID(rel.ID), Tags: tagMap(rel.Tags)}
			for _, m := range rel.Members {
				skel.Members = append(skel.Members, datatypes.RelationMember{
					Type: m.Type, Ref: datatypes.ObjectID(m.Ref), Role: m.Role})
			}
			applyMeta(&skel.Version, &skel.Timestamp, &skel.User, rel.Version, rel.Timestamp, rel.User)
			tx.PutRelation(skel)
		}
	}
}

type xmlTag struct {
	K string `xml:"k,attr"`
	V string `xml:"v,attr"`
}

type xmlNode struct {
	ID        uint64   `xml:"id,attr"`
	Lat       float64  `xml:"lat,attr"`
	Lon       float64  `xml:"lon,attr"`
	Version   string   `xml:"version,attr"`
	Timestamp string   `xml:"timestamp,attr"`
	User      string   `xml:"user,attr"`
	Tags      []xmlTag `xml:"tag"`
}

type xmlWay struct {
	ID        uint64 `xml:"id,attr"`
	Version   string `xml:"version,attr"`
	Timestamp string `xml:"timestamp,attr"`
	User      string `xml:"user,attr"`
	Nds       []struct {
		Ref uint64 `xml:"ref,attr"`
	} `xml:"nd"`
	Tags []xmlTag `xml:"tag"`
}

type xmlRelation struct {
	ID        uint64 `xml:"id,attr"`
	Version   string `xml:"version,attr"`
	Timestamp string `xml:"timestamp,attr"`
	User      string `xml:"user,attr"`
	Members   []struct {
		Type string `xml:"type,attr"`
		Ref  uint64 `xml:"ref,attr"`
		Role string `xml:"role,attr"`
	} `xml:"member"`
	Tags []xmlTag `xml:"tag"`
}

func tagMap(tags []xmlTag) map[string]string {
	if len(tags) == 0 {
		return nil
	}
	m := make(map[string]string, len(tags))
	for _, t := range tags {
		m[t.K] = t.V
	}
	return m
}

// applyMeta fills in whichever of the three metadata fields the file
// supplies. An absent or unparseable attribute leaves its field at the zero
// value, which is this rewrite's "unset" (datatypes.NodeSkeleton.Timestamp).
func applyMeta(version *uint32, timestamp *int64, user *string, rawVersion, rawTimestamp, rawUser string) {
	if v, err := strconv.ParseUint(rawVersion, 10, 32); err == nil {
		*version = uint32(v)
	}
	if t, err := time.Parse(time.RFC3339, rawTimestamp); err == nil {
		*timestamp = t.Unix()
	}
	*user = rawUser
}

// Counts reports how many of each element type the transaction holds, so a
// fixture loader can assert it read what it expected to.
func (m *MemTransaction) Counts() (nodes, ways, relations int) {
	return len(m.nodes), len(m.ways), len(m.relations)
}
