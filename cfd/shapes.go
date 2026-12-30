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
