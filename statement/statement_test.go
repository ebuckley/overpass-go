package statement

import (
	"testing"

	"github.com/ebuckley/overpass-go/diagnostics"
	"github.com/ebuckley/overpass-go/resource"
)

// fakeStatement is a minimal concrete statement used only to exercise Base's
// default behavior and the Factory, mirroring how a real statement embeds
// Base and overrides Name/ResultName/Execute.
type fakeStatement struct {
	Base
	executed bool
}

func newFakeStatement(lineNumber int, attributes map[string]string, gs *GlobalSettings) Statement {
	fullAttrs := map[string]string{"set": ""}
	EvalAttributesArray("fake", fullAttrs, attributes, gs.Errors)

	s := &fakeStatement{}
	s.Init(lineNumber, gs.Errors, s)
	return s
}

func (s *fakeStatement) Name() string       { return "fake" }
func (s *fakeStatement) ResultName() string { return "_" }
func (s *fakeStatement) Execute(rman *resource.Manager) {
	s.executed = true
}

func TestBaseRejectsChildrenByDefault(t *testing.T) {
	errs := diagnostics.NewErrorOutput()
	gs := &GlobalSettings{Errors: errs}
	parent := newFakeStatement(1, nil, gs)
	child := newFakeStatement(2, nil, gs)

	parent.AddStatement(child, "")

	if !errs.HasStaticError() {
		t.Fatalf("expected Base.AddStatement default to record a static error")
	}
}

func TestBaseRejectsNonWhitespaceFinalText(t *testing.T) {
	errs := diagnostics.NewErrorOutput()
	gs := &GlobalSettings{Errors: errs}
	s := newFakeStatement(1, nil, gs)

	s.AddFinalText("   \n\t")
	if errs.HasStaticError() {
		t.Fatalf("expected whitespace-only final text to be accepted")
	}

	s.AddFinalText("not whitespace")
	if !errs.HasStaticError() {
		t.Fatalf("expected non-whitespace final text to be rejected by default")
	}
}

func TestBaseQueryConstraintDefaultsNil(t *testing.T) {
	gs := &GlobalSettings{Errors: diagnostics.NewErrorOutput()}
	s := newFakeStatement(1, nil, gs)
	if s.QueryConstraint() != nil {
		t.Fatalf("expected default QueryConstraint to be nil (not usable inside query)")
	}
}

func TestEvalAttributesArrayRejectsUnknownKey(t *testing.T) {
	errs := diagnostics.NewErrorOutput()
	attrs := map[string]string{"from": "_"}
	EvalAttributesArray("union", attrs, map[string]string{"bogus": "x"}, errs)

	if !errs.HasStaticError() {
		t.Fatalf("expected unknown attribute to record a static error")
	}
	if attrs["from"] != "_" {
		t.Fatalf("expected known defaults to remain untouched when only unknown keys are supplied")
	}
}

func TestEvalAttributesArrayOverlaysKnownKey(t *testing.T) {
	errs := diagnostics.NewErrorOutput()
	attrs := map[string]string{"from": "_"}
	EvalAttributesArray("union", attrs, map[string]string{"from": "named"}, errs)

	if errs.HasStaticError() {
		t.Fatalf("expected known attribute overlay to not record an error")
	}
	if attrs["from"] != "named" {
		t.Fatalf("expected overlay to take effect, got %q", attrs["from"])
	}
}

func TestFactoryRegisterAndCreate(t *testing.T) {
	Register("fake-test-statement", newFakeStatement)

	gs := &GlobalSettings{Errors: diagnostics.NewErrorOutput()}
	s := Create("fake-test-statement", 1, nil, gs)
	if s == nil {
		t.Fatalf("expected Create to return a statement for a registered name")
	}
	if s.Name() != "fake" {
		t.Fatalf("expected the constructed statement's Name to be 'fake', got %q", s.Name())
	}
}

func TestFactoryCreateUnknownNameIsStaticErrorNotPanic(t *testing.T) {
	gs := &GlobalSettings{Errors: diagnostics.NewErrorOutput()}
	s := Create("no-such-statement", 1, nil, gs)
	if s != nil {
		t.Fatalf("expected nil for an unregistered name")
	}
	if !gs.Errors.HasStaticError() {
		t.Fatalf("expected unknown element to record a static error rather than panicking")
	}
}

func TestFactoryRegisterDuplicatePanics(t *testing.T) {
	Register("dup-test-statement", newFakeStatement)
	defer func() {
		if recover() == nil {
			t.Fatalf("expected duplicate Register to panic")
		}
	}()
	Register("dup-test-statement", newFakeStatement)
}
