package cfd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLESCase(t *testing.T) {
	steady, m := testModel(), testModel()
	m.Cases.Method = MethodLES
	if steady.Cases.Hash() == m.Cases.Hash() || strings.Contains(steady.Cases.Hash(), "les") {
		t.Fatal("the transient cases are other cases")
	}
	dir := ""
	var tools []string
	running := 0
	r, err := Run(context.Background(), m, Options{Threads: 4, Work: t.TempDir(), Keep: true, Command: func(_ context.Context, d string, log io.Writer, tool string, args ...string) error {
		running++
		defer func() { running-- }()
		if running > 1 {
			return errors.New("two transient cases at a time")
		}
		if dir == "" {
			dir = d
		}
		if d == dir {
			tools = append(tools, strings.Join(append([]string{tool}, args...), " "))
		}
		if tool == "checkMesh" {
			fmt.Fprintln(log, "    cells:            1234")
		}
		if tool != "mpirun" {
			return nil
		}
		f := newFrame(m.Cases.Grid, 0)
		s := buildingsIn(&m.Cases, f)
		var direction float64
		fmt.Sscanf(filepath.Base(d), "dir_%f", &direction)
		f = newFrame(m.Cases.Grid, direction)
		s = buildingsIn(&m.Cases, f)
		plan := newLESPlan(&m.Cases, newDomain(&m.Cases, f, s), s)
		fmt.Fprint(log, strings.Repeat("Time = 1\nExecutionTime = 2 s\n", plan.end))
		out := filepath.Join(d, "postProcessing", "gridSample", "812.5")
		if err := os.MkdirAll(out, 0o755); err != nil {
			return err
		}
		points, err := os.ReadFile(filepath.Join(d, "system", "points"))
		if err != nil {
			return err
		}
		var b strings.Builder
		for line := range strings.SplitSeq(string(points), "\n") {
			if line = strings.Trim(strings.TrimSpace(line), "()"); strings.Count(line, " ") == 2 {
				b.WriteString(line + " 1 0 0 0.04 9 9 0.03 9 0.01\n")
				if strings.HasSuffix(line, "0.0000 1.7500") { // between two processes: twice
					b.WriteString(line + " 1 0 0 0.04 9 9 0.03 9 0.01\n")
				}
			}
		}
		return os.WriteFile(filepath.Join(out, "grid_UMean_UPrime2Mean.xy"), []byte(b.String()), 0o644)
	}})
	if err != nil {
		t.Fatal(err)
	}
	want := "blockMesh; surfaceFeatureExtract; snappyHexMesh -overwrite; checkMesh -constant; setExprFields; decomposePar; mpirun --bind-to none --oversubscribe -np 4 pimpleFoam -parallel"
	if got := strings.Join(tools, "; "); got != want {
		t.Fatalf("tools %s", got)
	}
	if u := r.U[0][0][7*35+5]; !near(float64(u), 5, 1e-5) {
		t.Fatalf("u %g", u)
	}
	for _, name := range []string{"0/k", "0/omega"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			t.Errorf("%s is of the steady case", name)
		}
	}
	// k is half the trace
	c := &m.Cases
	_, _, k, missing, err := readSamples(dir, c, newFrame(c.Grid, 0), nil, false)
	if err != nil || missing != 0 || !near(float64(k[0][0]), 0.04, 1e-6) {
		t.Fatalf("k %v, %d missing, %v", k[0][0], missing, err)
	}
	// the lists of the inlet have the same length, and its wind is 1 m/s at 10 m
	count := func(name string) string {
		data, err := os.ReadFile(filepath.Join(dir, "constant", "boundaryData", "inlet", name))
		if err != nil {
			t.Fatal(err)
		}
		n, _, _ := strings.Cut(string(data), "\n")
		if strings.Count(string(data), "\n") != 3+atoi(t, n) {
			t.Errorf("%s says %s", name, n)
		}
		return n
	}
	if n := count("points"); n != count("0/U") || n != count("0/R") {
		t.Error("the lists of the inlet")
	}
	if u := logWind(0.3, 10); !near(u, 1, 1e-12) || logWind(0.3, -5) != 0 {
		t.Errorf("wind %g", u)
	}
}

func atoi(t *testing.T, s string) int {
	t.Helper()
	return int(math.Round(aijNumber(t, s)))
}

// TestLESTurbulence checks the turbulence of the inlet: that of the roughness, or the one given, whose stress it allows
func TestLESTurbulence(t *testing.T) {
	c := testModel().Cases
	c.Method, c.Roughness = MethodLES, 1.07
	c.Defaults()
	hash := c.Hash()
	ustar := 0.41 / math.Log((RefHeight+1.07)/1.07)
	near := func(name string, got, want float64) {
		t.Helper()
		if math.Abs(got-want) > 1e-9 {
			t.Errorf("%s: %g, not %g", name, got, want)
		}
	}
	su, sv, sw, shear := lesTurbulence(&c)
	near("u", su, 2.5*ustar)
	near("v", sv, 1.9*ustar)
	near("w", sw, 1.4*ustar)
	near("the stress", shear, ustar*ustar)
	c.InletTurbulence = []float64{0.27, 0.2, 0.16}
	if c.Hash() == hash {
		t.Error("another turbulence is another case")
	}
	if err := c.checkMethod(); err != nil {
		t.Error(err)
	}
	if su, sv, sw, _ = lesTurbulence(&c); su != 0.27 || sv != 0.2 || sw != 0.16 {
		t.Errorf("the turbulence given: %g %g %g", su, sv, sw)
	}
	f := newFrame(c.Grid, 0)
	s := buildingsIn(&c, f)
	if r := lesInlet(&c, newDomain(&c, f, s))["0/R"]; !strings.Contains(r, "(0.0729 0 -0.0302") || !strings.Contains(r, " 0.04 0 0.0256)") {
		t.Errorf("the stresses of the inlet: %.200s", r)
	}
	c.InletTurbulence = []float64{0.1, 0.1, 0.1}
	_, _, _, shear = lesTurbulence(&c)
	near("the stress of little turbulence", shear, 0.007)
}

