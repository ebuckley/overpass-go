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

// recordingSink stands in for the output handler resource.Manager installs.
type recordingSink struct{ remarks, errors []string }

func (s *recordingSink) DisplayRemark(text string) { s.remarks = append(s.remarks, text) }
func (s *recordingSink) DisplayError(text string)  { s.errors = append(s.errors, text) }

// TestSinkReceivesRuntimeDiagnostics pins the path a runtime remark takes to
// the document. The C++ Error_Output forwards each one to the output handler
// as it is raised; before this seam existed, a remark was recorded here and
// read by nobody.
func TestSinkReceivesRuntimeDiagnostics(t *testing.T) {
	e := NewErrorOutput()
	sink := &recordingSink{}
	e.SetSink(sink)

	e.RuntimeRemark("a remark")
	e.RuntimeError("a soft error")
	e.AddStaticError("a static error")

	if len(sink.remarks) != 1 || sink.remarks[0] != "a remark" {
		t.Errorf("expected the remark to reach the sink, got %v", sink.remarks)
	}
	if len(sink.errors) != 1 || sink.errors[0] != "a soft error" {
		t.Errorf("expected the soft error to reach the sink, got %v", sink.errors)
	}
	// A static error is raised before anything is serialized, so it must not
	// travel this way.
	if len(sink.remarks)+len(sink.errors) != 2 {
		t.Errorf("a static error must not reach the sink: %v %v", sink.remarks, sink.errors)
	}
	// Both are still accumulated for a caller that reads them afterwards.
	if len(e.RuntimeRemarks()) != 1 || len(e.RuntimeErrors()) != 1 {
		t.Errorf("the sink must not replace accumulation")
	}

	e.SetSink(nil)
	e.RuntimeRemark("after the sink is removed")
	if len(sink.remarks) != 1 {
		t.Errorf("a removed sink must receive nothing more, got %v", sink.remarks)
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
