package fem

import (
	"math"
	"strings"
)

// The sections of the bars in the viewer. A bar is drawn as a solid: its section, a polygon in its local y and z, is
// swept from station to station. A rectangle of hy × hz or a circle stand for the sections given by their numbers;
// those of the catalogue of steel profiles (profiles.go) and the tubes have their own shape: an I, a channel, an angle,
// or a hollow one, with its hole. The fillets are left out, except the rounded corners of the hollow ones.

// barOutline is a section as drawn: its points (y, z), the closed loops of points that its sides join (the outer one
// counterclockwise, a hole clockwise), the triangles of its ends (counterclockwise) and the points where the surface goes
// on without an edge (round ones). A section whose points do not have their mean at the axis (a channel, an angle) has
// a balance: one more point, at minus the sum of the others, drawn only as a triangle of no area, so that the viewer,
// which takes that mean as the axis of the bar (shrinking it to a line), finds it where it is.
type barOutline struct {
	pts     [][2]float64
	loops   [][2]int // first point and how many
	caps    [][3]int
	smooth  []bool
	balance *[2]float64
}

// arcPoints is how many points a quarter of a rounded corner has, ends included; circlePoints those of a whole
// circle or tube.
const (
	arcPoints    = 4
	circlePoints = 16
)

// outline is the section of a bar as drawn.
func (x *viewerExporter) outline(el *element) *barOutline {
	if x.p.radius == 0 && el.sec.shapeOwn() {
		if o := x.outlines[el.sec]; o != nil {
			return o
		}
		if x.outlines == nil {
			x.outlines = map[*Section]*barOutline{}
		}
		o := el.sec.ownOutline()
		x.outlines[el.sec] = o
		return o
	}
	return plainOutline(x.profile(el))
}

// profile is the section of a bar, as offsets in its local y and z: its points (without the balance).
func (x *viewerExporter) profile(el *element) [][2]float64 {
	if x.p.radius == 0 && el.sec.shapeOwn() {
		return x.outline(el).pts
	}
	if el.sec.Hy > 0 && el.sec.Hz > 0 && !el.sec.round && x.p.radius == 0 {
		y, z := el.sec.Hy/2, el.sec.Hz/2
		return [][2]float64{{-y, -z}, {y, -z}, {y, z}, {-y, z}}
	}
	r := x.p.radius
	if r == 0 {
		if r = math.Sqrt(el.sec.A / math.Pi); el.sec.round {
			r = el.sec.Hy / 2
		}
		// An area alone may be far from the size of the model.
		r = math.Min(r, el.bar.L/10)
	}
	out := [][2]float64{}
	for i := range 12 {
		a := 2 * math.Pi * float64(i) / 12
		out = append(out, [2]float64{r * math.Cos(a), r * math.Sin(a)})
	}
	return out
}

// plainOutline is a convex section (a rectangle or a circle, counterclockwise): one loop, its ends as fans.
func plainOutline(pts [][2]float64) *barOutline {
	o := &barOutline{pts: pts, loops: [][2]int{{0, len(pts)}}, smooth: make([]bool, len(pts))}
	for c := 1; c+1 < len(pts); c++ {
		o.caps = append(o.caps, [3]int{0, c, c + 1})
	}
	return o
}

// outlinePoints is how many points a section of a bar has as drawn (checkSize).
func (s *Section) outlinePoints(p *viewerOptions) int {
	if p.radius == 0 && s.shapeOwn() {
		o := s.ownOutline()
		if o.balance != nil {
			return len(o.pts) + 1
		}
		return len(o.pts)
	}
	return 12
}

// shapeOwn is whether the section has a shape of its own: a steel profile or a tube.
func (s *Section) shapeOwn() bool {
	return s.steel != nil && s.steel.kind() != "" || s.shape == "tube" && len(s.dims) == 2
}

// kind is how a profile of the catalogue is drawn: "I", "channel", "angle", "box", "tube" ("": as a rectangle).
func (p *SteelProfile) kind() string {
	s := p.Series
	switch {
	case strings.HasPrefix(s, "IPE"), strings.HasPrefix(s, "HE"), s == "IPN", s == "UB", s == "UC", s == "UBP":
		return "I"
	case s == "UPN", s == "UPE", s == "PFC":
		return "channel"
	case strings.HasPrefix(s, "L "):
		return "angle"
	case strings.HasPrefix(s, "RHS"), strings.HasPrefix(s, "SHS"):
		return "box"
	case strings.HasPrefix(s, "CHS"):
		return "tube"
	}
	return ""
}

