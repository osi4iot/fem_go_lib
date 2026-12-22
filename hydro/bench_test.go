package hydro

import (
	"context"
	"math"
	"os"
	"testing"
	"time"
)

// HYDRO_BENCH=1: the cells updated a second on a terrain of 500 × 500 cells with rain
func TestBenchSpeed(t *testing.T) {
	if os.Getenv("HYDRO_BENCH") == "" {
		t.Skip("HYDRO_BENCH=1")
	}
	n := 500
	z := make(Cells, n*n)
	for j := range n {
		for i := range n {
			z[j*n+i] = 5*math.Sin(float64(i)/40)*math.Cos(float64(j)/35) + 0.01*float64(i)
		}
	}
	m := &Model{Nx: n, Ny: n, Dx: 5, Elevation: z, Manning: 0.04, Duration: 1800, OutputEvery: 600,
		Rain: []Point{{0, 80}}, Boundaries: []Boundary{{Side: "west", Kind: "free"}}}
	begin := time.Now()
	r, err := Run(context.Background(), m, Options{})
	if err != nil {
		t.Fatal(err)
	}
	s := time.Since(begin).Seconds()
	t.Logf("%d steps in %.1f s: %.0f M cell-steps/s; dt %.2f–%.2f s; max depth %.2f m; balance %.2g", r.Steps, s,
		float64(r.Steps)*float64(n*n)/s/1e6, r.MinStep, r.MaxStep, maxOf(r.MaxDepth), r.Balance.Relative)
}

func maxOf(v []float32) float64 {
	m := 0.0
	for _, x := range v {
		m = math.Max(m, float64(x))
	}
	return m
}