func TestLESRefused(t *testing.T) {
	for name, change := range map[string]func(m *Model){
		"method":    func(m *Model) { m.Cases.Method = "dns" },
		"pressures": func(m *Model) { m.Cases.Method, m.Cases.Pressures = MethodLES, &Pressures{Buildings: []string{"L"}} },
		"terrain": func(m *Model) {
			m.Cases.Method, m.Cases.Terrain = MethodLES, &Terrain{X0: -20, Y0: -20, Dx: 100, Nx: 2, Ny: 2, Z: []float64{0, 0, 0, 0}}
		},
		"turbulence of a steady case": func(m *Model) { m.Cases.InletTurbulence = []float64{0.2, 0.2, 0.1} },
		"two turbulences":             func(m *Model) { m.Cases.Method, m.Cases.InletTurbulence = MethodLES, []float64{0.2, 0.2} },
		"no turbulence":               func(m *Model) { m.Cases.Method, m.Cases.InletTurbulence = MethodLES, []float64{0.2, 0, 0.1} },
	} {
		m := testModel()
		change(m)
		m.Cases.Defaults()
		if err := m.Check(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// the mesh at its limit, and a case that stops half way
	for cells, want := range map[int]string{49_000: "raise maxCells", 1234: "stopped at the step 1 of"} {
		m := testModel()
		m.Cases.Method, m.Cases.Directions = MethodLES, 1
		m.Times = nil
		_, err := Run(context.Background(), m, Options{Threads: 1, Command: func(_ context.Context, _ string, log io.Writer, tool string, _ ...string) error {
			switch tool {
			case "checkMesh":
				fmt.Fprintf(log, "    cells:            %d\n", cells)
			case "pimpleFoam":
				fmt.Fprintln(log, "Time = 0.4")
			}
			return nil
		}})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%d cells: %v", cells, err)
		}
	}
}

// TestOpenFOAMLES calculates a cube with coarse cells as a transient case: CFD_DOCKER=1 CFD_CPUS=4 go test ./cfd -run OpenFOAMLES
func TestOpenFOAMLES(t *testing.T) {
	docker := dockerFoam(t)
	m := &Model{
		Cases: Cases{
			Buildings: []Building{{Name: "cube", Footprint: [][2]float64{{-10, -10}, {10, -10}, {10, 10}, {-10, 10}}, Height: 20}},
			Grid:      Grid{X0: -60, Y0: -40, Dx: 5, Nx: 29, Ny: 17}, Directions: 1, CellSize: 2.5, MaxCells: 300_000, Method: MethodLES,
			Roughness: 0.1, Heights: []float64{2.5, 10},
		},
		Times: []Time{{T: 0, Speed: 10, Direction: 0}},
	}
	work, keep := os.Getenv("CFD_WORK"), true
	if work == "" {
		work, keep = t.TempDir(), false
	}
	r, err := Run(context.Background(), m, Options{Command: docker, Threads: aijProcesses(), Log: testLog{t}, Work: work, Keep: keep})
	if err != nil {
		t.Fatal(err)
	}
	// from the north: x across, -y along the wind; the cube over ±10
	g := m.Cases.Grid
	at := func(x, y float64, h int) (float64, float64) {
		k := int(math.Round((y-g.Y0)/g.Dx))*g.Nx + int(math.Round((x-g.X0)/g.Dx))
		return float64(r.U[0][h][k]), float64(r.V[0][h][k])
	}
	_, up := at(0, 40, 1)
	_, side := at(60, 0, 1)
	_, wake := at(0, -20, 0)
	_, corner := at(15, 0, 0)
	t.Logf("%+v; at 10 m, upstream %.2f and at the side %.2f m/s; at 2.5 m, the wake %.2f, by the wall %.2f", r.Cases, up, side, wake, corner)
	if !(side < -8.5 && side > -12) || !(up < -5) || !(wake > 0) || !(corner < -4) {
		t.Fatal("not the wind around a cube")
	}
}

// Each tenth of the steps is told once, whatever the pieces in which the output comes
func TestLESProgress(t *testing.T) {
	var out strings.Builder
	var told []int
	p := &solverProgress{w: &out, steps: 40, begin: time.Now(), tell: func(done int, left time.Duration) {
		if left < 0 {
			t.Errorf("%s left", left)
		}
		told = append(told, done)
	}}
	text := "deltaT = 1\n" + strings.Repeat("Time = 0.4\n\nExecutionTime = 2 s\nsmoothSolver: Time = no\n", 40)
	for k := 0; k < len(text); k += 5 {
		if n, err := p.Write([]byte(text[k:min(k+5, len(text))])); err != nil || n == 0 {
			t.Fatal(n, err)
		}
	}
	if out.String() != text || fmt.Sprint(told) != "[10 20 30 40 50 60 70 80 90]" {
		t.Fatalf("%v", told)
	}
}
