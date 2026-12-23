package wind

import (
	"context"
	"encoding/json"
	"math"
	"testing"

	"github.com/osi4iot/fem_go_lib/hydro"
)

func run(t *testing.T, m *Model) *Result {
	t.Helper()
	r, err := Run(context.Background(), m, Options{})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func flat(nx, ny int, z float64) hydro.Cells {
	c := make(hydro.Cells, nx*ny)
	for k := range c {
		c[k] = z
	}
	return c
}

// Over flat ground the wind is not changed: the profile of the roughness, the direction of the station.
func TestFlatGround(t *testing.T) {
	m := &Model{Nx: 20, Ny: 15, Dx: 50, Elevation: flat(20, 15, 100), Roughness: 0.1, Heights: []float64{10, 50},
		Times:  []Time{{T: 0, Stations: []Station{{X: 500, Y: 300, Speed: 8, Direction: 270}}}, {T: 3600, Stations: []Station{{X: 0, Y: 0, Height: 50, Speed: 12, Direction: 45}}}},
		Probes: []Probe{{Name: "mast", X: 500, Y: 300}}}
	r := run(t, m)
	at10 := 8.0
	at50 := 8 * math.Log(50/0.1) / math.Log(10/0.1)
	for c := range r.U[0][0] {
		if math.Abs(float64(r.U[0][0][c])-at10) > 1e-3 || math.Abs(float64(r.V[0][0][c])) > 1e-3 {
			t.Fatalf("cell %d at 10 m: %g, %g", c, r.U[0][0][c], r.V[0][0][c])
		}
		if math.Abs(float64(r.U[0][1][c])-at50) > 0.05 {
			t.Fatalf("cell %d at 50 m: %g, profile %g", c, r.U[0][1][c], at50)
		}
	}
	p := r.Probes[0]
	if math.Abs(p.Speed[0][0]-8) > 0.01 || p.Direction[0][0] != 270 || math.Abs(p.Speed[1][1]-12) > 0.05 || math.Abs(p.Direction[1][1]-45) > 0.1 {
		t.Fatalf("probe %+v", p)
	}
	if r.MaxSpeedup[0] > 1.001 {
		t.Fatalf("speed-up over flat ground: %g", r.MaxSpeedup[0])
	}
}

// Over a Gaussian hill, a uniform wind with equal weights is the potential flow: its speed-up at the crest, by the
// linear theory, is √(π/8) H/σ (u' = F⁻¹[U kx²/|k| ĥ]).
func TestHillSpeedup(t *testing.T) {
	const H, sigma, dx = 30.0, 300.0, 40.0
	n := 121
	z := make(hydro.Cells, n*n)
	c := float64(n-1) / 2 * dx
	for j := range n {
		for i := range n {
			x, y := float64(i)*dx-c, float64(j)*dx-c
			z[j*n+i] = H * math.Exp(-(x*x+y*y)/(2*sigma*sigma))
		}
	}
	m := &Model{Nx: n, Ny: n, Dx: dx, Elevation: z, Uniform: true, Layers: 30, FirstLayer: 2, Top: 3000, Heights: []float64{1},
		Times: []Time{{Stations: []Station{{X: c, Y: c, Speed: 10, Direction: 270}}}}, Probes: []Probe{{Name: "crest", X: c, Y: c}, {Name: "flank", X: c, Y: c + 2*sigma}}}
	r := run(t, m)
	want := math.Sqrt(math.Pi/8) * H / sigma
	got := r.Probes[0].Speed[0][0]/10 - 1
	t.Logf("speed-up at the crest %.2f%% (linear theory %.2f%%), on the side %.2f%%; %d nodes, %v iterations", 100*got, 100*want, 100*(r.Probes[1].Speed[0][0]/10-1), r.Nodes, r.Iterations)
	if math.Abs(got-want) > 0.15*want {
		t.Fatalf("speed-up %g, linear theory %g", got, want)
	}
	// beside the hill, across the wind, the flow speeds up too, less
	if side := r.Probes[1].Speed[0][0]/10 - 1; side <= 0 || side >= got {
		t.Fatalf("on the side: %g", side)
	}
}

func TestCheckAndJSON(t *testing.T) {
	bad := []Model{
		{Nx: 2, Ny: 3, Dx: 10},
		{Nx: 3, Ny: 3, Dx: 10, Elevation: flat(3, 3, 0)},
		{Nx: 3, Ny: 3, Dx: 10, Elevation: flat(3, 3, 0), Times: []Time{{Stations: []Station{{Speed: -1}}}}},
		{Nx: 3, Ny: 3, Dx: 10, Elevation: flat(3, 3, 0), Heights: []float64{50, 10}, Times: []Time{{Stations: []Station{{Speed: 1}}}}},
		{Nx: 3, Ny: 3, Dx: 10, Elevation: flat(3, 3, 0), Roughness: 5, Times: []Time{{Stations: []Station{{Speed: 1}}}}},
		{Nx: 3, Ny: 3, Dx: 10, Elevation: flat(3, 3, 0), Times: []Time{{T: 5, Stations: []Station{{Speed: 1}}}, {T: 5, Stations: []Station{{Speed: 1}}}}},
	}
	for k, m := range bad {
		if m.Check() == nil {
			t.Errorf("model %d passed", k)
		}
	}
	var m Model
	if err := json.Unmarshal([]byte(`{"nx": 3, "ny": 3, "dx": 10, "elevation": [1,2,3,4,null,6,7,8,9], "times": [{"t": 0, "stations": [{"x": 0, "y": 0, "speed": 5, "direction": 0}]}]}`), &m); err != nil {
		t.Fatal(err)
	}
	if err := m.Check(); err != nil || m.Layers != 20 || m.Roughness != 0.1 || m.Heights[0] != 10 || m.Top < 300 {
		t.Fatalf("%v %+v", err, m)
	}
	r := run(t, &m)
	if len(r.U) != 1 || len(r.U[0][0]) != 9 {
		t.Fatal("the result")
	}
}

func TestLayers(t *testing.T) {
	s := layerFractions(20, 2, 1000)
	if s[0] != 0 || s[20] != 1 || math.Abs(s[1]*1000-2) > 1e-6 {
		t.Fatalf("%v", s)
	}
	for k := 2; k <= 20; k++ {
		if s[k]-s[k-1] <= s[k-1]-s[k-2]-1e-12 {
			t.Fatalf("the layers do not grow: %v", s)
		}
	}
}