func (s *Section) ownOutline() *barOutline {
	if s.steel == nil {
		d, t := s.dims[0], s.dims[1]
		return hollowOutline(roundedRect(d, d, d/2, circlePoints/4), roundedRect(d-2*t, d-2*t, d/2-t, circlePoints/4), true)
	}
	p := s.steel
	switch p.kind() {
	case "I":
		a, f, w, t := p.H/2, p.B/2, p.Tw/2, p.Tf
		return solidOutline([][2]float64{{-a, -f}, {-a, f}, {-a + t, f}, {-a + t, w}, {a - t, w}, {a - t, f}, {a, f}, {a, -f},
			{a - t, -f}, {a - t, -w}, {-a + t, -w}, {-a + t, -f}})
	case "channel":
		// the web on the side of −z, the flanges towards +z
		a, f, w, t := p.H/2, p.B/2, p.Tw, p.Tf
		return solidOutline([][2]float64{{-a, -f}, {-a, f}, {-a + t, f}, {-a + t, -f + w}, {a - t, -f + w}, {a - t, f}, {a, f}, {a, -f}})
	case "angle":
		return angleOutline(p)
	case "box":
		return hollowOutline(roundedRect(p.H, p.B, p.R1, arcPoints), roundedRect(p.H-2*p.Tw, p.B-2*p.Tw, math.Max(p.R2, 1e-6*p.H), arcPoints), p.R1 > 0)
	case "tube":
		d, t := p.H, p.Tw
		return hollowOutline(roundedRect(d, d, d/2, circlePoints/4), roundedRect(d-2*t, d-2*t, d/2-t, circlePoints/4), true)
	}
	return plainOutline([][2]float64{{-p.Hy / 2, -p.Hz / 2}, {p.Hy / 2, -p.Hz / 2}, {p.Hy / 2, p.Hz / 2}, {-p.Hy / 2, p.Hz / 2}})
}

// solidOutline is a section without holes: centred at its centroid, counterclockwise, its ends cut in triangles.
func solidOutline(pts [][2]float64) *barOutline {
	area, cy, cz := polygonCentroid(pts)
	if area < 0 {
		for i, j := 0, len(pts)-1; i < j; i, j = i+1, j-1 {
			pts[i], pts[j] = pts[j], pts[i]
		}
	}
	for i := range pts {
		pts[i][0] -= cy
		pts[i][1] -= cz
	}
	o := &barOutline{pts: pts, loops: [][2]int{{0, len(pts)}}, caps: earClip(pts), smooth: make([]bool, len(pts))}
	o.balanced()
	return o
}

// balanced adds the balance when the mean of the points is not at the axis.
func (o *barOutline) balanced() {
	var sy, sz, size float64
	for _, p := range o.pts {
		sy, sz = sy+p[0], sz+p[1]
		size = math.Max(size, math.Hypot(p[0], p[1]))
	}
	if math.Hypot(sy, sz)/float64(len(o.pts)) > 1e-9*size {
		o.balance = &[2]float64{-sy, -sz}
	}
}

// angleOutline is an angle in its principal axes: local y along the larger spread of its area (that of Iz, the larger
// inertia), from the heel towards the toe of the leg h; z square to it.
func angleOutline(p *SteelProfile) *barOutline {
	h, b, t := p.H, p.B, p.Tw
	// in the axes of its legs: u along b, v along h, the heel at the origin
	legs := [][2]float64{{0, 0}, {b, 0}, {b, t}, {t, t}, {t, h}, {0, h}}
	_, cu, cv := polygonCentroid(legs)
	for i := range legs {
		legs[i][0] -= cu
		legs[i][1] -= cv
	}
	uu, vv, uv := polygonSpread(legs)
	// the direction of the larger spread
	angle := 0.5 * math.Atan2(2*uv, uu-vv)
	y := [2]float64{math.Cos(angle), math.Sin(angle)}
	if y[1] < 0 || y[1] == 0 && y[0] < 0 {
		y = [2]float64{-y[0], -y[1]}
	}
	z := [2]float64{-y[1], y[0]}
	pts := make([][2]float64, len(legs))
	for i, q := range legs {
		pts[i] = [2]float64{q[0]*y[0] + q[1]*y[1], q[0]*z[0] + q[1]*z[1]}
	}
	return solidOutline(pts)
}

