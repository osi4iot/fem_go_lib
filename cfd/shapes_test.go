package cfd

import (
	"math"
	"testing"
)

// what is drawn is what is meshed: the triangles of Shapes are those of buildingsIn in the same frame
func TestShapes(t *testing.T) {
	const x0, y0 = 700000.0, 4300000.0
	z := make([]float64, 30*30)
	for k := range z {
		z[k] = 20 + 0.1*float64(k%30)
	}
	c := Cases{Grid: Grid{X0: x0, Y0: y0, Dx: 5, Nx: 20, Ny: 20}, CellSize: 1,
		Buildings: []Building{
			{Name: "flat", Footprint: [][2]float64{{x0 + 10, y0 + 10}, {x0 + 30, y0 + 10}, {x0 + 30, y0 + 20}, {x0 + 10, y0 + 20}}, Height: 9, Base: 21},
			{Name: "gabled", Footprint: [][2]float64{{x0 + 50, y0 + 10}, {x0 + 70, y0 + 10}, {x0 + 70, y0 + 50}, {x0 + 50, y0 + 50}}, Height: 10, Base: 21,
				Roof: &Roof{Shape: "gabled", Height: 2}},
			{Name: "line", Footprint: [][2]float64{{x0, y0}, {x0 + 1, y0}}, Height: 3, Base: 21},
		},
		Surfaces: []Surface{{Name: "tetra", Points: [][3]float64{{x0, y0, 21}, {x0 + 5, y0, 21}, {x0, y0 + 5, 21}, {x0, y0, 26}},
			Triangles: [][3]int{{0, 2, 1}, {0, 1, 3}, {1, 2, 3}, {0, 3, 2}}}},
		Terrain: &Terrain{X0: x0 - 25, Y0: y0 - 25, Dx: 5, Nx: 30, Ny: 30, Z: z},
	}
	buildings, surfaces, ground := c.Shapes(20, 5)
	if len(buildings) != 3 || len(surfaces) != 1 || ground == nil || len(buildings[2].Triangles) != 0 {
		t.Fatalf("%d buildings, %d surfaces, ground %v", len(buildings), len(surfaces), ground != nil)
	}
	var drawn [][3][3]float64
	for _, s := range append(buildings, surfaces...) {
		drawn = append(drawn, s.Triangles...)
	}
	all := buildingsIn(&c, newFrame(c.Grid, 270))
	if len(drawn) != len(all.tris) {
		t.Fatalf("%d triangles drawn, %d meshed", len(drawn), len(all.tris))
	}
	for k, tri := range all.tris {
		for v := range 3 {
			for a := range 3 {
				if math.Abs(drawn[k][v][a]-tri[v][a]) > 1e-6 {
					t.Fatalf("the triangle %d: %v drawn, %v meshed", k, drawn[k], tri)
				}
			}
		}
	}
	// x is the east and y the north of the centre of the grid, and the ground is the terrain
	if p := drawn[0][0]; math.Abs(p[0]-(10-47.5)) > 1e-9 || math.Abs(p[1]-(10-47.5)) > 1e-9 {
		t.Fatalf("the first corner at %v", p)
	}
	for _, tri := range ground.Triangles {
		for _, p := range tri {
			if want := c.Terrain.at(p[0]+x0+47.5, p[1]+y0+47.5) - c.datum(); math.Abs(p[2]-want) > 1e-9 {
				t.Fatalf("the ground at %v is %g", p, want)
			}
		}
	}
	c.Terrain = nil
	if _, _, ground = c.Shapes(20, 5); ground != nil {
		t.Fatal("a flat ground has no triangles")
	}
}

