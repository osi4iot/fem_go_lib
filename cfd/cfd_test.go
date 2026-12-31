package cfd

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/osi4iot/fem_go_lib/geoset"
)

func near(a, b, tol float64) bool { return math.Abs(a-b) <= tol }

// an L of 30 × 20 m without a corner of 10 × 10, clockwise
var lShape = [][2]float64{{0, 0}, {0, 20}, {20, 20}, {20, 10}, {30, 10}, {30, 0}, {0, 0}}

func TestEarClip(t *testing.T) {
	p := footprint(lShape)
	if len(p) != 6 || polygonArea(p) <= 0 {
		t.Fatalf("footprint %v", p)
	}
	area := 0.0
	for _, tri := range earClip(p) {
		a := polygonArea([][2]float64{p[tri[0]], p[tri[1]], p[tri[2]]})
		if a <= 0 {
			t.Fatalf("a triangle clockwise or flat: %v", tri)
		}
		area += a
	}
	if !near(area, 500, 1e-9) {
		t.Fatalf("area %g, want 500", area)
	}
}

func TestBuildingsIn(t *testing.T) {
	c := &Cases{Buildings: []Building{{Footprint: lShape, Height: 12}}, Grid: Grid{X0: 0, Y0: 0, Dx: 5, Nx: 7, Ny: 5}}
	for _, d := range []float64{0, 37, 270} {
		s := buildingsIn(c, newFrame(c.Grid, d))
		if v := s.volume(); !near(v, 500*(12+below), 1e-6) {
			t.Fatalf("direction %g: volume %g, want %g (outwards)", d, v, 500*(12+below))
		}
		if !near(s.max[2], 12, 1e-12) || !near(s.min[2], -below, 1e-12) {
			t.Fatalf("heights %v %v", s.min, s.max)
		}
	}
}

func TestFrame(t *testing.T) {
	g := Grid{X0: 100, Y0: 200, Dx: 10, Nx: 3, Ny: 3}
	// from the west, the wind goes to the east: +x of the case is the east
	f := newFrame(g, 270)
	if x, y := f.to(120, 210); !near(x, 10, 1e-12) || !near(y, 0, 1e-12) {
		t.Fatalf("to %g %g", x, y)
	}
	if e, n := f.back(1, 0); !near(e, 1, 1e-12) || !near(n, 0, 1e-12) {
		t.Fatalf("back %g %g", e, n)
	}
	// from the north it goes to the south
	f = newFrame(g, 0)
	if e, n := f.back(1, 0); !near(e, 0, 1e-12) || !near(n, -1, 1e-12) {
		t.Fatalf("back %g %g", e, n)
	}
	// a point and back: the same vector
	f = newFrame(g, 123)
	x, y := f.to(g.X0+30, g.Y0+10)
	cx, cy := f.to(g.X0+10, g.Y0+10)
	if e, n := f.back(x-cx, y-cy); !near(e, 20, 1e-9) || !near(n, 0, 1e-9) {
		t.Fatalf("round trip %g %g", e, n)
	}
}

func TestNeighbours(t *testing.T) {
	d := []float64{0, 90, 180, 270}
	for _, c := range []struct {
		at   float64
		a, b int
		w    float64
	}{{0, 0, 1, 0}, {45, 0, 1, 0.5}, {315, 3, 0, 0.5}, {-45, 3, 0, 0.5}, {360, 0, 1, 0}} {
		a, b, w := neighbours(d, c.at)
		if a != c.a || b != c.b || !near(w, c.w, 1e-12) {
			t.Errorf("%g: %d %d %g", c.at, a, b, w)
		}
	}
}

