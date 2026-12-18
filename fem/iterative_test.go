package fem

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/osi4iot/fem_go_lib/fem/amg"
)

func needIterative(t *testing.T) {
	t.Helper()
	if !amg.Linked {
		t.Skip("built without -tags amgcl")
	}
}

// beam of nz elements along z; extra goes in the model
func iterativeBeam(solver, elem string, n, nz int, nu float64, supports, loads, property, analysis, extra string) string {
	return fmt.Sprintf(`{"problem":"structural","mesh":{"brick":{"lx":1,"ly":1,"lz":4,"nx":%d,"ny":%d,"nz":%d,"elemType":"%s"}},
		"materials":{"m":{"E":2.1e11,"nu":%g}},"properties":[{"elements":"all","material":"m"%s}],
		"supports":[%s],"loads":[%s],"analysis":{"type":"static","solver":"%s"%s}%s}`, n, n, nz, elem, nu, property, supports, loads, solver, analysis, extra)
}

const heldBelow = `{"nodes":"bottom","fix":"fixed"}`

func sameField(t *testing.T, what string, a, b *Result, tol float64) {
	t.Helper()
	big := 0.0
	for _, k := range []string{"ux", "uy", "uz"} {
		for _, x := range a.Nodes[k] {
			big = math.Max(big, math.Abs(x))
		}
	}
	for _, k := range []string{"ux", "uy", "uz"} {
		for i, x := range a.Nodes[k] {
			if d := math.Abs(x - b.Nodes[k][i]); d > tol*big {
				t.Fatalf("%s: %s[%d] = %g, %g", what, k, i, x, b.Nodes[k][i])
			}
		}
	}
}

// The iterative solver gives the displacements of the direct ones: heldBelow, on rollers and planes of symmetry (nodes
// with some of their displacements held), on springs, with settlements, two materials, load cases, and by Newton.
func TestIterative(t *testing.T) {
	needIterative(t)
	load := `{"nodes":"top","fx":1000,"fz":-500}`
	symmetric := `{"nodes":"left","fix":{"ux":0}},{"nodes":"front","fix":{"uy":0}},{"nodes":"bottom","fix":{"uz":0}}`
	for _, c := range []struct {
		name, elem                                  string
		nu                                          float64
		supports, loads, property, analysis, extras string
	}{
		{"clamped", "TETRA10", 0.3, heldBelow, load, "", "", ""},
		{"clamped", "HEXA8", 0.3, heldBelow, load, "", "", ""},
		{"clamped", "TETRA4", 0.3, heldBelow, load, "", "", ""},
		{"nearly incompressible", "TETRA10", 0.49, heldBelow, load, "", "", ""},
		{"symmetry", "TETRA10", 0.3, symmetric, `{"nodes":"top","fz":-500}`, "", "", ""},
		{"settlement", "TETRA10", 0.3, heldBelow + `,{"nodes":"top","fix":{"ux":0.01}}`, `{"nodes":"top","fz":-500}`, "", "", ""},
		{"springs", "TETRA10", 0.3, `{"nodes":"bottom","fix":{"uz":0}}`, load, "", "", `,"springs":[{"nodes":"bottom","k":{"ux":1e8,"uy":1e8}}]`},
		{"cases", "HEXA8", 0.3, heldBelow, `{"nodes":"top","fx":1000,"case":"A"},{"nodes":"top","fz":-1000,"case":"B"}`, "", "",
			`,"combinations":[{"name":"one","factors":{"A":1.5}},{"name":"two","factors":{"A":1,"B":1.35}}]`},
		{"large displacements", "TETRA10", 0.3, heldBelow, `{"nodes":"top","fx":8e6}`, "", `,"geometry":"nonlinear"`, ""},
		{"plastic", "HEXA8", 0.3, heldBelow, `{"nodes":"top","fx":3e5}`, `,"plasticity":{"fy":2.5e8,"hardening":1e9}`, "", ""},
	} {
		model := func(solver string) string {
			return iterativeBeam(solver, c.elem, 4, 16, c.nu, c.supports, c.loads, c.property, c.analysis, c.extras)
		}
		var log bytes.Buffer
		direct := solve(t, model("auto"))
		r, err := SolveJSON(context.Background(), []byte(model("iterative")), Options{MaxMemoryMB: 4000, Log: &log})
		if err != nil {
			t.Errorf("%s, %s: %v", c.name, c.elem, err)
			continue
		}
		if !strings.Contains(log.String(), "iterative solver:") || strings.Contains(log.String(), "gives up") {
			t.Errorf("%s, %s: %s", c.name, c.elem, log.String())
		}
		if r.Convergence == nil && r.Solver != "iterative" {
			t.Errorf("%s: solver %q", c.name, r.Solver)
		}
		if len(r.Warnings) != len(direct.Warnings) {
			t.Errorf("%s: warnings %v, %v", c.name, r.Warnings, direct.Warnings)
		}
		sameField(t, c.name+" "+c.elem, direct, r, 1e-5)
	}
}

