// Package print ports the attribute-parsing surface of Print_Statement
// (print.cc/print.h) — the `print`/`out` statement.
//
// Deliberately not implemented: actual serialization to any output format
// (XML/JSON/CSV). There is no Output_Handler-equivalent anywhere in this
// rewrite (see statements/osmscript's package doc for the matching gap on
// the container side), so print's core real-world job — writing formatted
// element data somewhere — has no destination in this rewrite. The
// geom/bb/center geometry modifiers, the noids modifier, and the
// bbox-restriction's actual filtering effect on the output (as opposed to
// just being validated) are all part of that same missing serialization
// layer: this package accepts and validates the bbox-restriction attributes
// (s/w/n/e) below, but does not implement them actually restricting
// anything, since there is nothing to restrict output *of*.
//
// What IS implemented and real: mode="count" has a genuinely observable,
// in-memory effect worth implementing (mirrors the spec's documented quirk
// that mode=count internally forces a synthetic counting structure).
// Execute, for mode="count" only, counts the elements of the `from` set and
// records the result on the exported LastCounts field of Statement — a
// from-scratch design choice standing in for "print something" (there being
// nothing to print to), not a port of any single C++ mechanism. For every
// other mode value, Execute is a genuine no-op beyond having already
// validated its attributes at construction time.
//
// order="qt" (quadtile sort) is accepted as a valid value but behaves
// identically to order="asc" (id sort) for every observable purpose in this
// rewrite, since there is no quadtile spatial index here to sort by.
package print

import (
	"fmt"
	"strconv"

	"overpass-go/datatypes"
	"overpass-go/diagnostics"
	"overpass-go/resource"
	"overpass-go/statement"
)

func init() {
	statement.Register("print", New)
}

// Counts is the per-category element count mode="count" produces, standing
// in for the real engine's Output_Mode::COUNT-driven serialized totals —
// see the package doc for why this rewrite has no output channel to print
// them to, and instead exposes them as an in-memory field for tests (or a
// future statement) to observe.
type Counts struct {
	Nodes, Ways, Relations, Areas, Deriveds int
}

// Statement is the Go port of Print_Statement's attribute surface.
type Statement struct {
	statement.Base

	from  string
	mode  string
	limit int
	order string

	hasBbox                  bool
	south, north, west, east float64

	// LastCounts is set by Execute only when mode == "count"; see package doc.
	LastCounts Counts
}

var validModes = map[string]bool{
	"ids": true, "skel": true, "body": true, "tags": true, "meta": true, "count": true,
}

// New constructs a print statement. Bad attributes are recorded as static
// errors on gs.Errors; construction always finishes normally (§1.1).
func New(lineNumber int, attributes map[string]string, gs *statement.GlobalSettings) statement.Statement {
	full := map[string]string{
		"from":  "_",
		"mode":  "body",
		"limit": "",
		"order": "asc",
		"s":     "",
		"w":     "",
		"n":     "",
		"e":     "",
	}
	statement.EvalAttributesArray("print", full, attributes, gs.Errors)

	s := &Statement{from: full["from"]}
	s.Init(lineNumber, gs.Errors, s)

	if !validModes[full["mode"]] {
		gs.Errors.AddStaticError(`For the attribute "mode" of the element "print" the only allowed values are "ids", "skel", "body", "tags", "meta", or "count".`)
	}
	s.mode = full["mode"]

	if full["limit"] != "" {
		n, err := strconv.Atoi(full["limit"])
		if err != nil || n < 0 {
			gs.Errors.AddStaticError(`For the attribute "limit" of the element "print" the value must be a non-negative integer.`)
		} else {
			s.limit = n
		}
	}

	if full["order"] != "asc" && full["order"] != "qt" {
		gs.Errors.AddStaticError(`For the attribute "order" of the element "print" the only allowed values are "asc" or "qt".`)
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
// within [min,max]) — not imported, since bboxquery doesn't export it.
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

// Execute reads the `from` set; if mode == "count", it counts elements per
// category (summing across every index bucket of each container) and
// records the result on LastCounts. Every other mode is a real no-op — see
// package doc for why there is nothing else to do without an output
// channel.
func (s *Statement) Execute(rman *resource.Manager) {
	if s.mode != "count" {
		return
	}

	set := rman.GetSet(s.from)
	if set == nil {
		return
	}

	var c Counts
	c.Nodes = countIndexed(set.Nodes)
	c.Ways = countIndexed(set.Ways)
	c.Relations = countIndexed(set.Relations)
	c.Areas = countIndexed(set.Areas)
	c.Deriveds = countIndexed(set.Deriveds)
	s.LastCounts = c
}

func countIndexed[T any](m map[datatypes.Index][]T) int {
	n := 0
	for _, v := range m {
		n += len(v)
	}
	return n
}
