package fem

import (
	"context"
	"testing"
)

// The load steps of a plastic analysis are kept for the postprocess, each with its state, and the result stays the last.
func TestPlasticLoadSteps(t *testing.T) {
	data := map[string]any{"problem": "structural", "elemType": "QU04", "nodes": [][]float64{{0, 0}, {1, 0}, {1, 1}, {0, 1}}, "elements": [][]int{{0, 1, 2, 3}},
		"materials": map[string]any{"m": map[string]any{"E": 2e11, "nu": 0.3, "fy": 2e8}}, "sections": map[string]any{"s": map[string]any{"t": 1.0}}, "planeType": "planeStress",
		"properties": []any{map[string]any{"elements": "all", "material": "m", "section": "s", "plasticity": map[string]any{"hardening": 2e10}}},
		"supports":   []any{map[string]any{"nodes": []int{0, 3}, "fix": []string{"ux"}}, map[string]any{"nodes": []int{0, 1}, "fix": []string{"uy"}}},
		"loads":      []any{map[string]any{"nodes": []int{1, 2}, "fx": 1.5e8}}, "analysis": map[string]any{"type": "static", "increments": 10}}
	m, err := Parse(roundTrip(t, data))
	if err != nil {
		t.Fatal(err)
	}
	r, err := Solve(context.Background(), m, Options{LoadSteps: true})
	if err != nil {
		t.Fatal(err)
	}
	n := len(r.LoadSteps)
	if n < 3 || n != len(r.Path) {
		t.Fatalf("%d steps of a path of %d", n, len(r.Path))
	}
	for i, s := range r.LoadSteps {
		stress := 3e8 * s.Load
		u := stress / 2e11
		if stress > 2e8 {
			u += (stress - 2e8) / 2e10
		}
		isNear(t, "ux", s.Nodes["ux"][1], u, 1e-6)
		if i > 0 && r.Path[i].Iterations == 0 && s.Load > 0.7 {
			t.Errorf("step %d without iterations", i)
		}
	}
	isNear(t, "the last", r.Nodes["ux"][1], 3e8/2e11+1e8/2e10, 1e-6)
	isNear(t, "its plastic strain", r.Nodes["plasticStrain"][1], 1e8/2e10, 1e-6)
}
