package cfd

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A canopy: a horizontal plate with points above (suction) and below (pressure) takes their difference upwards; with
// the points above only, the inside Cp stands for the side below
func TestTwoSidedShell(t *testing.T) {
	plate := map[string]any{"problem": "structural",
		"mesh":       map[string]any{"box": map[string]any{"lx": 4.0, "ly": 4.0, "lz": 1.0, "cell": 2.0, "faces": []any{"top"}}},
		"materials":  map[string]any{"c": map[string]any{"E": 2e11, "nu": 0.3}},
		"sections":   map[string]any{"s": map[string]any{"t": 0.01}},
		"properties": []any{map[string]any{"elements": "all", "material": "c", "section": "s"}},
		"supports":   []any{map[string]any{"nodes": map[string]any{"x": 0.0}, "fix": "fixed"}}}
	set := func(below bool) *PressureSet {
		s := &PressureSet{Spacing: 1, Directions: []float64{0}, Of: 1, Buildings: []string{"canopy"}}
		var cp []float32
		for x := 0.5; x < 4; x++ {
			for y := 0.5; y < 4; y++ {
				s.Points = append(s.Points, PressurePoint{X: x, Y: y, Z: 1.05, Normal: [3]float64{0, 0, 1}, Area: 1})
				cp = append(cp, -0.5)
				if below {
					s.Points = append(s.Points, PressurePoint{X: x, Y: y, Z: 0.95, Normal: [3]float64{0, 0, -1}, Area: 1})
					cp = append(cp, 0.3)
				}
			}
		}
		s.Cp = [][]float32{cp}
		return s
	}
	w := Wind{Speed: 10, Direction: 0, Internal: 0.2}
	q := 0.5 * 1.25 * 100
	for _, c := range []struct {
		below bool
		lift  float64 // the net upward pressure
	}{{true, 0.8 * q}, {false, 0.7 * q}} {
		r, err := PressureLoads(plate, set(c.below), w, Placement{}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if r.Loaded == 0 || math.Abs(r.Force[2]-c.lift*16) > 0.01*c.lift*16 || math.Abs(r.Force[0]) > 1 {
			t.Fatalf("below %v: %d loaded, force %v, not %.0f up", c.below, r.Loaded, r.Force, c.lift*16)
		}
	}
}

// slab is a closed box of triangles, outwards
func slab(name string, x0, y0, z0, x1, y1, z1 float64) Surface {
	s := Surface{Name: name}
	for _, z := range []float64{z0, z1} {
		for _, y := range []float64{y0, y1} {
			for _, x := range []float64{x0, x1} {
				s.Points = append(s.Points, [3]float64{x, y, z})
			}
		}
	}
	// the corners 0..7: x fastest, then y, then z
	s.Triangles = [][3]int{{0, 2, 3}, {0, 3, 1}, {4, 5, 7}, {4, 7, 6}, {0, 1, 5}, {0, 5, 4}, {2, 6, 7}, {2, 7, 3}, {0, 4, 6}, {0, 6, 2}, {1, 3, 7}, {1, 7, 5}}
	return s
}

// TestOpenFOAMCanopy: a canopy of 12 × 8 m at 5 m, open below, with the wind along it (CFD_DOCKER=1): both of its sides
// keep pressures, and a plate of shells in its place takes their difference
func TestOpenFOAMCanopy(t *testing.T) {
	docker := dockerFoam(t)
	m := &Model{
		Cases: Cases{
			Surfaces: []Surface{slab("canopy", -6, -4, 4.75, 6, 4, 5.25)},
			Grid:     Grid{X0: -20, Y0: -15, Dx: 2.5, Nx: 17, Ny: 13}, Directions: 4, CellSize: 0.25, MaxCells: 600_000, Iterations: 600,
			Pressures: &Pressures{Buildings: []string{"canopy"}, Spacing: 1},
		},
		Times: []Time{{T: 0, Speed: 10, Direction: 270}},
	}
	cache := t.TempDir()
	work, keep := os.Getenv("CFD_WORK"), true
	if work == "" {
		work, keep = t.TempDir(), false
	}
	begin := time.Now()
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
	cp, err := s.At(270)
	if err != nil {
		t.Fatal(err)
	}
	var top, bottom [2]float64
	for k, p := range s.Points {
		if math.IsNaN(cp[k]) {
			continue
		}
		switch {
		case p.Normal[2] > 0.9:
			top = [2]float64{top[0] + cp[k], top[1] + 1}
		case p.Normal[2] < -0.9:
			bottom = [2]float64{bottom[0] + cp[k], bottom[1] + 1}
		}
	}
	// a plate of shells at its mid-plane: 0.25 m over its base
	plate := map[string]any{"problem": "structural",
		"mesh":       map[string]any{"box": map[string]any{"lx": 12.0, "ly": 8.0, "lz": 0.25, "cell": 1.0, "faces": []any{"top"}}},
		"materials":  map[string]any{"c": map[string]any{"E": 2e11, "nu": 0.3}},
		"sections":   map[string]any{"s": map[string]any{"t": 0.01}},
		"properties": []any{map[string]any{"elements": "all", "material": "c", "section": "s"}},
		"supports":   []any{map[string]any{"nodes": map[string]any{"x": 0.0}, "fix": "fixed"}}}
	r, err := PressureLoads(plate, s, Wind{Speed: 10, Direction: 270}, Placement{X: -6, Y: -4}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%.0f s; Cp on top %.2f (%v points), below %.2f (%v); %d of %d shells loaded, force %v N",
		time.Since(begin).Seconds(), top[0]/top[1], top[1], bottom[0]/bottom[1], bottom[1], r.Loaded, r.Faces, r.Force)
	if top[1] == 0 || bottom[1] == 0 || r.Loaded < r.Faces/2 {
		t.Fatalf("top %v, bottom %v, loaded %d of %d", top, bottom, r.Loaded, r.Faces)
	}
}
