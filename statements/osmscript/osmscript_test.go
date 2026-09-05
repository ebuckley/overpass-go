package osmscript

import (
	"testing"
	"time"

	"github.com/ebuckley/overpass-go/diagnostics"
	"github.com/ebuckley/overpass-go/resource"
	"github.com/ebuckley/overpass-go/statement"
)

func newGS() *statement.GlobalSettings {
	return &statement.GlobalSettings{Errors: diagnostics.NewErrorOutput()}
}

// fakeChild appends its own name to a shared order slice each time Execute
// runs, so tests can assert substatements ran in the order they were added.
type fakeChild struct {
	statement.Base
	label string
	order *[]string
}

func (f *fakeChild) Name() string       { return "fake-child" }
func (f *fakeChild) ResultName() string { return "_" }
func (f *fakeChild) Execute(rman *resource.Manager) {
	*f.order = append(*f.order, f.label)
}

func newFakeChild(gs *statement.GlobalSettings, label string, order *[]string) *fakeChild {
	f := &fakeChild{label: label, order: order}
	f.Init(1, gs.Errors, f)
	return f
}

// fakeNewer stands in for a real "newer" statement — only its Name() is
// consulted by osm-script's AddStatement before rejection.
type fakeNewer struct {
	statement.Base
}

func (f *fakeNewer) Name() string                   { return "newer" }
func (f *fakeNewer) ResultName() string             { return "_" }
func (f *fakeNewer) Execute(rman *resource.Manager) {}

func TestDefaultTimeoutAndElementLimit(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{}, gs).(*Statement)
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}
	if s.timeout != 180*time.Second {
		t.Fatalf("expected default timeout 180s, got %v", s.timeout)
	}
	if s.elementLimit != 536870912 {
		t.Fatalf("expected default element-limit 536870912, got %v", s.elementLimit)
	}
}

func TestSetLimitsAppliesTighterElementLimit(t *testing.T) {
	gs := newGS()
	// Deliberately much tighter than the manager's original limits below.
	s := New(1, map[string]string{"element-limit": "1", "timeout": "3600"}, gs)
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}

	rman := resource.NewManager(resource.Limits{Timeout: time.Hour, ElementLimit: 1000000}, gs.Errors, nil)
	s.Execute(rman)

	// Under the original, generous manager limits this would not panic;
	// under the tighter limit osm-script installed via SetLimits, it must.
	func() {
		defer func() {
			if r := recover(); r == nil {
				t.Fatalf("expected HealthCheck to panic under the tighter element-limit osm-script installed")
			}
		}()
		rman.HealthCheck(0, 5)
	}()
}

func TestEvalNumberWithSuffix(t *testing.T) {
	cases := []struct {
		in   string
		want int64
	}{
		{"512", 512},
		{"2ki", 2 << 10},
		{"3 Mi", 3 << 20},
		{"1Gi", 1 << 30},
		{"5k", 5000},
		{"2 M", 2000000},
		{"1G", 1000000000},
		{"", 0},
		{"not-a-number", 0},
		{"7bogus", 0},
	}
	for _, c := range cases {
		if got := evalNumberWithSuffix(c.in); got != c.want {
			t.Errorf("evalNumberWithSuffix(%q) = %d, want %d", c.in, got, c.want)
		}
	}
}

func TestTimeoutStaticErrors(t *testing.T) {
	wantMsg := `For the attribute "timeout" of the element "osm-script" the only allowed values are positive integers optionally with suffix "ki", "Mi", or "Gi".`
	for _, v := range []string{"0", "-5", "not-a-number"} {
		gs := newGS()
		New(1, map[string]string{"timeout": v}, gs)
		if !gs.Errors.HasStaticError() {
			t.Fatalf("timeout=%q: expected a static error", v)
		}
		found := false
		for _, msg := range gs.Errors.StaticErrors() {
			if msg == wantMsg {
				found = true
			}
		}
		if !found {
			t.Fatalf("timeout=%q: expected message %q, got %v", v, wantMsg, gs.Errors.StaticErrors())
		}
	}
}