// the domain drawn is the box of the case of the nearest direction, turned with its wind, and its faces look inwards
func TestShapesDomain(t *testing.T) {
	c := Cases{Grid: Grid{X0: 1000, Y0: 2000, Dx: 5, Nx: 20, Ny: 20}, CellSize: 1,
		Buildings: []Building{{Name: "a", Footprint: [][2]float64{{1040, 2040}, {1060, 2040}, {1060, 2050}, {1040, 2050}}, Height: 10}}}
	z := make([]float64, 30*30)
	for k := range z {
		z[k] = 20 + 0.1*float64(k%30)
	}
	for name, terrain := range map[string]*Terrain{"flat": nil, "terrain": {X0: 975, Y0: 1975, Dx: 5, Nx: 30, Ny: 30, Z: z}} {
		c.Terrain = terrain
		c.Defaults()
		d := c.Domain(263, 0) // of the 12 directions, 270: the wind goes to the east
		f := newFrame(c.Grid, 270)
		box := newDomain(&c, f, buildingsIn(&c, f))
		if d.Direction != 270 || math.Abs(d.Length-(box.max[0]-box.min[0])) > 1e-9 || math.Abs(d.Width-(box.max[1]-box.min[1])) > 1e-9 || d.Height != box.max[2] {
			t.Fatalf("%s: %g°, %g x %g x %g", name, d.Direction, d.Length, d.Width, d.Height)
		}
		// the faces of the cells of blockMesh; over the terrain, those of the lowest ones that are over the ground
		if len(d.Top.Triangles) != 2*box.n[0]*box.n[1] || (terrain == nil && len(d.Inlet.Triangles) != 2*box.n[1]*box.n[2]) || d.Cell != box.h0 {
			t.Fatalf("%s: %d triangles at the top, %d at the inlet, cells %v", name, len(d.Top.Triangles), len(d.Inlet.Triangles), box.n)
		}
		area := 0.0
		for _, tri := range d.Inlet.Triangles {
			a := vec(tri[0])
			n := vec(tri[1]).sub(a).cross(vec(tri[2]).sub(a))
			area += math.Sqrt(n[0]*n[0]+n[1]*n[1]+n[2]*n[2]) / 2
		}
		if math.Abs(area-d.Width*d.Height) > 1e-6*area {
			t.Fatalf("%s: the inlet has %g m2 of %g", name, area, d.Width*d.Height)
		}
		middle := [3]float64{(box.min[0] + box.max[0]) / 2, (box.min[1] + box.max[1]) / 2, d.Height / 2}
		for _, s := range []Shape{d.Inlet, d.Outlet, d.Sides, d.Top} {
			for _, tri := range s.Triangles {
				a, b, e := vec(tri[0]), vec(tri[1]), vec(tri[2])
				n, in := b.sub(a).cross(e.sub(a)), vec(middle).sub(a)
				if n[0]*in[0]+n[1]*in[1]+n[2]*in[2] <= 0 {
					t.Fatalf("%s: a triangle of %s looks outwards", name, s.Name)
				}
			}
		}
		for _, p := range d.Inlet.Triangles[0] {
			if math.Abs(p[0]-box.min[0]) > 1e-9 {
				t.Fatalf("%s: the inlet at %g, the west side at %g", name, p[0], box.min[0])
			}
		}
		if len(d.Ground.Triangles) == 0 {
			t.Fatalf("%s: no ground", name)
		}
		for _, tri := range d.Ground.Triangles {
			for _, p := range tri {
				if edge := math.Abs(p[0]-box.min[0]) < 1e-9 || math.Abs(p[1]-box.max[1]) < 1e-9; edge && p[2] != 0 {
					t.Fatalf("%s: the ground of the edge at %g", name, p[2])
				}
			}
		}
	}
	// the whole ground of a flat case
	c.Terrain = nil
	d, area := c.Domain(270, -1), 0.0
	for _, tri := range d.Ground.Triangles {
		n := vec(tri[1]).sub(vec(tri[0])).cross(vec(tri[2]).sub(vec(tri[0])))
		area += n[2] / 2
	}
	if math.Abs(area-d.Length*d.Width) > 1e-6*area {
		t.Fatalf("the ground has %g m2 of %g", area, d.Length*d.Width)
	}
	// a wind from the north enters by the north; 350 is nearer to 0 than to 330
	if d := c.Domain(350, 0); d.Direction != 0 || d.Inlet.Triangles[0][0][1] < 50 {
		t.Fatalf("%g°, the inlet at %v", d.Direction, d.Inlet.Triangles[0][0])
	}
}
