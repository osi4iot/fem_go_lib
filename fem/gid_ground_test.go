package fem

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"
	"testing"
)

// gidValues are the values written for GiD of a result at its last step, by node or element (the first column).
func gidValues(t *testing.T, m *Model, r *Result, name, unit string) map[int][]float64 {
	t.Helper()
	var msh, res strings.Builder
	if err := WriteGiD(m, r, &msh, &res); err != nil {
		t.Fatal(err)
	}
	at := strings.LastIndex(res.String(), "Result \""+name+"\" ")
	if at < 0 {
		return nil
	}
	head, rest, _ := strings.Cut(res.String()[at:], "\nValues\n")
	if !strings.Contains(head, "\nUnit \""+unit+"\"") {
		t.Errorf("%s: %q, want the unit %s", name, head, unit)
	}
	block, _, _ := strings.Cut(rest, "End Values")
	out := map[int][]float64{}
	id := 0
	for _, line := range strings.Split(strings.TrimSpace(block), "\n") {
		f := strings.Fields(line)
		if line[0] != ' ' { // else another point of the same element
			id, _ = strconv.Atoi(f[0])
			f = f[1:]
		}
		for _, x := range f {
			v, err := strconv.ParseFloat(x, 64)
			if err != nil {
				t.Fatal(err)
			}
			out[id] = append(out[id], v)
		}
	}
	return out
}

