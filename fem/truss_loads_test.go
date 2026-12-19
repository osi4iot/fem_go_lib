package fem

import (
	"math"
	"strings"
	"testing"
)

func cableModel(elem string, loads []any, analysis map[string]any, prestress float64) map[string]any {
	return map[string]any{"problem": "structural", "elemType": elem, "nodes": [][]float64{{0, 0, 0}, {3, 0, 0}},
		"elements": [][]int{{0, 1}}, "materials": map[string]any{"m": map[string]any{"E": 1e8, "nu": 0.3}}, "sections": map[string]any{"s": map[string]any{"A": 1e-3}},
		"properties": []any{map[string]any{"elements": "all", "material": "m", "section": "s"}},
		"supports":   []any{map[string]any{"nodes": "all", "fix": "pinned"}}, "loads": loads, "analysis": analysis}
}

// The distributed loads of a truss go to its nodes: half each of a uniform one, and of a part of it the share of its place.
func TestTrussLineLoads(t *testing.T) {
	static := map[string]any{"type": "static"}
	for _, c := range []struct {
		load   map[string]any
		fz     [2]float64 // of the supports
		reason string
	}{
		{map[string]any{"elements": "all", "qz": -100}, [2]float64{150, 150}, ""},
		{map[string]any{"elements": "all", "qz": []float64{0, -100}}, [2]float64{50, 100}, ""},
		{map[string]any{"elements": "all", "qz": -100, "span": []float64{0, 0.5}}, [2]float64{112.5, 37.5}, ""},
		{map[string]any{"elements": "all", "qy": -100, "axes": "local"}, [2]float64{150, 150}, ""},
		{map[string]any{"elements": "all", "my": 5}, [2]float64{}, "takes no moments"},
		{map[string]any{"elements": "all", "qz": 5, "follower": true}, [2]float64{}, ""},
	} {
		data := cableModel("TRUSS3D", []any{c.load}, static, 0)
		if c.fz == [2]float64{} {
			if _, err := Parse(roundTrip(t, data)); err == nil || !strings.Contains(err.Error(), c.reason) {
				t.Errorf("%v: %v", c.load, err)
			}
			continue
		}
		r := solveMap(t, data)
		isNear(t, "first", r.Reactions["fz"]["0"], c.fz[0], 1e-9)
		isNear(t, "second", r.Reactions["fz"]["1"], c.fz[1], 1e-9)
	}
}

// A cable of 20 pieces under a uniform load takes the shape of a parabola: H = q·L²/(8·f).
func TestCableLineLoad(t *testing.T) {
	const n, L, q, H = 20, 10.0, 50.0, 2000.0
	nodes, elements := [][]float64{}, [][]int{}
	for i := 0; i <= n; i++ {
		nodes = append(nodes, []float64{L * float64(i) / n, 0, 0})
		if i > 0 {
			elements = append(elements, []int{i - 1, i})
		}
	}
	data := cableModel("CABLE3D", []any{map[string]any{"elements": "all", "qz": -q}}, fabricAnalysis(map[string]any{"maxIterations": 400}), 0)
	data["nodes"], data["elements"] = nodes, elements
	data["supports"] = []any{map[string]any{"nodes": []int{0, n}, "fix": "pinned"}}
	data["properties"].([]any)[0].(map[string]any)["prestress"] = H
	r := solveMap(t, data)
	f := -r.Nodes["uz"][n/2]
	h := math.Abs(r.Reactions["fx"]["0"])
	isNear(t, "H·f", h*f, q*L*L/8, 3e-3)
	isNear(t, "the load", r.Summary.Reactions["fz"], q*L, 1e-6)
}

// A cable drawn as a V, without prestress, under its weight alone: it hangs as the catenary of its length, whether the
// load comes at once or in steps, and whether the weight is in the plane of the V or across it.
func TestCableFromV(t *testing.T) {
	const n, half, depth = 16, 4.0, 1.0
	nodes, elements := [][]float64{}, [][]int{}
	for i := 0; i <= n; i++ {
		nodes = append(nodes, []float64{2 * half * float64(i) / n, math.Abs(1-2*float64(i)/n) * depth, 0})
		if i > 0 {
			elements = append(elements, []int{i - 1, i})
		}
	}
	length := math.Hypot(half, depth)
	lo, hi := 1e-6, 5.0 // sinh(x)/x = length/half
	for range 100 {
		if x := (lo + hi) / 2; math.Sinh(x)/x < length/half {
			lo = x
		} else {
			hi = x
		}
	}
	sag := half / lo * (math.Cosh(lo) - 1)
	for _, c := range []struct {
		g     []float64
		steps int
	}{{[]float64{0, -9.81, 0}, 1}, {[]float64{0, -9.81, 0}, 10}, {[]float64{0, 0, -9.81}, 10}} {
		data := cableModel("CABLE3D", []any{map[string]any{"gravity": c.g}}, fabricAnalysis(map[string]any{"maxIterations": 400, "increments": c.steps, "tolerance": 1e-7}), 0)
		data["nodes"], data["elements"] = nodes, elements
		data["materials"] = map[string]any{"m": map[string]any{"E": 2.1e11, "nu": 0.3, "rho": 7850}}
		data["supports"] = []any{map[string]any{"nodes": []int{0, n}, "fix": "pinned"}}
		r := solveMap(t, data)
		if !r.Convergence.Converged {
			t.Errorf("%v in %d steps: no equilibrium", c.g, c.steps)
			continue
		}
		got := depth - nodes[n/2][1] - r.Nodes["uy"][n/2]
		if c.g[2] != 0 {
			got = -r.Nodes["uz"][n/2]
		}
		isNear(t, "sag", got, sag, 1e-2)
	}
}
