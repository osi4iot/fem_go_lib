//go:build mumps

package fem

import (
	"context"
	"math"
	"strings"
	"testing"
)

// withMumps runs f with every matrix factorised by MUMPS (run 0), then by the skyline (1).
func withMumps(f func(run int)) {
	defer func(w float64) { MumpsMinWork = w }(MumpsMinWork)
	MumpsMinWork = 0
	f(0)
	MumpsMinWork = math.Inf(1)
	f(1)
}

func cantileverBrick(analysis string) string {
	return `{"problem":"structural","mesh":{"brick":{"lx":1,"ly":1,"lz":4,"nx":2,"ny":2,"nz":8,"elemType":"HEXA8"}},
		"materials":{"m":{"E":2.1e11,"nu":0.3,"rho":7850}},"properties":[{"elements":"all","material":"m"}],
		"supports":[{"nodes":"bottom","fix":"fixed"}],"loads":[{"nodes":"top","fx":2e7}],"analysis":` + analysis + `}`
}

// Newton factorises its tangent again and again with the same entries: the analysis is kept.
func TestMumpsKeepsTheAnalysis(t *testing.T) {
	model := cantileverBrick(`{"type":"static","geometry":"nonlinear","increments":3}`)
	var ux [2]float64
	withMumps(func(run int) {
		a, f := mumpsAnalyses, mumpsFactorisations
		r := solve(t, model)
		ux[run] = r.Nodes["ux"][len(r.Nodes["ux"])-1]
		if run == 0 {
			if a, f = mumpsAnalyses-a, mumpsFactorisations-f; f < 6 || 3*a > f { // a few while the union grows
				t.Errorf("%d analyses for %d factorisations", a, f)
			}
		}
	})
	near(t, "ux", ux[0], ux[1], 1e-9)
}

// Factors freed for the budget, and those of a copy of a factorised matrix, are made again when they solve.
func TestMumpsFactorsMadeAgain(t *testing.T) {
	defer func(b int) { mumpsBudgetMB = b }(mumpsBudgetMB)
	mumpsBudgetMB = 1
	model := cantileverBrick(`{"type":"modal","modes":6}`)
	var f [2][]float64
	withMumps(func(run int) {
		for _, m := range solve(t, model).Modes {
			f[run] = append(f[run], m.F)
		}
	})
	if len(f[0]) != 6 || len(f[1]) != 6 {
		t.Fatal(f)
	}
	for i := range f[0] {
		near(t, "f", f[0][i], f[1][i], 1e-9)
	}

	defer func(w float64) { MumpsMinWork = w }(MumpsMinWork)
	MumpsMinWork = 0
	s := newSkyline[float64]([]int{0, 0, 1})
	for _, e := range [][3]float64{{0, 0, 4}, {0, 1, 1}, {1, 1, 3}, {1, 2, -1}, {2, 2, 2}} {
		s.add(int(e[0]), int(e[1]), e[2])
	}
	a := s.clone()
	if neg, err := s.factorise(context.Background()); err != nil || neg != 0 {
		t.Fatal(neg, err)
	}
	c := s.clone()
	for _, k := range []*skyline[float64]{s, c} {
		x := []float64{1, 2, 3}
		k.solve(x)
		if r := residual(a, x, []float64{1, 2, 3}); math.Abs(r[0])+math.Abs(r[1])+math.Abs(r[2]) > 1e-12 {
			t.Error(r)
		}
	}
}

// The harmonic analysis by zmumps (complex symmetric): one analysis for all the frequencies, the same amplitudes and
// phases as the skyline.
func TestMumpsHarmonic(t *testing.T) {
	model := strings.Replace(cantileverBrick(`{"type":"harmonic","method":"direct","frequencies":{"from":10,"to":200,"steps":8},
		"damping":{"rayleigh":{"alpha":2,"beta":1e-5}}}`), `"loads":`,
		`"output":{"history":[{"nodes":[0,40],"fields":["ux","uz"]}]},"loads":`, 1)
	var r [2]*Result
	withMumps(func(run int) {
		a, f := mumpsAnalyses, mumpsFactorisations
		r[run] = solveDyn(t, model)
		if run == 0 {
			if a, f = mumpsAnalyses-a, mumpsFactorisations-f; a != 1 || f != 9 {
				t.Errorf("%d analyses for %d factorisations", a, f)
			}
		}
	})
	ux := r[1].History[0] // at nodes 0 (held) and 40; uz is round-off
	if ux.Field != "ux" || len(r[1].Frequencies) != 9 || ux.Amplitude[8][1] == 0 {
		t.Fatal(ux.Field, len(r[1].Frequencies))
	}
	for i := range r[1].Frequencies {
		near(t, "amplitude", r[0].History[0].Amplitude[i][1], ux.Amplitude[i][1], 1e-9)
		near(t, "phase", r[0].History[0].Phase[i][1], ux.Phase[i][1], 1e-9)
	}
}

