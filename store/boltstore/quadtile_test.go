package boltstore

import (
	"bytes"
	"encoding/binary"
	"path/filepath"
	"slices"
	"testing"

	"go.etcd.io/bbolt"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/geo"
	"github.com/ebuckley/overpass-go/geometry"
	"github.com/ebuckley/overpass-go/quadtile"
	"github.com/ebuckley/overpass-go/store"
)

func TestQuadtileBucketStoresNodeRecordAndPrimaryKeepsNode(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nodes.db")
	node := datatypes.NodeSkeleton{
		ID: 7, Version: 3, Lat: 52.5, Lon: 13.4, Timestamp: 42,
		User: "mapper", Tags: map[string]string{"amenity": "cafe"},
	}
	src := store.NewMemTransaction()
	src.PutNode(node)
	if err := Create(path, src, ""); err != nil {
		t.Fatal(err)
	}

	raw, err := bbolt.Open(path, 0o644, &bbolt.Options{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := raw.View(func(tx *bbolt.Tx) error {
		primary := tx.Bucket(bucketNodes).Get(idKey(nil, node.ID))
		posting := tx.Bucket(bucketNodesByQuadtile).Get(quadtileKey(nil,
			uint32(quadtile.NodeIndexAt(node.Lat, node.Lon)), node.ID))
		if len(posting) == 0 {
			t.Fatal("the quadtile posting has no encoded node")
		}
		if !bytes.Equal(posting, primary) {
			t.Fatal("the quadtile and ID-keyed buckets store different node records")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}

	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	tx, err := db.Read()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Close()
	if got, ok := tx.NodeByID(node.ID); !ok || got.ID != node.ID || got.Tags["amenity"] != "cafe" {
		t.Fatalf("NodeByID returned %+v, ok=%v", got, ok)
	}
	if got := slices.Collect(tx.Nodes(store.All())); len(got) != 1 || got[0].ID != node.ID {
		t.Fatalf("full node scan returned %+v", got)
	}
}

func TestPostingCursorCarriesRangeBoundaryAndExhaustion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "postings.db")
	db, err := bbolt.Open(path, 0o644, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Update(func(tx *bbolt.Tx) error {
		bucket, err := tx.CreateBucket(bucketNodesByQuadtile)
		if err != nil {
			return err
		}
		for _, posting := range []struct {
			index uint32
			id    datatypes.ObjectID
		}{{1, 30}, {2, 20}, {5, 10}} {
			value := encodeNode(nil, datatypes.NodeSkeleton{ID: posting.id})
			if err := bucket.Put(quadtileKey(nil, posting.index, posting.id), value); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.View(func(tx *bbolt.Tx) error {
		records, ok := collectPostingRecords(tx.Bucket(bucketNodesByQuadtile), []quadtile.NodeRange{
			{Start: 1, End: 2},
			{Start: 2, End: 3},
			{Start: 5, End: 6},
			{Start: 10, End: 11},
		}, 100)
		if !ok {
			t.Fatal("posting collection unexpectedly used the fallback")
		}
		ids := recordIDs(records)
		if want := []datatypes.ObjectID{10, 20, 30}; !slices.Equal(ids, want) {
			t.Fatalf("posting IDs %v, want %v", ids, want)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestQuadtilePostingsSelectAscendingUniqueCandidates(t *testing.T) {
	tx := worldStore(t, 20_000)
	records, ok := tx.nodeRecordsInBbox(*store.WithinBbox(10, 10, 12, 12).Bbox)
	if !ok {
		t.Fatal("a selective box must use complete quadtile postings")
	}
	ids := recordIDs(records)
	if !slices.IsSorted(ids) || len(ids) != len(slices.Compact(slices.Clone(ids))) {
		t.Errorf("posting IDs must be ascending and unique: %v", ids)
	}
	for n := range tx.Nodes(store.All()) {
		if n.Lat >= 10 && n.Lat <= 12 && n.Lon >= 10 && n.Lon <= 12 && !slices.Contains(ids, n.ID) {
			t.Errorf("node %d in the box is missing from postings", n.ID)
		}
	}
}

func TestQuadtileSelectionAndSafeFallbackMatchFullScan(t *testing.T) {
	tx := worldStore(t, 20_000)
	for _, tc := range []struct {
		name      string
		box       geometry.Bbox
		wantIndex bool
	}{
		{"selective", geometry.Bbox{South: -88.5, West: 10, North: -88.4, East: 12}, true},
		{"boundary", geometry.Bbox{South: -89, West: -179, North: -88.99, East: -178.99}, true},
		{"broad", geometry.Bbox{South: -90, West: -180, North: 90, East: 180}, false},
		{"antimeridian", geometry.Bbox{South: -1, West: 179, North: 1, East: -179}, false},
		{"polar", geometry.Bbox{South: 89, West: -1, North: 90, East: 1}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, usedIndex := tx.nodeRecordsInBbox(tc.box)
			if usedIndex != tc.wantIndex {
				t.Fatalf("used index=%v, want %v", usedIndex, tc.wantIndex)
			}
			selection := store.Selection{Bbox: &tc.box}
			indexedOrFallback := slices.Collect(tx.Nodes(selection))
			quad := tx.quadNodes
			tx.quadNodes = nil
			full := slices.Collect(tx.Nodes(selection))
			tx.quadNodes = quad
			if got, want := matchingNodeIDs(indexedOrFallback, tc.box), matchingNodeIDs(full, tc.box); !slices.Equal(got, want) {
				t.Fatalf("selected exact IDs %v differ from full-scan exact IDs %v", got, want)
			}
		})
	}
}

func recordIDs(records []nodeRecord) []datatypes.ObjectID {
	ids := make([]datatypes.ObjectID, len(records))
	for i, record := range records {
		ids[i] = record.id
	}
	return ids
}

func matchingNodeIDs(nodes []datatypes.NodeSkeleton, box geometry.Bbox) []datatypes.ObjectID {
	var ids []datatypes.ObjectID
	for _, node := range nodes {
		if geo.BboxMatches(node.Lat, node.Lon, box.South, box.North, box.West, box.East) {
			ids = append(ids, node.ID)
		}
	}
	return ids
}

func TestQuadtileCompletionMarkerCases(t *testing.T) {
	t.Run("empty complete", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "empty.db")
		if err := Create(path, store.NewMemTransaction(), ""); err != nil {
			t.Fatalf("Create: %v", err)
		}
		db, err := Open(path)
		if err != nil {
			t.Fatalf("Open empty complete store: %v", err)
		}
		defer db.Close()
		tx, err := db.Read()
		if err != nil {
			t.Fatalf("Read empty complete store: %v", err)
		}
		defer tx.Close()
		records, ok := tx.nodeRecordsInBbox(*store.WithinBbox(-1, -1, 1, 1).Bbox)
		if !ok || len(records) != 0 {
			t.Fatalf("empty complete index returned records=%v, ok=%v", records, ok)
		}
	})

	for _, tc := range []struct {
		name       string
		marker     []byte
		withBucket bool
		withCount  bool
		wantErr    bool
	}{
		{"absent incomplete", nil, false, false, false},
		{"interrupted write", nil, true, false, false},
		{"malformed marker", []byte{2}, true, true, true},
		{"marker without bucket", []byte{1}, false, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "marker.db")
			writePartialStore(t, path, tc.marker, tc.withBucket, tc.withCount)
			db, err := Open(path)
			if tc.wantErr {
				if err == nil {
					db.Close()
					t.Fatal("Open accepted malformed completion metadata")
				}
				return
			}
			if err != nil {
				t.Fatalf("Open incomplete store: %v", err)
			}
			defer db.Close()
			tx, err := db.Read()
			if err != nil {
				t.Fatalf("Read: %v", err)
			}
			defer tx.Close()
			if _, ok := tx.nodeRecordsInBbox(*store.WithinBbox(-1, -1, 1, 1).Bbox); ok {
				t.Fatal("an incomplete index must use a full scan")
			}
		})
	}
}

func writePartialStore(t *testing.T, path string, marker []byte, withBucket, withCount bool) {
	t.Helper()
	db, err := bbolt.Open(path, 0o644, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Update(func(tx *bbolt.Tx) error {
		for _, name := range [][]byte{bucketNodes, bucketWays, bucketRelations, bucketMeta} {
			if _, err := tx.CreateBucket(name); err != nil {
				return err
			}
		}
		if withBucket {
			if _, err := tx.CreateBucket(bucketNodesByQuadtile); err != nil {
				return err
			}
		}
		meta := tx.Bucket(bucketMeta)
		if err := meta.Put(metaVersion, []byte{formatVersion}); err != nil {
			return err
		}
		if withCount {
			var count [8]byte
			binary.BigEndian.PutUint64(count[:], 1)
			if err := meta.Put(metaNodeCount, count[:]); err != nil {
				return err
			}
		}
		if marker != nil {
			return meta.Put(metaNodeIndexComplete, marker)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