// fakeFoam plays OpenFOAM: the flow is 1 m/s along +x of each case, and the first point of each height is inside a
// building (no sample)
func fakeFoam(calls *int) func(ctx context.Context, dir string, log io.Writer, tool string, args ...string) error {
	return func(ctx context.Context, dir string, log io.Writer, tool string, args ...string) error {
		*calls++
		switch tool {
		case "checkMesh":
			fmt.Fprintln(log, "    cells:            1234")
		case "simpleFoam":
			fmt.Fprintln(log, "Time = 1\nSolving for p, Initial residual = 0.5\nTime = 99\nSolving for p, Initial residual = 9e-05\nSIMPLE solution converged in 99 iterations")
			points, err := os.ReadFile(filepath.Join(dir, "system", "points"))
			if err != nil {
				return err
			}
			out := filepath.Join(dir, "postProcessing", "gridSample", "99")
			if err := os.MkdirAll(out, 0o755); err != nil {
				return err
			}
			f, err := os.Create(filepath.Join(out, "grid_k_U.xy"))
			if err != nil {
				return err
			}
			defer f.Close()
			w := bufio.NewWriter(f)
			k := 0
			for line := range strings.SplitSeq(string(points), "\n") {
				line = strings.Trim(strings.TrimSpace(line), "()")
				if strings.Count(line, " ") != 2 {
					continue
				}
				if k%35 != 0 {
					fmt.Fprintf(w, "%s 0.04 1 0 0\n", line)
				}
				k++
			}
			if err := w.Flush(); err != nil {
				return err
			}
			// the pressures: 0.5 outside the walls (the fourth point missing), 0.1 at the reference (Cp 0.8)
			facets, err := os.ReadFile(filepath.Join(dir, "system", "facetPoints"))
			if err != nil {
				return nil
			}
			out = filepath.Join(dir, "postProcessing", "facetSample", "99")
			if err := os.MkdirAll(out, 0o755); err != nil {
				return err
			}
			var lines []string
			for line := range strings.SplitSeq(string(facets), "\n") {
				if line = strings.Trim(strings.TrimSpace(line), "()"); strings.Count(line, " ") == 2 {
					lines = append(lines, line)
				}
			}
			var b strings.Builder
			for k, line := range lines {
				switch {
				case k == len(lines)-1:
					b.WriteString(line + " 0.1\n")
				case k != 3:
					b.WriteString(line + " 0.5\n")
				}
			}
			return os.WriteFile(filepath.Join(out, "facets_p.xy"), []byte(b.String()), 0o644)
		}
		return nil
	}
}

func testModel() *Model {
	return &Model{
		Cases: Cases{
			Buildings:  []Building{{Name: "L", Footprint: lShape, Height: 12}},
			Grid:       Grid{X0: -20, Y0: -20, Dx: 2, Nx: 35, Ny: 30},
			Directions: 4, MaxCells: 50_000, Iterations: 200,
		},
		Times: []Time{{T: 0, Speed: 5, Direction: 270}, {T: 3600, Speed: 2, Direction: 315}},
		// one at a corner, one at the first cell (inside a building at every height) and one outside the grid
		Probes: []Probe{{Name: "corner", X: -20 + 2*5, Y: -20 + 2*7}, {Name: "inside", X: -20, Y: -20}, {Name: "out", X: 500, Y: 0}},
	}
}

