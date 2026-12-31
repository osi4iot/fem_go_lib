package fem

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
)

// A block of 2 × 1 × 1 of two hexahedra on a base, whose data name groups.
const grouped = `{"problem": "structural", "mesh": {"brick": {"lx": 2, "ly": 1, "lz": 1, "nx": 2, "ny": 1, "nz": 1}},
  "materials": {"m": {"E": 1e9, "nu": 0, "rho": 1000}}, "properties": [{"elements": "body", "material": "m"}],
  "groups": {"body": {"elements": [0, 1]}, "held": {"nodes": "bottom"}, "top": {"nodes": "top"},
    "deck": {"faces": [[6, 7, 10, 9], [7, 8, 11, 10]]}, "edge": {"lines": [[6, 7], [7, 8]]}, "half": {"faces": [[7, 8, 11, 10]]}},
  %s}`

func groupModel(rest string) string { return strings.Replace(grouped, "%s", rest, 1) }

func TestGroups(t *testing.T) {
	reaction := func(rest string) float64 {
		t.Helper()
		m, err := ParseJSON([]byte(groupModel(rest)))
		if err != nil {
			t.Fatal(err)
		}
		r, err := Solve(context.Background(), m, Options{})
		if err != nil {
			t.Fatal(err)
		}
		return r.Summary.Reactions["fz"]
	}
	supports := `"supports": [{"nodes": "held", "fix": "fixed"}]`
	// a pressure on the faces of the groups, on one and on several
	for boundary, want := range map[string]float64{`"deck"`: 2000, `"half"`: 1000, `"top"`: 2000, `["half", "deck"]`: 2000} {
		if r := reaction(supports + `, "loads": [{"boundary": ` + boundary + `, "p": 1000}]`); math.Abs(r-want) > 1e-6 {
			t.Errorf("a pressure on %s: %g, not %g", boundary, r, want)
		}
	}
	// a load on a line and on a surface, by its length and its area
	for load, want := range map[string]float64{`"on": "edge", "qz": -100`: 200, `"on": "edge", "per": "length", "qz": -100, "qx": 7`: 200, `"on": ["deck", "half"], "qz": -100`: 200} {
		if r := reaction(supports + `, "loads": [{` + load + `}]`); math.Abs(r-want) > 1e-6 {
			t.Errorf("a load %s: %g, not %g", load, r, want)
		}
	}
	// the masses of a surface and of a line, with the weight of everything
	weight := reaction(supports + `, "loads": [{"gravity": [0, 0, -10]}]`)
	masses := reaction(supports + `, "loads": [{"gravity": [0, 0, -10]}], "masses": [{"on": "deck", "mPerArea": 30}, {"on": "edge", "mPerLength": 5}, {"on": "top", "mPerArea": 1}]`)
	if got, want := masses-weight, 10.*(30*2+5*2+1*2); math.Abs(got-want) > 1e-6 {
		t.Errorf("the masses weigh %g, not %g", got, want)
	}
	// the ground of the base, given by its nodes: it sinks whole, and pushes only
	m, err := ParseJSON([]byte(groupModel(`"springs": [{"on": "held", "k": {"ux": 1e5, "uy": 1e5, "uz": 1e6}, "unilateral": {"uz": "+"}}], "loads": [{"boundary": "deck", "p": 1000}]`)))
	if err != nil {
		t.Fatal(err)
	}
	r, err := Solve(context.Background(), m, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if u := r.Nodes["uz"][0]; math.Abs(u+1e-3) > 1e-9 {
		t.Errorf("the base sinks %g, not 1e-3", u)
	}
	for _, sp := range m.springs {
		if area := 0.25 * float64(1+map[bool]int{true: 1}[m.Nodes[sp.node][0] == 1]); math.Abs(sp.area-area) > 1e-12 || (sp.sign != 0) != (sp.dof == 2) {
			t.Errorf("spring %+v: the area of its node is %g", sp, area)
		}
	}
	// what is wrong
	for rest, want := range map[string]string{
		`"loads": [{"boundary": "nobody", "p": 1}]`:           `no set or group "nobody"`,
		`"loads": [{"elements": "top", "gravity": [0,0,1]}]`:  `the group "top" has no elements`,
		`"masses": [{"on": "deck", "mPerLength": 1}]`:         "has no lines",
		`"masses": [{"on": "deck"}]`:                          "mPerLength",
		`"springs": [{"on": "nobody", "k": {"uz": 1}}]`:       `no set or group "nobody"`,
		`"loads": [{"on": "deck", "per": "length", "qz": 1}]`: "has no lines",
		`"loads": [{"on": "edge"}]`:                           "has no force",
	} {
		if _, err := ParseJSON([]byte(groupModel(supports + ", " + rest))); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", rest, err)
		}
	}
}

