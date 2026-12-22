package gidmodel

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"strings"
	"testing"

	"github.com/osi4iot/fem_go_lib/fem"
)

// spd is the data tree of the problemtype, as GiD has it before conditions are given.
func spd(t *testing.T) *Node {
	t.Helper()
	f, err := os.Open("../gid/femgo.gid/femgo.spd")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	tree, err := ReadTree(f)
	if err != nil {
		t.Fatal(err)
	}
	return tree
}

// assign gives a condition to a group, as CustomLib does: a group inside the condition with a copy of its values.
func assign(t *testing.T, tree *Node, condition, group string, values map[string]string) {
	t.Helper()
	c := tree.find("condition", condition)
	if c == nil {
		t.Fatalf("no condition %s in the spd", condition)
	}
	g := &Node{Tag: "group", Attrs: map[string]string{"n": group}}
	for _, v := range c.Children {
		if v.Tag != "value" {
			continue
		}
		copied := &Node{Tag: "value", Attrs: map[string]string{}}
		for k, a := range v.Attrs {
			copied.Attrs[k] = a
		}
		if nv, ok := values[v.Attrs["n"]]; ok {
			copied.Attrs["v"] = nv
			delete(values, v.Attrs["n"])
		}
		g.Children = append(g.Children, copied)
	}
	for k := range values {
		t.Fatalf("the condition %s has no value %s", condition, k)
	}
	c.Children = append(c.Children, g)
}

// assignOn is assign of a condition that takes points, lines and surfaces.
func assignOn(t *testing.T, tree *Node, condition, entity, group string, values map[string]string) {
	t.Helper()
	assign(t, tree, condition, group, values)
	c := tree.find("condition", condition)
	c.Children[len(c.Children)-1].Attrs["ov"] = entity
}

// set changes values of a container (or a blockdata, by "kind/name").
func set(t *testing.T, tree *Node, where string, values map[string]string) {
	t.Helper()
	var n *Node
	if kind, name, ok := strings.Cut(where, "/"); ok {
		for _, b := range tree.all("blockdata", kind) {
			if b.Attrs["name"] == name {
				n = b
			}
		}
	} else {
		n = tree.find("container", where)
	}
	if n == nil {
		t.Fatalf("no %s in the spd", where)
	}
	for k, v := range values {
		found := false
		for _, c := range n.Children {
			if c.Tag == "value" && c.Attrs["n"] == k {
				c.Attrs["v"], found = v, true
			}
		}
		if !found {
			t.Fatalf("%s has no value %s", where, k)
		}
	}
}

// copyBlock adds a blockdata like another one, with another name, as the button Copy of CustomLib.
func copyBlock(t *testing.T, tree *Node, kind, from, name string, values map[string]string) {
	t.Helper()
	for _, parent := range append([]*Node{tree}, tree.all("container", "")...) {
		for _, b := range parent.Children {
			if b.Tag == "blockdata" && b.Attrs["n"] == kind && b.Attrs["name"] == from {
				c := &Node{Tag: "blockdata", Attrs: map[string]string{"n": kind, "name": name}}
				for _, v := range b.Children {
					c.Children = append(c.Children, &Node{Tag: v.Tag, Attrs: map[string]string{"n": v.Attrs["n"], "v": v.Attrs["v"]}})
				}
				parent.Children = append(parent.Children, c)
				set(t, tree, kind+"/"+name, values)
				return
			}
		}
	}
	t.Fatalf("no %s %s", kind, from)
}