func TestRunWithCache(t *testing.T) {
	cache := t.TempDir()
	calls, cased := 0, 0
	m := testModel()
	shares := []float64{}
	r, err := Run(context.Background(), m, Options{Command: fakeFoam(&calls), Cache: cache, Threads: 2,
		OnProgress: func(share float64) { shares = append(shares, share) },
		OnCase:     func(file string, done, total int) { cased++ }})
	if err != nil {
		t.Fatal(err)
	}
	if calls != 4*5 || cased != 4 || len(r.Cases) != 4 || r.Cases[0].Cells != 1234 || !r.Cases[0].Converged || r.Cases[0].Iterations != 99 {
		t.Fatalf("calls %d, cases %d, %+v", calls, cased, r.Cases)
	}
	if len(shares) == 0 || !slices.IsSorted(shares) || shares[len(shares)-1] != 1 {
		t.Fatalf("the progress %v", shares)
	}
	if r.Cases[0].Missing != 2*30 {
		t.Fatalf("missing %d", r.Cases[0].Missing)
	}
	// from the west at 5 m/s: 5 m/s to the east; from the north-west at 2: the mix of the west and the north
	cell := 7*35 + 5
	if u, v := r.U[0][0][cell], r.V[0][0][cell]; !near(float64(u), 5, 1e-5) || !near(float64(v), 0, 1e-5) {
		t.Fatalf("time 0: %g %g", u, v)
	}
	if u, v := r.U[1][1][cell], r.V[1][1][cell]; !near(float64(u), 1, 1e-5) || !near(float64(v), -1, 1e-5) {
		t.Fatalf("time 1: %g %g", u, v)
	}
	if !math.IsNaN(float64(r.U[0][0][0])) || r.MaxSpeed[0] != 5 {
		t.Fatalf("the first cell %g, the greatest %v", r.U[0][0][0], r.MaxSpeed)
	}
	if p := r.Probes[0]; *p.Speed[1][0] != 1.41 || *p.Direction[1][0] != 315 || *p.Direction[0][1] != 270 {
		t.Fatalf("probe %+v", p)
	}
	if p := r.Probes[1]; p.Speed[0][0] != nil || p.Speed[1][1] != nil || r.Probes[2].Speed[0][0] != nil || len(r.Warnings) != 1 {
		t.Fatalf("probes %+v %+v, warnings %v", p, r.Probes[2], r.Warnings)
	}
	if _, err := json.Marshal(r.Probes); err != nil {
		t.Fatal(err)
	}
	// again: all from the cache, OpenFOAM not called
	calls = 0
	r2, err := Run(context.Background(), testModel(), Options{Command: func(context.Context, string, io.Writer, string, ...string) error {
		calls++
		return errors.New("not called")
	}, Cache: cache})
	if err != nil || calls != 0 || !r2.Cases[2].Cached || r2.U[1][1][cell] != r.U[1][1][cell] {
		t.Fatalf("from the cache: %v, %d calls", err, calls)
	}
	// other cases: not those of the cache
	m3 := testModel()
	m3.Cases.Roughness = 0.05
	if _, err := Run(context.Background(), m3, Options{Command: func(context.Context, string, io.Writer, string, ...string) error {
		return errors.New("blockMesh is not there")
	}, Cache: cache}); err == nil || !strings.Contains(err.Error(), "blockMesh failed") {
		t.Fatalf("other cases: %v", err)
	}
	// the geo set
	g := &geoset.Geo{Name: "cfd_wind", Grid: geoset.Grid{CRS: "EPSG:25830", Origin: [2]float64{-20, -20}, Dx: 2, Dy: 2, Nx: 35, Ny: 30},
		Start: "2026-12-23T10:00:00Z"}
	if err := CheckGeo(g, testModel()); err != nil {
		t.Fatal(err)
	}
	manifest, err := WriteGeoSet(t.TempDir(), g, r)
	if err != nil {
		t.Fatal(err)
	}
	if len(manifest.Times) != 2 || manifest.Times[1] != "2026-12-23T11:00:00Z" || manifest.Variables[0].Name != "wind_1_75m" || manifest.Variables[1].Name != "wind_10m" {
		t.Fatalf("manifest %+v", manifest)
	}
}

