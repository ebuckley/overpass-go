package evaluator

import (
	"context"
	"testing"
	"time"

	"overpass-go/datatypes"
	"overpass-go/diagnostics"
	"overpass-go/resource"
)

type cancelAfterEvaluatorChecks struct{ checks int }

func (*cancelAfterEvaluatorChecks) Deadline() (time.Time, bool) { return time.Time{}, false }
func (*cancelAfterEvaluatorChecks) Done() <-chan struct{}       { return nil }
func (c *cancelAfterEvaluatorChecks) Err() error {
	c.checks++
	if c.checks >= 3 {
		return context.Canceled
	}
	return nil
}
func (*cancelAfterEvaluatorChecks) Value(any) any { return nil }

func TestEvalOverChecksCancellationEvery256Elements(t *testing.T) {
	ctx := &cancelAfterEvaluatorChecks{}
	rman := resource.NewManagerWithContext(ctx, resource.Limits{}, diagnostics.NewErrorOutput(), nil)
	elems := make([]int, 1024)
	var iteration uint64

	defer func() {
		if _, ok := recover().(diagnostics.CancellationError); !ok {
			t.Fatal("evaluator loop did not stop with a cancellation error")
		}
		if ctx.checks != 3 {
			t.Fatalf("health checks = %d, want 3", ctx.checks)
		}
	}()
	evalOver(rman, &iteration, map[datatypes.Index][]int{0: elems}, func(*EvalContext) {},
		func(datatypes.Index, *int) *EvalContext { return nil })
}
