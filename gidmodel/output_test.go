package gidmodel

import (
	"context"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"

	"encoding/json"

	"github.com/osi4iot/fem_go_lib/fem"
)

// tube is a ring of inner radius 1, outer 2 and height 0.5, of 20 x 4 quadrilaterals: its section, in x ≥ 0.
func tube() *Mesh {
	const nx, ny = 20, 4
	m := &Mesh{Nodes: map[int][3]float64{}, Elements: map[int]Element{}, Groups: map[string]*Group{}}
	id := func(i, j int) int { return 1 + i + j*(nx+1) }
	section, inner, base := &Group{}, &Group{}, &Group{}
	for j := range ny + 1 {
		for i := range nx + 1 {
			m.Nodes[id(i, j)] = [3]float64{1 + float64(i)/nx, 0.5 * float64(j) / ny, 0}
			section.Nodes = append(section.Nodes, id(i, j))
			if i == 0 {
				inner.Nodes = append(inner.Nodes, id(i, j))
			}
			if j == 0 {
				base.Nodes = append(base.Nodes, id(i, j))
			}
		}
	}
	for j := range ny {
		for i := range nx {
			k := 1 + i + j*nx
			m.Elements[k] = Element{Type: "Quadrilateral", Nodes: []int{id(i, j), id(i+1, j), id(i+1, j+1), id(i, j+1)}}
			section.Elements = append(section.Elements, k)
		}
	}
	m.Groups["Section"], m.Groups["Inside"], m.Groups["Base"] = section, inner, base
	return m
}

// Revolution solids: a thick tube with a pressure inside, against Lamé; and the 2D models of before, axisymmetric.
func TestRevolution(t *testing.T) {
	for _, old := range []bool{false, true} {
		tree := spd(t)
		condition := "revolution"
		if old {
			condition = "plane"
			set(t, tree, "general", map[string]string{"dimension": "2D", "planeType": "axisymmetric"})
		} else {
			set(t, tree, "general", map[string]string{"dimension": "revolution"})
		}
		assign(t, tree, condition, "Section", nil)
		assign(t, tree, "supports", "Base", map[string]string{"fix_ux": "0", "fix_rz": "1"})
		assign(t, tree, "boundary_loads", "Inside", map[string]string{"p": "1e6"})
		model, _, _, err := Model(tube(), tree)
		if err != nil {
			t.Fatal(err)
		}
		if model["planeType"] != "axisymmetric" || model["sections"] != nil {
			t.Errorf("planeType %v, sections %v", model["planeType"], model["sections"])
		}
		data, _ := json.Marshal(model)
		r, err := fem.SolveJSON(context.Background(), data, fem.Options{})
		if err != nil {
			t.Fatal(err)
		}
		// the hoop stress on the inner face: p·(b² + a²)/(b² − a²)
		if got, want := r.Nodes["szz"][42], 1e6*5.0/3; math.Abs(got/want-1) > 0.04 {
			t.Errorf("hoop stress %g, want %g", got, want)
		}
	}
	// the section on the other side of the axis, and its condition in another model
	tree := spd(t)
	set(t, tree, "general", map[string]string{"dimension": "revolution"})
	assign(t, tree, "revolution", "Section", nil)
	mesh := tube()
	mesh.Nodes[1] = [3]float64{-0.1, 0, 0}
	if _, _, _, err := Model(mesh, tree); err == nil || !strings.Contains(err.Error(), "turns about the axis Y") {
		t.Errorf("x < 0: %v", err)
	}
	set(t, tree, "general", map[string]string{"dimension": "2D"})
	if _, _, _, err := Model(tube(), tree); err == nil || !strings.Contains(err.Error(), "choose Revolution solids") {
		t.Errorf("2D: %v", err)
	}
}

// Output results: what it leaves out are results that fem knows, and the steps of an analysis in time.
func TestOutputResults(t *testing.T) {
	tree := spd(t)
	var names []string
	for _, v := range tree.find("container", "output").all("value", "") {
		if name, ok := strings.CutPrefix(v.Attrs["n"], "out_"); ok {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	if want := slices.Sorted(slices.Values(fem.GiDResults)); !slices.Equal(names, want) {
		t.Errorf("the tree has %v and fem %v", names, want)
	}
	set(t, tree, "general", map[string]string{"dimension": "revolution"})
	assign(t, tree, "revolution", "Section", nil)
	assign(t, tree, "supports", "Base", nil)
	set(t, tree, "analysis", map[string]string{"type": "transient", "dt": "0.1", "steps": "10"})
	tree.find("value", "results_every").Attrs["v"] = "4"
	tree.find("value", "out_strains").Attrs["v"] = "0"
	model, run, _, err := Model(tube(), tree)
	if err != nil {
		t.Fatal(err)
	}
	if got := model["output"].(map[string]any)["fields"]; !reflect.DeepEqual(got, []float64{0.4, 0.8, 1}) {
		t.Errorf("states %v", got)
	}
	if run.Every != 4 || !slices.Equal(run.Without, []string{"strains"}) {
		t.Errorf("run %+v", run)
	}
}

// Rotation about the axis: a ring at 3000 rpm. Half of it is in equilibrium: the mean hoop stress is ρ·ω²·∫r²dr/(b − a).
func TestRotation(t *testing.T) {
	tree := spd(t)
	set(t, tree, "general", map[string]string{"dimension": "revolution"})
	assign(t, tree, "revolution", "Section", nil)
	assign(t, tree, "supports", "Base", map[string]string{"fix_ux": "0"})
	assign(t, tree, "rotation", "Section", map[string]string{"rpm": "3000"})
	model, _, _, err := Model(tube(), tree)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(model)
	r, err := fem.SolveJSON(context.Background(), data, fem.Options{})
	if err != nil {
		t.Fatal(err)
	}
	const nx, ny = 20, 4
	sum, weights := 0.0, 0.0
	for j := range ny + 1 {
		for i := range nx + 1 {
			w := 1.0
			if i == 0 || i == nx {
				w /= 2
			}
			if j == 0 || j == ny {
				w /= 2
			}
			sum, weights = sum+w*r.Nodes["szz"][i+j*(nx+1)], weights+w
		}
	}
	omega := 100 * math.Pi
	if got, want := sum/weights, 7850*omega*omega*7/3; math.Abs(got/want-1) > 0.005 {
		t.Errorf("mean hoop stress %g, want %g", got, want)
	}
	// the tree hides it in the other analyses
	set(t, tree, "analysis", map[string]string{"type": "modal"})
	if model, _, _, err = Model(tube(), tree); err != nil || model["loads"] != nil {
		t.Errorf("modal: loads %v, %v", model["loads"], err)
	}
}
