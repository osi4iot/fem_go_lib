package fem

import (
	"context"
	"strconv"
	"strings"
	"testing"
)

// The diagrams of the bars for GiD: the axial force towards the local y, the torsion that is only rounding written as 0,
// and the units of the results.
func TestGiDBars(t *testing.T) {
	m, err := ParseJSON([]byte(`{"problem":"structural","elemType":"FRAME3D","nodes":[[0,0,0],[0,0,3],[5,0,3],[5,0,0],[0,5,0],[0,5,3],[5,5,3],[5,5,0]],
		"elements":[[0,1],[1,2],[2,3],[4,5],[5,6],[6,7],[1,5],[2,6]],"materials":{"m":"S275"},"sections":{"s":{"shape":{"profile":"IPN 220"}}},
		"properties":[{"elements":"all","material":"m","section":"s"}],"supports":[{"nodes":[0,3,4,7],"fix":"fixed"}],
		"loads":[{"elements":[1,4,6,7],"qz":-10000}],"analysis":{"type":"static"}}`))
	if err != nil {
		t.Fatal(err)
	}
	r, err := Solve(context.Background(), m, Options{})
	if err != nil {
		t.Fatal(err)
	}
	var msh, res strings.Builder
	if err := WriteGiD(m, r, &msh, &res); err != nil {
		t.Fatal(err)
	}
	values := func(name, unit string) [][]float64 {
		_, rest, ok := strings.Cut(res.String(), "Result \""+name+"\" ")
		if !ok {
			t.Fatalf("no %s", name)
		}
		head, rest, _ := strings.Cut(rest, "\nValues\n")
		if !strings.Contains(head, "\nUnit \""+unit+"\"") {
			t.Errorf("%s: no unit %s in %q", name, unit, head)
		}
		block, _, _ := strings.Cut(rest, "End Values")
		var out [][]float64
		for _, line := range strings.Split(strings.TrimSpace(block), "\n") {
			var row []float64
			for _, f := range strings.Fields(line) {
				v, err := strconv.ParseFloat(f, 64)
				if err != nil {
					t.Fatal(err)
				}
				row = append(row, v)
			}
			out = append(out, row)
		}
		return out
	}
	for name, unit := range map[string]string{"Displacements": "m", "Rotations": "rad", "Reactions": "N", "M_Reactions": "N·m", "Beams//Y'_Shear": "N", "Beams//Z'_Moments": "N·m"} {
		values(name, unit)
	}
	for _, row := range values("Diagrams//T", "N·m") {
		if row[len(row)-1] != 0 {
			t.Fatalf("a torsion of %g", row[len(row)-1])
		}
	}
	turned := false
	for _, row := range values("Rotations", "rad") {
		turned = turned || row[2] != 0
		if row[3] != 0 {
			t.Fatalf("a rotation rz of %g", row[3])
		}
	}
	if !turned {
		t.Error("no rotation ry")
	}
	// the first column: the number of the element, then N·y' and N
	first := values("Diagrams//N", "N")[0]
	y, n := m.elems[0].bar.axes[1], first[4]
	if n > -20000 {
		t.Errorf("N %g in the column", n)
	}
	for c := range 3 {
		near(t, "N towards y'", first[1+c], y[c]*n, 1e-9)
	}
}
