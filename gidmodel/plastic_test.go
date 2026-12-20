package gidmodel

import (
	"fmt"
	"math"
	"strings"
	"testing"
)

// A cantilever with a load at its tip past its plastic moment, from fy·Z and given.
func TestPlasticHinges(t *testing.T) {
	m := mesh(t, cantilever)
	for mp, want := range map[string]float64{"": 275e6 * 2.206e-4, "3e4": 3e4} {
		tree := spd(t)
		assign(t, tree, "bars", "Bar", map[string]string{"plasticHinges": "1", "Mpz": mp})
		assign(t, tree, "supports", "Start", map[string]string{"fix_rx": "1", "fix_ry": "1", "fix_rz": "1"})
		assign(t, tree, "point_loads", "Tip", map[string]string{"fz": "-1e5"})
		_, r := solve(t, m, tree)
		if r.Summary.CriticalFactor == nil {
			t.Fatalf("Mp %q: no collapse", mp)
		}
		near(t, "collapse", *r.Summary.CriticalFactor, want/(1e5*3), 1e-3)
	}
	// past the loads given, only if it is told to
	tree := spd(t)
	assign(t, tree, "bars", "Bar", map[string]string{"plasticHinges": "1"})
	assign(t, tree, "supports", "Start", map[string]string{"fix_rx": "1", "fix_ry": "1", "fix_rz": "1"})
	assign(t, tree, "point_loads", "Tip", map[string]string{"fz": "-1e4"})
	_, r := solve(t, m, tree)
	if r.Summary.CriticalFactor != nil {
		t.Errorf("collapse %g", *r.Summary.CriticalFactor)
	}
	set(t, tree, "analysis", map[string]string{"collapse": "1"})
	_, r = solve(t, m, tree)
	near(t, "collapse, past the loads", *r.Summary.CriticalFactor, 275e6*2.206e-4/3e4, 1e-3)
	set(t, tree, "analysis", map[string]string{"control": "load"})
	if _, _, _, err := Model(m, tree); err == nil || !strings.Contains(err.Error(), "arc length") {
		t.Errorf("collapse by load steps: %v", err)
	}
	set(t, tree, "analysis", map[string]string{"control": "auto", "collapse": "0", "type": "modal"})
	model, _, _, err := Model(m, tree)
	if s := fmt.Sprint(model["properties"], model["analysis"]); err != nil || strings.Contains(s, "plastic") || strings.Contains(s, "increments") {
		t.Errorf("modal: %s %v", s, err)
	}
}

// A plate of 1 m × 10 mm of S275 pulled with more than fy·A, and with a displacement given.
func TestPlasticShell(t *testing.T) {
	m := mesh(t, plate)
	m.Groups["Left"], m.Groups["Right"] = &Group{Nodes: []int{1, 4}}, &Group{Nodes: []int{2, 3}}
	m.Groups["All"] = &Group{Nodes: []int{1, 2, 3, 4}}
	make := func(values map[string]string) *Node {
		tree := spd(t)
		set(t, tree, "material/Steel", map[string]string{"plasticity": "1", "hardening": values["hardening"], "fy": values["fy"]})
		assign(t, tree, "shells", "Plate", nil)
		assign(t, tree, "supports", "Left", map[string]string{"fix_uy": "0", "fix_uz": "0"})
		assign(t, tree, "supports", "Corner", map[string]string{"fix_ux": "0", "fix_uz": "0"})
		assign(t, tree, "supports", "All", map[string]string{"fix_ux": "0", "fix_uy": "0", "fix_rx": "1", "fix_ry": "1", "fix_rz": "1"})
		return tree
	}
	for fy, want := range map[string]float64{"": 275e6, "200e6": 200e6} {
		tree := make(map[string]string{"fy": fy})
		assign(t, tree, "point_loads", "Right", map[string]string{"fx": "2e6"})
		_, r := solve(t, m, tree)
		near(t, "collapse", *r.Summary.CriticalFactor, want*0.01/4e6, 2e-2)
	}
	tree := make(nil)
	assign(t, tree, "supports", "Right", map[string]string{"ux": "0.01", "fix_uy": "0", "fix_uz": "0"})
	model, r := solve(t, m, tree)
	if model["analysis"].(map[string]any)["control"] != "load" {
		t.Errorf("analysis %v", model["analysis"])
	}
	near(t, "force", math.Abs(r.Reactions["fx"]["0"]+r.Reactions["fx"]["3"]), 275e6*0.01, 2e-2)
	if len(r.Nodes["plasticStrain"]) == 0 {
		t.Error("no plastic strain")
	}
	// bars of that material stay elastic, and it says so
	assign(t, tree, "bars", "Bar", nil)
	if _, _, w, _ := Model(m, tree); !strings.Contains(strings.Join(w, ";"), "stay elastic") {
		t.Errorf("warnings %v", w)
	}
}

