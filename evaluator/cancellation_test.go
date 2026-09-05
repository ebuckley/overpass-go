package evaluator

import (
	"context"
	"testing"
	"time"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/diagnostics"
	"github.com/ebuckley/overpass-go/geo"
	"github.com/ebuckley/overpass-go/geometry"
	"github.com/ebuckley/overpass-go/resource"
	"github.com/ebuckley/overpass-go/statement"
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

type fixedGeometryEvaluator struct {
	statement.Base
	geom geometry.Geometry
}

func (*fixedGeometryEvaluator) Name() string                                      { return "fixed-geometry" }
func (*fixedGeometryEvaluator) ResultName() string                                { return "" }
func (*fixedGeometryEvaluator) Execute(*resource.Manager)                         {}
func (*fixedGeometryEvaluator) EvalString(*resource.Manager, *EvalContext) string { return "" }
func (e *fixedGeometryEvaluator) EvalGeometry(*resource.Manager, *EvalContext) (geometry.Geometry, bool) {
	return e.geom, true
}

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

func TestGeometryEndomorphismUsesCheckedTrace(t *testing.T) {
	ctx := &cancelAfterEvaluatorChecks{}
	rman := resource.NewManagerWithContext(ctx, resource.Limits{}, diagnostics.NewErrorOutput(), nil)
	points := make([]geo.Point, 1024)
	for i := range points {
		points[i] = geo.Point{Lat: float64(i) / 100, Lon: float64(i) / 100}
	}
	e := &GeometryEndomorphism{
		name:    traceName,
		process: geometry.TraceChecked,
		rhs:     &fixedGeometryEvaluator{geom: geometry.Linestring(points)},
	}
	defer func() {
		if _, ok := recover().(diagnostics.CancellationError); !ok {
			t.Fatal("trace did not stop with a cancellation error")
		}
		if ctx.checks != 3 {
			t.Fatalf("health checks = %d, want 3", ctx.checks)
		}
	}()
	e.EvalGeometry(rman, nil)
}
