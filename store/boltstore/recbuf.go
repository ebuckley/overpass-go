package boltstore

import (
	"bytes"
	"fmt"
	"sort"
)

// This file is the buffer the three index buckets are collected in: a flat
// []byte seen as fixed-size records, sorted in place.
//
// # Why a flat buffer and not a slice of slices
//
// The three index buckets are keyed by something which is not an element id,
// so their keys arrive scattered however well the source ascends. Writing
// them as they arrive splits pages and stops FillPercent from helping:
// measured over 8 million 16-byte keys, batched at one million and sorted
// within each batch, a scattered insert cost 14.5 s and 1.01 GB of file
// against 4.0 s and 0.26 GB ascending — 3.6 times the time and 3.9 times the
// file. At New Zealand's 63.3 million way_by_node keys that is about 8 GB of
// file for one index.
//
// So the keys are collected first and sorted once. The form of the buffer is
// then the whole question, because it is the biggest allocation of an
// ingest. A [][]byte of 63 million rows costs about 3 GB of slice header
// before one key byte. A []byte of fixed-size records costs exactly the size
// of the data: 63.3 M × 16 B is 0.95 GB, which is what was measured.
//
// # The growth rule
//
// append doubles, so growing a 0.5 GB buffer to 1 GB holds 1.5 GB at once
// for the copy. recBuf grows by a quarter instead, plus a chunk floor for
// the small sizes, which puts the peak of the same growth near 1.13 GB.
//
// # The sort
//
// sort.Sort over an index of records, with a Swap which exchanges the bytes
// of two records in place. It costs about 20 s for 56 million 12-byte
// records and about 28 s for 63 million 16-byte ones. A radix pass over the
// leading bytes would cut that, and is not done: the sort is under a third
// of the ingest and a radix pass is a second correctness argument.

// recBuf is a growable array of fixed-size byte records.
type recBuf struct {
	size int // the size of one record, in bytes
	buf  []byte
}

// chunk is the floor of a growth step: below this size the buffer grows by a
// chunk, above it by a quarter. 4 MB is small enough that a store of a few
// thousand elements does not reserve much, and big enough that a country
// does not grow one page at a time.
const chunk = 4 << 20

func newRecBuf(size int) *recBuf { return &recBuf{size: size} }

// add appends one record, which must be exactly size bytes.
//
// A record of another size is a programming error, and it panics. The
// alternative is silent corruption of every record after it: the buffer has
// no delimiters, so a short record moves the boundary of all its
// successors, and each one then reads as the bytes of two different keys.
// The three callers all give a fixed-size array, so this cannot happen from
// a caller which compiles against the sizes writer.go states.
func (r *recBuf) add(rec []byte) {
	if len(rec) != r.size {
		panic(fmt.Sprintf("a record of %d bytes was added to a buffer of %d-byte records", len(rec), r.size))
	}
	if len(r.buf)+len(rec) > cap(r.buf) {
		r.grow(len(rec))
	}
	r.buf = append(r.buf, rec...)
}

// grow reserves room for at least n more bytes, by a quarter of what is
// there or by one chunk, whichever is more. See the file comment.
func (r *recBuf) grow(n int) {
	want := len(r.buf) + n
	next := cap(r.buf) + cap(r.buf)/4
	if next < cap(r.buf)+chunk {
		next = cap(r.buf) + chunk
	}
	if next < want {
		next = want
	}
	grown := make([]byte, len(r.buf), next)
	copy(grown, r.buf)
	r.buf = grown
}

// len reports how many records are in the buffer.
func (r *recBuf) len() int { return len(r.buf) / r.size }

// at returns record i. The result points into the buffer, so a caller must
// not keep it across an add — every caller here hands it straight to bbolt's
// Put, which copies the key itself.
func (r *recBuf) at(i int) []byte { return r.buf[i*r.size : (i+1)*r.size] }

// sortRecords orders the records by their bytes and removes equal adjacent
// records. Each index is a set of posting keys, so a duplicate has no value
// and must not consume another ordered bbolt Put.
func (r *recBuf) sortRecords() {
	sort.Sort(byRecord{r})
	if r.len() < 2 {
		return
	}
	write := 1
	for read := 1; read < r.len(); read++ {
		if bytes.Equal(r.at(write-1), r.at(read)) {
			continue
		}
		if write != read {
			copy(r.at(write), r.at(read))
		}
		write++
	}
	r.buf = r.buf[:write*r.size]
}

// free drops the buffer, so that the memory of one index is returned before
// the next one is sorted.
func (r *recBuf) free() { r.buf = nil }

// byRecord is the sort.Interface of a recBuf. Swap exchanges the bytes of
// two records, which is what makes the sort in place and therefore free of
// any second allocation.
type byRecord struct{ r *recBuf }

func (b byRecord) Len() int { return b.r.len() }

func (b byRecord) Less(i, j int) bool {
	return bytes.Compare(b.r.at(i), b.r.at(j)) < 0
}

func (b byRecord) Swap(i, j int) {
	a, c := b.r.at(i), b.r.at(j)
	for k := range a {
		a[k], c[k] = c[k], a[k]
	}
}
