package gidmodel

import (
	"fmt"
	"testing"
)

func groupsOf(model map[string]any) any { return model["groups"] }

// Each datum names its group of GiD, which keeps its name, its entities and, if others took some, what is its own apart.
func TestGroups(t *testing.T) {
	m := mesh(t, plate)
	m.Groups["Half"] = &Group{Nodes: []int{1, 3, 4}, Elements: []int{2}}
	m.Groups["Nothing"] = &Group{Nodes: []int{99}}
	tree := spd(t)
	assign(t, tree, "shells", "Plate", map[string]string{"thickness": "0.01"})
	assign(t, tree, "shells", "Half", map[string]string{"thickness": "0.02"})
	assign(t, tree, "supports", "Corners", map[string]string{"fix_rx": "1"})
	assignOn(t, tree, "springs", "line", "Side", map[string]string{"line_kuz": "3e6"})
	assign(t, tree, "shell_loads", "Plate", map[string]string{"qz": "-1e4"})
	model, _ := solve(t, m, tree)
	if s := fmt.Sprint(model["groups"]); s != "map[Bar:map[nodes:[1]] Corner:map[nodes:[2]] Corners:map[nodes:[0 1 2 3]] Half:map[elements:[1]] Plate:map[elements:[0 1]] Side:map[lines:[[0 1]]]]" {
		t.Errorf("groups %s", s)
	}
	if s := fmt.Sprint(model["elementSets"]); s != "map[Plate (its own):[0]]" {
		t.Errorf("element sets %s", s)
	}
	for i, want := range []any{"Plate (its own)", "Half"} {
		if p := model["properties"].([]any)[i].(map[string]any); p["elements"] != want || p["thickness"] == nil || p["section"] != nil {
			t.Errorf("property %d: %v", i, p)
		}
	}
}
