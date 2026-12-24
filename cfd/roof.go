package cfd

import (
	"fmt"
	"math"
	"slices"
)

// Roof is the roof of a building (docs/cfd_viento.md §16), with the shapes of OpenStreetMap (roof:shape): its height
// over the eaves is part of the building's (the walls are Height − Roof.Height high). The shapes are functions of
// the height over the footprint:
//   - skillion: a plane, down towards Direction;
//   - gabled, gambrel (two slopes) and round (a barrel vault): a ridge along the longest side of the smallest box
//     around the footprint (across it with Across), the gables on the short walls;
//   - hipped and mansard (two slopes): the height grows with the distance to the walls (the straight skeleton of a
//     convex footprint), the ridge where the distance is greatest;
//   - pyramidal and dome: from the walls to an apex over the centroid, flat or round.
type Roof struct {
	Shape  string  `json:"shape"`
	Height float64 `json:"height"`
	// skillion: where the roof faces, down the slope, degrees from the north of the metres
	Direction float64 `json:"direction,omitempty"`
	// gabled, gambrel, round: the ridge across the longest side
	Across bool `json:"across,omitempty"`
}

// RoofShapes is the shapes known
var RoofShapes = []string{"flat", "skillion", "gabled", "hipped", "pyramidal", "gambrel", "mansard", "dome", "round"}

func (r *Roof) check(height float64) error {
	if !slices.Contains(RoofShapes, r.Shape) {
		return fmt.Errorf("the roof is %v", RoofShapes)
	}
	if !finite(r.Height, r.Direction) || r.Height < 0 || (r.Shape != "flat" && height-r.Height < 0.5) {
		return fmt.Errorf("the roof is from 0 m high to 0.5 m less than the building (%g m)", height)
	}
	return nil
}

// sloped says whether a building has a roof that is not flat
func (b *Building) sloped() bool {
	return b.Roof != nil && b.Roof.Shape != "flat" && b.Roof.Height > 0
}

// eaves is the height of the walls of a building
func (b *Building) eaves() float64 {
	if b.sloped() {
		return b.Height - b.Roof.Height
	}
	return b.Height
}

// roofShape is the height of a roof over the eaves at each point of the footprint (counter-clockwise, in the metres
// of the buildings)
type roofShape struct {
	r *Roof
	p [][2]float64
	// the smallest box: its centre, the unit vector of the ridge and that across it, half its length and width
	c      [2]float64
	u, v   [2]float64
	hl, hw float64
	// skillion: where it goes down, and how far the footprint goes along it
	d          [2]float64
	smin, smax float64
	// hipped, mansard: the greatest distance to the walls; pyramidal, dome: the centroid
	dmax float64
	g    [2]float64
}

func newRoofShape(r *Roof, p [][2]float64) *roofShape {
	s := &roofShape{r: r, p: p}
	// the smallest box has a side along a side of the footprint
	best := math.Inf(1)
	for k := range p {
		q := p[(k+1)%len(p)]
		l := math.Hypot(q[0]-p[k][0], q[1]-p[k][1])
		if l < 1e-9 {
			continue
		}
		u := [2]float64{(q[0] - p[k][0]) / l, (q[1] - p[k][1]) / l}
		v := [2]float64{-u[1], u[0]}
		a0, a1, b0, b1 := math.Inf(1), math.Inf(-1), math.Inf(1), math.Inf(-1)
		for _, x := range p {
			a, b := x[0]*u[0]+x[1]*u[1], x[0]*v[0]+x[1]*v[1]
			a0, a1, b0, b1 = math.Min(a0, a), math.Max(a1, a), math.Min(b0, b), math.Max(b1, b)
		}
		if area := (a1 - a0) * (b1 - b0); area < best-1e-9 {
			best = area
			ca, cb := (a0+a1)/2, (b0+b1)/2
			s.c = [2]float64{ca*u[0] + cb*v[0], ca*u[1] + cb*v[1]}
			s.u, s.v, s.hl, s.hw = u, v, (a1-a0)/2, (b1-b0)/2
		}
	}
	if s.hw > s.hl {
		s.u, s.v, s.hl, s.hw = s.v, [2]float64{-s.v[1], s.v[0]}, s.hw, s.hl
	}
	if r.Across {
		s.u, s.v, s.hl, s.hw = s.v, [2]float64{-s.v[1], s.v[0]}, s.hw, s.hl
	}
	t := r.Direction * math.Pi / 180
	s.d = [2]float64{math.Sin(t), math.Cos(t)}
	s.smin, s.smax = math.Inf(1), math.Inf(-1)
	for _, x := range p {
		a := x[0]*s.d[0] + x[1]*s.d[1]
		s.smin, s.smax = math.Min(s.smin, a), math.Max(s.smax, a)
	}
	// the centroid
	area, gx, gy := 0.0, 0.0, 0.0
	for k := range p {
		q := p[(k+1)%len(p)]
		cr := p[k][0]*q[1] - q[0]*p[k][1]
		area += cr
		gx, gy = gx+(p[k][0]+q[0])*cr, gy+(p[k][1]+q[1])*cr
	}
	s.g = [2]float64{gx / (3 * area), gy / (3 * area)}
	if !insidePolygon(p, s.g[0], s.g[1]) {
		s.g = s.c
	}
	// the greatest distance to the walls, over a grid inside the footprint
	for i := 0; i <= 40; i++ {
		for j := 0; j <= 40; j++ {
			a, b := -s.hl+2*s.hl*float64(i)/40, -s.hw+2*s.hw*float64(j)/40
			x, y := s.c[0]+a*s.u[0]+b*s.v[0], s.c[1]+a*s.u[1]+b*s.v[1]
			if insidePolygon(p, x, y) {
				s.dmax = math.Max(s.dmax, s.wallDistance(x, y))
			}
		}
	}
	s.dmax = math.Max(s.dmax, 1e-6)
	return s
}

