// Package osmscript ports Osm_Script_Statement (osm_script.cc/osm_script.h):
// the root container statement every top-level query is wrapped in. Its one
// genuinely load-bearing job in this rewrite is installing the query's
// resource budget (timeout/element-limit) onto the shared resource.Manager
// via resource.Manager.SetLimits (see that method's doc comment for why the
// seam exists) before running its substatements in order.
//
// Deliberately not ported (see PLAN.md Phase 8 for the reasoning):
//   - the diff-mode paths of execute() (comparison_timestamp/desired_timestamp,
//     start_diff/switch_diff_rhs) — nothing in this rewrite reads diff mode,
//     the same gap Phase 7 already documented for changed/compare.
//   - global-output-handler wiring — format lookup now records the selected
//     output.Format in GlobalSettings, while engine constructs the handler.
//
// "output", "output-config", "date", "from", and "augmented" are still
// accepted as plain string attributes (so a real query using them doesn't
// spuriously fail to parse with an "unknown attribute" error), but their
// contents are not validated beyond being present as strings, and they are
// not wired to any behavior:
//   - output/output-config need an output-handler subsystem that doesn't
//     exist anywhere in this rewrite.
//   - date/from/augmented need diff-mode infrastructure that doesn't exist —
//     the same gap changed/compare already have (Phase 7).
package osmscript

import (
	"strconv"
	"strings"
	"time"

	"github.com/ebuckley/overpass-go/output"
	"github.com/ebuckley/overpass-go/resource"
	"github.com/ebuckley/overpass-go/statement"
)

func init() {
	statement.Register("osm-script", New)
}

// Statement is the Go port of Osm_Script_Statement.
type Statement struct {
	statement.Base

	timeout      time.Duration
	elementLimit uint64

	substatements []statement.Statement
}

// New constructs an osm-script statement. Bad attributes are recorded as
// static errors on gs.Errors; construction always finishes normally (§1.1).
func New(lineNumber int, attributes map[string]string, gs *statement.GlobalSettings) statement.Statement {
	full := map[string]string{
		"bbox":          "",
		"timeout":       "180",
		"element-limit": "536870912",
		"output":        "",
		"output-config": "",
		"date":          "",
		"from":          "",
		"augmented":     "",
	}
	statement.EvalAttributesArray("osm-script", full, attributes, gs.Errors)

	s := &Statement{}
	s.Init(lineNumber, gs.Errors, s)

	timeout := evalNumberWithSuffix(full["timeout"])
	if timeout <= 0 {
		gs.Errors.AddStaticError(`For the attribute "timeout" of the element "osm-script" the only allowed values are positive integers optionally with suffix "ki", "Mi", or "Gi".`)
	}
	s.timeout = time.Duration(timeout) * time.Second

	elementLimit := evalNumberWithSuffix(full["element-limit"])
	if elementLimit <= 0 {
		gs.Errors.AddStaticError(`For the attribute "element-limit" of the element "osm-script" the only allowed values are positive integers optionally with suffix "ki", "Mi", or "Gi".`)
	}
	s.elementLimit = uint64(elementLimit)

	if full["bbox"] != "" {
		parseGlobalBBox(full["bbox"], gs)
	}

	// XML root format selection ports osm_script.cc:67-113. An absent
	// attribute selects XML; a present empty attribute is an unavailable
	// format and is a static error.
	if name, present := attributes["output"]; present {
		format, ok := output.Lookup(name)
		if !ok {
			gs.Errors.AddStaticError("Unknown output format: " + name)
		} else {
			gs.OutputFormat = format
		}
	}

	// output-config/date/from/augmented remain accepted but unwired.
	return s
}

// parseGlobalBBox ports Osm_Script_Statement's bbox parsing and validation
// (osm_script.cc:117-182). It keeps the C++ repeated comma-count error and
// atof reading rules. A south value greater than north produces an invalid
// bbox without a static error, as Bbox_Double::valid later decides.
func parseGlobalBBox(value string, gs *statement.GlobalSettings) {
	parts := [4]string{}
	from := 0
	for i := 0; i < 3; i++ {
		pos := strings.IndexByte(value[from:], ',')
		if pos < 0 {
			gs.Errors.AddStaticError("A bounding box needs four comma-separated values.")
			continue
		}
		pos += from
		parts[i] = value[from:pos]
		from = pos + 1
	}
	parts[3] = value[from:]

	south, _ := statement.Atof(parts[0])
	west, _ := statement.Atof(parts[1])
	north, _ := statement.Atof(parts[2])
	east, _ := statement.Atof(parts[3])

	latValid := south >= -90 && south <= 90 && north >= -90 && north <= 90
	if !latValid {
		gs.Errors.AddStaticError("Latitudes in bounding boxes must be between -90.0 and 90.0.")
	}
	lonValid := west >= -180 && west <= 180 && east >= -180 && east <= 180
	if !lonValid {
		gs.Errors.AddStaticError("Longitudes in bounding boxes must be between -180.0 and 180.0.")
	}
	if latValid && lonValid {
		gs.GlobalBBox = &statement.Bbox{South: south, West: west, North: north, East: east}
	}
}

// evalNumberWithSuffix ports eval_number_with_suffix (osm_script.cc:33-57):
// parse a leading base-0 integer (accepting 0x/0 prefixes, matching C's
// strtoll with base 0), then interpret whatever's left as a multiplier
// suffix. Returns 0 on a leading-integer parse failure or an unrecognized
// suffix, matching the C++ function's fallthrough `return 0;`.
func evalNumberWithSuffix(arg string) int64 {
	n, ok, consumed := parseLeadingInt(arg)
	if !ok {
		return 0
	}
	if consumed >= len(arg) {
		return n
	}
	switch arg[consumed:] {
	case "ki", " ki":
		return n << 10
	case "Mi", " Mi":
		return n << 20
	case "Gi", " Gi":
		return n << 30
	case "k", " k":
		return n * 1000
	case "M", " M":
		return n * 1000000
	case "G", " G":
		return n * 1000000000
	default:
		return 0
	}
}

// parseLeadingInt finds the longest prefix of s that parses as a base-0
// (strconv-auto-detected, matching strtoll's base=0 0x/0 prefix handling)
// int64, mirroring strtoll's greedy-prefix-then-stop consumption. Returns
// the parsed value, whether any non-empty prefix parsed, and how many bytes
// were consumed.
func parseLeadingInt(s string) (int64, bool, int) {
	for i := len(s); i > 0; i-- {
		if v, err := strconv.ParseInt(s[:i], 0, 64); err == nil {
			return v, true, i
		}
	}
	return 0, false, 0
}

func (s *Statement) Name() string       { return "osm-script" }
func (s *Statement) ResultName() string { return "" }

// AddStatement mirrors osm_script.cc:220-231: a "newer" child is always a
// static error (only "query" may contain it) and is not appended; everything
// else is appended unconditionally.
func (s *Statement) AddStatement(child statement.Statement, text string) {
	if child.Name() == "newer" {
		s.Errors.AddStaticError(`"newer" can appear only inside "query" statements.`)
		return
	}
	s.substatements = append(s.substatements, child)
}

// Execute mirrors osm_script.cc:234-256's non-diff-mode path: install the
// parsed timeout/element-limit onto rman, run every substatement in order,
// then a final HealthCheck.
func (s *Statement) Execute(rman *resource.Manager) {
	rman.SetLimits(resource.Limits{Timeout: s.timeout, ElementLimit: s.elementLimit})

	for _, child := range s.substatements {
		child.Execute(rman)
	}

	rman.HealthCheck(0, 0)
}
