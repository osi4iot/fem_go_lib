package hydro

import (
	"context"
	"encoding/json"
	"math"
	"testing"
)

func flat(nx, ny int, z float64) Cells {
	c := make(Cells, nx*ny)
	for k := range c {
		c[k] = z
	}
	return c
}

func run(t *testing.T, m *Model) *Result {
	t.Helper()
	r, err := Run(context.Background(), m, Options{Threads: 2})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// A lake at rest over a bumpy bottom does not move (well balanced), and its volume stays.
func TestLakeAtRest(t *testing.T) {
	nx, ny := 40, 30
	z := make(Cells, nx*ny)
	for j := range ny {
		for i := range nx {
			z[j*nx+i] = 2*math.Sin(float64(i)/4)*math.Cos(float64(j)/5) + 0.3*float64(i%3)
		}
	}
	level := 1.5
	m := &Model{Nx: nx, Ny: ny, Dx: 10, Elevation: z, Manning: 0.03, InitialLevel: &level, Duration: 3600, OutputEvery: 600}
	r := run(t, m)
	last := r.Depth[len(r.Depth)-1]
	for k := range last {
		want := math.Max(0, level-z[k])
		if math.Abs(float64(last[k])-want) > 1e-6 {
			t.Fatalf("cell %d: depth %g, at rest %g", k, last[k], want)
		}
	}
	if math.Abs(r.Balance.Error) > 1e-6 || len(r.Times) != 7 {
		t.Fatalf("balance %+v, times %v", r.Balance, r.Times)
	}
}

// The water of an inflow into a closed basin stays, and it ends level.
func TestClosedBasinFills(t *testing.T) {
	nx, ny := 30, 20
	z := make(Cells, nx*ny)
	for j := range ny {
		for i := range nx {
			// a bowl
			x, y := float64(i-nx/2), float64(j-ny/2)
			z[j*nx+i] = 0.01 * (x*x + y*y)
		}
	}
	m := &Model{Nx: nx, Ny: ny, Dx: 20, Elevation: z, Manning: 0.03, Duration: 6 * 3600, OutputEvery: 3600,
		Inflows: []Inflow{{I: 2, J: 3, Hydrograph: []Point{{0, 5}, {3600, 5}, {3601, 0}}}}}
	r := run(t, m)
	// the step over the fall of the hydrograph takes it at its middle: a few m³ off
	want := 5*3600 + 5*0.5
	if math.Abs(r.Balance.Inflow-want) > 10 || math.Abs(r.Balance.Relative) > 1e-9 || r.Balance.Left != 0 {
		t.Fatalf("balance %+v, want inflow %g", r.Balance, want)
	}
	// level at the end: the depth plus the bottom of the wet cells is the same
	last := r.Depth[len(r.Depth)-1]
	lo, hi := math.Inf(1), math.Inf(-1)
	for k, h := range last {
		if h > 0.05 {
			e := float64(h) + z[k]
			lo, hi = math.Min(lo, e), math.Max(hi, e)
		}
	}
	if hi-lo > 0.01 {
		t.Fatalf("the water is not level: %g to %g", lo, hi)
	}
	if !(r.Arrival[nx/2+ny/2*nx] > 0) {
		t.Fatal("no arrival time at the bottom of the bowl")
	}
	// a probe at the bottom of the bowl and one at its rim, which the water does not reach
	m.Probes = []Probe{{Name: "bottom", I: nx / 2, J: ny / 2}, {Name: "rim", I: 0, J: 0}}
	probes := ProbeResults(m, r)
	bottom, rim := probes[0], probes[1]
	c := ny/2*nx + nx/2
	if len(bottom.Depth) != len(r.Times) || bottom.MaxDepth != math.Round(float64(r.MaxDepth[c])*1000)/1000 ||
		bottom.Arrival != float64(r.Arrival[c]) || bottom.Depth[len(r.Times)-1] < 0.5 {
		t.Fatalf("bottom %+v", bottom)
	}
	if rim.Arrival != -1 || rim.MaxDepth != 0 {
		t.Fatalf("rim %+v", rim)
	}
	m.Probes = []Probe{{I: nx, J: 0}}
	if m.Check() == nil {
		t.Fatal("a probe outside the grid passed")
	}
}

// The flood wave over a horizontal plane with friction (Hunter et al. 2005; the test of Bates et al. 2010 and de
// Almeida et al. 2012): with a speed u constant, h(x, t) = [7/3 n² u² (u t − x)]^(3/7) behind the front x = u t. It is
// the solution of the diffusive wave, without inertia: the local inertial scheme has it, as much as Fr² = u²/(g h),
// so the test is slow (with u = 1 m/s the front lags 7 %, as the inertia; with 0.2 m/s, 1.5 %).
func TestWaveOverPlane(t *testing.T) {
	const u, n = 0.2, 0.01
	nx, ny, dx := 200, 3, 5.0
	exact := func(x, t float64) float64 {
		if x >= u*t {
			return 0
		}
		return math.Pow(7.0/3*n*n*u*u*(u*t-x), 3.0/7)
	}
	var level []Point
	for s := 0.0; s <= 3600; s += 10 {
		level = append(level, Point{s, exact(0, s)})
	}
	m := &Model{Nx: nx, Ny: ny, Dx: dx, Elevation: flat(nx, ny, 0), Manning: n, Duration: 3600, OutputEvery: 3600,
		Boundaries: []Boundary{{Side: "west", Kind: "level", Level: level}}}
	r := run(t, m)
	h := r.Depth[len(r.Depth)-1]
	worst := 0.0
	front := 0.0
	for i := range nx {
		x := (float64(i) + 0.5) * dx
		got := float64(h[nx+i])
		if got > 0.01 {
			front = x
		}
		if x < 0.85*u*3600 {
			worst = math.Max(worst, math.Abs(got-exact(x, 3600))/exact(0, 3600))
		}
	}
	t.Logf("front %g m (exact %g), worst error behind it %.2f%% of h(0), steps %d", front, u*3600, 100*worst, r.Steps)
	if worst > 0.03 || math.Abs(front-u*3600) > 4*dx {
		t.Fatalf("the wave: worst error %.3g, front %g", worst, front)
	}
	if math.Abs(r.Balance.Relative) > 1e-9 {
		t.Fatalf("balance %+v", r.Balance)
	}
}

// Down a slope, an inflow becomes the normal depth of Manning: q = h^(5/3) S^(1/2) / n.
func TestNormalDepthOnSlope(t *testing.T) {
	nx, ny, dx := 120, 1, 10.0
	S, n, Q := 0.002, 0.03, 2.0
	z := make(Cells, nx)
	for i := range nx {
		z[i] = S * dx * float64(nx-i)
	}
	m := &Model{Nx: nx, Ny: ny, Dx: dx, Elevation: z, Manning: n, Duration: 6 * 3600, OutputEvery: 6 * 3600,
		Inflows:    []Inflow{{I: 0, J: 0, Hydrograph: []Point{{0, Q}}}},
		Boundaries: []Boundary{{Side: "east", Kind: "free", Slope: S}}}
	r := run(t, m)
	q := Q / dx
	want := math.Pow(q*n/math.Sqrt(S), 3.0/5)
	got := float64(r.Depth[0][nx/2])
	if len(r.Depth) > 1 {
		got = float64(r.Depth[len(r.Depth)-1][nx/2])
	}
	t.Logf("normal depth %.4f m, simulated %.4f m; left %.0f of %.0f m³", want, got, r.Balance.Left, r.Balance.Inflow)
	if math.Abs(got-want)/want > 0.02 {
		t.Fatalf("depth %g, normal %g", got, want)
	}
	if math.Abs(r.Balance.Relative) > 1e-9 {
		t.Fatalf("balance %+v", r.Balance)
	}
}

// Rain over a closed flat area raises the water as much as it rains; cells without elevation stay dry.
func TestRainAndWalls(t *testing.T) {
	nx, ny := 10, 10
	z := flat(nx, ny, 3)
	for j := range ny {
		z[j*nx+5] = math.NaN()
	}
	m := &Model{Nx: nx, Ny: ny, Dx: 5, Elevation: z, Manning: 0.02, Duration: 3600, OutputEvery: 1800,
		Rain: []Point{{0, 36}}}
	r := run(t, m)
	last := r.Depth[len(r.Depth)-1]
	for k, h := range last {
		if math.IsNaN(z[k]) {
			if !math.IsNaN(float64(h)) {
				t.Fatalf("a wall has water: %g", h)
			}
			continue
		}
		if math.Abs(float64(h)-0.036) > 1e-6 {
			t.Fatalf("cell %d: %g m after 36 mm", k, h)
		}
	}
	if math.Abs(r.Balance.Rain-0.036*90*25) > 1e-6 {
		t.Fatalf("rain %g", r.Balance.Rain)
	}
}

func TestCheckAndJSON(t *testing.T) {
	bad := []Model{
		{Nx: 0, Ny: 1, Dx: 1},
		{Nx: 2, Ny: 1, Dx: 1, Elevation: Cells{0}, Duration: 1},
		{Nx: 1, Ny: 1, Dx: 1, Elevation: Cells{math.NaN()}, Duration: 1},
		{Nx: 1, Ny: 1, Dx: 1, Elevation: Cells{0}, Duration: 1, Inflows: []Inflow{{I: 1}}},
		{Nx: 1, Ny: 1, Dx: 1, Elevation: Cells{0}, Duration: 1, Boundaries: []Boundary{{Side: "up", Kind: "free"}}},
		{Nx: 1, Ny: 1, Dx: 1, Elevation: Cells{0}, Duration: 1, Boundaries: []Boundary{{Side: "west", Kind: "level"}}},
		{Nx: 1, Ny: 1, Dx: 1, Elevation: Cells{0}, Duration: 10000, OutputEvery: 1},
	}
	for k, m := range bad {
		if m.Check() == nil {
			t.Errorf("model %d passed", k)
		}
	}
	var m Model
	if err := json.Unmarshal([]byte(`{"nx":2,"ny":1,"dx":5,"elevation":[1,null],"manning":0.03,"duration":60}`), &m); err != nil {
		t.Fatal(err)
	}
	if err := m.Check(); err != nil || !math.IsNaN(m.Elevation[1]) || m.OutputEvery != 60 || m.Alpha != 0.6 {
		t.Fatalf("%v %+v", err, m)
	}
	data, _ := json.Marshal(m.Elevation)
	if string(data) != "[1,null]" {
		t.Fatal(string(data))
	}
}

func TestCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	m := &Model{Nx: 10, Ny: 10, Dx: 1, Elevation: flat(10, 10, 0), Duration: 3600, Rain: []Point{{0, 10}}}
	if _, err := Run(ctx, m, Options{}); err == nil {
		t.Fatal("not stopped")
	}
}