// wallDistance is the distance from a point to the nearest side of the footprint
func (s *roofShape) wallDistance(x, y float64) float64 {
	d := math.Inf(1)
	for k := range s.p {
		a, b := s.p[k], s.p[(k+1)%len(s.p)]
		ex, ey := b[0]-a[0], b[1]-a[1]
		t := 0.0
		if l := ex*ex + ey*ey; l > 0 {
			t = math.Min(math.Max(((x-a[0])*ex+(y-a[1])*ey)/l, 0), 1)
		}
		d = math.Min(d, math.Hypot(x-a[0]-t*ex, y-a[1]-t*ey))
	}
	return d
}

// radial is how far a point is from the centroid towards the walls: 0 at the centroid, 1 on them
func (s *roofShape) radial(x, y float64) float64 {
	dx, dy := x-s.g[0], y-s.g[1]
	r := math.Hypot(dx, dy)
	if r < 1e-9 {
		return 0
	}
	// the farthest crossing of the ray from the centroid through the point with a side
	reach := 0.0
	for k := range s.p {
		a, b := s.p[k], s.p[(k+1)%len(s.p)]
		ex, ey := b[0]-a[0], b[1]-a[1]
		den := dx*ey - dy*ex
		if math.Abs(den) < 1e-12 {
			continue
		}
		t := ((a[0]-s.g[0])*ey - (a[1]-s.g[1])*ex) / den
		w := ((a[0]-s.g[0])*dy - (a[1]-s.g[1])*dx) / den
		if t > 0 && w >= -1e-9 && w <= 1+1e-9 {
			reach = math.Max(reach, t)
		}
	}
	if reach == 0 {
		return 1
	}
	return math.Min(1/reach, 1)
}

// twoSlopes is the profile of gambrel and mansard roofs: steep up to 70% of the height at 30% of the way in
func twoSlopes(t float64) float64 {
	if t <= 0.3 {
		return t / 0.3 * 0.7
	}
	return 0.7 + 0.3*(t-0.3)/0.7
}

// at is the height of the roof over the eaves at a point
func (s *roofShape) at(x, y float64) float64 {
	h := s.r.Height
	across := func() float64 { // 0 at the eaves, 1 under the ridge
		b := math.Abs((x-s.c[0])*s.v[0] + (y-s.c[1])*s.v[1])
		return math.Max(0, 1-b/math.Max(s.hw, 1e-9))
	}
	var f float64
	switch s.r.Shape {
	case "skillion":
		a := x*s.d[0] + y*s.d[1]
		f = (s.smax - a) / math.Max(s.smax-s.smin, 1e-9)
	case "gabled":
		f = across()
	case "gambrel":
		f = twoSlopes(across())
	case "round":
		t := 1 - across()
		f = math.Sqrt(math.Max(0, 1-t*t))
	case "hipped":
		f = math.Min(1, s.wallDistance(x, y)/s.dmax)
	case "mansard":
		f = twoSlopes(math.Min(1, s.wallDistance(x, y)/s.dmax))
	case "pyramidal":
		f = 1 - s.radial(x, y)
	case "dome":
		r := s.radial(x, y)
		f = math.Sqrt(math.Max(0, 1-r*r))
	}
	return h * math.Min(math.Max(f, 0), 1)
}

// normal is the unit normal of the roof at a point, outwards (up)
func (s *roofShape) normal(x, y, e float64) [3]float64 {
	fx := (s.at(x+e, y) - s.at(x-e, y)) / (2 * e)
	fy := (s.at(x, y+e) - s.at(x, y-e)) / (2 * e)
	l := math.Sqrt(fx*fx + fy*fy + 1)
	return [3]float64{-fx / l, -fy / l, 1 / l}
}

// roofDivisions is how many pieces each side of the triangles of a footprint is cut in for a roof: about spacing
// long, at most 32, and even, so that the middles of the sides and of the diagonals are points (the ridges and apexes
// of the roofs of boxes)
func roofDivisions(p [][2]float64, tris [][3]int, spacing float64) int {
	longest := 0.0
	for _, t := range tris {
		for k := range 3 {
			a, b := p[t[k]], p[t[(k+1)%3]]
			longest = math.Max(longest, math.Hypot(b[0]-a[0], b[1]-a[1]))
		}
	}
	n := min(32, max(1, int(math.Ceil(longest/spacing))))
	return n + n%2
}
