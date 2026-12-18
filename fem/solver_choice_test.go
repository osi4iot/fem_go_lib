package fem

import (
	"context"
	"math"
	"strings"
	"testing"
)

// A brick under a load at its top, with the solver the model asks for.
func brickWithSolver(solver, analysis string) string {
	return `{"problem":"structural","mesh":{"brick":{"lx":1,"ly":1,"lz":4,"nx":3,"ny":3,"nz":10,"elemType":"HEXA8"}},
		"materials":{"m":{"E":2.1e11,"nu":0.3,"rho":7850}},"properties":[{"elements":"all","material":"m"}],
		"supports":[{"nodes":"bottom","fix":"fixed"}],"loads":[{"nodes":"top","fx":2e5}],
		"analysis":{"type":"` + analysis + `","solver":"` + solver + `"` + map[string]string{"modal": `,"modes":3`}[analysis] + `}}`
}

// analysis.solver: "skyline" always by the skyline, "mumps" always by MUMPS (refused without it), and both give the same
// answer; the result names the one that factorised.
func TestSolverChoice(t *testing.T) {
	defer func(was float64) { MumpsMinWork = was }(MumpsMinWork)
	MumpsMinWork = 1e8 // the default, also when MUMPS_MIN_WORK runs the tests with MUMPS
	for _, analysis := range []string{"static", "modal"} {
		sky := solve(t, brickWithSolver("skyline", analysis))
		if sky.Solver != "skyline" {
			t.Errorf("%s, skyline asked: solver %q", analysis, sky.Solver)
		}
		auto := solve(t, brickWithSolver("auto", analysis))
		if auto.Solver != "skyline" { // a small model
			t.Errorf("%s, auto: solver %q", analysis, auto.Solver)
		}
		_, err := SolveJSON(context.Background(), []byte(brickWithSolver("mumps", analysis)), Options{})
		if !mumpsLinked {
			if err == nil || !strings.Contains(err.Error(), "MUMPS is not in this build") {
				t.Errorf("%s, mumps asked without it: %v", analysis, err)
			}
			continue
		}
		mumps := solve(t, brickWithSolver("mumps", analysis))
		if mumps.Solver != "MUMPS" {
			t.Errorf("%s, mumps asked: solver %q", analysis, mumps.Solver)
		}
		if analysis == "static" {
			a, b := sky.Nodes["ux"], mumps.Nodes["ux"]
			for i := range a {
				if math.Abs(a[i]-b[i]) > 1e-9*math.Abs(a[len(a)-1]) {
					t.Fatalf("ux[%d]: skyline %g, MUMPS %g", i, a[i], b[i])
				}
			}
		} else if f, g := sky.Modes[0].F, mumps.Modes[0].F; math.Abs(f-g) > 1e-9*f {
			t.Errorf("first frequency: skyline %g, MUMPS %g", f, g)
		}
	}
	if _, err := SolveJSON(context.Background(), []byte(brickWithSolver("pardiso", "static")), Options{}); err == nil {
		t.Error("an unknown solver is taken")
	}
}
