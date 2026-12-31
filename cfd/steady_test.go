package cfd

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// writeHistory writes the pressures of a function of a case at an iteration: p of each point, and 0.1 at the reference
func writeHistory(t *testing.T, dir, function string, at int, points []vec, p func(k int) float64) {
	t.Helper()
	var b strings.Builder
	for k, x := range points {
		v := 0.1
		if k < len(points)-1 {
			v = p(k)
		}
		fmt.Fprintf(&b, "%g %g %g %g\n", x[0], x[1], x[2], v)
	}
	out := filepath.Join(dir, "postProcessing", function, strconv.Itoa(at))
	if err := os.MkdirAll(out, 0o755); err != nil {
		t.Fatal(err)
	}
	name := "facets_p.xy"
	if function == "facetMean" {
		name = "facets_pMean.xy"
	}
	if err := os.WriteFile(filepath.Join(out, name), []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestMeanPressures(t *testing.T) {
	points := make([]vec, 101)
	for k := range points {
		points[k] = vec{float64(k), 0, 1}
	}
	a := newAveraging(1000)
	if a.start != 500 || a.half() != 750 || a.end() != 1000 {
		t.Fatalf("the average of 1000: %+v", a)
	}
	if a := newAveraging(10); a.start != 4 || a.end() != 8 {
		t.Fatalf("the average of 10: %+v", a)
	}
	dir := t.TempDir()
	if cpSwing(dir, points, a) != nil {
		t.Fatal("a swing without samples")
	}
	// the mean goes from 0.5 to 0.505 between the halfway and the end: its second half was 0.51, Cp 0.02 more; two corners
	// move much more. The iterations swing 0.1 (Cp 0.2), and before the average anything
	writeHistory(t, dir, "facetMean", 750, points, func(int) float64 { return 0.5 })
	writeHistory(t, dir, "facetMean", 1000, points, func(k int) float64 {
		if k < 2 {
			return 2
		}
		return 0.505
	})
	for at := 50; at <= 1000; at += 50 {
		writeHistory(t, dir, "facetHistory", at, points, func(int) float64 {
			if at <= 500 {
				return float64(500 - at)
			}
			return 0.5 + 0.1*float64(at/50%2)
		})
	}
	cp, missing, change, err := meanPressures(dir, points, a)
	if err != nil || missing != 0 || !near(float64(cp[5]), 0.81, 1e-6) || change == nil || !near(*change, 0.02, 1e-6) {
		t.Fatalf("cp %v, %d missing, change %v, %v", cp[5], missing, change, err)
	}
	if s := cpSwing(dir, points, a); s == nil || !near(*s, 0.2, 1e-6) {
		t.Fatalf("swing %v", s)
	}
}

func TestConvergenceTexts(t *testing.T) {
	small, large, swing := 0.004, 0.2, 0.31
	cases := []CaseInfo{
		{Direction: 0, Converged: true, Iterations: 300, Cached: true},
		{Direction: 90, Iterations: 1000, Averaged: 500, CpChange: &small, CpSwing: &swing},
		{Direction: 180, Iterations: 1000, Averaged: 500, CpChange: &large, CpSwing: &swing, Cached: true},
		{Direction: 270, Iterations: 500, Cached: true},
		{Direction: 300, Iterations: 1000, Averaged: 500},
	}
	got := strings.Join(convergenceTexts(cases), "\n")
	want := `1 of 5 directions did not converge in 1000 iterations (180°): they give the mean of the last 500, and that of the pressures still moves up to 0.20 of Cp; raise iterations
1 of 5 directions did not converge in 1000 iterations (90°): they give the mean of the last 500, as is usual between buildings, and that of the pressures is steady: it moves up to 0.004 of Cp (a single iteration swings up to 0.31)
1 of 5 directions did not converge in 1000 iterations (300°): they give the mean of the last 500
1 of 5 directions did not converge in 500 iterations (270°): they were calculated before the mean of the iterations was taken, and give the last one, which may be far from it; change iterations to calculate them again`
	if got != want {
		t.Fatalf("got\n%s", got)
	}
	if n := len(convergenceTexts(cases[:1])); n != 0 {
		t.Fatalf("all converged: %d warnings", n)
	}
}