// A column of water in the middle of a square spreads the same in the eight directions (x and y are alike), with the
// threads or without.
func TestSymmetry(t *testing.T) {
	n := 81
	depth := make(Cells, n*n)
	for j := range n {
		for i := range n {
			if math.Hypot(float64(i-n/2), float64(j-n/2)) < 6 {
				depth[j*n+i] = 2
			}
		}
	}
	m := &Model{Nx: n, Ny: n, Dx: 2, Elevation: flat(n, n, 0), Manning: 0.02, InitialDepth: depth, Duration: 60, OutputEvery: 60,
		Boundaries: []Boundary{{Side: "west", Kind: "free"}, {Side: "east", Kind: "free"}, {Side: "south", Kind: "free"}, {Side: "north", Kind: "free"}}}
	var results [2][]float32
	for k, threads := range []int{1, 4} {
		r, err := Run(context.Background(), m, Options{Threads: threads})
		if err != nil {
			t.Fatal(err)
		}
		results[k] = r.Depth[1]
	}
	h := results[0]
	worst := 0.0
	for j := range n {
		for i := range n {
			v := float64(h[j*n+i])
			for _, o := range []float64{float64(h[i*n+j]), float64(h[j*n+n-1-i]), float64(h[(n-1-j)*n+i])} {
				worst = math.Max(worst, math.Abs(v-o))
			}
			if h[j*n+i] != results[1][j*n+i] {
				t.Fatalf("the threads change the result at %d, %d", i, j)
			}
		}
	}
	if worst > 1e-4 || h[n/2*n+n/2] >= 2 {
		t.Fatalf("not symmetric: %g; centre %g", worst, h[n/2*n+n/2])
	}
	t.Logf("asymmetry %.2g m", worst)
}
