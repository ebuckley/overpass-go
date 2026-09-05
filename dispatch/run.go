// Package dispatch is the root driver contract (§1.2, §1.8.3): it does
// nothing but call Execute over the top-level statements, and it is the only
// place a hard runtime error (a panicked diagnostics value) is recovered.
package dispatch

import (
	"fmt"

	"github.com/ebuckley/overpass-go/diagnostics"
	"github.com/ebuckley/overpass-go/resource"
	"github.com/ebuckley/overpass-go/statement"
)

// RunTopLevel executes every top-level statement in order. Static errors
// must already have been checked by the caller (via ErrorOutput.HasStaticError)
// before calling this — per §1.1/§1.8.1, Execute is never called on any
// statement if a static error was recorded anywhere in the tree.
//
// A hard error (ResourceError/FileError/ContextError/ExitError/CancellationError) raised via
// panic anywhere in the call stack is recovered exactly once here and turned
// into a returned error, matching the C++ engine's try/catch in
// dispatch/web_query.cc and dispatch/osm3s_query.cc. Any other panic is not
// a recognized hard-error type and is left to propagate.
func RunTopLevel(statements []statement.Statement, rman *resource.Manager) (err error) {
	defer func() {
		r := recover()
		if r == nil {
			return
		}
		switch e := r.(type) {
		case diagnostics.ResourceError:
			// web_query.cc:171-180 adds its own runtime framing. Keep the
			// resource text unchanged for that caller.
			err = fmt.Errorf("%s", e.Message)
		case diagnostics.FileError:
			err = fmt.Errorf("File error: %s", e.Error())
		case diagnostics.ContextError:
			err = fmt.Errorf("Context error: %s", e.Message)
		case diagnostics.ExitError:
			err = fmt.Errorf("exit requested with code %d", e.Code)
		case diagnostics.CancellationError:
			err = e
		default:
			panic(r)
		}
	}()

	for _, s := range statements {
		s.Execute(rman)
	}
	return nil
}