func mesh(t *testing.T, text string) *Mesh {
	t.Helper()
	m, err := ReadMesh(strings.NewReader(text))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func solve(t *testing.T, m *Mesh, tree *Node) (map[string]any, *fem.Result) {
	t.Helper()
	model, run, warnings, err := Model(m, tree)
	if err != nil {
		t.Fatal(err)
	}
	// the numbers of GiD of each node and element of the model, for the postprocess
	nodes, elements := model["nodes"].([][]float64), model["elements"].([][]int)
	if len(run.NodeIDs) != len(nodes) || len(run.ElementIDs) != len(elements) {
		t.Fatalf("%d and %d numbers of GiD for %d nodes and %d elements", len(run.NodeIDs), len(run.ElementIDs), len(nodes), len(elements))
	}
	for i, id := range run.NodeIDs {
		if p := m.Nodes[id]; p[0] != nodes[i][0] || p[1] != nodes[i][1] {
			t.Errorf("node %d of the model is not node %d of GiD", i, id)
		}
	}
	for k, id := range run.ElementIDs {
		if e := m.Elements[id]; run.NodeIDs[elements[k][0]] != e.Nodes[0] {
			t.Errorf("element %d of the model is not element %d of GiD", k, id)
		}
	}
	for _, w := range warnings {
		t.Log("warning:", w)
	}
	data, err := json.Marshal(model)
	if err != nil {
		t.Fatal(err)
	}
	fm, err := fem.ParseJSON(data)
	if err != nil {
		t.Fatalf("%v\n%s", err, data)
	}
	r, err := fem.Solve(context.Background(), fm, fem.Options{})
	if err != nil {
		t.Fatalf("%v\n%s", err, data)
	}
	return model, r
}

// A portal frame of three lines in 3D (each line one element, GiD numbers them as it likes) with its supports, a
// horizontal load in the case W, the weight in G and a combination.
const portal = `femgo-gid 1
nodes
1 0 0 0
2 0 0 3
3 4 0 3
4 4 0 0
7 9 9 9
end nodes
elements
11 Linear 2 1 2
12 Linear 2 2 3
13 Linear 2 4 3
end elements
group Columns
nodes 1 2 3 4
elements 11 13
end group
group Beam
nodes 2 3
elements 12
end group
group {Base supports}
nodes 1 4 7
elements
end group
group Top
nodes 2
elements
end group
`

func TestPortal(t *testing.T) {
	tree := spd(t)
	assign(t, tree, "bars", "Columns", map[string]string{"section": "IPE 200"})
	assign(t, tree, "bars", "Beam", map[string]string{"section": "Rectangle 0.3x0.5", "material": "Concrete", "release_end": "hinge"})
	assign(t, tree, "supports", "Base supports", map[string]string{"fix_rx": "1", "fix_ry": "1", "fix_rz": "1"})
	assign(t, tree, "point_loads", "Top", map[string]string{"fx": "1e4", "case": "W"})
	set(t, tree, "gravity", map[string]string{"active": "1", "case": "G"})
	copyBlock(t, tree, "case", "G", "W", map[string]string{"type": "variable"})
	set(t, tree, "combination/Combination 1", map[string]string{"active": "1", "factors": "G: 1.35, W: 1.5"})
	model, r := solve(t, mesh(t, portal), tree)

	if s := fmt.Sprint(model["sets"]); s != "map[Base supports:[0 3] Top:[1]]" {
		t.Errorf("sets %s", s) // node 7 is in no element
	}
	if s := fmt.Sprint(model["elementSets"]); s != "map[Beam:[1] Columns:[0 2]]" {
		t.Errorf("element sets %s", s)
	}
	if s := fmt.Sprint(model["supports"]); s != "[map[fix:fixed nodes:Base supports]]" {
		t.Errorf("supports %s", s)
	}
	if s := fmt.Sprint(model["materials"]); s != "map[Concrete:M023 Steel:M002]" {
		t.Errorf("materials %s", s)
	}
	if r.Combination == nil || *r.Combination != "Combination 1" {
		t.Fatalf("combination %v", r.Combination)
	}
	// the reactions take the load of the combination
	if fx := r.Summary.Reactions["fx"]; math.Abs(fx+1.5e4) > 1 {
		t.Errorf("Σ reactions fx %g, want -1.5e4", fx)
	}
	if fz := r.Summary.Reactions["fz"]; fz <= 0 {
		t.Errorf("Σ reactions fz %g: the weight", fz)
	}
}

// A 2D plate of quadrilaterals with a pressure on its right edge, and the 2D continuum in a 3D model refused.
func TestPlane(t *testing.T) {
	m := mesh(t, `femgo-gid 1
nodes
1 0 0 0
2 1 0 0
3 2 0 0
4 0 1 0
5 1 1 0
6 2 1 0
end nodes
elements
1 Quadrilateral 4 1 2 5 4
2 Quadrilateral 4 2 3 6 5
end elements
group Plate
nodes 1 2 3 4 5 6
elements 1 2
end group
group Left
nodes 1 4
end group
group Right
nodes 3 6
end group
`)
	tree := spd(t)
	assign(t, tree, "plane", "Plate", map[string]string{"thickness": "0.1"})
	assign(t, tree, "supports", "Left", nil)
	assign(t, tree, "boundary_loads", "Right", map[string]string{"qx": "1e6"})
	if _, _, _, err := Model(m, tree); err == nil || !strings.Contains(err.Error(), "2D models") {
		t.Fatalf("a 2D continuum in 3D: %v", err)
	}
	set(t, tree, "general", map[string]string{"dimension": "2D"})
	model, r := solve(t, m, tree)
	if model["elemType"] != "QU04" || model["planeType"] != "planeStress" {
		t.Errorf("elemType %v, planeType %v", model["elemType"], model["planeType"])
	}
	// on an edge qx is per unit length (the thickness in it): 1e6 N/m × 1 m
	if fx := r.Summary.Reactions["fx"]; math.Abs(fx+1e6) > 1 {
		t.Errorf("Σ reactions fx %g", fx)
	}
}

// Contact: a block pressed on another one, the two at the same place on y = 1 with their own nodes. The slave is
// given with its body; the pressure goes through the contact.
func TestContact(t *testing.T) {
	m := mesh(t, `femgo-gid 1
nodes
1 0 0 0
2 1 0 0
3 2 0 0
4 0 1 0
5 1 1 0
6 2 1 0
7 0 1 0
8 1 1 0
9 2 1 0
10 0 2 0
11 1 2 0
12 2 2 0
end nodes
elements
1 Quadrilateral 4 1 2 5 4
2 Quadrilateral 4 2 3 6 5
3 Quadrilateral 4 7 8 11 10
4 Quadrilateral 4 8 9 12 11
end elements
group Lower
nodes 1 2 3 4 5 6
elements 1 2
end group
group Upper
nodes 7 8 9 10 11 12
elements 3 4
end group
group Base
nodes 1 2 3
end group
group Corner
nodes 10
end group
group Top
nodes 10 11 12
end group
group Below
nodes 4 5 6 7 8 9
end group
group Above
nodes 4 5 6 7 8 9
end group
`)
	tree := spd(t)
	set(t, tree, "general", map[string]string{"dimension": "2D", "planeType": "planeStrain"})
	assign(t, tree, "plane", "Lower", nil)
	assign(t, tree, "plane", "Upper", nil)
	assign(t, tree, "supports", "Base", nil)
	assign(t, tree, "supports", "Corner", map[string]string{"fix_uy": "0"})
	assign(t, tree, "boundary_loads", "Top", map[string]string{"p": "1e6"})
	if _, _, _, err := Model(m, tree); err != nil {
		t.Fatalf("without contact the model is made (and then is a mechanism): %v", err)
	}
	// the two surfaces have the nodes of both bodies there: each says its body
	assign(t, tree, "contact_surfaces", "Above", map[string]string{"role": "slave", "body": "Upper"})
	if _, _, _, err := Model(m, tree); err == nil || !strings.Contains(err.Error(), "slave surface and a master") {
		t.Fatalf("a pair without master: %v", err)
	}
	assign(t, tree, "contact_surfaces", "Below", map[string]string{"role": "master", "body": "Lower"})
	model, r := solve(t, m, tree)
	// in 2D a support of ux alone is not "pinned" (ux and uy)
	if fix := model["supports"].([]any)[1].(map[string]any)["fix"]; fmt.Sprint(fix) != "[ux]" {
		t.Errorf("the corner holds %v, want [ux]", fix)
	}
	contacts := model["contacts"].([]any)
	c := contacts[0].(map[string]any)
	if c["slave"].(map[string]any)["elements"] != "contact Contact 1 slave body" || c["master"].(map[string]any)["boundary"] != "contact Contact 1 master" {
		t.Errorf("contacts %v", contacts)
	}
	// 1 MPa on 2 m (per unit thickness) goes through the contact to the base
	if r.Contact == nil || len(r.Contact.Pairs) != 1 {
		t.Fatalf("contact %+v", r.Contact)
	}
	if fy := r.Contact.Pairs[0].Force[1]; math.Abs(fy-2e6) > 1 {
		t.Errorf("force of the master on the slave %g, want 2e6", fy)
	}
	if fy := r.Summary.Reactions["fy"]; math.Abs(fy-2e6) > 1 {
		t.Errorf("Σ reactions fy %g", fy)
	}
	// a pair of the conditions that is not among the pairs, and a self surface with a slave
	assign(t, tree, "contact_surfaces", "Top", map[string]string{"role": "self"})
	if _, _, _, err := Model(m, tree); err == nil || !strings.Contains(err.Error(), "self contact is of one surface") {
		t.Fatalf("self with slave and master: %v", err)
	}
	c2 := tree.find("condition", "contact_surfaces")
	c2.Children = c2.Children[:len(c2.Children)-1]
	assign(t, tree, "contact_surfaces", "Top", map[string]string{"pair": "Contact 2", "role": "self"})
	if _, _, _, err := Model(m, tree); err == nil || !strings.Contains(err.Error(), "not among the pairs") {
		t.Fatalf("an unknown pair: %v", err)
	}
}

// Shells: triangles only; the modes of a plate.
func TestShellModes(t *testing.T) {
	m := mesh(t, `femgo-gid 1
nodes
1 0 0 0
2 1 0 0
3 1 1 0
4 0 1 0
end nodes
elements
1 Quadrilateral 4 1 2 3 4
end elements
group Slab
nodes 1 2 3 4
elements 1
end group
group Edge
nodes 1 4
end group
`)
	tree := spd(t)
	assign(t, tree, "shells", "Slab", nil)
	assign(t, tree, "supports", "Edge", map[string]string{"fix_rx": "1", "fix_ry": "1", "fix_rz": "1"})
	if _, _, _, err := Model(m, tree); err == nil || !strings.Contains(err.Error(), "linear triangles") {
		t.Fatalf("shells of quadrilaterals: %v", err)
	}
	m = mesh(t, `femgo-gid 1
nodes
1 0 0 0
2 1 0 0
3 1 1 0
4 0 1 0
end nodes
elements
1 Triangle 3 1 2 3
2 Triangle 3 1 3 4
end elements
group Slab
nodes 1 2 3 4
elements 1 2
end group
group Edge
nodes 1 4
end group
`)
	set(t, tree, "analysis", map[string]string{"type": "modal", "modes": "3"})
	_, r := solve(t, m, tree)
	if len(r.Modes) != 3 || r.Modes[0].F <= 0 {
		t.Errorf("modes %v", len(r.Modes))
	}
}

// A transient of a cantilever with a load that grows by a time function: its states every 10 steps.
func TestTransient(t *testing.T) {
	m := mesh(t, `femgo-gid 1
nodes
1 0 0 0
2 2 0 0
end nodes
elements
1 Linear 2 1 2
end elements
group Bar
nodes 1 2
elements 1
end group
group Root
nodes 1
end group
group Tip
nodes 2
end group
`)
	tree := spd(t)
	set(t, tree, "general", map[string]string{"dimension": "2D"})
	assign(t, tree, "bars", "Bar", nil)
	assign(t, tree, "supports", "Root", map[string]string{"fix_rz": "1"})
	assign(t, tree, "point_loads", "Tip", map[string]string{"fy": "-100", "function": "ramp"})
	set(t, tree, "analysis", map[string]string{"type": "transient", "dt": "0.01", "steps": "50"})
	set(t, tree, "output", map[string]string{"results_every": "10"})
	model, r := solve(t, m, tree)
	if s := fmt.Sprint(model["output"]); s != "map[fields:[0.1 0.2 0.3 0.4 0.5]]" {
		t.Errorf("output %s", s)
	}
	if s := fmt.Sprint(model["functions"]); s != "map[ramp:map[t0:0 t1:1 type:ramp]]" {
		t.Errorf("functions %s", s)
	}
	if len(r.Snapshots) != 5 {
		t.Errorf("%d snapshots", len(r.Snapshots))
	}
}

// The explicit method: geometry nonlinear by itself, the motion of the supports by its function, and the results at the
// steps asked.
func TestExplicit(t *testing.T) {
	m := mesh(t, `femgo-gid 1
nodes
1 0 0 0
2 2 0 0
end nodes
elements
1 Linear 2 1 2
end elements
group Bar
nodes 1 2
elements 1
end group
group Root
nodes 1
end group
group Tip
nodes 2
end group
`)
	tree := spd(t)
	set(t, tree, "general", map[string]string{"dimension": "2D"})
	assign(t, tree, "bars", "Bar", nil)
	assign(t, tree, "supports", "Root", map[string]string{"fix_rz": "1"})
	assign(t, tree, "point_loads", "Tip", map[string]string{"fy": "-100"})
	set(t, tree, "analysis", map[string]string{"type": "transient", "method": "explicit", "dt": "0.001", "steps": "10",
		"maxIterations": "30", "mass": "consistent"})
	model, r := solve(t, m, tree)
	a := model["analysis"].(map[string]any)
	if a["method"] != "explicit" || a["geometry"] != "nonlinear" || a["maxIterations"] != nil || a["mass"] != nil || a["motion"] != nil {
		t.Errorf("analysis %v", a)
	}
	if r.Explicit == nil || len(r.Snapshots) == 0 {
		t.Errorf("explicit %v, %d snapshots", r.Explicit, len(r.Snapshots))
	}
	set(t, tree, "analysis", map[string]string{"motion": "push"})
	if _, _, _, err := Model(m, tree); err == nil || !strings.Contains(err.Error(), `"push", which is not among the time functions`) {
		t.Errorf("a motion without its function: %v", err)
	}
}

// The self contact of shells in the explicit method: GiD gives only the nodes of the contact surface, whose shells are
// the surface; the plasticity of their material is followed.
func TestExplicitShellSelfContact(t *testing.T) {
	m := mesh(t, `femgo-gid 1
nodes
1 0 0 0
2 1 0 0
3 1 1 0
4 0 1 0
5 2 0 0
end nodes
elements
1 Triangle 3 1 2 3
2 Triangle 3 1 3 4
3 Triangle 3 2 5 3
end elements
group Slab
nodes 1 2 3 4 5
elements 1 2 3
end group
group Edge
nodes 1 4
end group
group Fold
nodes 1 2 3 4
end group
`)
	tree := spd(t)
	set(t, tree, "material/Steel", map[string]string{"plasticity": "1", "fy": "2.5e8", "hardening": "1e9"})
	assign(t, tree, "shells", "Slab", nil)
	assign(t, tree, "supports", "Edge", map[string]string{"fix_rx": "1", "fix_ry": "1", "fix_rz": "1"})
	assign(t, tree, "contact_surfaces", "Fold", map[string]string{"role": "self"})
	set(t, tree, "pair/Contact 1", map[string]string{"method": "dual", "penalty": "50"}) // hidden in the explicit method
	set(t, tree, "analysis", map[string]string{"type": "transient", "method": "explicit", "dt": "0.001", "steps": "2"})
	model, _, warnings, err := Model(m, tree)
	if err != nil {
		t.Fatal(err)
	}
	c := model["contacts"].([]any)[0].(map[string]any)
	if c["method"] != nil || c["penalty"] != nil {
		t.Errorf("the explicit method has its own penalty: %v", c)
	}
	if self := c["self"].(map[string]any); self["elements"] != "contact Contact 1 self" {
		t.Errorf("self %v", self)
	}
	if got := fmt.Sprint(model["elementSets"].(map[string]any)["contact Contact 1 self"]); got != "[0 1]" {
		t.Errorf("the shells of the surface %s, want the two of the nodes of Fold", got)
	}
	p := model["properties"].([]any)[0].(map[string]any)
	if fmt.Sprint(p["plasticity"]) != "map[fy:2.5e+08 hardening:1e+09]" || len(warnings) > 0 {
		t.Errorf("plasticity %v, warnings %v", p["plasticity"], warnings)
	}
}

// The imperfection, a shape of linear buckling added to the geometry: in the static analysis and the transient ones
// (direct and explicit) with geometry nonlinear, and only there.
func TestImperfection(t *testing.T) {
	m := mesh(t, `femgo-gid 1
nodes
1 0 0 0
2 0 1 0
3 0 2 0
end nodes
elements
1 Linear 2 1 2
2 Linear 2 2 3
end elements
group Column
nodes 1 2 3
elements 1 2
end group
group Foot
nodes 1
end group
group Head
nodes 3
end group
`)
	tree := spd(t)
	set(t, tree, "general", map[string]string{"dimension": "2D"})
	set(t, tree, "material/Steel", map[string]string{"rho": "7850"})
	assign(t, tree, "bars", "Column", nil)
	assign(t, tree, "supports", "Foot", nil)
	assign(t, tree, "supports", "Head", map[string]string{"fix_uy": "0"})
	assign(t, tree, "point_loads", "Head", map[string]string{"fy": "-1000", "function": "ramp"})
	for _, c := range []map[string]string{
		{"type": "static", "geometry": "nonlinear"},
		{"type": "transient", "geometry": "nonlinear", "method": "direct", "dt": "0.01", "steps": "3"},
		{"type": "transient", "geometry": "linear", "method": "explicit", "dt": "0.001", "steps": "2"},
	} {
		c["imperfectionMode"], c["imperfectionAmplitude"] = "1", "-0.002"
		set(t, tree, "analysis", c)
		model, r := solve(t, m, tree)
		a := model["analysis"].(map[string]any)
		if fmt.Sprint(a["imperfection"]) != "map[amplitude:-0.002 mode:1]" {
			t.Errorf("%v: imperfection %v", c, a["imperfection"])
		}
		if len(r.Imperfection) != 1 || r.Imperfection[0].Amplitude != -0.002 {
			t.Errorf("%v: the result has %+v", c, r.Imperfection)
		}
	}
	// only on the elements of Imperfection zone: the upper bar
	m.Groups["Upper"] = &Group{Nodes: []int{2, 3}, Elements: []int{2}}
	set(t, tree, "analysis", map[string]string{"type": "static", "geometry": "nonlinear", "imperfectionOn": "zone"})
	if _, _, _, err := Model(m, tree); err == nil || !strings.Contains(err.Error(), "Imperfection zone (Analysis), which has none") {
		t.Errorf("a zone without groups: %v", err)
	}
	assign(t, tree, "imperfection_zone", "Upper", nil)
	model, r := solve(t, m, tree)
	if a := model["analysis"].(map[string]any); fmt.Sprint(a["imperfection"]) != "map[amplitude:-0.002 elements:imperfection zone mode:1]" ||
		fmt.Sprint(model["elementSets"].(map[string]any)["imperfection zone"]) != "[1]" {
		t.Errorf("zone: %v %v", a["imperfection"], model["elementSets"])
	}
	if len(r.Imperfection) != 1 {
		t.Errorf("zone: the result has %+v", r.Imperfection)
	}
	set(t, tree, "analysis", map[string]string{"imperfectionOn": "all"})
	// geometry linear: the tree hides it, and the model has none
	set(t, tree, "analysis", map[string]string{"type": "static", "geometry": "linear"})
	if model, _, _, err := Model(m, tree); err != nil || model["analysis"].(map[string]any)["imperfection"] != nil {
		t.Errorf("geometry linear: %v %v", err, model["analysis"])
	}
	set(t, tree, "analysis", map[string]string{"geometry": "nonlinear", "imperfectionAmplitude": ""})
	if _, _, _, err := Model(m, tree); err == nil || !strings.Contains(err.Error(), "needs its amplitude") {
		t.Errorf("without amplitude: %v", err)
	}
}

// What the problemtype gets wrong is said.
func TestErrors(t *testing.T) {
	m := mesh(t, portal)
	for _, c := range []struct {
		name string
		edit func(*Node)
		want string
	}{
		{"no properties", func(*Node) {}, "no element has properties"},
		{"unknown case", func(tree *Node) {
			assign(t, tree, "bars", "Columns", nil)
			assign(t, tree, "point_loads", "Top", map[string]string{"fx": "1", "case": "Q"})
		}, `load case "Q"`},
		{"group not meshed", func(tree *Node) {
			assign(t, tree, "bars", "Columns", nil)
			assign(t, tree, "supports", "Missing", nil)
		}, "generate the mesh again"},
		{"bad number", func(tree *Node) {
			assign(t, tree, "bars", "Columns", map[string]string{"divisions": "four"})
		}, "not a number"},
	} {
		tree := spd(t)
		c.edit(tree)
		if _, _, _, err := Model(m, tree); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", c.name, err, c.want)
		}
	}
	if _, err := ReadMesh(strings.NewReader("nodes\n")); err == nil {
		t.Error("a file that is not of the problemtype")
	}
	if _, err := ReadMesh(strings.NewReader("femgo-gid 1\nelements\n1 Linear 3 1 2\nend elements\n")); err == nil {
		t.Error("an element with fewer nodes than it says")
	}
}

