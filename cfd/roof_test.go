package cfd

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// a building of 20 × 10 m along x, 10 m high with a roof of 4 m
func roofBuilding(shape string) Building {
	return Building{Name: shape, Footprint: [][2]float64{{-10, -5}, {10, -5}, {10, 5}, {-10, 5}}, Height: 10,
		Roof: &Roof{Shape: shape, Height: 4, Direction: 90}}
}

func TestRoofShapes(t *testing.T) {
	at := func(shape string, x, y float64) float64 {
		b := roofBuilding(shape)
		return newRoofShape(b.Roof, footprint(b.Footprint)).at(x, y)
	}
	for _, c := range []struct {
		shape      string
		x, y, want float64
	}{
		{"gabled", 0, 0, 4}, {"gabled", 7, 0, 4}, {"gabled", 0, 5, 0}, {"gabled", 0, 2.5, 2},
		{"round", 0, 2.5, 4 * math.Sqrt(0.75)}, {"gambrel", 0, 3.5, 2.8},
		{"hipped", 0, 0, 4}, {"hipped", 5, 0, 4}, {"hipped", 10, 0, 0}, {"hipped", 7.5, 0, 2},
		{"mansard", 8.5, 0, 2.8},
		{"pyramidal", 0, 0, 4}, {"pyramidal", 5, 0, 2}, {"dome", 5, 0, 4 * math.Sqrt(0.75)},
		// skillion facing east: high on the west wall
		{"skillion", -10, 0, 4}, {"skillion", 10, 0, 0}, {"skillion", 0, 3, 2},
	} {
		if got := at(c.shape, c.x, c.y); math.Abs(got-c.want) > 1e-6 {
			t.Errorf("%s at (%g, %g): %.3f, not %.3f", c.shape, c.x, c.y, got, c.want)
		}
	}
	// across: the ridge of a gable across the long side
	b := roofBuilding("gabled")
	b.Roof.Across = true
	if h := newRoofShape(b.Roof, footprint(b.Footprint)).at(5, 0); math.Abs(h-2) > 1e-6 {
		t.Errorf("gabled across: %.3f", h)
	}
	// the checks
	for _, r := range []Roof{{Shape: "onion", Height: 2}, {Shape: "gabled", Height: 9.8}, {Shape: "gabled", Height: -1}} {
		bad := roofBuilding("gabled")
		bad.Roof = &r
		c := Cases{Buildings: []Building{bad}, Grid: Grid{X0: -20, Y0: -20, Dx: 5, Nx: 9, Ny: 9}}
		c.Defaults()
		if err := (&Model{Cases: c}).Check(); err == nil {
			t.Errorf("%+v: not refused", r)
		}
	}
}

// The solid of a sloped building is closed and outwards: its volume is that of the walls and of the roof
func TestSlopedSolid(t *testing.T) {
	for shape, roof := range map[string]float64{"gabled": 400, "skillion": 400, "hipped": 4 * 10 / 6.0 * (2*20 + 10), "pyramidal": 4 * 200 / 3.0} {
		c := &Cases{Buildings: []Building{roofBuilding(shape)}, Grid: Grid{X0: -20, Y0: -20, Dx: 5, Nx: 9, Ny: 9}, CellSize: 0.5}
		c.Defaults()
		s := buildingsIn(c, newFrame(c.Grid, 30))
		want := 200*(6+below) + roof
		// the pieces follow the roof only at their points: some cubic metres between them on the hips
		if v := s.volume(); math.Abs(v-want) > 0.01*want {
			t.Errorf("%s: volume %.1f, not %.1f", shape, v, want)
		}
		if !near(s.max[2], 10, 1e-9) {
			t.Errorf("%s: top %.2f", shape, s.max[2])
		}
	}
}

// The points of a gabled roof follow its slopes, with their areas over them; those of a surface face outwards
func TestSlopedAndSurfacePoints(t *testing.T) {
	tank := cylinder("tank", 30, 0, 5, 8, 24)
	// turned inwards: the points must face out all the same
	for k := range tank.Triangles {
		tank.Triangles[k][1], tank.Triangles[k][2] = tank.Triangles[k][2], tank.Triangles[k][1]
	}
	c := &Cases{Buildings: []Building{roofBuilding("gabled")}, Surfaces: []Surface{tank}, Grid: Grid{X0: -20, Y0: -20, Dx: 5, Nx: 13, Ny: 9},
		CellSize: 0.5, Pressures: &Pressures{Buildings: []string{"gabled", "tank"}, Spacing: 1}}
	c.Defaults()
	if err := (&Model{Cases: *c}).Check(); err != nil {
		t.Fatal(err)
	}
	points, _ := pressurePoints(c)
	var roof, south, walls, side float64
	outward := true
	for _, p := range points {
		switch {
		case p.Building == 0 && p.Facet == 4:
			roof += p.Area
			if p.Y < 0 {
				south += p.Area
				if !(p.Normal[1] < -0.5 && p.Normal[2] > 0.7) {
					t.Fatalf("a point of the south slope: %+v", p)
				}
			}
		case p.Building == 0:
			walls += p.Area
		default:
			// the radial part of the normal looks away from the axis of the tank
			if p.Normal[2] == 0 {
				side += p.Area
				outward = outward && (p.X-30)*p.Normal[0]+p.Y*p.Normal[1] > 0
			}
			if p.Z < 0 || p.Z > 8 {
				t.Fatalf("a point of the tank from its base: %+v", p)
			}
		}
	}
	slope := 20 * math.Hypot(5, 4)
	wallsArea := 2*20*6 + 2*(10*6+10*4/2.0)
	if math.Abs(roof-2*slope) > 0.01*roof || math.Abs(south-slope) > 0.06*slope || math.Abs(walls-wallsArea) > 0.03*wallsArea {
		t.Fatalf("roof %.1f (south %.1f), walls %.1f: not %.1f and %.1f", roof, south, walls, 2*slope, wallsArea)
	}
	if want := 24 * 2 * 5 * math.Sin(math.Pi/24) * 8; !outward || math.Abs(side-want) > 1e-6*want {
		t.Fatalf("the side of the tank: %.2f, not %.2f; outward %v", side, want, outward)
	}
}

