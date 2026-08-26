package statement

import "fmt"

// Maker constructs one concrete statement, mirroring
// Generic_Statement_Maker<T>::create_statement — a thin wrapper around
// `new T(line_number, attributes, global_settings)`. It must never fail
// loudly; bad attributes are recorded on gs.Errors instead (§1.1, §1.3).
type Maker func(lineNumber int, attributes map[string]string, gs *GlobalSettings) Statement

// makerByName is the "one factory map per concept, keyed by name/token,
// populated by self-registering statics" pattern (§1.3). Go's init()
// ordering across packages need not be deterministic here because lookup is
// purely by string key — the same guarantee the C++ static-initialization
// order relies on.
var makerByName = map[string]Maker{}

// Register adds a maker under name, called from each statement package's
// init(). Registering the same name twice is a programmer error (not a
// query error), so it panics at init time rather than recording a static
// error.
func Register(name string, maker Maker) {
	if _, exists := makerByName[name]; exists {
		panic(fmt.Sprintf("statement: duplicate registration for %q", name))
	}
	makerByName[name] = maker
}

// Create looks up name and constructs the statement. An unknown tag is a
// static error, not a thrown exception (§1.3) — it returns nil and records
// the error on gs.Errors.
//
// The message is Statement::Factory::create_statement's own
// (statement.cc:139-144), line number and all. Until the XML front-end
// (Phase 17) no caller could reach it with a name a user wrote — package ql
// only ever creates names it chose itself — so it was worded loosely here.
func Create(name string, lineNumber int, attributes map[string]string, gs *GlobalSettings) Statement {
	maker, ok := makerByName[name]
	if !ok {
		gs.Errors.AddStaticError(fmt.Sprintf("Unknown tag %q in line %d.", name, lineNumber))
		return nil
	}
	return maker(lineNumber, attributes, gs)
}