// What many nodes lack is said once, and the summary tells what they have.
func TestNoRotations(t *testing.T) {
	model := groupModel(`"supports": [{"nodes": "held", "fix": ["uy", "uz", "rx", "ry"]}], "loads": [{"nodes": "top", "mz": 1}]`)
	_, err := ParseJSON([]byte(model))
	invalid, ok := errors.AsType[*ValidationError](err)
	if !ok || len(invalid.Errors) != 3 || invalid.Errors[0] != (FieldError{"supports[0].fix", "6 nodes have no rx (node 0 and others)"}) {
		t.Fatalf("%v", err)
	}
	var v any
	json.Unmarshal([]byte(model), &v)
	view, sum, _, _, err := ViewModel(v, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"ux", "uy", "uz"}; !slices.Equal(sum.DOFs, want) || !slices.Equal(sum.ModelGroups["edge"].DOFs, want) {
		t.Errorf("%v %v", sum.DOFs, sum.ModelGroups["edge"])
	}
	if s := view.Selections["groups.edge"]; !slices.Equal(s.Lines, []int{6, 7, 7, 8}) || s.Boundary != nil || s.Nodes != nil {
		t.Errorf("%+v", s)
	}
}

// The thickness given to a group is as one of its section.
func TestThicknessOfGroup(t *testing.T) {
	plate := func(properties string) float64 {
		t.Helper()
		m, err := ParseJSON([]byte(`{"problem": "structural", "mesh": {"rect": {"lx": 1, "ly": 1, "nx": 2, "ny": 2, "elemType": "SHELL3D"}},
			"materials": {"m": {"E": 1e9, "nu": 0.3}}, "sections": {"s": {"t": 0.05}}, "groups": {"slab": {"elements": "all"}},
			"properties": [` + properties + `], "supports": [{"nodes": "left", "fix": "fixed"}], "loads": [{"elements": "slab", "qz": -10}]}`))
		if err != nil {
			t.Fatal(err)
		}
		r, err := Solve(context.Background(), m, Options{})
		if err != nil {
			t.Fatal(err)
		}
		return r.Summary.Max["displacement"].Value
	}
	section := plate(`{"elements": "slab", "material": "m", "section": "s"}`)
	if own := plate(`{"elements": "slab", "material": "m", "thickness": 0.05}`); own != section {
		t.Errorf("%g, with the section %g", own, section)
	}
	if own := plate(`{"elements": "slab", "material": "m", "thickness": 0.1}`); math.Abs(8*own/section-1) > 1e-6 {
		t.Errorf("twice the thickness: %g, of %g", own, section)
	}
}

// The shares of a line or a surface add up to its length or area, none negative.
func TestShares(t *testing.T) {
	m := &Model{Dim: 2, Nodes: []vec3{{0, 0, 0}, {3, 0, 0}, {4, 2, 0}, {0, 2, 0}, {1.5, 0, 0}, {3.5, 1, 0}, {2, 2, 0}, {0, 1, 0}, {1.75, 1, 0}}}
	for _, c := range []struct {
		line  bool
		nodes []int
		size  float64
	}{
		{true, []int{0, 1}, 3}, {true, []int{0, 1, 4}, 3}, {false, []int{0, 1, 3}, 3}, {false, []int{0, 1, 3, 4, 8, 7}, 3},
		{false, []int{0, 1, 2, 3}, 7}, {false, []int{0, 1, 2, 3, 4, 5, 6, 7}, 7}, {false, []int{0, 1, 2, 3, 4, 5, 6, 7, 8}, 7},
	} {
		sum := 0.0
		for _, v := range m.shares(part{-1, c.nodes, c.line}) {
			if sum += v; v < 0 {
				t.Errorf("%v: negative", c.nodes)
			}
		}
		if math.Abs(sum-c.size) > 1e-12 {
			t.Errorf("%v: %g, not %g", c.nodes, sum, c.size)
		}
	}
}

func TestGroupsView(t *testing.T) {
	model, err := decodeJSON([]byte(groupModel(`"supports": [{"nodes": "held", "fix": "fixed"}], "masses": [{"on": ["deck"], "mPerArea": 3}, {"on": "top", "mPerArea": 3}]`)))
	if err != nil {
		t.Fatal(err)
	}
	view, sum, problems, _, err := ViewModel(model, Options{})
	if err != nil || len(problems) > 0 {
		t.Fatal(err, problems)
	}
	if g := sum.ModelGroups["deck"]; g.Faces != 2 || g.Nodes != 6 || math.Abs(g.Area-2) > 1e-12 {
		t.Errorf("deck %+v", g)
	}
	if g := sum.ModelGroups["body"]; g.Elements != 2 || g.Nodes != 12 || math.Abs(g.Volume-2) > 1e-12 {
		t.Errorf("body %+v", g)
	}
	for path, want := range map[string]string{"groups.body": "{[] [0 2] [] []}", "groups.held": "{[0 6] [] [] []}", "groups.deck": "{[] [] [6 6] []}",
		"supports[0]": "{[0 6] [] [] []}", "masses[0]": "{[] [] [6 6] []}", "masses[1]": "{[] [] [6 6] []}"} {
		if got := fmt.Sprint(view.Selections[path]); got != want {
			t.Errorf("%s: %s, not %s", path, got, want)
		}
	}
}