// cylinder is a closed cylinder of n sides, outwards
func cylinder(name string, cx, cy, r, h float64, n int) Surface {
	s := Surface{Name: name}
	for k := range n {
		a := 2 * math.Pi * float64(k) / float64(n)
		s.Points = append(s.Points, [3]float64{cx + r*math.Cos(a), cy + r*math.Sin(a), 0}, [3]float64{cx + r*math.Cos(a), cy + r*math.Sin(a), h})
	}
	s.Points = append(s.Points, [3]float64{cx, cy, 0}, [3]float64{cx, cy, h})
	bottom, top := 2*n, 2*n+1
	for k := range n {
		i, j := 2*k, 2*((k+1)%n)
		s.Triangles = append(s.Triangles, [3]int{i, j, j + 1}, [3]int{i, j + 1, i + 1}, [3]int{bottom, j, i}, [3]int{top, i + 1, j + 1})
	}
	return s
}

// TestOpenFOAMRoofs: the wind from the south on a gabled warehouse and a round tank (CFD_DOCKER=1): the slope that
// faces it pushed less than the one behind sucked, and the tank pushed in front and sucked at its sides
func TestOpenFOAMRoofs(t *testing.T) {
	docker := dockerFoam(t)
	b := roofBuilding("gabled")
	b.Roof.Height = 5 // 45°
	m := &Model{
		Cases: Cases{
			Buildings: []Building{b}, Surfaces: []Surface{cylinder("tank", 35, 0, 6, 10, 32)},
			Grid: Grid{X0: -30, Y0: -30, Dx: 5, Nx: 17, Ny: 13}, Directions: 4, CellSize: 0.75, MaxCells: 500_000, Iterations: 800,
			Pressures: &Pressures{Buildings: []string{"gabled", "tank"}, Spacing: 1.5},
		},
		Times: []Time{{T: 0, Speed: 10, Direction: 180}},
	}
	begin := time.Now()
	cache := t.TempDir()
	work, keep := os.Getenv("CFD_WORK"), true
	if work == "" {
		work, keep = t.TempDir(), false
	}
	if _, err := Run(context.Background(), m, Options{Command: docker, Threads: 1, Log: testLog{t}, Work: work, Keep: keep, Cache: cache}); err != nil {
		t.Fatal(err)
	}
	var files [][]byte
	for _, d := range m.Cases.DirectionsList() {
		data, err := os.ReadFile(filepath.Join(cache, CaseFile(d)))
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, data)
	}
	s, err := ReadPressureSet(files)
	if err != nil {
		t.Fatal(err)
	}
	cp, err := s.At(180)
	if err != nil {
		t.Fatal(err)
	}
	mean := map[string][2]float64{}
	add := func(key string, k int) {
		if !math.IsNaN(cp[k]) {
			v := mean[key]
			mean[key] = [2]float64{v[0] + cp[k]*s.Points[k].Area, v[1] + s.Points[k].Area}
		}
	}
	for k, p := range s.Points {
		switch {
		case p.Building == 0 && p.Facet == 4 && p.Normal[1] < -0.3:
			add("south slope", k)
		case p.Building == 0 && p.Facet == 4 && p.Normal[1] > 0.3:
			add("north slope", k)
		case p.Building == 1 && p.Normal[1] < -0.9 && p.Normal[2] == 0:
			add("tank front", k)
		case p.Building == 1 && math.Abs(p.Normal[0]) > 0.95 && p.Normal[2] == 0:
			add("tank sides", k)
		}
	}
	cps := map[string]float64{}
	for key, v := range mean {
		cps[key] = v[0] / v[1]
	}
	t.Logf("%.0f s; Cp %v", time.Since(begin).Seconds(), cps)
	if !(cps["south slope"] > cps["north slope"]) || !(cps["north slope"] < 0) || !(cps["tank front"] > 0.3) || !(cps["tank sides"] < -0.3) {
		t.Fatalf("Cp %v", cps)
	}
}
