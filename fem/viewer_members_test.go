package fem

import (
	"encoding/json"
	"testing"
)

// dividedPortal is a frame of two columns of 3 m and a beam of 5 m, each one in n bars, pushed sideways at the top.
func dividedPortal(t *testing.T, n int) string {
	t.Helper()
	corners := [][3]float64{{0, 0, 0}, {0, 0, 3}, {5, 0, 3}, {5, 0, 0}}
	var nodes [][3]float64
	var elements [][2]int
	for side := range 3 {
		a, b := corners[side], corners[side+1]
		if side == 0 {
			nodes = append(nodes, a)
		}
		for i := 1; i <= n; i++ {
			f := float64(i) / float64(n)
			nodes = append(nodes, [3]float64{a[0] + f*(b[0]-a[0]), a[1] + f*(b[1]-a[1]), a[2] + f*(b[2]-a[2])})
			elements = append(elements, [2]int{len(nodes) - 2, len(nodes) - 1})
		}
	}
	data, err := json.Marshal(map[string]any{
		"problem": "structural", "elemType": "FRAME3D", "nodes": nodes, "elements": elements,
		"materials": map[string]any{"s": map[string]any{"E": 2.1e11, "nu": 0.3}},
		"sections":  map[string]any{"p": map[string]any{"A": 0.01, "Iy": 1e-4, "Iz": 1e-4, "J": 1e-4}},
		"supports":  []any{map[string]any{"nodes": []int{0, len(nodes) - 1}, "fix": "fixed"}},
		"loads":     []any{map[string]any{"nodes": []int{n}, "fx": 1000}},
		"analysis":  map[string]any{"type": "static"},
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// A frame divided in many bars, as GiD meshes it, has the diagrams of the same size as the one of a bar for each member:
// the size follows the longest member (the beam of 5 m), not the bars of 0.5 m.
func TestViewerDiagramOfDividedMembers(t *testing.T) {
	scales := map[int]map[string]float64{}
	for _, n := range []int{1, 10} {
		scales[n] = map[string]float64{}
		for _, m := range view(t, dividedPortal(t, n), `{}`).Results.MeshResults {
			if m.Diagram != nil {
				scales[n][m.Diagram.Field] = m.Diagram.Scale
			}
		}
	}
	if len(scales[1]) == 0 {
		t.Fatal("no diagrams")
	}
	for field, s := range scales[1] {
		if s == 0 {
			continue
		}
		near(t, field, scales[10][field], s, 1e-6*s)
	}
	m := mustParse(t, dividedPortal(t, 10))
	all := make([]int, len(m.elems))
	for k := range all {
		all[k] = k
	}
	near(t, "longest member", m.longestMember(all), 5, 1e-9)
	near(t, "a column", m.longestMember(all[:10]), 3, 1e-9)
}
