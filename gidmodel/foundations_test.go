package gidmodel

import (
	"fmt"
	"math"
	"strings"
	"testing"
)

// The ground under a plate, along its side and under a bar: the weight over the stiffness.
func TestFoundations(t *testing.T) {
	m := mesh(t, plate)
	tree := spd(t)
	assign(t, tree, "shells", "Plate", nil)
	assignOn(t, tree, "springs", "surface", "Plate", map[string]string{"surface_kux": "1e6", "surface_kuy": "1e6", "surface_kuz": "5e6"})
	assign(t, tree, "shell_loads", "Plate", map[string]string{"qz": "-1e4"})
	model, r := solve(t, m, tree)
	for i := range 4 { // a uniform pressure on a uniform ground: it sinks whole
		near(t, "settlement", -r.Nodes["uz"][i], 1e4/5e6, 1e-6)
	}
	if s := fmt.Sprint(model["springs"]); strings.Contains(s, "elements") {
		t.Errorf("springs %s", s)
	}

	// a line of it, which is in no property: 2 m of 3e6 N/m²
	tree = spd(t)
	assign(t, tree, "shells", "Plate", nil)
	assignOn(t, tree, "springs", "line", "Side", map[string]string{"line_kuz": "3e6"})
	model, _, _, err := Model(m, tree)
	if err != nil {
		t.Fatal(err)
	}
	if s := fmt.Sprint(model["springs"]); s != "[map[k:map[uz:3e+06] length:1 nodes:[0 1]]]" {
		t.Errorf("springs %s", s)
	}

	// a bar of one element on the ground: continuous; with rotations too, at its nodes, and it says so
	bar := mesh(t, cantilever)
	tree = spd(t)
	assign(t, tree, "bars", "Bar", nil)
	assignOn(t, tree, "springs", "line", "Bar", map[string]string{"line_kux": "1e6", "line_kuy": "1e6", "line_kuz": "2e6", "line_krx": "1e3"})
	assign(t, tree, "bar_loads", "Bar", map[string]string{"qz": "-1e3"})
	model, r = solve(t, bar, tree)
	near(t, "bar", -r.Nodes["uz"][1], 1e3/2e6, 1e-6)
	if s := fmt.Sprint(model["springs"]); !strings.Contains(s, "map[elements:bars on Bar k:map[ux:1e+06 uy:1e+06 uz:2e+06]]") || !strings.Contains(s, "map[k:map[rx:1500] length:1.5 nodes:[0 1]]") {
		t.Errorf("springs %s", s)
	}
	_, _, w, _ := Model(bar, tree)
	if !strings.Contains(strings.Join(w, ";"), "several elements") {
		t.Errorf("warnings %v", w)
	}
	set(t, tree, "analysis", map[string]string{"geometry": "nonlinear"})
	_, r = solve(t, bar, tree)
	if u := -r.Nodes["uz"][1]; math.Abs(u-1e3/2e6) > 1e-5 {
		t.Errorf("nonlinear: %g", u)
	}
}

// The ground that only pushes: that stiffness apart, one way, and the others both ways.
func TestFoundationsOnlyPush(t *testing.T) {
	m := mesh(t, plate)
	tree := spd(t)
	assign(t, tree, "shells", "Plate", nil)
	assignOn(t, tree, "springs", "surface", "Plate", map[string]string{"surface_kux": "1e6", "surface_kuy": "1e6", "surface_kuz": "5e6", "pushes": "+Z"})
	assign(t, tree, "shell_loads", "Plate", map[string]string{"qz": "-1e4"})
	model, r := solve(t, m, tree)
	near(t, "settlement", -r.Nodes["uz"][0], 1e4/5e6, 1e-6)
	if s := fmt.Sprint(model["springs"]); !strings.Contains(s, "k:map[uz:") || strings.Contains(s, "ux") != true || strings.Count(s, "unilateral:+") != strings.Count(s, "uz:") {
		t.Errorf("springs %s", s)
	}
	// a bar: at its nodes, as a foundation works both ways
	bar := mesh(t, cantilever)
	tree = spd(t)
	assign(t, tree, "bars", "Bar", nil)
	assignOn(t, tree, "springs", "line", "Bar", map[string]string{"line_kux": "1e6", "line_kuz": "2e6", "pushes": "+Z"})
	model, _, _, err := Model(bar, tree)
	if err != nil {
		t.Fatal(err)
	}
	if s := fmt.Sprint(model["springs"]); !strings.Contains(s, "map[elements:bars on Bar k:map[ux:1e+06]]") || !strings.Contains(s, "map[k:map[uz:3e+06] length:1.5 nodes:[0 1] unilateral:+]") {
		t.Errorf("springs %s", s)
	}
}