// A structure that nothing holds in some motion is told so, also when its loads do not move it.
func TestIterativeMechanism(t *testing.T) {
	needIterative(t)
	for name, supports := range map[string]string{
		"slides":     `{"nodes":"bottom","fix":{"uz":0}}`,
		"turns":      `{"nodes":{"near":[0,0,0]},"fix":{"ux":0,"uy":0,"uz":0}}`,
		"one free":   `{"nodes":"bottom","fix":{"uz":0}},{"nodes":"left","fix":{"ux":0}}`,
		"everything": `{"nodes":{"near":[0,0,0]},"fix":{"uz":0}}`,
	} {
		_, err := SolveJSON(context.Background(), []byte(iterativeBeam("iterative", "HEXA8", 3, 12, 0.3, supports,
			`{"nodes":"top","fz":-500}`, "", "", "")), Options{MaxMemoryMB: 4000})
		if err == nil || !strings.Contains(err.Error(), "can move freely") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// Where the iterations do not converge a direct solver goes on, or the analysis ends with the reason.
func TestIterativeFallback(t *testing.T) {
	needIterative(t)
	thin := strings.Replace(iterativeBeam("iterative", "TETRA10", 24, 2, 0.3, heldBelow, `{"nodes":"top","fx":1000}`, "", "", ""),
		`"lx":1,"ly":1,"lz":4,"nx":24,"ny":24,"nz":2`, `"lx":0.003,"ly":1,"lz":1,"nx":1,"ny":16,"nz":16`, 1)
	direct := solve(t, strings.Replace(thin, `"iterative"`, `"auto"`, 1))
	r, err := SolveJSON(context.Background(), []byte(thin), Options{MaxMemoryMB: 4000})
	if err != nil {
		t.Fatal(err)
	}
	if r.Solver != "iterative, then direct" || len(r.Warnings) == 0 || !strings.Contains(r.Warnings[len(r.Warnings)-1], "did not solve") {
		t.Errorf("solver %q, warnings %v", r.Solver, r.Warnings)
	}
	sameField(t, "fallback", direct, r, 1e-5)
	// what a direct solver needs is over the limit, the multigrid is not
	e, err := EstimateModel(mustParse(t, thin), Options{MaxMemoryMB: 4000})
	if err != nil || e.Solver != "iterative" {
		t.Fatal(e, err)
	}
	if _, err = SolveJSON(context.Background(), []byte(thin), Options{MaxMemoryMB: int(e.MemoryMB) + 1}); mumpsLinked && (err == nil ||
		!strings.Contains(err.Error(), "the iterative solver failed")) {
		t.Errorf("without memory for a direct solver (limit %.0f MB): %v", e.MemoryMB+1, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := SolveJSON(ctx, []byte(thin), Options{MaxMemoryMB: 4000}); err == nil {
		t.Error("a cancelled call gives a result")
	}
}

// What the iterative solver does not take is refused when the model is read.
func TestIterativeRefused(t *testing.T) {
	frame := `{"problem":"structural","elemType":"FRAME2D","nodes":[[0,0],[1,0]],"elements":[[0,1]],
		"materials":{"m":{"E":2e11,"nu":0.3}},"sections":{"s":{"A":0.01,"Iz":1e-5}},"properties":[{"elements":"all","material":"m","section":"s"}],
		"supports":[{"nodes":[0],"fix":"fixed"}],"loads":[{"nodes":[1],"fy":-1}],"analysis":{"type":"static","solver":"iterative"}}`
	modal := brickWithSolver("iterative", "modal")
	for name, model := range map[string]string{"frame": frame, "modal": modal} {
		_, err := ParseJSON([]byte(model))
		want := "the iterative solver takes"
		if !amg.Linked {
			want = "not in this build"
		}
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func mustParse(t *testing.T, model string) *Model {
	t.Helper()
	m, err := ParseJSON([]byte(model))
	if err != nil {
		t.Fatal(err)
	}
	return m
}