func TestTclWord(t *testing.T) {
	for in, want := range map[string]string{"Columns": "Columns", "{Base supports}": "Base supports", `a\ b`: "a b", `"x y"`: "x y"} {
		if got, err := tclWord(in); err != nil || got != want {
			t.Errorf("%s: %q %v", in, got, err)
		}
	}
}

// What the tree hides is ignored: the time function of a load in a static analysis, a follower load with small
// displacements, the supports of the structure in a thermal problem.
func TestHidden(t *testing.T) {
	tree := spd(t)
	assign(t, tree, "bars", "Columns", map[string]string{"section": "IPE 200"})
	assign(t, tree, "bars", "Beam", map[string]string{"section": "IPE 200"})
	assign(t, tree, "supports", "Base supports", map[string]string{"fix_rx": "1", "fix_ry": "1", "fix_rz": "1"})
	assign(t, tree, "point_loads", "Top", map[string]string{"fx": "1e4", "function": "ramp", "follower": "1"})
	assign(t, tree, "temperatures", "Top", map[string]string{"T": "50"})
	model, _, _, err := Model(mesh(t, portal), tree)
	if err != nil {
		t.Fatal(err)
	}
	if s := fmt.Sprint(model["loads"]); s != "[map[fx:10000 nodes:Top]]" {
		t.Errorf("loads %s: no function nor follower in a linear static analysis", s)
	}
	if model["temperatures"] != nil {
		t.Errorf("temperatures %v in a structural problem", model["temperatures"])
	}
	set(t, tree, "general", map[string]string{"problem": "thermal"})
	model, _, _, err = Model(mesh(t, portal), tree)
	if err != nil {
		t.Fatal(err)
	}
	if model["supports"] != nil || model["temperatures"] == nil {
		t.Errorf("supports %v and temperatures %v in a thermal problem", model["supports"], model["temperatures"])
	}
}

