//go:build mumps

package fem

import (
	"context"
	"math"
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
