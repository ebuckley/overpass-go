package output

import (
	"bytes"
	"testing"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/geometry"
)

type checkpointPanic struct{}

func nodeRefs(n int) []datatypes.ObjectID {
	refs := make([]datatypes.ObjectID, n)
	for i := range refs {
		refs[i] = datatypes.ObjectID(i + 1)
	}
	return refs
}

func assertBoundedSerializationCheck(t *testing.T, install func(func()), print func()) {
	t.Helper()
	checks := 0
	install(func() {
		checks++
		if checks == 3 {
			panic(checkpointPanic{})
		}
	})
	defer func() {
		if _, ok := recover().(checkpointPanic); !ok {
			t.Fatal("serialization did not stop at a bounded checkpoint")
		}
		if checks != 3 {
			t.Fatalf("health checks = %d, want 3", checks)
		}
	}()
	print()
}

func TestXMLChecksLongElementSerializationEvery256Items(t *testing.T) {
	h := NewXML(&bytes.Buffer{})
	way := datatypes.WaySkeleton{ID: 1, NodeRefs: nodeRefs(1024)}
	assertBoundedSerializationCheck(t, h.SetCheckpoint, func() {
		h.PrintWay(way, geometry.Null(), nil, ModeNDs)
	})
}

func TestJSONChecksLongElementSerializationEvery256Items(t *testing.T) {
	h := NewJSON(&bytes.Buffer{}, "")
	way := datatypes.WaySkeleton{ID: 1, NodeRefs: nodeRefs(1024)}
	assertBoundedSerializationCheck(t, h.SetCheckpoint, func() {
		h.PrintWay(way, geometry.Null(), nil, ModeNDs)
	})
}
