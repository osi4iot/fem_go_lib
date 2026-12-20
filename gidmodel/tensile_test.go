package gidmodel

import (
	"fmt"
	"math"
	"strings"
	"testing"
)

func near(t *testing.T, what string, got, want, tol float64) {
	t.Helper()
	if math.IsNaN(got) || math.Abs(got-want) > tol*math.Abs(want) {
		t.Errorf("%s: %.8g, not %.8g", what, got, want)
	}
}

var nonlinear = map[string]string{"geometry": "nonlinear", "increments": "1"}

// Two cables in line, prestressed, with a load across their middle: 2·T·sin θ = P, T = (N₀ + EA·tan²θ/2)/cos θ.
const line3 = `femgo-gid 1
nodes
1 0 0 0
2 5 0 0
3 10 0 0
end nodes
elements
11 Linear 2 1 2
12 Linear 2 2 3
end elements
group Cable
nodes 1 2 3
elements 11 12
end group
group Ends
nodes 1 3
end group
group Middle
nodes 2
end group
`

func TestCables(t *testing.T) {
	const N0, P, L = 1e5, 1e4, 5.0
	EA := 1.65e11 * math.Pi * 0.02 * 0.02 / 4
	cable := func(values map[string]string) *Node {
		tree := spd(t)
		values["section"], values["material"], values["prestress"] = "Cable d20", "Cable", "1e5"
		assign(t, tree, "bars", "Cable", values)
		assign(t, tree, "supports", "Ends", nil)
		assign(t, tree, "point_loads", "Middle", map[string]string{"fz": "-1e4"})
		return tree
	}
	m := mesh(t, line3)
	// only: of the trusses, hidden for a cable
	tree := cable(map[string]string{"type": "cable", "only": "compression", "release_start": "hinge", "divisions": "4"})
	if _, _, _, err := Model(m, tree); err == nil || !strings.Contains(err.Error(), "geometry nonlinear") {
		t.Fatalf("cables in a linear analysis: %v", err)
	}
	set(t, tree, "analysis", nonlinear)
	model, r := solve(t, m, tree)
	if s := fmt.Sprint(model["properties"]); s != "[map[elemType:CABLE3D elements:Cable material:Cable prestress:100000 section:Cable d20]]" {
		t.Errorf("properties %s", s)
	}
	if a := model["analysis"].(map[string]any); a["maxIterations"] != 400 {
		t.Errorf("analysis %v", a)
	}
	w := -r.Nodes["uz"][1]
	tan := w / L
	near(t, "load held", 2*(N0+EA*tan*tan/2)*tan, P, 1e-4)
	near(t, "N", r.Elements.N[0][0], (N0+EA*tan*tan/2)*math.Hypot(1, tan), 1e-4)

	set(t, tree, "analysis", map[string]string{"maxIterations": "70", "tolerance": "1e-7", "solver": "skyline"})
	model, _, _, err := Model(m, tree)
	if err != nil {
		t.Fatal(err)
	}
	if a := model["analysis"].(map[string]any); a["maxIterations"] != 70 || a["tolerance"] != 1e-7 || a["solver"] != "skyline" {
		t.Errorf("analysis %v", a)
	}

	// a truss with the same prestress; in a linear analysis it is refused, not forgotten
	tree = cable(map[string]string{"type": "truss"})
	if _, _, _, err := Model(m, tree); err == nil || !strings.Contains(err.Error(), "prestress") {
		t.Errorf("a prestress in a linear analysis: %v", err)
	}
	set(t, tree, "analysis", nonlinear)
	if _, r = solve(t, m, tree); math.Abs(r.Nodes["uz"][1]+w) > 1e-6*w {
		t.Errorf("truss %g, cable %g", r.Nodes["uz"][1], -w)
	}

	// in 2D there are no cables
	tree = cable(map[string]string{"type": "cable"})
	set(t, tree, "analysis", nonlinear)
	set(t, tree, "general", map[string]string{"dimension": "2D"})
	if _, _, _, err := Model(m, tree); err == nil || !strings.Contains(err.Error(), "3D models") {
		t.Errorf("cables in 2D: %v", err)
	}
}

