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