const cube = `femgo-gid 1
nodes
1 0 0 0
2 1 0 0
3 1 1 0
4 0 1 0
5 0 0 1
6 1 0 1
7 1 1 1
8 0 1 1
end nodes
elements
1 Hexahedra 8 1 2 3 4 5 6 7 8
end elements
group Body
nodes 1 2 3 4 5 6 7 8
elements 1
end group
group Base
nodes 1 2 3 4
end group
group Top
nodes 5 6 7 8
end group
`

// The pressure of a liquid on a plate, above or below it, on a cube under water and on the side of a 2D wall.
func TestHydrostatic(t *testing.T) {
	m := mesh(t, plate)
	m.Groups["All"] = &Group{Nodes: []int{1, 2, 3, 4}}
	for z, sign := range map[string]float64{"1": -1, "-1": 1} {
		tree := spd(t)
		assign(t, tree, "shells", "Plate", nil)
		assign(t, tree, "supports", "All", nil)
		assign(t, tree, "shell_loads", "Plate", map[string]string{"kind": "hydrostatic", "level": "2", "rho": "800", "fluid_x": "1", "fluid_y": "0.5", "fluid_z": z, "p": "7"})
		_, r := solve(t, m, tree)
		near(t, "plate", r.Summary.Applied["fz"], sign*800*9.81*2*2, 1e-9)
	}
	tree := spd(t)
	assign(t, tree, "shells", "Plate", nil)
	assign(t, tree, "supports", "All", nil)
	assign(t, tree, "shell_loads", "Plate", map[string]string{"kind": "hydrostatic", "level": "2"})
	if _, _, _, err := Model(m, tree); err == nil || !strings.Contains(err.Error(), "point in the liquid") {
		t.Errorf("without a point: %v", err)
	}

	tree = spd(t)
	assign(t, tree, "solids", "Body", nil)
	assign(t, tree, "supports", "Base", nil)
	assign(t, tree, "boundary_loads", "Top", map[string]string{"kind": "hydrostatic", "level": "3"})
	_, r := solve(t, mesh(t, cube), tree)
	near(t, "cube", r.Summary.Applied["fz"], -9810*2, 1e-9)

	wall := mesh(t, plate)
	delete(wall.Elements, 3)
	wall.Groups["Wet"] = &Group{Nodes: []int{1, 4}}
	wall.Groups["Foot"] = &Group{Nodes: []int{1, 2}}
	tree = spd(t)
	set(t, tree, "general", map[string]string{"dimension": "2D"})
	assign(t, tree, "plane", "Plate", nil)
	assign(t, tree, "supports", "Foot", nil)
	assign(t, tree, "boundary_loads", "Wet", map[string]string{"kind": "hydrostatic", "level": "1"})
	_, r = solve(t, wall, tree)
	near(t, "wall", r.Summary.Applied["fx"], 9810./2, 1e-9)
}