func TestCaseFiles(t *testing.T) {
	dir := t.TempDir()
	m := testModel()
	m.Cases.Defaults()
	d, err := writeCase(dir, &m.Cases, 45)
	if err != nil {
		t.Fatal(err)
	}
	// the domain: 5 H in front, 15 H behind, 6 H high, with the grid inside
	if d.max[2] < 72 || d.cells() > m.Cases.MaxCells || d.h0 != m.Cases.CellSize*math.Pow(2, float64(d.levels)) {
		t.Fatalf("domain %+v", d)
	}
	for _, name := range []string{"system/controlDict", "system/blockMeshDict", "system/snappyHexMeshDict", "system/points",
		"constant/triSurface/buildings.stl", "0/U", "0/p", "0/k", "0/omega", "0/nut", "0/include"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	data, _ := os.ReadFile(filepath.Join(dir, "0", "include"))
	if !strings.Contains(string(data), "Uref 1; Zref 10; z0 uniform 0.3;") {
		t.Fatalf("include: %s", data)
	}
	m.Cases.Directions = 37
	if err := m.Check(); err == nil {
		t.Fatal("37 directions")
	}
	m.Cases.Directions, m.Cases.Buildings = 12, nil
	if err := m.Check(); err == nil {
		t.Fatal("no buildings")
	}
}

func TestComfort(t *testing.T) {
	cache := t.TempDir()
	calls := 0
	m := testModel()
	m.Times = nil
	// from the west only, even from 0 to 20 m/s, over the ground of the cases
	hours := make([]float64, 20)
	for k := range hours {
		hours[k] = 5
	}
	zero := make([]float64, 20)
	m.Comfort = &Comfort{Roughness: 0.3, Bin: 1, Hours: [][]float64{zero, zero, zero, hours}}
	r, err := Run(context.Background(), m, Options{Command: fakeFoam(&calls), Cache: cache})
	if err != nil {
		t.Fatal(err)
	}
	c := r.Comfort
	// Lawson: the gust equivalent mean (1 + 3·√(2·0.04/3))/1.85 = 0.805 is below the mean, 1 m/s for 1 m/s: 5% of the time
	// above 19 m/s (uncomfortable), above 15 m/s 25% (unsafe), above 20 m/s never
	cell := 7*35 + 5
	if c.Criteria != CriteriaLawson || !c.Gusts || c.Factor != 1 || c.Speed5[0][cell] != 19 || c.Class[0][cell] != 5 || c.Safety[0][cell] != 1 ||
		c.Over5[0][cell] != 75 || !math.IsNaN(float64(c.Class[0][0])) {
		t.Fatalf("%+v: %g %g %g %g", c, c.Speed5[0][cell], c.Class[0][cell], c.Safety[0][cell], c.Over5[0][cell])
	}
	if p := c.Probes[0]; *p.Class[0] != 5 || c.Probes[1].Class[0] != nil || c.Probes[2].Speed5[1] != nil || c.Areas[0][4] != 1 || c.SafetyAreas[0][1] != 1 {
		t.Fatalf("probes %+v, areas %v %v", c.Probes, c.Areas, c.SafetyAreas)
	}
	// NEN 8100 with the climate over open land: the wind of the cases is 0.86 of it
	m2 := testModel()
	m2.Times = nil
	m2.Comfort = &Comfort{Criteria: CriteriaNen8100, Bin: 1, Hours: [][]float64{zero, zero, zero, hours}}
	r2, err := Run(context.Background(), m2, Options{Command: fakeFoam(&calls), Cache: cache})
	if err != nil {
		t.Fatal(err)
	}
	f := Factor(0.03, 0.3)
	if math.Abs(f-0.8668) > 1e-3 || math.Abs(float64(r2.Comfort.Speed5[0][cell])-19*f) > 0.01 || r2.Comfort.Class[0][cell] != 5 || r2.Comfort.Safety[0][cell] != 2 {
		t.Fatalf("factor %g, %g %g %g", f, r2.Comfort.Speed5[0][cell], r2.Comfort.Class[0][cell], r2.Comfort.Safety[0][cell])
	}
	g := &geoset.Geo{Name: "cfd_comfort", Grid: geoset.Grid{CRS: "EPSG:25830", Origin: [2]float64{-20, -20}, Dx: 2, Dy: 2, Nx: 35, Ny: 30},
		Start: "2026-12-23T10:00:00Z"}
	if err := CheckGeo(g, m2); err != nil {
		t.Fatal(err)
	}
	manifest, err := WriteComfortSet(t.TempDir(), g, r2.Comfort)
	if err != nil || len(manifest.Times) != 1 || len(manifest.Variables) != 8 || manifest.Variables[4].Name != "comfort_10m" {
		t.Fatalf("%v %+v", err, manifest)
	}
	// a case of the first version (u and v, no k): the mean wind, with a warning
	head, _ := json.Marshal(caseData{Info: CaseInfo{Direction: 0}, Hash: m.Cases.Hash(), Nx: 35, Ny: 30, H: 2})
	var b bytes.Buffer
	b.Write(caseMagicV1)
	binary.Write(&b, binary.LittleEndian, uint32(len(head)))
	b.Write(head)
	for range 4 {
		binary.Write(&b, binary.LittleEndian, make([]float32, 35*30))
	}
	if err := os.WriteFile(filepath.Join(cache, CaseFile(0)), b.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	if cd := readCase(filepath.Join(cache, CaseFile(0)), m.Cases.Hash(), 35*30, 2); cd == nil || cd.k != nil {
		t.Fatal("a case of the first version")
	}
	m3 := testModel()
	m3.Times = nil
	m3.Comfort = &Comfort{Roughness: 0.3, Bin: 1, Hours: [][]float64{zero, zero, zero, hours}}
	r3, err := Run(context.Background(), m3, Options{Command: fakeFoam(&calls), Cache: cache})
	if err != nil || r3.Comfort.Gusts || len(r3.Warnings) == 0 {
		t.Fatalf("%v %+v", err, r3.Warnings)
	}
	// a job of comfort has no times
	m4 := testModel()
	m4.Comfort = &Comfort{Bin: 1, Hours: [][]float64{hours}}
	m4.Cases.Defaults()
	if err := m4.Check(); err == nil {
		t.Fatal("comfort with times")
	}
	m4.Times, m4.Comfort.Hours = nil, [][]float64{{0, 0}}
	if err := m4.Check(); err == nil {
		t.Fatal("a climate without hours")
	}
}

// a box of shells over the building Nave (20 × 10 × 8 m), lx along its x, without the floor
func boxModel(lx, ly float64) map[string]any {
	return map[string]any{"problem": "structural",
		"mesh":       map[string]any{"box": map[string]any{"lx": lx, "ly": ly, "lz": 8.0, "cell": 2.0, "faces": []any{"top", "front", "back", "left", "right"}}},
		"materials":  map[string]any{"c": map[string]any{"E": 3e10, "nu": 0.2}},
		"sections":   map[string]any{"s": map[string]any{"t": 0.2}},
		"properties": []any{map[string]any{"elements": "all", "material": "c", "section": "s"}},
		"supports":   []any{map[string]any{"nodes": map[string]any{"z": 0.0}, "fix": "fixed"}}}
}

func TestPressures(t *testing.T) {
	cache := t.TempDir()
	calls := 0
	m := &Model{
		Cases: Cases{
			Buildings: []Building{{Name: "Nave", Footprint: [][2]float64{{0, 0}, {20, 0}, {20, 10}, {0, 10}}, Height: 8},
				{Name: "other", Footprint: [][2]float64{{40, 0}, {50, 0}, {50, 10}, {40, 10}}, Height: 6}},
			Grid:       Grid{X0: -20, Y0: -20, Dx: 4, Nx: 25, Ny: 13},
			Directions: 4, MaxCells: 50_000, Iterations: 200,
			Pressures: &Pressures{Buildings: []string{"Nave"}, CRS: "EPSG:25830"},
		},
		Times: []Time{{T: 0, Speed: 5, Direction: 270}},
	}
	if _, err := Run(context.Background(), m, Options{Command: fakeFoam(&calls), Cache: cache}); err != nil {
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
	// points 2 m apart: the walls of 20 and 10 m by 8 m, 10·4 and 5·4 points each, and the roof 10·5
	if len(s.Points) != 2*40+2*20+50 || s.CRS != "EPSG:25830" || s.Spacing != 2 || len(s.Directions) != 4 || s.Buildings[0] != "Nave" {
		t.Fatalf("%d points, %+v", len(s.Points), s.Directions)
	}
	cp, err := s.At(300)
	if err != nil {
		t.Fatal(err)
	}
	if !math.IsNaN(cp[3]) || math.Abs(cp[0]-0.8) > 1e-6 || s.Points[0].Normal != [3]float64{0, -1, 0} || s.Points[0].Area != 4 {
		t.Fatalf("%v %+v", cp[:5], s.Points[0])
	}
	// the cases are read back for the winds as before
	if _, err := Run(context.Background(), m, Options{Command: func(context.Context, string, io.Writer, string, ...string) error {
		return errors.New("not called")
	}, Cache: cache}); err != nil {
		t.Fatal(err)
	}
	// a box of shells on the building: each face takes q · 0.8 inwards, the roof pushes down 0.8 · 62.5 · 200 N
	r, err := PressureLoads(boxModel(20, 10), s, Wind{Speed: 10, Direction: 270}, Placement{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if r.Faces != 340 || r.Loaded != 340 || r.Q != 62.5 || r.MaxPressure != 50 || r.MinPressure != 50 || math.Abs(r.Force[2]+10000) > 1 ||
		math.Abs(r.Force[0]) > 1 || math.Abs(r.Force[1]) > 1 || r.Loads[0]["p"] != -50.0 || len(r.Warnings) != 0 {
		t.Fatalf("%+v", r)
	}
	// turned: its y axis to the east, x to the south, from (0, 10); a gust and an inside Cp of -0.3
	r, err = PressureLoads(boxModel(10, 20), s, Wind{Speed: 10, Direction: 270, Gust: 1.2, Internal: -0.3}, Placement{Y: 10, Bearing: 90}, "all")
	if err != nil {
		t.Fatal(err)
	}
	if q := 0.5 * 1.25 * 144; r.Loaded != 340 || math.Abs(r.Q-q) > 0.01 || math.Abs(r.MaxPressure-q*1.1) > 0.01 {
		t.Fatalf("%+v", r)
	}
	// elsewhere, and only the roof
	if _, err := PressureLoads(boxModel(20, 10), s, Wind{Speed: 10}, Placement{X: 500}, nil); err == nil || !strings.Contains(err.Error(), "place the model") {
		t.Fatal(err)
	}
	if r, err := PressureLoads(boxModel(20, 10), s, Wind{Speed: 10}, Placement{}, "top"); err != nil || r.Faces != 100 {
		t.Fatal(err, r)
	}
	// a direction that is not calculated yet: the winds of the others have their loads
	some, err := ReadPressureSet(files[:3])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := PressureLoads(boxModel(20, 10), some, Wind{Speed: 10, Direction: 200}, Placement{}, nil); err == nil || !strings.Contains(err.Error(), "needs the cases of 180°, 270°, and those of 0°, 90°, 180° are calculated") {
		t.Fatal(err)
	}
	if some.Has(180) != nil || some.Has(120) != nil || some.Has(270) == nil {
		t.Fatal("the winds of the directions calculated")
	}
	// the peaks are of the transient cases
	if _, err := PressureLoads(boxModel(20, 10), s, Wind{Speed: 10, Direction: 270, Peak: PeakSuction}, Placement{}, nil); err == nil || !strings.Contains(err.Error(), "transient") {
		t.Fatal(err)
	}
	m.Cases.Pressures.Buildings = []string{"nope"}
	if err := m.Check(); err == nil {
		t.Fatal("a building that is not there")
	}
}

// dockerFoam runs the tools of OpenFOAM in docker (CFD_IMAGE, opencfd/openfoam-run:2606 by default), each container
// with CFD_CPUS (1) and at most CFD_MEMORY (2g); it skips the test without CFD_DOCKER
func dockerFoam(t *testing.T) func(ctx context.Context, dir string, log io.Writer, tool string, args ...string) error {
	if os.Getenv("CFD_DOCKER") == "" {
		t.Skip("CFD_DOCKER=1 runs OpenFOAM in docker (opencfd/openfoam-run:2606)")
	}
	image := os.Getenv("CFD_IMAGE")
	if image == "" {
		image = "opencfd/openfoam-run:2606"
	}
	uid := fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid())
	mem := os.Getenv("CFD_MEMORY")
	if mem == "" {
		mem = "2g"
	}
	cpus := os.Getenv("CFD_CPUS")
	if cpus == "" {
		cpus = "1"
	}
	return func(ctx context.Context, dir string, log io.Writer, tool string, args ...string) error {
		// killing the client leaves the container running
		name := fmt.Sprintf("cfd-test-%d-%d", os.Getpid(), time.Now().UnixNano())
		cmd := exec.CommandContext(ctx, "docker", append([]string{"run", "--rm", "--name=" + name, "--cpus=" + cpus, "--shm-size=1g", "-e", "HOME=/tmp", "--memory=" + mem, "--memory-swap=" + mem, "-u", uid, "-v", dir + ":" + dir, "-w", dir,
			"--entrypoint", "openfoam", image, tool}, args...)...)
		cmd.Stdout, cmd.Stderr = log, log
		cmd.Cancel = func() error { return exec.Command("docker", "kill", name).Run() }
		return cmd.Run()
	}
}

// TestOpenFOAM calculates a cube with OpenFOAM in docker: CFD_DOCKER=1 go test ./cfd -run OpenFOAM
func TestOpenFOAM(t *testing.T) {
	docker := dockerFoam(t)
	// a cube of 20 m, the grid of 5 m around it
	m := &Model{
		Cases: Cases{
			Buildings: []Building{{Name: "cube", Footprint: [][2]float64{{-10, -10}, {10, -10}, {10, 10}, {-10, 10}}, Height: 20}},
			Grid:      Grid{X0: -60, Y0: -60, Dx: 5, Nx: 41, Ny: 25}, Directions: 4, CellSize: 1.25, MaxCells: 300_000, Iterations: 600,
			Pressures: &Pressures{Buildings: []string{"cube"}, Spacing: 2.5},
		},
		Times: []Time{{T: 0, Speed: 10, Direction: 270}},
	}
	begin := time.Now()
	// CFD_WORK keeps the folders of the cases there
	work, keep := os.Getenv("CFD_WORK"), true
	if work == "" {
		work, keep = t.TempDir(), false
	}
	cache := t.TempDir()
	r, err := Run(context.Background(), m, Options{Command: docker, Threads: 2, Log: testLog{t}, Work: work, Keep: keep, Cache: cache})
	if err != nil {
		t.Fatal(err)
	}
	g := m.Cases.Grid
	at := func(x, y float64, h int) (float64, float64) {
		k := int(math.Round((y-g.Y0)/g.Dx))*g.Nx + int(math.Round((x-g.X0)/g.Dx))
		return float64(r.U[0][h][k]), float64(r.V[0][h][k])
	}
	for _, x := range []float64{-60, -40, -20, 20, 40, 60, 100} {
		u0, _ := at(x, 0, 0)
		u1, _ := at(x, 0, 1)
		t.Logf("x %4.0f m: u %.2f m/s at 1.75 m, %.2f at 10 m", x, u0, u1)
	}
	speed := func(x, y float64) float64 { return math.Hypot(at(x, y, 0)) }
	// 10 m/s at 10 m upstream; at 1.75 m the profile gives 5 m/s, a little less 2.5 H before the cube
	up10, _ := at(-60, 0, 1)
	up := speed(-60, 0)
	// the corners speed it up, and behind it the wind turns back (the recirculation, some 2 H long)
	corner := math.Max(speed(-10, 15), speed(-10, -15))
	wake, _ := at(20, 0, 0)
	t.Logf("%.0f s, cases %+v; upstream %.2f m/s at 10 m and %.2f at 1.75 m, corner %.2f, wake %.2f", time.Since(begin).Seconds(), r.Cases, up10, up, corner, wake)
	if !near(up10, 10, 0.5) || !(up > 3.5 && up < 6) || !(corner > 1.5*up) || !(wake < 0) || !math.IsNaN(float64(r.U[0][0][12*41+12])) {
		t.Fatalf("upstream %.2f and %.2f, corner %.2f, wake %.2f", up10, up, corner, wake)
	}
	// the pressures on the cube, from the west: the facets 0 south, 1 east, 2 north, 3 west, 4 the roof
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
	mean, area := make([]float64, 5), make([]float64, 5)
	missing := 0
	for k, p := range s.Points {
		if math.IsNaN(cp[k]) {
			missing++
			continue
		}
		mean[p.Facet] += cp[k] * p.Area
		area[p.Facet] += p.Area
	}
	for k := range mean {
		mean[k] /= area[k]
	}
	t.Logf("Cp from the west (to U at 10 m): south %.2f, east (leeward) %.2f, north %.2f, west (windward) %.2f, roof %.2f; %d of %d points missing",
		mean[0], mean[1], mean[2], mean[3], mean[4], missing, len(s.Points))
	if !(mean[3] > 0.3 && mean[3] < 1.5) || !(mean[1] < 0 && mean[1] > -1.2) || !(mean[4] < 0) || !(mean[0] < 0) || missing > len(s.Points)/10 {
		t.Fatalf("Cp %v, %d missing", mean, missing)
	}
}

type testLog struct{ t *testing.T }

func (l testLog) Write(p []byte) (int, error) {
	l.t.Log(strings.TrimSpace(string(p)))
	return len(p), nil
}
