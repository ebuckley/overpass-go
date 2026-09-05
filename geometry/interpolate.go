// This file (interpolate.go) ports interpolation_point (core/geometry.cc:
// 635-654), the Interpolation_Collector (658-751) and interpolate_segment
// (759-822): the step that turns a straight-looking edge between two corners
// into the chain of points that follows the great circle between them.
//
// It matters more than it looks. The right-hand-rule polygon construction
// runs it on every edge before it does anything else, so the vertices a
// polygon prints are not always the vertices it was given: an edge long
// enough gets extra points, and an edge that crosses the date line gets one
// near the crossing. Two cases of the C++'s own `hull` corpus (make_129 and
// make_130) differ from each other exactly there.
package geometry

import (
	"math"

	"github.com/ebuckley/overpass-go/geo"
)

// interpolationDegToArc is the C++'s deg_to_arc, acos(0)/90.
const interpolationDegToArc = math.Pi / 180

// interpolationPoint ports interpolation_point (core/geometry.cc:635-654):
// the point at arc distance `factor` along the great circle that starts at
// the point (lhsGcX, lhsGcZ) on the meridian lhsLon and turns towards the
// orthogonal direction (orthX, orthY, orthZ).
func interpolationPoint(orthX, orthY, orthZ, lhsGcX, lhsGcZ, factor, lhsLon float64) geo.Point {
	sinFactor := math.Sin(factor)
	cosFactor := math.Cos(factor)
	newX := sinFactor*orthX + cosFactor*lhsGcX
	newY := sinFactor * orthY
	newZ := sinFactor*orthZ + cosFactor*lhsGcZ

	newLat := math.Asin(newX) / interpolationDegToArc
	newLon := math.Atan2(newY, newZ)/interpolationDegToArc + lhsLon
	if newLon < -180 {
		newLon += 360
	} else if newLon > 180 {
		newLon -= 360
	}
	return geo.Point{Lat: newLat, Lon: newLon}
}

// interpolationCollector ports Interpolation_Collector (core/geometry.cc:
// 658-751): it writes the interpolated points of one edge into a target list.
//
// `center` is the arc distance at which the great circle reaches its extreme
// latitude, clamped into the edge. The point density is finer near it, since
// that is where a great circle bends away from a straight line in lat/lon
// most, which is what collectCenter's recursion is for.
type interpolationCollector struct {
	orthX, orthY, orthZ float64
	lhsGcX, lhsGcZ      float64
	lhsLon              float64
	center              float64
	exGcPtLat           float64
	acceptableMaxLength float64
	target              *[]geo.Point
}

func newInterpolationCollector(orthX, orthY, orthZ, lhsGcX, lhsGcZ, dist, lhsLon float64,
	target *[]geo.Point) *interpolationCollector {
	c := &interpolationCollector{
		orthX: orthX, orthY: orthY, orthZ: orthZ,
		lhsGcX: lhsGcX, lhsGcZ: lhsGcZ, lhsLon: lhsLon,
		target: target,
	}
	if lhsGcX == 0 {
		c.center = dist
	} else {
		c.center = math.Atan(orthX / lhsGcX)
	}

	boundedCenter := math.Max(math.Min(c.center, dist), 0)
	exPt := interpolationPoint(orthX, orthY, orthZ, lhsGcX, lhsGcZ, boundedCenter, lhsLon)
	c.exGcPtLat = exPt.Lat
	c.acceptableMaxLength = .0065536 * math.Cos(exPt.Lat*interpolationDegToArc)

	if c.acceptableMaxLength < .0016384 && c.center != boundedCenter {
		exGcPt := interpolationPoint(orthX, orthY, orthZ, lhsGcX, lhsGcZ, c.center, lhsLon)
		c.exGcPtLat = exGcPt.Lat
	}
	c.center = boundedCenter
	return c
}

func (c *interpolationCollector) collectSinglePoint(dist float64) {
	*c.target = append(*c.target,
		interpolationPoint(c.orthX, c.orthY, c.orthZ, c.lhsGcX, c.lhsGcZ, dist, c.lhsLon))
}

// collectSequence writes the points that divide [from, to] into as few equal
// parts as keeps each part under maxStep. The count is
// int((to-from)/maxStep)+1, so a stretch shorter than one step gets no point
// at all — which is why a short edge stays two points long.
func (c *interpolationCollector) collectSequence(from, to, maxStep float64) {
	numSections := int((to-from)/maxStep) + 1
	for j := 1; j < numSections; j++ {
		*c.target = append(*c.target, interpolationPoint(c.orthX, c.orthY, c.orthZ,
			c.lhsGcX, c.lhsGcZ, from+(to-from)*float64(j)/float64(numSections), c.lhsLon))
	}
}