// dependsOn tells whether a value of the tree declares that another one beside it depends on it.
func dependsOn(selector *Node, name string) bool {
	for _, d := range selector.Children {
		if d.Tag == "dependencies" && strings.HasPrefix(d.Attrs["node"], "../value[") && strings.Contains(d.Attrs["node"], "@n='"+name+"'") {
			return true
		}
	}
	return false
}

// The rules of the states of the tree (femgo::Show in femgo.tcl) name what exists.
func TestShowRules(t *testing.T) {
	tree := spd(t)
	known := map[string]bool{"problem": true, "dimension": true, "planeType": true, "type": true, "geometry": true, "method": true, "damping": true, "ov": true}
	var check func(parent, n *Node)
	count := 0
	check = func(parent, n *Node) {
		// GiD fails when it draws a list of names that does not go in pairs (one with a comma)
		if d := n.Attrs["dict"]; d != "" && len(strings.Split(d, ","))%2 != 0 {
			t.Errorf("%s: the names %q do not go in pairs", n.Attrs["n"], d)
		}
		if st := n.Attrs["state"]; st != "" {
			rule, ok := strings.CutPrefix(strings.Replace(st, "femgo::ShowDisabled ", "femgo::Show ", 1), "[femgo::Show %W {")
			if rule, ok = strings.CutSuffix(rule, "}]"); !ok {
				t.Fatalf("state %q of %s", st, n.Attrs["n"])
			}
			count++
			for _, alt := range strings.Split(rule, " or ") {
				for _, c := range strings.Fields(alt) {
					if c == "mechanics" || c == "heat" || c == "plastic" {
						continue
					}
					if c == "custom" || c == "usual" { // by the Material beside it, which must refresh it
						if parent.find("value", "usual") == nil || n.Tag == "value" && n.Attrs["n"] != "usual" && !dependsOn(parent.find("value", "usual"), n.Attrs["n"]) {
							t.Errorf("%s: %s needs a value usual beside it that has <dependencies> on it", n.Attrs["n"], c)
						}
						continue
					}
					key, wanted, ok := strings.Cut(c, "=")
					switch {
					case !ok || wanted == "":
						t.Errorf("%s: condition %q", n.Attrs["n"], c)
					case strings.HasPrefix(key, "./"):
						if n.find("value", key[2:]) == nil {
							t.Errorf("%s: no value %s inside it", n.Attrs["n"], key[2:])
						}
					case strings.HasPrefix(key, "."):
						if parent.value(key[1:]) == "" && parent.find("value", key[1:]) == nil {
							t.Errorf("%s: no value %s beside it", n.Attrs["n"], key[1:])
						}
						// GiD's windows show or hide a value only when the one it depends on says so
						if n.Tag == "value" && !dependsOn(parent.find("value", key[1:]), n.Attrs["n"]) {
							t.Errorf("%s: the value %s beside it has no <dependencies> on it", n.Attrs["n"], key[1:])
						}
					case !known[key]:
						t.Errorf("%s: unknown key %q", n.Attrs["n"], key)
					}
				}
			}
		}
		for _, c := range n.Children {
			check(n, c)
		}
	}
	check(nil, tree)
	if count < 100 {
		t.Errorf("%d rules", count)
	}
}

