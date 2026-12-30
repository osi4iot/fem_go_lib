package cfd

import (
	"bufio"
	"fmt"
	"io"
	"math"
)

// polygonArea is the signed area of a polygon (positive: counter-clockwise)
func polygonArea(p [][2]float64) float64 {
	a := 0.0
	for k := range p {
		q := p[(k+1)%len(p)]
		a += p[k][0]*q[1] - q[0]*p[k][1]
	}
	return a / 2
}

// footprint is a polygon without its repeated last point nor points on top of each other, counter-clockwise
func footprint(in [][2]float64) [][2]float64 {
	var p [][2]float64
	for _, x := range in {
		if len(p) > 0 && math.Hypot(x[0]-p[len(p)-1][0], x[1]-p[len(p)-1][1]) < 1e-6 {
			continue
		}
		p = append(p, x)
	}
	if len(p) > 1 && math.Hypot(p[0][0]-p[len(p)-1][0], p[0][1]-p[len(p)-1][1]) < 1e-6 {
		p = p[:len(p)-1]
	}
	if polygonArea(p) < 0 {
		for i, j := 0, len(p)-1; i < j; i, j = i+1, j-1 {
			p[i], p[j] = p[j], p[i]
		}
	}
	return p
}

// earClip triangulates a simple counter-clockwise polygon (indices into it, counter-clockwise triangles)
func earClip(p [][2]float64) [][3]int {
	idx := make([]int, len(p))
	for k := range idx {
		idx[k] = k
	}
	cross := func(a, b, c [2]float64) float64 { return (b[0]-a[0])*(c[1]-a[1]) - (b[1]-a[1])*(c[0]-a[0]) }
	inside := func(x, a, b, c [2]float64) bool {
		return cross(a, b, x) >= -1e-12 && cross(b, c, x) >= -1e-12 && cross(c, a, x) >= -1e-12
	}
	var out [][3]int
	for guard := 0; len(idx) > 3 && guard < 10*len(p)*len(p); guard++ {
		cut := false
		for k := range idx {
			i, j, l := idx[(k+len(idx)-1)%len(idx)], idx[k], idx[(k+1)%len(idx)]
			if cross(p[i], p[j], p[l]) <= 1e-12 {
				continue // a reflex or flat corner
			}
			ear := true
			for _, m := range idx {
				if m != i && m != j && m != l && inside(p[m], p[i], p[j], p[l]) {
					ear = false
					break
				}
			}
			if !ear {
				continue
			}
			out = append(out, [3]int{i, j, l})
			idx = append(idx[:k], idx[k+1:]...)
			cut = true
			break
		}
		if !cut {
			// not simple (it crosses itself): a fan of what is left
			for k := 1; k+1 < len(idx); k++ {
				out = append(out, [3]int{idx[0], idx[k], idx[k+1]})
			}
			return out
		}
	}
	if len(idx) == 3 {
		out = append(out, [3]int{idx[0], idx[1], idx[2]})
	}
	return out
}

// frame turns the metres of the buildings into those of a case: the centre of the grid at the origin and the wind of
// the direction (where it comes from, degrees from the north) along +x
type frame struct {
	cx, cy float64
	dx, dy float64 // where the wind goes, east and north
}

func newFrame(g Grid, direction float64) frame {
	t := direction * math.Pi / 180
	return frame{
		cx: g.X0 + float64(g.Nx-1)*g.Dx/2, cy: g.Y0 + float64(g.Ny-1)*g.Dx/2,
		dx: -math.Sin(t), dy: -math.Cos(t),
	}
}

// to is a point of the buildings in the case
func (f frame) to(x, y float64) (float64, float64) {
	x, y = x-f.cx, y-f.cy
	return f.dx*x + f.dy*y, -f.dy*x + f.dx*y
}

// back is a vector of the case towards the east and the north
func (f frame) back(u, v float64) (float64, float64) {
	return f.dx*u - f.dy*v, f.dy*u + f.dx*v
}

type vec [3]float64

func (a vec) sub(b vec) vec { return vec{a[0] - b[0], a[1] - b[1], a[2] - b[2]} }
func (a vec) cross(b vec) vec {
	return vec{a[1]*b[2] - a[2]*b[1], a[2]*b[0] - a[0]*b[2], a[0]*b[1] - a[1]*b[0]}
}

// solid is the triangles of the buildings in a case, outwards
type solid struct {
	tris []([3]vec)
	// the box of the buildings, and the greatest height of one over its base
	min, max vec
	tall     float64
}

func (s *solid) add(a, b, c vec) {
	s.tris = append(s.tris, [3]vec{a, b, c})
	for _, p := range []vec{a, b, c} {
		for k := range 3 {
			s.min[k] = math.Min(s.min[k], p[k])
			s.max[k] = math.Max(s.max[k], p[k])
		}
	}
}

// below is how far the buildings go under the ground, so that they cut it cleanly
const below = 1.0

// buildingsIn is the buildings and surfaces of the cases in a frame, z from the datum of the cases (terrain.go)
func buildingsIn(c *Cases, f frame) *solid {
	s := newSolid()
	datum := c.datum()
	for k := range c.Buildings {
		addBuilding(s, c, &c.Buildings[k], f, datum)
	}
	for k := range c.Surfaces {
		addSurface(s, &c.Surfaces[k], f, datum)
	}
	return s
}

func newSolid() *solid {
	return &solid{min: vec{math.Inf(1), math.Inf(1), math.Inf(1)}, max: vec{math.Inf(-1), math.Inf(-1), math.Inf(-1)}}
}