// collectCenter ports Interpolation_Collector::collect_center (721-750): the
// recursion that refines the neighbourhood of the latitude extreme, dividing
// the step by four each time until the step is coarse enough for the local
// latitude or until the divisor reaches 65536.
func (c *interpolationCollector) collectCenter(from, to float64, divisor int) {
	maxLengthThreshold := .0065536 / float64(divisor)
	if c.acceptableMaxLength < maxLengthThreshold && divisor < 65536 {
		distExS := math.Acos(math.Sqrt(1-1/float64(divisor)/float64(divisor)) /
			math.Sin(c.exGcPtLat*interpolationDegToArc))
		boundL := math.Max(math.Min(c.center-distExS, to), from)
		boundR := math.Max(math.Min(c.center+distExS, to), from)

		c.collectSequence(from, boundL, maxLengthThreshold*interpolationDegToArc)
		if boundL > 0 && boundL < to {
			c.collectSinglePoint(boundL)
		}

		c.collectCenter(boundL, boundR, divisor*4)

		if boundR > 0 && boundR < to {
			c.collectSinglePoint(boundR)
		}
		c.collectSequence(boundR, to, maxLengthThreshold*interpolationDegToArc)
		return
	}

	if c.acceptableMaxLength < 1e-9 {
		c.acceptableMaxLength = 1e-9
	}
	c.acceptableMaxLength *= interpolationDegToArc

	c.collectSequence(from, c.center, c.acceptableMaxLength)
	if c.center > from && c.center < to {
		c.collectSinglePoint(c.center)
	}
	c.collectSequence(c.center, to, c.acceptableMaxLength)
}

// interpolateSegment ports interpolate_segment (core/geometry.cc:759-822): it
// appends to target the points of the edge from (lhsLat, lhsLon) to
// (rhsLat, rhsLon), the far end included and the near end not.
//
// Three cases, in the C++'s own order:
//
//   - An edge shorter than 0.0065536 degrees in both directions is left
//     alone. This is the case every ordinary edge of an ordinary polygon
//     takes.
//   - An edge that spans almost half the globe in longitude is drawn over the
//     nearer pole, in three straight runs.
//   - Everything else follows the great circle, through the collector.
//
// The longitude of the far end is moved by a whole turn before the work and
// moved back after it, which is how an edge that crosses the date line is
// handled without a special case.
func interpolateSegment(lhsLat, lhsLon, rhsLat, rhsLon float64, target *[]geo.Point) {
	if math.Abs(rhsLat-lhsLat) < .0065536 && math.Abs(rhsLon-lhsLon) < .0065536 {
		*target = append(*target, geo.Point{Lat: rhsLat, Lon: rhsLon})
		return
	}

	if math.Abs(rhsLon-lhsLon) > 180 {
		if lhsLon < 0 {
			rhsLon -= 360
		} else {
			rhsLon += 360
		}
	}

	if math.Abs(rhsLon-lhsLon) > 179.999999 {
		poleLat := 90.0
		if lhsLat+rhsLat < 0 {
			poleLat = -90.0
		}

		numSections := int(math.Abs(poleLat-lhsLat)/.0065536) + 1
		for j := 1; j < numSections; j++ {
			*target = append(*target, geo.Point{
				Lat: lhsLat + (poleLat-lhsLat)*float64(j)/float64(numSections), Lon: lhsLon})
		}
		*target = append(*target, geo.Point{Lat: poleLat, Lon: lhsLon})

		numSections = int(math.Abs(rhsLon-lhsLon)/.0065536) + 1
		for j := 1; j < numSections; j++ {
			*target = append(*target, geo.Point{
				Lat: poleLat, Lon: lhsLon + (rhsLon-lhsLon)*float64(j)/float64(numSections)})
		}
		*target = append(*target, geo.Point{Lat: poleLat, Lon: rhsLon})

		numSections = int(math.Abs(rhsLat-poleLat)/.0065536) + 1
		for j := 1; j < numSections; j++ {
			*target = append(*target, geo.Point{
				Lat: poleLat + (rhsLat-poleLat)*float64(j)/float64(numSections), Lon: rhsLon})
		}
	} else {
		lhsCos := math.Cos(lhsLat * interpolationDegToArc)
		lhsGcX := math.Sin(lhsLat * interpolationDegToArc)
		lhsGcZ := lhsCos

		rhsCos := math.Cos(rhsLat * interpolationDegToArc)
		rhsGcX := math.Sin(rhsLat * interpolationDegToArc)
		rhsGcY := math.Sin((rhsLon-lhsLon)*interpolationDegToArc) * rhsCos
		rhsGcZ := math.Cos((rhsLon-lhsLon)*interpolationDegToArc) * rhsCos

		prod := lhsGcX*rhsGcX + lhsGcZ*rhsGcZ
		dist := math.Acos(prod)

		orthX := rhsGcX - prod*lhsGcX
		orthY := rhsGcY
		orthZ := rhsGcZ - prod*lhsGcZ
		lgOrth := math.Sqrt(orthX*orthX + orthY*orthY + orthZ*orthZ)
		orthX /= lgOrth
		orthY /= lgOrth
		orthZ /= lgOrth

		collector := newInterpolationCollector(orthX, orthY, orthZ, lhsGcX, lhsGcZ, dist, lhsLon, target)
		collector.collectCenter(0, dist, 4)
	}

	if rhsLon < -180 {
		rhsLon += 360
	} else if rhsLon > 180 {
		rhsLon -= 360
	}
	*target = append(*target, geo.Point{Lat: rhsLat, Lon: rhsLon})
}