// The reactions of the elastic supports: a plate that sinks whole, on a foundation and on springs that say their area
// (the pressure is the load, at the nodes of the ground alone); a spring at a point among the reactions; a bar on the
// ground, per metre.
func TestGiDElasticReactions(t *testing.T) {
	plate := func(springs string) (*Model, *Result) {
		m, err := ParseJSON([]byte(`{"problem":"structural","elemType":"SHELL3D","nodes":[[0,0,0],[2,0,0],[2,1,0],[0,1,0],[0,0,1],[2,0,1]],
			"elements":[[0,1,2],[0,2,3],[0,1,5],[0,5,4]],"materials":{"m":"S275"},"sections":{"s":{"t":0.1}},
			"properties":[{"elements":"all","material":"m","section":"s"}],"springs":` + springs + `,
			"loads":[{"elements":[0,1],"qz":-5000}],"analysis":{"type":"static"}}`))
		if err != nil {
			t.Fatal(err)
		}
		r, err := Solve(context.Background(), m, Options{})
		if err != nil {
			t.Fatal(err)
		}
		return m, r
	}
	third := 1.0 / 3
	shares := fmt.Sprintf(`[{"nodes":[0,2],"k":{"ux":1e6,"uy":1e6,"uz":1e6},"area":%v},{"nodes":[1,3],"k":{"ux":1e6,"uy":1e6,"uz":1e6},"area":%v}]`, 2*third, third)
	for name, springs := range map[string]string{"foundation": `[{"elements":[0,1],"k":{"ux":1e7,"uy":1e7,"uz":1e7}}]`, "springs": shares} {
		m, r := plate(springs)
		p := gidValues(t, m, r, "Elastic_surfaces//pz", "Pa")
		if len(p) != 4 {
			t.Fatalf("%s: the pressure at %d nodes: %v", name, len(p), p)
		}
		sum := 0.0
		for i, area := range []float64{2 * third, third, 2 * third, third} {
			sum += p[i+1][0] * area
		}
		near(t, name+": the pressures over their areas", sum, 10000, 1e-6)
		if gidValues(t, m, r, "Reactions", "N") != nil {
			t.Errorf("%s: there are reactions at points", name)
		}
	}
	m, r := plate(`[{"nodes":[0,1,2,3],"k":{"ux":1e6,"uy":1e6,"uz":1e6}}]`)
	sum := 0.0
	for _, v := range gidValues(t, m, r, "Reactions_by_axis//Fz", "N") {
		sum += v[2]
	}
	near(t, "the springs at points", sum, 10000, 1e-6)

	m, err := ParseJSON([]byte(`{"problem":"structural","elemType":"FRAME3D","nodes":[[0,0,0],[4,0,0]],"elements":[[0,1]],"materials":{"m":"S275"},
		"sections":{"s":{"shape":{"profile":"HEB 200"}}},"properties":[{"elements":"all","material":"m","section":"s"}],
		"supports":[{"nodes":0,"fix":["rx"]}],"springs":[{"elements":0,"k":{"ux":1e6,"uy":1e6,"uz":2e6}}],
		"loads":[{"elements":0,"qz":-3000}],"analysis":{"type":"static"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if r, err = Solve(context.Background(), m, Options{}); err != nil {
		t.Fatal(err)
	}
	for i, v := range gidValues(t, m, r, "Beams//Ground_qz", "N/m")[1] {
		near(t, fmt.Sprintf("under the bar, %d", i), v, 3000, 1e-6)
	}
	if d := gidValues(t, m, r, "Diagrams//Ground_qz", "N/m")[1]; math.Abs(d[2]-3000) > 1e-3 || math.Abs(d[3]-3000) > 1e-3 {
		t.Errorf("the diagram %v", d)
	}
}

// One-way springs with geometry nonlinear: a beam on the ground with an end pulled up comes off it there, at each load step
// with no spring that pulls, as with geometry linear while the displacements are small, and in a single analysis.
func TestOneWaySpringsNonlinear(t *testing.T) {
	solveAs := func(analysis string) (*Model, *Result) {
		var nodes, elements, inner []string
		for i := range 11 {
			nodes = append(nodes, fmt.Sprintf("[%d,0]", i))
			if i > 0 {
				elements = append(elements, fmt.Sprintf("[%d,%d]", i-1, i))
				inner = append(inner, strconv.Itoa(i))
			}
		}
		m, err := ParseJSON([]byte(`{"problem":"structural","elemType":"FRAME2D","nodes":[` + strings.Join(nodes, ",") + `],"elements":[` + strings.Join(elements, ",") + `],
			"materials":{"m":"S275"},"sections":{"s":{"A":0.01,"Iz":1e-4}},"properties":[{"elements":"all","material":"m","section":"s"}],
			"supports":[{"nodes":0,"fix":["ux"]}],"springs":[{"nodes":[0,` + strings.Join(inner, ",") + `],"k":{"uy":1e7},"unilateral":"+","length":1}],
			"loads":[{"elements":"all","qy":-1000},{"nodes":10,"fy":2500}],"analysis":` + analysis + `}`))
		if err != nil {
			t.Fatal(err)
		}
		r, err := Solve(context.Background(), m, Options{LoadSteps: true})
		if err != nil {
			t.Fatal(err)
		}
		return m, r
	}
	_, linear := solveAs(`{"type":"static"}`)
	m, r := solveAs(`{"type":"static","geometry":"nonlinear","increments":3}`)
	if n := len(r.Unilateral.OpenSprings); n == 0 || n != len(linear.Unilateral.OpenSprings) || r.Unilateral.Iterations != 1 {
		t.Errorf("%d springs off (linear: %d), in %d solutions", n, len(linear.Unilateral.OpenSprings), r.Unilateral.Iterations)
	}
	for i, v := range r.Nodes["uy"] {
		near(t, fmt.Sprintf("uy of %d", i), v, linear.Nodes["uy"][i], 1e-3*(math.Abs(v)+1e-3))
	}
	sum := 0.0
	for node, v := range gidValues(t, m, r, "Elastic_lines//qy", "N/m") {
		if v[1] < 0 {
			t.Errorf("the ground pulls at node %d: %g", node, v[1])
		}
		sum += v[1]
	}
	near(t, "the ground", sum, 7500, 1)
	near(t, "the reactions", r.Summary.Springs["fy"], 7500, 1)
}