// Factorised by MUMPS, the matrices are kept sparse: far fewer values than the profile, and the same results.
func TestMumpsSparse(t *testing.T) {
	model := strings.NewReplacer(`"lz":4`, `"lz":1`, `"nx":2,"ny":2,"nz":8`, `"nx":6,"ny":6,"nz":6`).Replace(cantileverBrick(`{"type":"static"}`))
	m, err := ParseJSON([]byte(model))
	if err != nil {
		t.Fatal(err)
	}
	var ux [2]float64
	withMumps(func(run int) {
		e, err := EstimateModel(m, Options{})
		if err != nil {
			t.Fatal(err)
		}
		if want := map[int]string{0: "MUMPS", 1: "skyline"}[run]; e.Solver != want || (run == 0) != (e.Entries < e.Profile/2) {
			t.Errorf("%s: %d values of a profile of %d", e.Solver, e.Entries, e.Profile)
		}
		r := solve(t, model)
		ux[run] = r.Nodes["ux"][len(r.Nodes["ux"])-1]
	})
	near(t, "ux", ux[0], ux[1], 1e-9)
}

// With follower loads Newton counts the negative pivots of a tangent that is not symmetric, which only the L·U of the
// skyline gives: the estimate says so, with the profile and U and L beside it.
func TestMumpsEstimateFollowers(t *testing.T) {
	defer func(w float64) { MumpsMinWork = w }(MumpsMinWork)
	MumpsMinWork = 0
	model := `{"problem":"structural","elemType":"FRAME3D","nodes":[[0,0,0],[1,0,0]],"elements":[[0,1]],
		"materials":{"m":{"E":1e4,"nu":0.3}},"sections":{"s":{"A":100,"Iz":1e-4,"Iy":1e-4,"J":1e-4}},
		"supports":[{"nodes":0,"fix":"fixed"}],"loads":[{"nodes":1,"fy":3,"follower":true}],
		"analysis":{"type":"static","geometry":"nonlinear","frameDivisions":40,"increments":4}}`
	m, err := ParseJSON([]byte(model))
	if err != nil {
		t.Fatal(err)
	}
	e, err := EstimateModel(m, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if e.Solver != "skyline" || e.Entries != e.Profile || e.ElementsMB <= 0 ||
		math.Abs(e.MemoryMB-e.ElementsMB-float64(3*e.Profile)*8/(1<<20)) > 1e-9 {
		t.Errorf("%+v", e)
	}
	solve(t, model)
}

// The threads of MUMPS: those of the environment, or the processors up to a limit.
func TestMumpsTreeThreads(t *testing.T) {
	t.Setenv("OMP_NUM_THREADS", "")
	t.Setenv("OPENBLAS_NUM_THREADS", "")
	for cpus, want := range map[int]int{1: 1, 4: 4, 8: 8, 20: 8} {
		if n := mumpsTreeThreads(cpus); n != want {
			t.Errorf("%d processors: %d threads, not %d", cpus, n, want)
		}
	}
	t.Setenv("OPENBLAS_NUM_THREADS", "3")
	if n := mumpsTreeThreads(20); n != 3 {
		t.Errorf("OPENBLAS_NUM_THREADS=3: %d threads", n)
	}
	t.Setenv("OMP_NUM_THREADS", "12")
	if n := mumpsTreeThreads(20); n != 12 {
		t.Errorf("OMP_NUM_THREADS=12: %d threads", n)
	}
}

func TestQuotaOf(t *testing.T) {
	for limit, want := range map[string]int{"100000 100000\n": 1, "150000 100000": 2, "400000 100000": 4, "max 100000": 20, "": 20} {
		if n := quotaOf(limit, 20); n != want {
			t.Errorf("%q: %d processors, not %d", limit, n, want)
		}
	}
}

// The iterative solver changes the threads of OpenMP between the analysis of a matrix and its factorisation (Newton): MUMPS
// goes on with its own.
func TestMumpsAfterIterative(t *testing.T) {
	needIterative(t)
	defer func(w float64) { MumpsMinWork = w }(MumpsMinWork)
	MumpsMinWork = 0
	iterate := func() {
		if _, err := SolveJSON(context.Background(), []byte(iterativeBeam("iterative", "HEXA8", 3, 12, 0.3, heldBelow, `{"nodes":"top","fz":-500}`, "", "", "")), Options{MaxMemoryMB: 4000}); err != nil {
			t.Fatal(err)
		}
	}
	s := newSkyline[float64]([]int{0, 0, 1})
	for _, e := range [][3]float64{{0, 0, 4}, {0, 1, 1}, {1, 1, 3}, {1, 2, -1}, {2, 2, 2}} {
		s.add(int(e[0]), int(e[1]), e[2])
	}
	t.Setenv("OMP_NUM_THREADS", "3")
	rows, cols, values := mumpsEntries(s)
	for i := range rows {
		rows[i]--
		cols[i]--
	}
	m := newMumps(s.n, rows, cols, values, 2)
	defer m.free()
	for _, job := range []func() error{m.analyse, m.factorise, m.factorise} {
		if err := job(); err != nil {
			t.Fatal(err)
		}
		iterate()
	}
	b := []float64{5, 3, 1} // the matrix by (1, 1, 1)
	if err := m.solve(b); err != nil {
		t.Fatal(err)
	}
	for _, x := range b {
		near(t, "x", x, 1, 1e-12)
	}
}
