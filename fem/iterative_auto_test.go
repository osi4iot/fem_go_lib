package fem

import (
	"bytes"
	"context"
	"math"
	"strings"
	"testing"
)

func autoSolve(t *testing.T, what, model string, limitMB int) (*Result, string) {
	t.Helper()
	var log bytes.Buffer
	r, err := SolveJSON(context.Background(), []byte(model), Options{MaxMemoryMB: limitMB, Log: &log})
	if err != nil {
		t.Fatalf("%s: %v\n%s", what, err, log.String())
	}
	return r, log.String()
}

// "auto" gives the large compact solids to the iterative solver, and the log tells who solves and why.
func TestAutoIterative(t *testing.T) {
	needIterative(t)
	defer func(n int) { autoEquations = n }(autoEquations)
	autoEquations = 1000
	beam := func(elem, analysis, extra string, nu float64) string {
		return iterativeBeam("auto", elem, 4, 16, nu, heldBelow, `{"nodes":"top","fx":1000}`, "", analysis, extra)
	}
	solid := beam("TETRA10", "", "", 0.3)
	sized := func(size, cells string) string {
		return strings.NewReplacer(`"lx":1,"ly":1,"lz":4`, size, `"nx":4,"ny":4,"nz":16`, cells).Replace(solid)
	}
	const direct = "not the iterative one: "
	for _, c := range []struct{ name, model, says string }{
		{"column", solid, ""},
		{"hexahedra", beam("HEXA8", "", "", 0.3), ""},
		{"plate", sized(`"lx":1,"ly":1,"lz":0.02`, `"nx":20,"ny":20,"nz":1`), direct + "a thin or slender piece"},
		{"bar", sized(`"lx":1,"ly":1,"lz":40`, `"nx":2,"ny":2,"nz":80`), direct + "a thin or slender piece"},
		{"stretched", sized(`"lx":1,"ly":1,"lz":4`, `"nx":8,"ny":8,"nz":4`), direct + "100 % of the elements are much stretched"},
		{"incompressible", beam("TETRA10", "", "", 0.49), direct + "a material nearly incompressible"},
		{"large displacements", beam("TETRA10", `,"geometry":"nonlinear"`, "", 0.3), direct + "it does not follow the stability"},
		{"few equations", sized(`"lx":1,"ly":1,"lz":2`, `"nx":2,"ny":2,"nz":4`), direct + "fewer than 1000 equations"},
		{"a shell", `{"problem":"structural","mesh":{"rect":{"lx":1,"ly":1,"nx":20,"ny":20,"elemType":"SHELL3D"}},"materials":{"m":{"E":2e11,"nu":0.3}},
			"sections":{"s":{"t":0.1}},"properties":[{"elements":"all","material":"m","section":"s"}],"supports":[{"nodes":"left","fix":"fixed"}],
			"loads":[{"elements":"all","p":1}],"analysis":{"type":"static"}}`, "(direct), chosen by auto: "},
	} {
		r, log := autoSolve(t, c.name, c.model, 4000)
		if strings.Count(log, "solver: ") != 1+strings.Count(log, "iterative solver: ") {
			t.Errorf("%s: the solver is not told once:\n%s", c.name, log)
		}
		if c.says == "" {
			if r.Solver != "iterative" || !strings.Contains(log, "solver: iterative (conjugate gradient, multigrid of AMGCL), chosen by auto") ||
				!strings.Contains(log, "by the solver iterative") || len(r.Warnings) > 0 {
				t.Errorf("%s: solver %q, %v\n%s", c.name, r.Solver, r.Warnings, log)
			}
			asked, log := autoSolve(t, c.name, strings.Replace(c.model, `"auto"`, `"skyline"`, 1), 4000)
			sameField(t, c.name, asked, r, 1e-5)
			if !strings.Contains(log, "solver: skyline (direct), asked by the model") {
				t.Errorf("%s: %s", c.name, log)
			}
		} else if !strings.Contains(log, c.says) || strings.HasPrefix(r.Solver, "iterative") {
			t.Errorf("%s: solver %q\n%s", c.name, r.Solver, log)
		}
		e, err := EstimateModel(mustParse(t, c.model), Options{MaxMemoryMB: 4000})
		if err != nil || (e.Solver == "iterative") != (c.says == "") {
			t.Errorf("%s: estimate %+v, %v", c.name, e, err)
		}
	}
}

// What "auto" gives to the iterative solver and does not converge soon goes to a direct one, without warnings; if that
// does not fit in the memory limit the iterations go on.
func TestAutoGivesUp(t *testing.T) {
	needIterative(t)
	defer func(n, its int) { autoEquations, autoIterations = n, its }(autoEquations, autoIterations)
	autoEquations, autoIterations = 1000, 5
	model := iterativeBeam("auto", "TETRA10", 6, 24, 0.3, heldBelow, `{"nodes":"top","fx":1000}`, "", "", "")
	direct, _ := autoSolve(t, "skyline", strings.Replace(model, `"auto"`, `"skyline"`, 1), 4000)
	r, log := autoSolve(t, "auto", model, 4000)
	sameField(t, "a direct solver goes on", direct, r, 1e-5)
	if r.Solver != "iterative, then direct" || len(r.Warnings) > 0 || !strings.Contains(log, "(direct) goes on, the iterative one gives up") {
		t.Errorf("solver %q, %v\n%s", r.Solver, r.Warnings, log)
	}
	e, err := EstimateModel(mustParse(t, model), Options{})
	if err != nil {
		t.Fatal(err)
	}
	r, log = autoSolve(t, "little memory", model, int(math.Ceil(e.MemoryMB)))
	sameField(t, "the iterations go on", direct, r, 1e-5)
	if r.Solver != "iterative" || !strings.Contains(log, "the iterations go on") {
		t.Errorf("solver %q\n%s", r.Solver, log)
	}
}
