package fem

import (
	"bytes"
	"context"
	"math"
	"slices"
	"strings"
	"testing"
)

// The stiffness of the solid elements set aside while the iterative solver works is made again as it was: the
// reactions, the error of equilibrium and the stresses are those of a calculation that keeps it.
func TestShedSolids(t *testing.T) {
	needIterative(t)
	load := `{"nodes":"top","fx":1000,"fz":-500}`
	for _, c := range []struct {
		name, elem, supports, extra string
		sheds                       bool
	}{
		{"clamped", "TETRA10", heldBelow, "", true},
		{"clamped", "HEXA8", heldBelow, "", true},
		{"settlement", "TETRA10", heldBelow + `,{"nodes":"top","fix":{"ux":0.01}}`, "", true},
		{"springs", "TETRA10", `{"nodes":"bottom","fix":{"uz":0}}`, `,"springs":[{"nodes":"bottom","k":{"ux":1e8,"uy":1e8}}]`, true},
		{"cases", "HEXA8", heldBelow, `,"combinations":[{"name":"one","factors":{"A":1.5}}]`, false},
	} {
		loads := load
		if c.name == "cases" {
			loads = `{"nodes":"top","fx":1000,"case":"A"}`
		}
		model := iterativeBeam("iterative", c.elem, 4, 16, 0.3, c.supports, loads, "", "", c.extra)
		solveWith := func(values int) (*Result, string) {
			t.Helper()
			defer func(v int) { shedValues = v }(shedValues)
			shedValues = values
			var log bytes.Buffer
			r, err := SolveJSON(context.Background(), []byte(model), Options{MaxMemoryMB: 4000, Log: &log})
			if err != nil {
				t.Fatalf("%s, %s: %v", c.name, c.elem, err)
			}
			return r, log.String()
		}
		kept, _ := solveWith(math.MaxInt)
		shed, log := solveWith(0)
		if got := strings.Contains(log, "set aside while it solves"); got != c.sheds {
			t.Errorf("%s, %s: set aside %v: %s", c.name, c.elem, got, log)
		}
		what := c.name + " " + c.elem
		sameField(t, what, kept, shed, 1e-9)
		if a, b := kept.Summary.Equilibrium, shed.Summary.Equilibrium; math.Abs(a-b) > 1e-9 {
			t.Errorf("%s: equilibrium %g, %g", what, a, b)
		}
		for name, at := range kept.Reactions {
			big := 0.0
			for _, x := range at {
				big = math.Max(big, math.Abs(x))
			}
			if len(shed.Reactions[name]) != len(at) {
				t.Fatalf("%s: reactions %s at %d nodes, %d", what, name, len(at), len(shed.Reactions[name]))
			}
			for node, x := range at {
				if y := shed.Reactions[name][node]; math.Abs(x-y) > 1e-8*big {
					t.Errorf("%s: %s at %s = %g, %g", what, name, node, x, y)
				}
			}
		}
		for name, p := range kept.Summary.Max {
			if q := shed.Summary.Max[name]; math.Abs(p.Value-q.Value) > 1e-8*math.Max(1, math.Abs(p.Value)) {
				t.Errorf("%s: largest %s %g, %g", what, name, p.Value, q.Value)
			}
		}
		if !slices.Equal(kept.Warnings, shed.Warnings) {
			t.Errorf("%s: warnings %v, %v", what, kept.Warnings, shed.Warnings)
		}
	}
}

// restore makes the stiffness of each solid element again bit for bit.
func TestShedRestore(t *testing.T) {
	m := mustParse(t, iterativeBeam("auto", "TETRA10", 2, 4, 0.3, heldBelow, `{"nodes":"top","fz":-500}`, "", "", ""))
	s := newSystem(m)
	before := map[int][]float64{}
	for k, p := range s.byElem {
		before[k] = slices.Clone(p.k)
	}
	s.shed()
	if len(s.shedElems) != len(m.elems) {
		t.Fatalf("%d of %d elements set aside", len(s.shedElems), len(m.elems))
	}
	for _, k := range s.shedElems {
		if s.byElem[k].k != nil {
			t.Fatalf("element %d kept its stiffness", k)
		}
	}
	s.restore()
	for k, p := range s.byElem {
		if !slices.Equal(p.k, before[k]) {
			t.Fatalf("element %d: its stiffness is not the same", k)
		}
	}
	if s.shedElems != nil {
		t.Error("the elements set aside are still listed")
	}
}