func TestElementLimitStaticErrors(t *testing.T) {
	wantMsg := `For the attribute "element-limit" of the element "osm-script" the only allowed values are positive integers optionally with suffix "ki", "Mi", or "Gi".`
	for _, v := range []string{"0", "-5", "not-a-number"} {
		gs := newGS()
		New(1, map[string]string{"element-limit": v}, gs)
		if !gs.Errors.HasStaticError() {
			t.Fatalf("element-limit=%q: expected a static error", v)
		}
		found := false
		for _, msg := range gs.Errors.StaticErrors() {
			if msg == wantMsg {
				found = true
			}
		}
		if !found {
			t.Fatalf("element-limit=%q: expected message %q, got %v", v, wantMsg, gs.Errors.StaticErrors())
		}
	}
}

func TestNewerChildIsStaticallyRejected(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{}, gs).(*Statement)

	n := &fakeNewer{}
	n.Init(1, gs.Errors, n)
	s.AddStatement(n, "")

	if !gs.Errors.HasStaticError() {
		t.Fatalf("expected a static error for a \"newer\" child")
	}
	if len(s.substatements) != 0 {
		t.Fatalf("expected the \"newer\" child not to be appended, got %d substatements", len(s.substatements))
	}
	found := false
	for _, msg := range gs.Errors.StaticErrors() {
		if msg == `"newer" can appear only inside "query" statements.` {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected the newer-rejection message, got %v", gs.Errors.StaticErrors())
	}
}

func TestSubstatementsExecuteInOrder(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{}, gs).(*Statement)

	var order []string
	a := newFakeChild(gs, "a", &order)
	b := newFakeChild(gs, "b", &order)
	s.AddStatement(a, "")
	s.AddStatement(b, "")
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	s.Execute(rman)

	if len(order) != 2 || order[0] != "a" || order[1] != "b" {
		t.Fatalf("expected substatements to execute in order [a b], got %v", order)
	}
}

func TestGlobalBboxAndDeferredAttributesAreAccepted(t *testing.T) {
	gs := newGS()
	attrs := map[string]string{
		"bbox":          "10,10,20,20",
		"output":        "json",
		"output-config": "",
		"date":          "2020-01-01T00:00:00Z",
		"from":          "2019-01-01T00:00:00Z",
		"augmented":     "deletions",
	}
	s := New(1, attrs, gs)
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors constructing with attributes set: %v", gs.Errors.StaticErrors())
	}
	if gs.GlobalBBox == nil || *gs.GlobalBBox != (statement.Bbox{South: 10, West: 10, North: 20, East: 20}) {
		t.Fatalf("global bbox was not parsed: %+v", gs.GlobalBBox)
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	s.Execute(rman) // must not panic
}

func TestEmptyOutputFormatIsStaticError(t *testing.T) {
	gs := newGS()
	New(1, map[string]string{"output": ""}, gs)
	if got := gs.Errors.StaticErrors(); len(got) != 1 || got[0] != "Unknown output format: " {
		t.Fatalf("unexpected static errors: %v", got)
	}
}

func TestGlobalBboxValidationMessages(t *testing.T) {
	for _, tc := range []struct {
		value     string
		want      string
		installed bool
	}{
		{"1,2,3", "A bounding box needs four comma-separated values.", true},
		{"-91,2,3,4", "Latitudes in bounding boxes must be between -90.0 and 90.0.", false},
		{"1,-181,3,4", "Longitudes in bounding boxes must be between -180.0 and 180.0.", false},
	} {
		t.Run(tc.value, func(t *testing.T) {
			gs := newGS()
			New(1, map[string]string{"bbox": tc.value}, gs)
			errs := gs.Errors.StaticErrors()
			if len(errs) != 1 || errs[0] != tc.want {
				t.Fatalf("want [%q], got %q", tc.want, errs)
			}
			if (gs.GlobalBBox != nil) != tc.installed {
				t.Fatalf("bbox installed=%t, want %t: %+v", gs.GlobalBBox != nil, tc.installed, gs.GlobalBBox)
			}
		})
	}
}
