package cfd

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// writeHistory writes the pressures of a case at an iteration: p of each point, and 0.1 at the reference
func writeHistory(t *testing.T, dir string, at int, points []vec, p func(k int) float64) {
	t.Helper()
	var b strings.Builder
	for k, x := range points {
		v := 0.1
		if k < len(points)-1 {
			v = p(k)
		}
		fmt.Fprintf(&b, "%g %g %g %g\n", x[0], x[1], x[2], v)
	}
	out := filepath.Join(dir, "postProcessing", "facetHistory", strconv.Itoa(at))
	if err := os.MkdirAll(out, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(out, "facets_p.xy"), []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestCpChange(t *testing.T) {
	points := make([]vec, 101)
	for k := range points {
		points[k] = vec{float64(k), 0, 1}
	}
	dir := t.TempDir()
	if c, _ := cpChange(dir, points, 500, 500); c != nil {
		t.Fatalf("without samples: %g", *c)
	}
	// it falls until 400, then every point swings 0.01 (Cp 0.02) and two corners 1
	for at := 25; at <= 500; at += 25 {
		writeHistory(t, dir, at, points, func(k int) float64 {
			switch swing := float64(at / 25 % 2); {
			case at < 400:
				return float64(500 - at)
			case k < 2:
				return swing
			default:
				return 0.5 + 0.01*swing
			}
		})
	}
	c, over := cpChange(dir, points, 500, 500)
	if c == nil || !near(*c, 0.02, 1e-6) || over != 100 {
		t.Fatalf("change %v over %d", c, over)
	}
	// it converged so soon that the last iterations are those of the start
	if c, _ := cpChange(dir, points, 500, 150); c != nil {
		t.Fatalf("a short case: %g", *c)
	}
}

func TestConvergenceTexts(t *testing.T) {
	small, large := 0.004, 0.2
	cases := []CaseInfo{
		{Direction: 0, Converged: true, Iterations: 300, Cached: true},
		{Direction: 90, Iterations: 500, Residual: 3e-3, CpChange: &small, CpOver: 100},
		{Direction: 180, Iterations: 500, Residual: 5e-3, CpChange: &large, CpOver: 100, Cached: true},
		{Direction: 270, Iterations: 500, Residual: 2e-3, Cached: true},
	}
	got := strings.Join(convergenceTexts(cases, true), "\n")
	want := `1 of 4 directions did not converge in 500 iterations (180°; residual of p up to 5.0e-03), and their pressures still change: up to 0.20 of Cp in the last 100 iterations; raise iterations
1 of 4 directions did not converge in 500 iterations (90°; residual of p up to 3.0e-03), but their pressures are steady: they change up to 0.004 of Cp in the last 100 iterations
1 of 4 directions did not converge in 500 iterations (270°; residual of p up to 2.0e-03): how much their pressures still changed at the end was not kept`
	if got != want {
		t.Fatalf("got\n%s", got)
	}
	if n := len(convergenceTexts(cases[:1], true)); n != 0 {
		t.Fatalf("all converged: %d warnings", n)
	}
}