// A material takes what its Material and Type show: one of the list by its id (with its own density if given), a
// custom isotropic one without E2 nor G, an orthotropic one with them, a fabric without plasticity; a tree from before
// Type keeps what it has.
func TestMaterialKinds(t *testing.T) {
	m := mesh(t, `femgo-gid 1
nodes
1 0 0 0
2 1 0 0
3 1 1 0
4 0 1 0
end nodes
elements
1 Triangle 3 1 2 3
2 Triangle 3 1 3 4
end elements
group Slab
nodes 1 2 3 4
elements 1 2
end group
group Edge
nodes 1 4
end group
`)
	material := func(values map[string]string) (any, map[string]any) {
		t.Helper()
		tree := spd(t)
		assign(t, tree, "shells", "Slab", map[string]string{"material": "Fabric"})
		assign(t, tree, "supports", "Edge", map[string]string{"fix_rx": "1", "fix_ry": "1", "fix_rz": "1"})
		set(t, tree, "material/Fabric", values)
		model, _, _, err := Model(m, tree)
		if err != nil {
			t.Fatal(err)
		}
		props, _ := model["properties"].([]any)
		var p map[string]any
		if len(props) > 0 {
			p, _ = props[0].(map[string]any)
		}
		return model["materials"].(map[string]any)["Fabric"], p
	}
	if got, _ := material(map[string]string{"usual": "Aluminium alloy 6061-T6 (M011)", "E": "1", "rho": ""}); got != "M011" {
		t.Errorf("usual: %v", got)
	}
	if got, _ := material(map[string]string{"usual": "Aluminium alloy 6061-T6 (M011)", "rho": "270000"}); fmt.Sprint(got) != "map[rho:270000 usual:M011]" {
		t.Errorf("usual with rho: %v", got)
	}
	if got, _ := material(map[string]string{"usual": "S275", "rho": ""}); got != "S275" {
		t.Errorf("a name of an older tree: %v", got)
	}
	if got, _ := material(map[string]string{"kind": "isotropic", "E": "7e10"}); fmt.Sprint(got) != "map[E:7e+10 nu:0.3 rho:1000]" {
		t.Errorf("isotropic: %v", got)
	}
	if got, p := material(map[string]string{"kind": "orthotropic", "plasticity": "1", "fy": "2e8"}); fmt.Sprint(got) != "map[E:1e+09 E2:8e+08 G:5e+07 fy:2e+08 nu:0.3 rho:1000]" || p["plasticity"] == nil {
		t.Errorf("orthotropic: %v, %v", got, p)
	}
	if got, p := material(map[string]string{"plasticity": "1", "fy": "2e8"}); fmt.Sprint(got) != "map[E:1e+09 E2:8e+08 G:5e+07 nu:0.3 rho:1000]" || p["plasticity"] != nil {
		t.Errorf("fabric: %v, %v", got, p)
	}
	if got, _ := material(map[string]string{"usual": "", "kind": ""}); fmt.Sprint(got) != "map[E:1e+09 E2:8e+08 G:5e+07 nu:0.3 rho:1000]" {
		t.Errorf("a tree from before Type: %v", got)
	}
}
