package fem

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// The progress of a nonlinear analysis: the force out of balance of each iteration over the load, which may be far more
// than 1 (the residual, over the largest force of the iterate, stays at 1), and under the tolerance at the end.
func TestNewtonProgress(t *testing.T) {
	m, err := ParseJSON([]byte(`{"problem":"structural","elemType":"FRAME2D","nodes":[[0,0],[1,0],[2,0],[3,0],[4,0]],"elements":[[0,1],[1,2],[2,3],[3,4]],
		"materials":{"m":{"E":2.1e11,"nu":0.3}},"sections":{"s":{"A":0.01,"Iz":1e-8}},"properties":[{"elements":"all","material":"m","section":"s"}],
		"supports":[{"nodes":0,"fix":"fixed"}],"loads":[{"nodes":4,"fy":-200}],"analysis":{"type":"static","geometry":"nonlinear","increments":2}}`))
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	if _, err := Solve(context.Background(), m, Options{Log: &out}); err != nil {
		t.Fatal(err)
	}
	log := out.String()
	if !strings.Contains(log, "  Load 0.5, start: out of balance 1.00e+00 of the largest load") || !strings.Contains(log, "  Load 0.5: converged in ") || strings.Contains(log, "of the one before") {
		t.Errorf("the progress:\n%s", log)
	}
	largest, last := 0.0, 1.0
	for _, found := range regexp.MustCompile(`iteration \d+: (\S+)`).FindAllStringSubmatch(log, -1) {
		v, err := strconv.ParseFloat(found[1], 64)
		if err != nil {
			t.Fatal(err)
		}
		largest, last = max(largest, v), v
	}
	if largest <= 1 || last > 1e-6 {
		t.Errorf("the largest %g, the last %g:\n%s", largest, last, log)
	}
}