// An orthotropic fabric stretched in a square, its edges held, under a pressure: the reactions take it, and the tension
// of a prestress alone is that given.
func TestMembranes(t *testing.T) {
	m := mesh(t, `femgo-gid 1
nodes
1 0 0 0
2 2 0 0
3 2 2 0
4 0 2 0
5 1 1 0
end nodes
elements
1 Triangle 3 1 2 5
2 Triangle 3 2 3 5
3 Triangle 3 3 4 5
4 Triangle 3 4 1 5
end elements
group Fabric
nodes 1 2 3 4 5
elements 1 2 3 4
end group
group Edge
nodes 1 2 3 4
end group
`)
	tree := spd(t)
	assign(t, tree, "membranes", "Fabric", map[string]string{"axes": "direction", "orientation": "1,0,0", "prestress_warp": "5850", "prestress_weft": "5550"})
	assign(t, tree, "supports", "Edge", nil)
	if _, _, _, err := Model(m, tree); err == nil || !strings.Contains(err.Error(), "geometry nonlinear") {
		t.Fatalf("membranes in a linear analysis: %v", err)
	}
	set(t, tree, "analysis", nonlinear)
	model, r := solve(t, m, tree)
	if s := fmt.Sprint(model["properties"]); s != "[map[elemType:MEMBRANE3 elements:Fabric material:Fabric orientation:[1 0 0] prestress:[5850 5550] section:t=0.001]]" {
		t.Errorf("properties %s", s)
	}
	if s := fmt.Sprint(model["materials"]); s != "map[Fabric:map[E:1e+09 E2:8e+08 G:5e+07 nu:0.3 rho:1000]]" {
		t.Errorf("materials %s", s)
	}
	near(t, "N1", *r.Membranes.N1[0], 5850, 1e-6)
	near(t, "N2", *r.Membranes.N2[0], 5550, 1e-6)
	assign(t, tree, "shell_loads", "Fabric", map[string]string{"p": "600"})
	_, r = solve(t, m, tree)
	if r.Nodes["uz"][4] <= 0 || *r.Membranes.N1[0] <= 5850 {
		t.Errorf("uz %g, N1 %g under the pressure", r.Nodes["uz"][4], *r.Membranes.N1[0])
	}
	near(t, "reactions", -r.Summary.Reactions["fz"], 600*4, 1e-6)
}

const cantilever = `femgo-gid 1
nodes
1 0 0 0
2 3 0 0
end nodes
elements
1 Linear 2 1 2
end elements
group Bar
nodes 1 2
elements 1
end group
group Start
nodes 1
end group
group Tip
nodes 2
end group
`

// A cantilever on a semi-rigid end: P·L³/3EI + P·L²/k at its tip.
func TestSemirigid(t *testing.T) {
	m, clamped := mesh(t, cantilever), map[string]string{"fix_rx": "1", "fix_ry": "1", "fix_rz": "1"}
	tree := spd(t)
	assign(t, tree, "bars", "Bar", map[string]string{"release_start": "semirigid", "kz_start": "1e6"})
	assign(t, tree, "supports", "Start", clamped)
	assign(t, tree, "point_loads", "Tip", map[string]string{"fz": "-1e4"})
	model, r := solve(t, m, tree)
	if s := fmt.Sprint(model["properties"].([]any)[0].(map[string]any)["releases"]); s != "map[start:map[rz:1e+06]]" {
		t.Errorf("releases %s", s)
	}
	near(t, "tip", -r.Nodes["uz"][1], 1e4*27/(3*210e9*1.943e-5)+1e4*9/1e6, 5e-3)
	tree = spd(t)
	assign(t, tree, "bars", "Bar", map[string]string{"release_end": "semirigid"})
	if _, _, _, err := Model(m, tree); err == nil || !strings.Contains(err.Error(), "no stiffness") {
		t.Errorf("a semi-rigid end without stiffness: %v", err)
	}
}

// A bar pushed along its axis on a roller over a plane at 30° from the horizontal about y: the tip moves along it.
func TestInclined(t *testing.T) {
	m := mesh(t, cantilever)
	inclined := map[string]string{"fix_ux": "0", "fix_uy": "1", "fix_uz": "1", "axes": "vectors", "axis_x": "0.8660254037844386,0,0.5", "axis_y": "0,1,0"}
	tree := spd(t)
	assign(t, tree, "bars", "Bar", nil)
	assign(t, tree, "supports", "Start", map[string]string{"fix_rx": "1"})
	assign(t, tree, "supports", "Tip", inclined)
	assign(t, tree, "point_loads", "Tip", map[string]string{"fx": "1e5"})
	model, r := solve(t, m, tree)
	if s := fmt.Sprint(model["supports"].([]any)[1]); s != "map[axes:map[x:[0.8660254037844386 0 0.5] y:[0 1 0]] fix:[uy uz] nodes:Tip]" {
		t.Errorf("support %s", s)
	}
	near(t, "slope", r.Nodes["uz"][1]/r.Nodes["ux"][1], math.Tan(math.Pi/6), 1e-6)

	for want, values := range map[string]map[string]string{
		"only one":      {"axes": "vectors", "axis_x": "1,0,0", "axis_y": ""},
		"only holds at": {"axes": "angle", "angle": "30", "uz": "0.01"},
	} {
		tree = spd(t)
		assign(t, tree, "bars", "Bar", nil)
		assign(t, tree, "supports", "Tip", values)
		if _, _, _, err := Model(m, tree); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%v: %v", values, err)
		}
	}

	// the same roller, its normal a spring
	tree = spd(t)
	assign(t, tree, "bars", "Bar", nil)
	assign(t, tree, "supports", "Start", map[string]string{"fix_rx": "1"})
	assign(t, tree, "springs", "Tip", map[string]string{"kuy": "1e12", "kuz": "1e12", "axes": "vectors", "axis_x": "0.8660254037844386,0,0.5", "axis_y": "0,1,0"})
	assign(t, tree, "point_loads", "Tip", map[string]string{"fx": "1e5"})
	_, rs := solve(t, m, tree)
	near(t, "spring", rs.Nodes["ux"][1], r.Nodes["ux"][1], 1e-2)
}

