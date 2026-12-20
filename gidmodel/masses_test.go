package gidmodel

import (
	"fmt"
	"math"
	"strings"
	"testing"
)

// A plate of 2 × 1 m, with the line of its first side meshed and in no property, and a bar that goes on from a corner.
const plate = `femgo-gid 1
nodes
1 0 0 0
2 2 0 0
3 2 1 0
4 0 1 0
5 5 0 0
end nodes
elements
1 Triangle 3 1 2 3
2 Triangle 3 1 3 4
3 Linear 2 1 2
4 Linear 2 2 5
end elements
group Plate
nodes 1 2 3 4
elements 1 2
end group
group Side
nodes 1 2
elements 3
end group
group Bar
nodes 2 5
elements 4
end group
group Corners
nodes 1 2 3 4 5
end group
group Corner
nodes 3
end group
`

// The masses on points, lines and surfaces: their weight, and where it goes.
func TestMasses(t *testing.T) {
	m := mesh(t, plate)
	tree := spd(t)
	assign(t, tree, "shells", "Plate", nil)
	assign(t, tree, "bars", "Bar", nil)
	assign(t, tree, "supports", "Corners", map[string]string{"fix_rx": "1", "fix_ry": "1", "fix_rz": "1"})
	assign(t, tree, "self_weight", "Plate", nil)
	assign(t, tree, "self_weight", "Bar", nil)
	weight := func(r float64) float64 { return r / 9.81 }
	steel := 2*0.01*7850 + 3*2.85e-3*7850
	_, r := solve(t, m, tree)
	near(t, "the steel", weight(r.Summary.Reactions["fz"]), steel, 1e-3)

	// the self weight of all the elements, in one group
	m.Groups["All"] = &Group{Nodes: []int{1, 2, 3, 4, 5}, Elements: []int{1, 2, 4}}
	tree = spd(t)
	assign(t, tree, "shells", "Plate", nil)
	assign(t, tree, "bars", "Bar", nil)
	assign(t, tree, "supports", "Corners", map[string]string{"fix_rx": "1", "fix_ry": "1", "fix_rz": "1"})
	assign(t, tree, "self_weight", "All", nil)
	assign(t, tree, "masses", "Corner", map[string]string{"m": "7"})
	assignOn(t, tree, "masses", "line", "Side", map[string]string{"line_m": "30"})
	assignOn(t, tree, "masses", "line", "Bar", map[string]string{"line_m": "40"})
	assignOn(t, tree, "masses", "surface", "Plate", map[string]string{"surface_m": "60"})
	model, r2 := solve(t, m, tree)
	near(t, "with the masses", weight(r2.Summary.Reactions["fz"])-weight(r.Summary.Reactions["fz"]), 7+30*2+40*3+60*2, 1e-6)
	if s := fmt.Sprint(model["masses"]); !strings.Contains(s, "map[elements:bars with the mass Bar mPerLength:40]") || strings.Count(s, "mPerLength") != 1 {
		t.Errorf("masses %s", s)
	}
	for node, want := range map[string]float64{"3": 7 + 40, "4": 20, "0": 30 + 40} { // the third of each triangle of 1 m²
		got := weight(r2.Reactions["fz"][fmt.Sprint(nodeOf(node))] - r.Reactions["fz"][fmt.Sprint(nodeOf(node))])
		near(t, "node "+node, got, want, 1e-6)
	}

	// the same with the self weight in a group for each part
	c := tree.find("condition", "self_weight")
	c.Children = c.Children[:len(c.Children)-1]
	assign(t, tree, "self_weight", "Plate", nil)
	assign(t, tree, "self_weight", "Bar", nil)
	model, r3 := solve(t, m, tree)
	near(t, "by parts", r3.Summary.Reactions["fz"], r2.Summary.Reactions["fz"], 1e-9)
	if n := len(model["loads"].([]any)); n != 1 {
		t.Errorf("%d loads", n)
	}

	delete(m.Elements, 3)
	m.Groups["Side"].Elements = nil
	if _, _, _, err := Model(m, tree); err == nil || !strings.Contains(err.Error(), "mesh again") {
		t.Errorf("a line that is not meshed: %v", err)
	}
}

// nodeOf is the node of the model (from 0) of a corner: "0" the first, "3" and "4" those of GiD.
func nodeOf(name string) int { return map[string]int{"0": 0, "3": 2, "4": 3}[name] }

// The shares of each element add up to its length or area, none negative.
func TestMassShares(t *testing.T) {
	b := &builder{mesh: &Mesh{Nodes: map[int][3]float64{1: {0, 0, 0}, 2: {3, 0, 0}, 3: {4, 2, 0}, 4: {0, 2, 0}, 5: {1.5, 0, 0}, 6: {3.5, 1, 0}, 7: {2, 2, 0}, 8: {0, 1, 0}, 9: {1.75, 1, 0}}}}
	for _, c := range []struct {
		kind  string
		nodes []int
		size  float64
	}{
		{"Linear", []int{1, 2}, 3}, {"Linear", []int{1, 2, 5}, 3}, {"Triangle", []int{1, 2, 4}, 3}, {"Triangle", []int{1, 2, 4, 5, 9, 8}, 3},
		{"Quadrilateral", []int{1, 2, 3, 4}, 7}, {"Quadrilateral", []int{1, 2, 3, 4, 5, 6, 7, 8}, 7}, {"Quadrilateral", []int{1, 2, 3, 4, 5, 6, 7, 8, 9}, 7},
	} {
		sum := 0.0
		for _, v := range b.shares(Element{c.kind, c.nodes}) {
			if sum += v; v < 0 {
				t.Errorf("%s %d: negative", c.kind, len(c.nodes))
			}
		}
		if math.Abs(sum-c.size) > 1e-12 {
			t.Errorf("%s of %d nodes: %g, not %g", c.kind, len(c.nodes), sum, c.size)
		}
	}
	if b.shares(Element{"Tetrahedra", []int{1, 2, 3, 4}}) != nil {
		t.Error("a solid has shares")
	}
}

// What is written of the local axes counts only where they are chosen.
func TestAxesNotChosen(t *testing.T) {
	tree := spd(t)
	assign(t, tree, "bars", "Bar", map[string]string{"orientation": "0,1,0"})
	assign(t, tree, "supports", "Start", map[string]string{"fix_rx": "1", "angle": "30"})
	model, _, _, err := Model(mesh(t, cantilever), tree)
	if s := fmt.Sprint(model["properties"], model["supports"]); err != nil || strings.Contains(s, "orientation") || strings.Contains(s, "angle") || strings.Contains(s, "axes") {
		t.Errorf("%s %v", s, err)
	}
}
