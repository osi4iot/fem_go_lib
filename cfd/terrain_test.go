package cfd

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// hillTerrain is a round hill of 25 m on a plain at 50 m, its top at (cx, cy), 400 × 400 m in cells of 5 m
func hillTerrain(cx, cy float64) *Terrain {
	t := &Terrain{X0: -200, Y0: -200, Dx: 5, Nx: 81, Ny: 81}
	for j := range t.Ny {
		for i := range t.Nx {
			x, y := t.X0+float64(i)*t.Dx-cx, t.Y0+float64(j)*t.Dx-cy
			t.Z = append(t.Z, 50+25*math.Exp(-(x*x+y*y)/(2*50*50)))
		}
	}
	return t
}

func TestTerrainCase(t *testing.T) {
	c := &Cases{
		Buildings: []Building{{Name: "cube", Footprint: [][2]float64{{-5, -125}, {5, -125}, {5, -115}, {-5, -115}}, Height: 10, Base: 50}},
		Terrain:   hillTerrain(0, 0),
		Grid:      Grid{X0: -100, Y0: -100, Dx: 10, Nx: 21, Ny: 21}, Directions: 1, Heights: []float64{10, 30}, MaxCells: 400_000,
	}
	c.Defaults()
	if err := (&Model{Cases: *c}).Check(); err != nil {
		t.Fatal(err)
	}
	// the datum: the mean along the edge of the grid, a little over the plain
	datum := c.datum()
	if !(datum > 50 && datum < 55) {
		t.Fatalf("datum %.2f", datum)
	}
	dir := t.TempDir()
	d, err := writeCase(dir, c, 0)
	if err != nil {
		t.Fatal(err)
	}
	g := d.ground
	if g == nil {
		t.Fatal("no ground")
	}
	// the top of the hill in the core; flat at the edges of the domain
	f := newFrame(c.Grid, 0)
	x, y := f.to(0, 0)
	if top := g.at(x, y); !near(top, 75-datum, 0.01) {
		t.Fatalf("the top of the hill %.2f, not %.2f", top, 75-datum)
	}
	for _, p := range [][2]float64{{d.min[0] + 1, 0}, {d.max[0] - 1, 0}, {0, d.min[1] + 1}, {0, d.max[1] - 1}} {
		if z := g.at(p[0], p[1]); z != 0 {
			t.Fatalf("the ground at the edge (%.0f, %.0f) is %.2f", p[0], p[1], z)
		}
	}
	// the domain makes room for the band (6 times the relief) and starts under the ground
	if d.min[0] > -100-150 || d.min[2] >= -datum+50-d.h0/2 || d.max[2] < 75-datum+60 {
		t.Fatalf("domain %v %v, h0 %.2f", d.min, d.max, d.h0)
	}
	// the cube from its base, a metre into the ground
	s := buildingsIn(c, f)
	if !near(s.min[2], 50-datum-below, 1e-9) || !near(s.max[2], 60-datum, 1e-9) || s.tall != 10 {
		t.Fatalf("cube from %.2f to %.2f, tall %.2f", s.min[2], s.max[2], s.tall)
	}
	// the samples follow the ground
	pts := samplePoints(c, f, g)
	centre := 10*21 + 10
	if !near(pts[centre][2], 75-datum+10, 0.01) || !near(pts[21*21+centre][2], 75-datum+30, 0.01) {
		t.Fatalf("samples over the top at %.2f and %.2f", pts[centre][2], pts[21*21+centre][2])
	}
	// the files: the terrain, the ground of the grid, the patch terrain with the walls of the ground
	for _, name := range []string{"constant/triSurface/terrain.stl", "constant/triSurface/gridGround.stl"} {
		if info, err := os.Stat(filepath.Join(dir, name)); err != nil || info.Size() < 1000 {
			t.Fatalf("%s: %v", name, err)
		}
	}
	snappy, _ := os.ReadFile(filepath.Join(dir, "system", "snappyHexMeshDict"))
	nut, _ := os.ReadFile(filepath.Join(dir, "0", "nut"))
	if !strings.Contains(string(snappy), "terrain { level") || !strings.Contains(string(snappy), "gridGround { mode distance") ||
		!strings.Contains(string(nut), `"(ground|terrain)" { type atmNutkWallFunction`) {
		t.Fatalf("snappyHexMeshDict:\n%s\nnut:\n%s", snappy, nut)
	}
	// a base needs a terrain
	flat := *c
	flat.Terrain = nil
	if err := (&Model{Cases: flat}).Check(); err == nil {
		t.Fatal("a base without a terrain")
	}
	// and a flat case keeps its files as they were
	flat.Buildings = []Building{{Name: "cube", Footprint: c.Buildings[0].Footprint, Height: 10}}
	d, err = writeCase(t.TempDir(), &flat, 0)
	if err != nil || d.ground != nil || d.min[2] != 0 {
		t.Fatalf("flat: %v %v", err, d.min)
	}
}

// TestOpenFOAMTerrain: the wind over a hill speeds up at its top (CFD_DOCKER=1)
func TestOpenFOAMTerrain(t *testing.T) {
	docker := dockerFoam(t)
	m := &Model{
		Cases: Cases{
			Buildings: []Building{{Name: "cube", Footprint: [][2]float64{{-5, -125}, {5, -125}, {5, -115}, {-5, -115}}, Height: 10, Base: 50}},
			Terrain:   hillTerrain(0, 0),
			Grid:      Grid{X0: -100, Y0: -100, Dx: 10, Nx: 21, Ny: 21}, Directions: 1, Heights: []float64{10, 30}, CellSize: 2.5,
			MaxCells: 400_000, Iterations: 800,
		},
		Times: []Time{{T: 0, Speed: 10, Direction: 0}},
	}
	work, keep := os.Getenv("CFD_WORK"), true
	if work == "" {
		work, keep = t.TempDir(), false
	}
	r, err := Run(context.Background(), m, Options{Command: docker, Threads: 1, Log: testLog{t}, Work: work, Keep: keep, Cache: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	g := m.Cases.Grid
	speed := func(x, y float64, h int) float64 {
		k := int(math.Round((y-g.Y0)/g.Dx))*g.Nx + int(math.Round((x-g.X0)/g.Dx))
		return math.Hypot(float64(r.U[0][h][k]), float64(r.V[0][h][k]))
	}
	// from the north: upstream at the north edge of the grid, the top of the hill in the middle
	up, top := speed(0, 100, 0), speed(0, 0, 0)
	t.Logf("cases %+v; at 10 m above the ground: %.2f m/s upstream, %.2f at the top (%.2f), %.2f behind", r.Cases, up, top, top/up, speed(0, -100, 0))
	if !(up > 5 && up < 15) || !(top > 1.1*up) {
		t.Fatalf("upstream %.2f, top %.2f", up, top)
	}
}
