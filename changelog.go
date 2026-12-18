// Package overpassgo provides the project's embedded release history.
package overpassgo

import _ "embed"

// Changelog contains the Markdown release history from the source tree.
//
//go:embed CHANGELOG.md
var Changelog string
