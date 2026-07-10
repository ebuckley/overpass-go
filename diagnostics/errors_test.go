package diagnostics

import "testing"

func TestStaticErrorTracking(t *testing.T) {
	e := NewErrorOutput()
	if e.HasStaticError() {
		t.Fatalf("fresh ErrorOutput must report no static error")
	}
	e.AddStaticError("Unknown attribute \"foo\".")
	if !e.HasStaticError() {
		t.Fatalf("expected HasStaticError true after AddStaticError")
	}
	if got := len(e.StaticErrors()); got != 1 {
		t.Fatalf("expected 1 static error, got %d", got)
	}
}

func TestRuntimeChannelsDoNotAffectHasStaticError(t *testing.T) {
	e := NewErrorOutput()
	e.RuntimeError("Filters too weak.")
	e.RuntimeRemark("just a remark")
	if e.HasStaticError() {
		t.Fatalf("runtime soft errors/remarks must not count as static errors")
	}
	if len(e.RuntimeErrors()) != 1 || len(e.RuntimeRemarks()) != 1 {
		t.Fatalf("expected runtime error and remark to be recorded")
	}
}

func TestHardErrorTypesArePanicValuesNotThrownAutomatically(t *testing.T) {
	defer func() {
		r := recover()
		if r == nil {
			t.Fatalf("expected a panic to recover")
		}
		re, ok := r.(ResourceError)
		if !ok {
			t.Fatalf("expected recovered value to be a ResourceError, got %T", r)
		}
		if re.Error() == "" {
			t.Fatalf("expected non-empty message")
		}
	}()
	panic(ResourceError{Message: "Query timed out."})
}
