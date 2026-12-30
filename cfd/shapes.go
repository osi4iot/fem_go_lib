package cfd

import "math"

// Shape is a body of the cases as the mesher receives it: its triangles, facing outwards, in metres east (x) and
// north (y) of the centre of the grid and up (z) from the datum of the cases
type Shape struct {
	Name      string
	Triangles [][3][3]float64
}

// Shapes is the geometry that the cases calculate, to draw it (docs/cfd_viento.md of OSI4IOT): the buildings with their
// roofs, in their order, and the surfaces, made by the same code that writes buildings.stl; a building whose footprint
// has no area has no triangles and is not in the cases. terrain is the ground over the grid and margin metres around it
// (nil: a flat ground, at 0), in pieces about step long. Far from the grid and the buildings each case takes that terrain
// smoothly to a flat edge, which depends on its direction and is not drawn.
func (c *Cases) Shapes(margin, step float64) (buildings, surfaces []Shape, terrain *Shape) {
	// the frame of a wind to the east: x is the east and y the north
	f := newFrame(c.Grid, 270)
	f.dx, f.dy = 1, 0
	datum := c.datum()
	shape := func(name string, s *solid) Shape {
		out := Shape{Name: name, Triangles: make([][3][3]float64, len(s.tris))}
		for k, t := range s.tris {
			out.Triangles[k] = [3][3]float64{t[0], t[1], t[2]}
		}
		return out
	}
	for k := range c.Buildings {
		s := newSolid()
		addBuilding(s, c, &c.Buildings[k], f, datum)
		buildings = append(buildings, shape(c.Buildings[k].Name, s))
	}
	for k := range c.Surfaces {
		s := newSolid()
		addSurface(s, &c.Surfaces[k], f, datum)
		surfaces = append(surfaces, shape(c.Surfaces[k].Name, s))
	}
	if c.Terrain == nil {
		return buildings, surfaces, nil
	}
	hx, hy := float64(c.Grid.Nx)*c.Grid.Dx/2+margin, float64(c.Grid.Ny)*c.Grid.Dx/2+margin
	step = math.Max(step, math.Sqrt(8*hx*hy/MaxTerrainTriangles))
	inf := math.Inf(1)
	g := &ground{t: c.Terrain, f: f, datum: datum, core: [2][2]float64{{-inf, -inf}, {inf, inf}}}
	s := shape("Terrain", g.surface([2]float64{-hx, -hy}, [2]float64{hx, hy}, step))
	return buildings, surfaces, &s
}

// Domain is the air that the case of a direction calculates, to draw it with the Shapes: the box of blockMesh from the
// ground up, in their frame. The faces look inwards: seen from outside, only the far ones face the eye.
type Domain struct {
	Direction float64 // where the wind comes from, one of DirectionsList
	// along the wind, across it and up from the ground at its edges, m
	Length, Width, Height float64
	// the wind enters by the inlet and leaves by the outlet; it slips along the sides and the top
	Inlet, Outlet, Sides, Top Shape
	// the ground around that of Shapes, to the edges, where it is flat
	Ground Shape
	// the four of the ground and, over them, the four of the top, in the same order around the box: 0-1 goes along the wind
	Corners [8][3]float64
}

// Domain is that of the case whose direction is the nearest to direction (degrees from the north, where the wind comes
// from): each direction has its own, turned with the wind. margin is that of Shapes, whose ground it goes round (negative:
// the whole ground, for a flat one, which Shapes does not give).
func (c *Cases) Domain(direction, margin float64) Domain {
	nearest, least := 0.0, math.Inf(1)
	for _, d := range c.DirectionsList() {
		if away := math.Abs(math.Remainder(direction-d, 360)); away < least-1e-9 {
			nearest, least = d, away
		}
	}
	f := newFrame(c.Grid, nearest)
	d := newDomain(c, f, buildingsIn(c, f))
	// over a terrain the box starts under the lowest ground, but the ground of its edges is at 0
	lo, hi := d.min, d.max
	lo[2] = 0
	out := Domain{Direction: nearest, Length: hi[0] - lo[0], Width: hi[1] - lo[1], Height: hi[2]}
	back := func(p vec) [3]float64 {
		x, y := f.back(p[0], p[1])
		return [3]float64{x, y, p[2]}
	}
	for k, z := range [2]float64{lo[2], hi[2]} {
		for i, p := range [4][2]float64{{lo[0], lo[1]}, {hi[0], lo[1]}, {hi[0], hi[1]}, {lo[0], hi[1]}} {
			out.Corners[4*k+i] = back(vec{p[0], p[1], z})
		}
	}
	face := func(s *Shape, i, j, k, l int) {
		a, b, c, d := out.Corners[i], out.Corners[j], out.Corners[k], out.Corners[l]
		s.Triangles = append(s.Triangles, [3][3]float64{a, b, c}, [3][3]float64{a, c, d})
	}
	out.Inlet.Name, out.Outlet.Name, out.Sides.Name, out.Top.Name, out.Ground.Name = "Inlet", "Outlet", "Sides", "Top", "Ground"
	face(&out.Inlet, 0, 3, 7, 4)
	face(&out.Outlet, 1, 5, 6, 2)
	face(&out.Sides, 0, 4, 5, 1)
	face(&out.Sides, 3, 2, 6, 7)
	face(&out.Top, 4, 7, 6, 5)
	// the ground, but for the pieces inside that of Shapes; those of its border pass under it, without crossing it
	hx, hy := float64(c.Grid.Nx)*c.Grid.Dx/2+margin, float64(c.Grid.Ny)*c.Grid.Dx/2+margin
	const pieces = 100 // along the longest side
	const under = 1.0  // m
	s := d.ground.surface([2]float64{lo[0], lo[1]}, [2]float64{hi[0], hi[1]}, math.Max(out.Length, out.Width)/pieces)
	for _, t := range s.tris {
		tri, inside := [3][3]float64{}, true
		for k, p := range t {
			tri[k] = back(p)
			if margin >= 0 && math.Abs(tri[k][0]) < hx && math.Abs(tri[k][1]) < hy {
				tri[k][2] -= under
			} else {
				inside = false
			}
		}
		if !inside {
			out.Ground.Triangles = append(out.Ground.Triangles, tri)
		}
	}
	return out
}
