package fem

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
)

// The forces, the moments, the shears and the stresses of a plate are continuous in the files of GiD: each node has one
// value, the same in all its elements.
func TestGiDShellsSmoothed(t *testing.T) {
	const n = 4
	var nodes [][]float64
	var elements [][]int
	var clamped []int
	for j := range n + 1 {
		for i := range n + 1 {
			if i == 0 {
				clamped = append(clamped, len(nodes))
			}
			nodes = append(nodes, []float64{float64(i) / n, float64(j) / n, 0})
			if i < n && j < n {
				a := j*(n+1) + i
				elements = append(elements, []int{a, a + 1, a + n + 2}, []int{a, a + n + 2, a + n + 1})
			}
		}
	}
	data := map[string]any{"problem": "structural", "elemType": "SHELL3D", "nodes": nodes, "elements": elements,
		"materials": map[string]any{"m": "S275"}, "sections": map[string]any{"p": map[string]any{"t": 0.02}},
		"properties": []any{map[string]any{"elements": "all", "material": "m", "section": "p"}},
		"supports":   []any{map[string]any{"nodes": clamped, "fix": "fixed"}},
		"loads":      []any{map[string]any{"nodes": len(nodes) - 1, "fz": -1000, "fx": 500}}, "analysis": map[string]any{"type": "static"}}
	m, err := Parse(roundTrip(t, data))
	if err != nil {
		t.Fatal(err)
	}
	var msh, res bytes.Buffer
	if err := WriteGiD(m, solveMap(t, data), &msh, &res); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Axial_Force", "Moments", "Shear", "Stresses_Top", "Stresses_Bottom", "N1", "N2", "M1", "M2", "S2_Top"} {
		_, after, ok := strings.Cut(res.String(), `Result "Shells//`+name+`"`)
		if !ok {
			t.Fatalf("no %s", name)
		}
		_, after, _ = strings.Cut(after, "Values\n")
		after, _, _ = strings.Cut(after, "End Values")
		at := map[int][]float64{}
		largest, jump := 0.0, 0.0
		element, corner := 0, 0
		for _, line := range strings.Split(strings.TrimSpace(after), "\n") {
			f := strings.Fields(line)
			if !strings.HasPrefix(line, " ") {
				fmt.Sscan(f[0], &element)
				f, corner = f[1:], 0
			}
			v := make([]float64, len(f))
			for i := range f {
				fmt.Sscan(f[i], &v[i])
				largest = max(largest, v[i], -v[i])
			}
			node := elements[element-1][corner]
			corner++
			if at[node] == nil {
				at[node] = v
			}
			for i := range v {
				jump = max(jump, v[i]-at[node][i], at[node][i]-v[i])
			}
		}
		if largest == 0 || len(at) != len(nodes) || jump > 1e-9*largest {
			t.Errorf("%s: largest %g, jump %g at the nodes (%d of %d)", name, largest, jump, len(at), len(nodes))
		}
	}
	for _, names := range []string{`"Nx'", "Ny'", "Nz'", "Nxy'"`, `"Mx'", "My'", "Mz'", "Mxy'"`, `"Sx'", "Sy'", "Sz'", "Txy'"`, `"Qx'", "Qy'"`} {
		if !strings.Contains(res.String(), "ComponentNames "+names) {
			t.Errorf("no components %s", names)
		}
	}
	if p1, p2 := planePrincipal([]float64{3}, []float64{-5}, []float64{0}, 1); p1[0] != 3 || p2[0] != -5 {
		t.Errorf("principal values %g and %g", p1[0], p2[0])
	}
}