// roundedRect is a rectangle of h along y and b along z with corners of radius r (each with n points, ends
// included; r = 0: sharp corners), counterclockwise from the corner of −y, −z. A circle is one with r half its side.
func roundedRect(h, b, r float64, n int) [][2]float64 {
	// (corners that would touch keep a flat between them, so that every corner has its n points)
	r = math.Max(0, math.Min(r, math.Min(h, b)/2*(1-1e-6)))
	var out [][2]float64
	// the centres of the corners, counterclockwise, and where their arcs start
	corners := [4][3]float64{{-h/2 + r, -b/2 + r, math.Pi}, {h/2 - r, -b/2 + r, 1.5 * math.Pi}, {h/2 - r, b/2 - r, 0}, {-h/2 + r, b/2 - r, 0.5 * math.Pi}}
	for _, c := range corners {
		if r == 0 {
			out = append(out, [2]float64{c[0], c[1]})
			continue
		}
		for i := range n {
			a := c[2] + 0.5*math.Pi*float64(i)/float64(n-1)
			out = append(out, [2]float64{c[0] + r*math.Cos(a), c[1] + r*math.Sin(a)})
		}
	}
	return out
}

// hollowOutline is a section with a hole: the outer loop and the inner one have as many points, each one of the hole
// facing one of the outside, so that the ends are strips of quadrilaterals.
func hollowOutline(outer, inner [][2]float64, smooth bool) *barOutline {
	n := len(outer)
	if len(inner) != n {
		return solidOutline(outer)
	}
	o := &barOutline{pts: append([][2]float64{}, outer...), loops: [][2]int{{0, n}, {n, n}}, smooth: make([]bool, 2*n)}
	// the hole goes clockwise: its sides face into it
	for i := range n {
		o.pts = append(o.pts, inner[(n-i)%n])
	}
	in := func(i int) int { return n + (n-i)%n } // the point of the hole facing outer point i
	for i := range n {
		j := (i + 1) % n
		o.caps = append(o.caps, [3]int{i, j, in(j)}, [3]int{i, in(j), in(i)})
	}
	if smooth {
		for i := range o.smooth {
			o.smooth[i] = true
		}
	}
	return o
}

// polygonCentroid is the signed area of a polygon (positive counterclockwise) and its centroid.
func polygonCentroid(pts [][2]float64) (area, cy, cz float64) {
	for i, p := range pts {
		q := pts[(i+1)%len(pts)]
		c := p[0]*q[1] - q[0]*p[1]
		area += c / 2
		cy += (p[0] + q[0]) * c
		cz += (p[1] + q[1]) * c
	}
	return area, cy / (6 * area), cz / (6 * area)
}

// polygonSpread is ∫y², ∫z² and ∫yz over a polygon (counterclockwise), about the origin.
func polygonSpread(pts [][2]float64) (yy, zz, yz float64) {
	for i, p := range pts {
		q := pts[(i+1)%len(pts)]
		c := p[0]*q[1] - q[0]*p[1]
		yy += (p[0]*p[0] + p[0]*q[0] + q[0]*q[0]) * c / 12
		zz += (p[1]*p[1] + p[1]*q[1] + q[1]*q[1]) * c / 12
		yz += (p[0]*q[1] + 2*p[0]*p[1] + 2*q[0]*q[1] + q[0]*p[1]) * c / 24
	}
	return yy, zz, yz
}

// earClip cuts a simple polygon (counterclockwise) in triangles.
func earClip(pts [][2]float64) [][3]int {
	left := make([]int, len(pts))
	for i := range left {
		left[i] = i
	}
	cross := func(a, b, c [2]float64) float64 { return (b[0]-a[0])*(c[1]-a[1]) - (b[1]-a[1])*(c[0]-a[0]) }
	var out [][3]int
	for len(left) > 3 {
		cut := false
		for i := range left {
			a, b, c := left[(i+len(left)-1)%len(left)], left[i], left[(i+1)%len(left)]
			if cross(pts[a], pts[b], pts[c]) <= 0 {
				continue // not convex
			}
			ear := true
			for _, d := range left {
				if d == a || d == b || d == c {
					continue
				}
				if cross(pts[a], pts[b], pts[d]) >= 0 && cross(pts[b], pts[c], pts[d]) >= 0 && cross(pts[c], pts[a], pts[d]) >= 0 {
					ear = false
					break
				}
			}
			if ear {
				out = append(out, [3]int{a, b, c})
				left = append(left[:i], left[i+1:]...)
				cut = true
				break
			}
		}
		if !cut {
			break // degenerate: what is left is a fan
		}
	}
	for c := 1; c+1 < len(left); c++ {
		out = append(out, [3]int{left[0], left[c], left[c+1]})
	}
	return out
}