// addBuilding adds a building of the cases (nothing of a footprint without area)
func addBuilding(s *solid, c *Cases, b *Building, f frame, datum float64) {
	p := footprint(b.Footprint)
	if len(p) < 3 {
		return
	}
	q := make([][2]float64, len(p))
	for k, x := range p {
		q[k][0], q[k][1] = f.to(x[0], x[1])
	}
	// a rotation keeps the order
	at := func(k int, z float64) vec { return vec{q[k][0], q[k][1], z} }
	base := 0.0
	if c.Terrain != nil {
		base = b.Base - datum
	}
	top, bottom := base+b.Height, base-below
	s.tall = math.Max(s.tall, b.Height)
	if b.sloped() {
		slopedBuilding(s, b, p, f, base+b.eaves(), bottom, math.Max(2*c.CellSize, 1))
		return
	}
	for k := range q {
		l := (k + 1) % len(q)
		s.add(at(k, bottom), at(l, bottom), at(l, top))
		s.add(at(k, bottom), at(l, top), at(k, top))
	}
	for _, t := range earClip(q) {
		s.add(at(t[0], top), at(t[1], top), at(t[2], top))
		s.add(at(t[0], bottom), at(t[2], bottom), at(t[1], bottom))
	}
}

// addSurface adds a surface of the cases
func addSurface(s *solid, m *Surface, f frame, datum float64) {
	pts := make([]vec, len(m.Points))
	lo, hi := math.Inf(1), math.Inf(-1)
	for k, p := range m.Points {
		x, y := f.to(p[0], p[1])
		pts[k] = vec{x, y, p[2] - datum}
		lo, hi = math.Min(lo, p[2]), math.Max(hi, p[2])
	}
	s.tall = math.Max(s.tall, hi-lo)
	for _, t := range m.Triangles {
		s.add(pts[t[0]], pts[t[1]], pts[t[2]])
	}
}

// slopedBuilding adds a building with a roof that is not flat: the triangles of its footprint cut in pieces about
// spacing long, each point raised to the eaves and the roof over them, and the walls in as many pieces up to the roof
func slopedBuilding(s *solid, b *Building, p [][2]float64, f frame, eaves, bottom, spacing float64) {
	rs := newRoofShape(b.Roof, p)
	tris := earClip(p)
	n := roofDivisions(p, tris, spacing)
	at := func(x, y, z float64) vec {
		cx, cy := f.to(x, y)
		return vec{cx, cy, z}
	}
	for _, t := range tris {
		a, b2, c := p[t[0]], p[t[1]], p[t[2]]
		pt := func(i, j int) vec {
			fi, fj := float64(i)/float64(n), float64(j)/float64(n)
			x, y := a[0]+fi*(b2[0]-a[0])+fj*(c[0]-a[0]), a[1]+fi*(b2[1]-a[1])+fj*(c[1]-a[1])
			return at(x, y, eaves+rs.at(x, y))
		}
		for i := range n {
			for j := 0; i+j < n; j++ {
				s.add(pt(i, j), pt(i+1, j), pt(i, j+1))
				if i+j < n-1 {
					s.add(pt(i+1, j), pt(i+1, j+1), pt(i, j+1))
				}
			}
		}
	}
	for k := range p {
		a, e := p[k], p[(k+1)%len(p)]
		for m := range n {
			t0, t1 := float64(m)/float64(n), float64(m+1)/float64(n)
			x0, y0 := a[0]+t0*(e[0]-a[0]), a[1]+t0*(e[1]-a[1])
			x1, y1 := a[0]+t1*(e[0]-a[0]), a[1]+t1*(e[1]-a[1])
			s.add(at(x0, y0, bottom), at(x1, y1, bottom), at(x1, y1, eaves+rs.at(x1, y1)))
			s.add(at(x0, y0, bottom), at(x1, y1, eaves+rs.at(x1, y1)), at(x0, y0, eaves+rs.at(x0, y0)))
		}
	}
	// the bottom, its sides cut in the same points (they are on its edges)
	for _, t := range tris {
		s.add(at(p[t[0]][0], p[t[0]][1], bottom), at(p[t[2]][0], p[t[2]][1], bottom), at(p[t[1]][0], p[t[1]][1], bottom))
	}
}

// writeSTL writes the triangles as an ASCII STL of one solid
func (s *solid) writeSTL(w io.Writer, name string) error {
	b := bufio.NewWriter(w)
	fmt.Fprintf(b, "solid %s\n", name)
	for _, t := range s.tris {
		n := t[1].sub(t[0]).cross(t[2].sub(t[0]))
		if l := math.Sqrt(n[0]*n[0] + n[1]*n[1] + n[2]*n[2]); l > 0 {
			n = vec{n[0] / l, n[1] / l, n[2] / l}
		}
		fmt.Fprintf(b, " facet normal %g %g %g\n  outer loop\n", n[0], n[1], n[2])
		for _, p := range t {
			fmt.Fprintf(b, "   vertex %.6f %.6f %.6f\n", p[0], p[1], p[2])
		}
		b.WriteString("  endloop\n endfacet\n")
	}
	fmt.Fprintf(b, "endsolid %s\n", name)
	return b.Flush()
}

// volume is the volume the triangles enclose (positive when they face outwards)
func (s *solid) volume() float64 {
	v := 0.0
	for _, t := range s.tris {
		a, b, c := t[0], t[1], t[2]
		v += a[0]*(b[1]*c[2]-b[2]*c[1]) - a[1]*(b[0]*c[2]-b[2]*c[0]) + a[2]*(b[0]*c[1]-b[1]*c[0])
	}
	return v / 6
}
