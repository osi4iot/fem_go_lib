package cfd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeStart plays the steps of the start of a transient case, in the folders of its processes: false when it is not them
func fakeStart(dir string, parts ...string) (bool, error) {
	schemes, err := os.ReadFile(filepath.Join(dir, "system", "fvSchemes"))
	if err != nil || !strings.Contains(string(schemes), "div(phi,U) Gauss upwind;") || strings.Contains(string(schemes), "backward") {
		return false, err
	}
	for _, part := range parts {
		for _, at := range []string{"0", "0.05", "0.1/uniform"} {
			if err := os.MkdirAll(filepath.Join(dir, part, at), 0o755); err != nil {
				return true, err
			}
		}
		for _, name := range []string{"U", "p", "phi", "nut"} {
			if err := os.WriteFile(filepath.Join(dir, part, "0.1", name), []byte("started "+name), 0o644); err != nil {
				return true, err
			}
		}
	}
	return true, nil
}

// The fields of the start are the initial ones, and an invalid number says that the calculation diverged
func TestLESStart(t *testing.T) {
	dir := t.TempDir()
	if err := asInitial(dir); err == nil {
		t.Error("no fields: no error")
	}
	if err := writeFile(dir, "system/fvSchemes", "dictionary", lesFirstSchemes); err != nil {
		t.Fatal(err)
	}
	if ok, err := fakeStart(dir, "processor0", "processor1"); !ok || err != nil {
		t.Fatal(ok, err)
	}
	// (the last time is the one taken)
	if err := os.Remove(filepath.Join(dir, "processor1", "0.05")); err != nil {
		t.Fatal(err)
	}
	if err := asInitial(dir); err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{"processor0", "processor1"} {
		if data, _ := os.ReadFile(filepath.Join(dir, part, "0", "phi")); string(data) != "started phi" {
			t.Errorf("%s: phi %q", part, data)
		}
		if _, err := os.Stat(filepath.Join(dir, part, "0.1")); err == nil {
			t.Errorf("%s: the time of the start is still there", part)
		}
	}
	log := filepath.Join(dir, "log")
	if err := os.WriteFile(log, []byte("Time = 0.1\n\nTime = 0.2\n\n#1 Foam::sigFpe\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	err := toolError(270, "mpirun", log, exec.Command("sh", "-c", "exit 136").Run(), 0)
	if !strings.Contains(err.Error(), "at the step 2") || strings.Contains(err.Error(), "sigFpe") {
		t.Error(err)
	}
}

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
		if ok, err := fakeStart(d, "processor0", "processor1", "processor2", "processor3"); ok || err != nil {
			return err
		}
		if data, _ := os.ReadFile(filepath.Join(d, "processor3", "0", "U")); string(data) != "started U" {
			return errors.New("the fields of the start are not the initial ones")
		}
		control, err := os.ReadFile(filepath.Join(d, "system", "controlDict"))
		if err != nil {
			return err
		}
		if !strings.Contains(string(control), "functions") { // the trial of the time step
			fmt.Fprint(log, strings.Repeat("Courant Number mean: 0.1 max: 1\nTime = 1\n", lesTrial))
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
	want := "blockMesh; surfaceFeatureExtract; snappyHexMesh -overwrite; checkMesh -constant; setExprFields; decomposePar; mpirun --bind-to none --oversubscribe -np 4 pimpleFoam -parallel; mpirun --bind-to none --oversubscribe -np 4 pimpleFoam -parallel; mpirun --bind-to none --oversubscribe -np 4 pimpleFoam -parallel"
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
		"method":                      func(m *Model) { m.Cases.Method = "dns" },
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
		_, err := Run(context.Background(), m, Options{Threads: 1, Command: func(_ context.Context, d string, log io.Writer, tool string, _ ...string) error {
			switch tool {
			case "checkMesh":
				fmt.Fprintf(log, "    cells:            %d\n", cells)
			case "pimpleFoam":
				if ok, err := fakeStart(d, "."); ok || err != nil {
					return err
				}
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
			Roughness: 0.1, Heights: []float64{2.5, 10}, Pressures: &Pressures{Buildings: []string{"cube"}},
		},
		Times: []Time{{T: 0, Speed: 10, Direction: 0}},
	}
	work, keep := os.Getenv("CFD_WORK"), true
	if work == "" {
		work, keep = t.TempDir(), false
	}
	cache := t.TempDir()
	r, err := Run(context.Background(), m, Options{Command: docker, Threads: aijProcesses(), Log: testLog{t}, Work: work, Keep: keep, Cache: cache})
	if err != nil {
		t.Fatal(err)
	}
	// the evolution of the pressures, from the case file: its mean is that of the case, and it swings around it
	data, err := os.ReadFile(filepath.Join(cache, CaseFile(0)))
	if err != nil {
		t.Fatal(err)
	}
	s, err := ReadPressureSet([][]byte{data})
	if err != nil {
		t.Fatal(err)
	}
	off := 0.0
	for k := range s.Points {
		sum := 0.0
		for f := range s.series[0].frames {
			sum += s.series[0].at(f, len(s.Points), k)
		}
		off = math.Max(off, math.Abs(sum/float64(s.series[0].frames)-float64(s.Cp[0][k])))
	}
	e, err := PressureEvolution(boxModel(20, 20), s, Wind{Speed: 25}, Placement{X: -10, Y: -10}, nil, Evolution{})
	if err != nil {
		t.Fatal(err)
	}
	mean, err := PressureLoads(boxModel(20, 20), s, Wind{Speed: 25}, Placement{X: -10, Y: -10}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%d points, %d times every %.2f s, off the mean %.4f; %d instants of %.1f s from %.1f of %.1f s, the peak at %.1f", len(s.Points), s.series[0].frames, s.series[0].time,
		off, len(e.Instants), e.Instants[len(e.Instants)-1].Time, e.From, e.Of, e.Peak)
	t.Logf("the mean force %v", mean.Force)
	for k := 0; k < len(e.Instants); k += 5 {
		t.Logf("%.2f s: %v", e.Instants[k].Time, e.Instants[k].Force)
	}
	if off > 0.02 || e.Of < 20 {
		t.Fatal("not the evolution of the case")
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

// The time step of a transient case: that whose largest Courant number is about 1, by the one of its trial, with the same
// times
func TestLESStep(t *testing.T) {
	log := filepath.Join(t.TempDir(), "log")
	text := "Courant Number mean: 0 max: 9\n" + strings.Repeat("Courant Number mean: 0.2 max: 3\n", 20) + strings.Repeat("Courant Number mean: 0.1 max: 1.5\nCourant Number mean: 0.1 max: 1.7\n", 20)
	if err := os.WriteFile(log, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	co, peak := courant(log, 20)
	if !near(co, 1.6, 1e-9) || peak != 1.7 {
		t.Fatalf("Courant %g, peak %g", co, peak)
	}
	for co, want := range map[float64]float64{0: 1, 1.6: 0.625, 0.5: lesMostStep, 10: lesLeastStep, math.NaN(): 1} {
		if got := stepFactor(co); got != want {
			t.Errorf("a Courant number of %g changes the step by %g, not %g", co, got, want)
		}
	}
	p := lesPlan{dt: 0.4, start: 100, end: 1100}.scaled(0.5)
	if p.dt != 0.2 || p.start != 200 || p.end != 2200 {
		t.Fatalf("%+v", p)
	}
	if p.sampleEvery(100) != 5 || (lesPlan{end: 100_000}).sampleEvery(100) != 50 || (lesPlan{end: 100_000}).sampleEvery(50_000) != 250 {
		t.Fatal("the samples of the pressures")
	}
	if strings.Contains(p.control(0), "facetSeries") || !strings.Contains(p.control(10), "timeStart 40.1; writeControl timeStep; writeInterval 5;") {
		t.Fatal(p.control(10))
	}
}

// The pressures of a transient case along the time: from the mean of the reference, without the points out of the mesh
func TestCpSeries(t *testing.T) {
	dir := t.TempDir()
	at := filepath.Join(dir, "postProcessing", "facetSeries", "10.5")
	if err := os.MkdirAll(at, 0o755); err != nil {
		t.Fatal(err)
	}
	text := "# Probe 0 (1 2 3)\n# Probe 1 (1 2 3)  # Not Found\n#  Time\n"
	for k := range 40 {
		p := 0.5 // 0.5 ± 0.1 in the first half, 0.7 ± 0.1 in the second; the reference 0.1 ± 0.02
		if k >= 20 {
			p = 0.7
		}
		sign := float64(1 - 2*(k%2))
		text += fmt.Sprintf(" %d  %g  -1.79769e+307 %s\n", k+11, p+0.1*sign, strings.Repeat(fmt.Sprintf(" %g", 0.1+0.02*sign), lesReferenceAcross*lesReferenceUp))
	}
	if err := os.WriteFile(filepath.Join(at, "p"), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := readCpSeries(dir, 2)
	if err != nil {
		t.Fatal(err)
	}
	if s.samples != 40 || s.missing != 1 || !near(float64(s.mean[0]), 1, 1e-6) || !near(float64(s.high[0]), 1.4, 1e-6) || !near(float64(s.low[0]), 0.6, 1e-6) ||
		!near(float64(s.rms[0]), 2*math.Sqrt(0.02), 1e-6) || !math.IsNaN(float64(s.mean[1])) || !math.IsNaN(float64(s.high[1])) ||
		!near(*s.change, 0.4, 1e-4) || !near(*s.swing(), 0.8, 1e-4) || !near(s.referenceRms, 0.04, 1e-9) {
		t.Fatalf("%+v %g %g", s, *s.change, *s.swing())
	}
	// the evolution, from the mean of the reference
	if len(s.frames) != 80 || !near(s.frameTime, 1, 1e-9) || !near(float64(s.frames[0]), 1, 1e-6) || !near(float64(s.frames[2]), 0.6, 1e-6) || !math.IsNaN(float64(s.frames[1])) {
		t.Fatalf("%d values, %g s, %v", len(s.frames), s.frameTime, s.frames[:4])
	}
	if _, err := readCpSeries(dir, 3); err == nil {
		t.Fatal("other points")
	}
}

// Only some directions: the cases are those of all, and the winds must blow from them or between two of them
func TestOnlyDirections(t *testing.T) {
	cache := t.TempDir()
	calls := 0
	m := testModel()
	m.Only = []float64{270}
	if err := (&Model{Cases: m.Cases, Only: []float64{45}}).withDefaults().Check(); err == nil || !strings.Contains(err.Error(), "some of the 4") {
		t.Fatal(err)
	}
	run := func() (*Result, error) {
		return Run(context.Background(), m, Options{Command: fakeFoam(&calls), Cache: cache, Threads: 2})
	}
	if _, err := run(); err == nil || !strings.Contains(err.Error(), "315° needs the cases of 270°, 0°") {
		t.Fatal(err)
	}
	m.Times = m.Times[:1]
	r, err := run()
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Cases) != 1 || r.Cases[0].Direction != 270 {
		t.Fatalf("%+v", r.Cases)
	}
	// the others later: that one comes from the cache
	m.Only = []float64{0, 270}
	m.Times = testModel().Times
	if r, err = run(); err != nil || len(r.Cases) != 2 || r.Cases[0].Cached || !r.Cases[1].Cached {
		t.Fatalf("%v %+v", err, r)
	}
}

func (m *Model) withDefaults() *Model { m.Cases.Defaults(); return m }

// The file of a transient case keeps the peaks after the points, and the loads take them
func TestPeakLoads(t *testing.T) {
	c := &Cases{Buildings: []Building{{Name: "Nave", Footprint: [][2]float64{{0, 0}, {20, 0}, {20, 10}, {0, 10}}, Height: 8}},
		Directions: 4, CellSize: 1, Method: MethodLES, Pressures: &Pressures{Buildings: []string{"Nave"}}}
	points, spacing := pressurePoints(c)
	fill := func(x float32) []float32 {
		v := make([]float32, len(points))
		for k := range v {
			v[k] = x
		}
		return v
	}
	var files [][]byte
	for k, d := range []float64{90, 180} {
		x := float32(k)
		cd := &caseData{Info: CaseInfo{Direction: d}, Hash: "h", Nx: 2, Ny: 1, H: 1, u: [][]float32{{1, 1}}, v: [][]float32{{1, 1}}, k: [][]float32{{1, 1}},
			cp: fill(-0.5 - x), points: pointBlock(points, 0, 0), rms: fill(0.2), high: fill(0.4), low: fill(-2 - x),
			Pressure: &pressureHead{Points: len(points), Buildings: []string{"Nave"}, Spacing: spacing, Directions: 4, Method: MethodLES, Peaks: true, AverageTime: 900}}
		path := filepath.Join(t.TempDir(), "case")
		if err := cd.write(path); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, data)
	}
	s, err := ReadPressureSet(files)
	if err != nil || s.Method != MethodLES || s.AverageTime != 900 || s.Rms[1][3] != 0.2 {
		t.Fatal(err, s)
	}
	for _, x := range []struct {
		wind Wind
		want float64 // towards the inside
	}{{Wind{Direction: 90}, -0.5}, {Wind{Direction: 90, Peak: PeakPressure}, 0.4}, {Wind{Direction: 90, Peak: PeakSuction}, -2}, {Wind{Direction: 135, Peak: PeakSuction}, -2.5}} {
		x.wind.Speed = 10
		r, err := PressureLoads(boxModel(20, 10), s, x.wind, Placement{}, nil)
		if err != nil || !near(r.MaxPressure, 62.5*x.want, 0.01) || !near(r.MinPressure, 62.5*x.want, 0.01) {
			t.Errorf("%+v: %v %+v", x.wind, err, r)
		}
	}
	if _, err := PressureLoads(boxModel(20, 10), s, Wind{Speed: 10, Direction: 90, Peak: PeakSuction, Gust: 1.4}, Placement{}, nil); err == nil {
		t.Error("the peaks have the gusts")
	}
}

// Over a terrain: the ground has the walls of the case, the eddies and the times are those of the height of the buildings
// over their bases, and the reference is over the ground
func TestLESTerrain(t *testing.T) {
	c := &Cases{
		Buildings: []Building{{Name: "cube", Footprint: [][2]float64{{-5, -5}, {5, -5}, {5, 5}, {-5, 5}}, Height: 10, Base: 74}},
		Terrain:   hillTerrain(0, 0), Method: MethodLES,
		Grid: Grid{X0: -100, Y0: -100, Dx: 10, Nx: 21, Ny: 21}, Directions: 1, Heights: []float64{10}, MaxCells: 400_000,
	}
	c.Defaults()
	if err := (&Model{Cases: *c}).Check(); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	d, err := writeCase(dir, c, 0)
	if err != nil {
		t.Fatal(err)
	}
	s := buildingsIn(c, newFrame(c.Grid, 0))
	if err := writeLES(dir, c, d, s, 4); err != nil {
		t.Fatal(err)
	}
	if !(s.max[2] > 25) || lesHeight(c, s) != 10 || d.layerDist != 14 {
		t.Fatalf("the cube up to %.1f, %.1f high, the layer %.1f", s.max[2], lesHeight(c, s), d.layerDist)
	}
	if p := newLESPlan(c, d, s); !near(float64(p.end-p.start)*p.dt, 1200, p.dt) {
		t.Fatalf("%+v", p)
	}
	for name, want := range map[string]string{"0/U": `L uniform 25;`, "0/nut": `"(ground|terrain)" { type atmNutUWallFunction`, "0/p": `"(ground|terrain)"`, "system/setExprFieldsDict": "mag(pos().z()-(-"} {
		if data, err := os.ReadFile(filepath.Join(dir, name)); err != nil || !strings.Contains(string(data), want) {
			t.Errorf("%s: %v\n%s", name, err, data)
		}
	}
	for _, p := range lesReference(d, s) {
		if h := p[2] - d.ground.at(p[0], p[1]); h < RefHeight-1e-9 || p[2] >= d.max[2] {
			t.Errorf("a reference at %.1f over the ground", h)
		}
	}
}
