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
//   - Output_Handler_Parser and the resulting global-output-handler wiring —
//     no output-handler subsystem exists in this rewrite (see statements/print's
//     package doc for the matching gap on the output side).
//   - global_settings.set_global_bbox — statements/query's package doc
//     already documents the missing GlobalSettings seam for a global bbox.
//
// "bbox", "output", "output-config", "date", "from", "augmented" are still
// accepted as plain string attributes (so a real query using them doesn't
// spuriously fail to parse with an "unknown attribute" error), but their
// contents are not validated beyond being present as strings, and they are
// not wired to any behavior:
//   - bbox needs the global-bbox-injection seam noted above.
//   - output/output-config need an output-handler subsystem that doesn't
//     exist anywhere in this rewrite.
//   - date/from/augmented need diff-mode infrastructure that doesn't exist —
//     the same gap changed/compare already have (Phase 7).
package osmscript

import (
	"strconv"
	"time"

	"overpass-go/resource"
	"overpass-go/statement"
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

	// bbox/output/output-config/date/from/augmented: accepted, unvalidated,
	// unwired — see package doc.

	return s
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
