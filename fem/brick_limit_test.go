package fem

import (
	"strings"
	"testing"
)

// brick is limited by the nodes and elements it makes (maxGenerated each), not by a bound of its cells: TETRA10 with
// 20 × 20 × 80 cells has 270641 nodes, which it makes, and HEXA8 a block of 49³ cells too; one node more is refused.
func TestBrickLimit(t *testing.T) {
	gen := func(typ string, nx, ny, nz int) (map[string]any, error) {
		return Generate("brick", map[string]any{"lx": 1.0, "ly": 1.0, "lz": 4.0, "nx": nx, "ny": ny, "nz": nz, "elemType": typ})
	}
	for _, c := range []struct {
		typ          string
		nx, ny, nz   int
		nodes, elems int
	}{
		{"TETRA10", 20, 20, 80, 41 * 41 * 161, 6 * 20 * 20 * 80},
		{"HEXA8", 49, 49, 49, 50 * 50 * 50, 49 * 49 * 49},
	} {
		mesh, err := gen(c.typ, c.nx, c.ny, c.nz)
		if err != nil {
			t.Fatalf("%s: %v", c.typ, err)
		}
		if n, e := len(mesh["nodes"].([]any)), len(mesh["elements"].([]any)); n != c.nodes || e != c.elems {
			t.Errorf("%s: %d nodes and %d elements, not %d and %d", c.typ, n, e, c.nodes, c.elems)
		}
	}
	// 51 · 51 · 201 = 522801 nodes of TETRA10; 6 · 100³ tetrahedra
	for _, c := range [][4]any{{"TETRA10", 25, 25, 100}, {"TETRA4", 100, 100, 100}} {
		if _, err := gen(c[0].(string), c[1].(int), c[2].(int), c[3].(int)); err == nil || !strings.Contains(err.Error(), "the mesh is too large") {
			t.Errorf("%v: %v", c, err)
		}
	}
}
