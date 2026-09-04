package boltstore

import (
	"encoding/binary"
	"path/filepath"
	"slices"
	"testing"

	"go.etcd.io/bbolt"

	"overpass-go/datatypes"
	"overpass-go/geo"
	"overpass-go/geometry"
	"overpass-go/store"
)

func TestQuadtilePostingsSelectAscendingUniqueCandidates(t *testing.T) {
	tx := worldStore(t, 20_000)
	ids, ok := tx.nodesInBbox(*store.WithinBbox(10, 10, 12, 12).Bbox)
	if !ok {
		t.Fatal("a selective box must use complete quadtile postings")
	}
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
			_, usedIndex := tx.nodesInBbox(tc.box)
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
		ids, ok := tx.nodesInBbox(*store.WithinBbox(-1, -1, 1, 1).Bbox)
		if !ok || len(ids) != 0 {
			t.Fatalf("empty complete index returned ids=%v, ok=%v", ids, ok)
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
			if _, ok := tx.nodesInBbox(*store.WithinBbox(-1, -1, 1, 1).Bbox); ok {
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
