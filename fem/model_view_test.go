package fem

import (
	"math"
	"testing"
)

// A box of 2 × 1 × 1 cut in each kind of solid measures 2, and the best shape of each one has a quality of 1.
func TestModelViewShapes(t *testing.T) {
	h := math.Sqrt(3) / 2
	for name, c := range map[string]struct {
		typ      string
		nodes    [][]float64
		elements [][]int
		measure  Measure
		quality  float64
		faces    int // triangles of its outside
	}{
		"brick":   {"HEXA8", [][]float64{{0, 0, 0}, {1, 0, 0}, {1, 1, 0}, {0, 1, 0}, {0, 0, 1}, {1, 0, 1}, {1, 1, 1}, {0, 1, 1}}, [][]int{{0, 1, 2, 3, 4, 5, 6, 7}}, Measure{Volume: 1}, 1, 12},
		"pyramid": {"PYRA5", [][]float64{{0, 0, 0}, {1, 0, 0}, {1, 1, 0}, {0, 1, 0}, {.5, .5, math.Sqrt2 / 2}}, [][]int{{0, 1, 2, 3, 4}}, Measure{Volume: math.Sqrt2 / 6}, 1, 6},
		"wedge":   {"WEDGE6", [][]float64{{0, 0, 0}, {1, 0, 0}, {.5, h, 0}, {0, 0, 1}, {1, 0, 1}, {.5, h, 1}}, [][]int{{0, 1, 2, 3, 4, 5}}, Measure{Volume: h / 2}, 1, 8},
		"tetra":   {"TETRA4", [][]float64{{0, 0, 0}, {1, 0, 0}, {.5, h, 0}, {.5, h / 3, math.Sqrt(2.0 / 3)}}, [][]int{{0, 1, 2, 3}}, Measure{Volume: math.Sqrt2 / 12}, 1, 4},
		"flat":    {"TETRA4", [][]float64{{0, 0, 0}, {1, 0, 0}, {0, 1, 0}, {.3, .3, .01}}, [][]int{{0, 1, 2, 3}}, Measure{Volume: .01 / 6}, .03, 4},
		"bar":     {"BAR03", [][]float64{{0, 0}, {2, 0}, {1, 0}}, [][]int{{0, 1, 2}}, Measure{Length: 2}, 1, 0},
	} {
		model, err := plainJSON(map[string]any{"problem": "structural", "elemType": c.typ, "nodes": c.nodes, "elements": c.elements})
		if err != nil {
			t.Fatal(err)
		}
		view, sum, _, _, err := ViewModel(model, Options{})
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		m := sum.Measure
		if math.Abs(m.Volume-c.measure.Volume)+math.Abs(m.Area-c.measure.Area)+math.Abs(m.Length-c.measure.Length) > 1e-12 {
			t.Errorf("%s: %+v", name, m)
		}
		if n := len(view.TriangleElements) / 4 * 3 / 4; n != c.faces && n != c.faces+1 && (c.faces > 0 || view.LineElements == "") {
			t.Errorf("%s: %d triangles", name, n)
		}
		if c.faces > 0 && (sum.Quality == nil || math.Abs(sum.Quality.Min-c.quality) > .05) {
			t.Errorf("%s: quality %+v", name, sum.Quality)
		}
	}
}