// Two cantilever plates that meet at a line hinge: without it the plate is continuous and stiffer.
func TestLineHinges(t *testing.T) {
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
1 Triangle 3 1 2 5
2 Triangle 3 1 5 4
3 Triangle 3 2 3 6
4 Triangle 3 2 6 5
end elements
group Left
nodes 1 2 4 5
elements 1 2
end group
group Right
nodes 2 3 5 6
elements 3 4
end group
group Ends
nodes 1 3 4 6
end group
group Fold
nodes 2 5
end group
`)
	tree := spd(t)
	assign(t, tree, "shells", "Left", nil)
	assign(t, tree, "shells", "Right", nil)
	assign(t, tree, "supports", "Ends", map[string]string{"fix_rx": "1", "fix_ry": "1", "fix_rz": "1"})
	assign(t, tree, "point_loads", "Fold", map[string]string{"fz": "-100"})
	_, rigid := solve(t, m, tree)
	assign(t, tree, "line_hinges", "Fold", map[string]string{"leaf": "Right"})
	model, r := solve(t, m, tree)
	if s := fmt.Sprint(model["lineHinges"]); s != "[map[elements:elements of Right nodes:Fold]]" {
		t.Errorf("line hinges %s", s)
	}
	if a, b := r.Nodes["uz"][1], rigid.Nodes["uz"][1]; len(r.Hinges) == 0 || a/b < 2 {
		t.Errorf("uz %g with the hinge, %g without", a, b)
	}
}

// Self weight by groups, downwards in 3D (−Z) and in 2D (−Y) unless it says where.
func TestSelfWeight(t *testing.T) {
	m := mesh(t, portal)
	frame := func() *Node {
		tree := spd(t)
		assign(t, tree, "bars", "Columns", nil)
		assign(t, tree, "bars", "Beam", nil)
		assign(t, tree, "supports", "Base supports", map[string]string{"fix_rx": "1", "fix_ry": "1", "fix_rz": "1"})
		return tree
	}
	const q = 2.8499e-3 * 7850 * 9.81 // of the IPE 200
	tree := frame()
	assign(t, tree, "self_weight", "Beam", nil)
	model, r := solve(t, m, tree)
	if s := fmt.Sprint(model["loads"]); s != "[map[elements:elements of Beam gravity:[0 0 -9.81]]]" {
		t.Errorf("loads %s", s)
	}
	near(t, "the beam", r.Summary.Reactions["fz"], 4*q, 1e-6)
	assign(t, tree, "self_weight", "Columns", nil)
	_, r = solve(t, m, tree)
	near(t, "all the bars", r.Summary.Reactions["fz"], 10*q, 1e-6)
	assign(t, tree, "self_weight", "Beam", nil)
	if _, _, w, _ := Model(m, tree); len(w) == 0 || !strings.Contains(strings.Join(w, ";"), "twice") {
		t.Errorf("warnings %v", w)
	}
	tree = frame() // the gravity of Problem, with any length of its direction
	assign(t, tree, "self_weight", "Beam", nil)
	set(t, tree, "general", map[string]string{"gravity": "2", "gravity_nx": "3", "gravity_nz": "-4"})
	model, _ = solve(t, m, tree)
	if s := fmt.Sprint(model["loads"]); s != "[map[elements:elements of Beam gravity:[1.2 0 -1.6]]]" {
		t.Errorf("loads %s", s)
	}

	tree = spd(t)
	set(t, tree, "general", map[string]string{"dimension": "2D"})
	assign(t, tree, "bars", "Bar", nil)
	assign(t, tree, "supports", "Start", map[string]string{"fix_rz": "1"})
	assign(t, tree, "masses", "Tip", map[string]string{"m": "100"})
	assign(t, tree, "self_weight", "Bar", nil)
	model, r = solve(t, mesh(t, cantilever), tree)
	if s := fmt.Sprint(model["loads"]); s != "[map[gravity:[0 -9.81]]]" {
		t.Errorf("loads %s", s)
	}
	near(t, "2D, with the mass", r.Summary.Reactions["fy"], 3*q+981, 1e-6)
}
