package fem

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"
)

const testHangarStudy = `{"name": "hangar", "play": "w_front",
	"parameters": [{"name": "p_int", "units": "Pa", "default": 300}, {"name": "w_front", "units": "Pa"}, {"name": "w_lat", "units": "Pa"}],
	"families": [
		{"name": "frontal", "grid": {"p_int": [200, 300, 400], "w_front": [0, 100, 200, 300]}, "order": ["p_int", "w_front"]},
		{"name": "lateral", "grid": {"p_int": [200, 300, 400], "w_lat": [0, 100, 200, 300]}, "order": ["p_int", "w_lat"]}]}`

func testStudy(t *testing.T, s string) any {
	t.Helper()
	v, err := decodeJSON([]byte(s))
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// The points of two families that share those without wind: each once.
func TestStudyPoints(t *testing.T) {
	points, err := Points(testStudy(t, testHangarStudy))
	if err != nil {
		t.Fatal(err)
	}
	if len(points) != 21 {
		t.Fatalf("%d points, want 12 + 12 − 3", len(points))
	}
	if fmt.Sprint(points[0], points[1], points[12]) != "map[p_int:200 w_front:0 w_lat:0] map[p_int:200 w_front:100 w_lat:0] map[p_int:200 w_front:0 w_lat:100]" {
		t.Errorf("%v %v %v", points[0], points[1], points[12])
	}
	// a family of points, and the fixed values of the others
	points, err = Points(testStudy(t, `{"parameters": [{"name": "x"}, {"name": "y", "default": 5}],
		"families": [{"name": "f", "points": [{"x": 1}, {"x": 2}], "fixed": {"y": 7}}, {"name": "g", "grid": {"y": [1, 5]}}]}`))
	if err != nil || fmt.Sprint(points) != "[map[x:1 y:7] map[x:2 y:7] map[x:0 y:1] map[x:0 y:5]]" {
		t.Errorf("%v %v", points, err)
	}
	for what, c := range map[string]struct{ study, want string }{
		"unknown":   {`{"parameters": [{"name": "x"}], "families": [{"name": "f", "grid": {"y": [1]}}]}`, `there is no parameter "y"`},
		"order":     {`{"parameters": [{"name": "x"}], "families": [{"name": "f", "grid": {"x": [2, 1]}}]}`, "from the least to the greatest"},
		"fixed":     {`{"parameters": [{"name": "x"}], "families": [{"name": "f", "grid": {"x": [1]}, "fixed": {"x": 1}}]}`, "cannot be fixed"},
		"both":      {`{"parameters": [{"name": "x"}], "families": [{"name": "f", "grid": {"x": [1]}, "points": [{"x": 1}]}]}`, "a grid or a list of points"},
		"word":      {`{"parameters": [{"name": "x"}], "families": [{"name": "f", "grid": {"x": [1]}}], "familes": []}`, `unknown field "familes"`},
		"play":      {`{"play": "y", "parameters": [{"name": "x"}], "families": [{"name": "f", "grid": {"x": [1]}}]}`, `there is no parameter "y"`},
		"seven":     {`{"parameters": [{"name": "a"}, {"name": "b"}, {"name": "c"}, {"name": "d"}, {"name": "e"}, {"name": "f"}, {"name": "g"}], "families": [{"name": "f", "grid": {"a": [1], "b": [1], "c": [1], "d": [1], "e": [1], "f": [1], "g": [1]}}]}`, "more than 6"},
		"no family": {`{"parameters": [{"name": "x"}], "families": []}`, "families"},
	} {
		if _, err := Points(testStudy(t, c.study)); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", what, err, c.want)
		}
	}
}

func exportParametric(t *testing.T, study, points, options string) (*ParametricExport, error) {
	t.Helper()
	c, err := decodeJSON([]byte(points))
	if err != nil {
		t.Fatal(err)
	}
	o, err := decodeJSON([]byte(options))
	if err != nil {
		t.Fatal(err)
	}
	return ExportParametric(context.Background(), testStudy(t, study), c, Options{}, o)
}

// the parametric model as the viewer reads it
func parametricView(t *testing.T, x *ParametricExport) *fakeViewer {
	t.Helper()
	f := &fakeViewer{ViewerExport: &ViewerExport{GLB: x.GLB, Results: x.Results, Layout: x.Layout}}
	f.readGLB(t)
	f.check(t)
	return f
}

// largestDifference compares a step of the parametric model with the analysis of its model alone: the largest difference
// of each result, against its largest value.
func (f *fakeViewer) largestDifference(t *testing.T, step int, model string) map[string]float64 {
	t.Helper()
	q := make([]float64, len(f.Results.Metadata.ModeScales))
	q[step] = 1
	full := view(t, model, `{"animation": false}`)
	out := map[string]float64{}
	for m, mesh := range f.Results.MeshResults {
		if mesh.Symbols != "" || mesh.Diagram != nil {
			continue
		}
		for name := range mesh.ResultFields {
			top, off := 0.0, 0.0
			for v := range mesh.ElemConnectivities.Array {
				y := full.field(m, v, name, nil)
				top, off = math.Max(top, math.Abs(y)), math.Max(off, math.Abs(y-f.field(m, v, name, q)))
			}
			if top > 0 {
				out[name] = off / top
			}
		}
	}
	return out
}

// A cantilever that bends a lot, for two moduli and three loads: each step is the analysis of its point.
func TestParametricNonlinear(t *testing.T) {
	study := `{"name": "cantilever", "label": "Modulus and load", "play": "P",
		"parameters": [{"name": "E", "units": "GPa", "default": 2}, {"name": "P", "units": "N"}],
		"families": [{"name": "all", "grid": {"E": [2, 3], "P": [0, 200, 400]}}]}`
	points, err := Points(testStudy(t, study))
	if err != nil || len(points) != 6 {
		t.Fatal(points, err)
	}
	x, err := exportParametric(t, study, caseList(points, bigDeflection), `{}`)
	if err != nil {
		t.Fatal(err)
	}
	f := parametricView(t, x)
	m := f.Results.Metadata
	if len(m.Parameters) != 3-1 || len(m.Sequences) != 1 || len(m.States) != 0 || len(m.ModeScales) != 6 {
		t.Fatalf("parameters %+v, sequences %+v, %d states, %d entries", m.Parameters, m.Sequences, len(m.States), len(m.ModeScales))
	}
	s := m.Sequences[0]
	if s.Name != "cantilever" || s.Label != "Modulus and load" || s.Axis != "parameters" || fmt.Sprint(s.Entries) != "[1 6]" || s.Play != "P" || len(s.Families) != 1 || len(s.Points) != 6 {
		t.Errorf("sequence %+v", s)
	}
	for k, c := range x.Points {
		if c.Step == nil || *c.Step != k || c.Problem != "" {
			t.Errorf("case %d: %+v", k, c)
		}
	}
	for _, k := range []int{2, 4} {
		for name, off := range f.largestDifference(t, k, bigDeflection(points[k])) {
			if off > 1e-4 {
				t.Errorf("step %d (%v): %s differs %g", k, points[k], name, off)
			}
		}
	}
	// the loads of each point are not drawn (they are not those of the model drawn), the supports are
	for _, mesh := range f.Results.MeshResults {
		if mesh.Symbols == "loads" && len(mesh.ElemConnectivities.Array) > 0 {
			t.Errorf("load arrows in a parametric model")
		}
	}
}

// A case that cannot be calculated is left out, and the others go on.
func TestParametricLeftOut(t *testing.T) {
	study := `{"parameters": [{"name": "P"}], "families": [{"name": "f", "grid": {"P": [100, 200, 300]}}]}`
	model := func(p map[string]float64) string {
		m := bigDeflection(map[string]float64{"E": 2, "P": p["P"]})
		if p["P"] == 200 { // without supports: a mechanism
			m = strings.Replace(m, `"supports":[{"nodes":"left","fix":"fixed"}]`, `"supports":[]`, 1)
		}
		return m
	}
	x, err := exportParametric(t, study, caseList([]map[string]float64{{"P": 100}, {"P": 200}, {"P": 300}}, model), `{}`)
	if err != nil {
		t.Fatal(err)
	}
	if c := x.Points[1]; c.Step != nil || c.Problem == "" || x.Points[2].Step == nil || *x.Points[2].Step != 1 {
		t.Errorf("points %+v", x.Points)
	}
	if s := x.Results.Metadata.Sequences[0]; fmt.Sprint(s.Entries, s.Points) != "[1 2] [map[P:100] map[P:300]]" {
		t.Errorf("sequence %+v", s)
	}
}

// An inflated sphere for two pressures: membranes are points too.
func TestParametricMembrane(t *testing.T) {
	study := `{"parameters": [{"name": "p", "units": "Pa"}], "families": [{"name": "inflation", "grid": {"p": [1000, 2000]}}]}`
	var points []string
	for _, p := range []float64{1000, 2000} {
		data, _ := json.Marshal(sphereModel(1, 1e6, 0.3, p, false, 0))
		points = append(points, fmt.Sprintf(`{"parameters": {"p": %g}, "model": %s}`, p, data))
	}
	x, err := exportParametric(t, study, "["+strings.Join(points, ",")+"]", `{}`)
	if err != nil {
		t.Fatal(err)
	}
	f := parametricView(t, x)
	mesh := f.Results.MeshResults[0]
	top := [2]float64{}
	for k := range 2 {
		q := []float64{0, 0}
		q[k] = 1
		for v := range mesh.ElemConnectivities.Array {
			top[k] = math.Max(top[k], f.field(0, v, "Membrane_N1", q))
		}
	}
	// N = p·R/2, more or less on each triangle
	if math.Abs(top[0]/500-1) > 0.2 || math.Abs(top[1]/top[0]-2) > 0.05 {
		t.Errorf("largest N1 %v", top)
	}
}

func TestParametricErrors(t *testing.T) {
	study := `{"parameters": [{"name": "P"}], "families": [{"name": "f", "grid": {"P": [100, 200]}}]}`
	beam := func(p map[string]float64) string { return bigDeflection(map[string]float64{"E": 2, "P": p["P"]}) }
	for what, c := range map[string]struct{ points, options, want string }{
		"of no family": {caseList([]map[string]float64{{"P": 150}}, beam), `{}`, "P = 150 is of no family"},
		"twice":        {caseList([]map[string]float64{{"P": 100}, {"P": 100}}, beam), `{}`, "is that of points[0]"},
		"unknown":      {caseList([]map[string]float64{{"Q": 100}}, beam), `{}`, "there is no such parameter"},
		"other mesh": {caseList([]map[string]float64{{"P": 100}, {"P": 200}}, func(p map[string]float64) string {
			return strings.Replace(beam(p), `"nx":10`, fmt.Sprintf(`"nx":%d`, int(p["P"]/10)), 1)
		}), `{}`, "the nodes and elements of the first point"},
		"modal": {caseList([]map[string]float64{{"P": 100}}, func(p map[string]float64) string {
			return strings.Replace(beam(p), `"analysis":{"type":"static","geometry":"nonlinear"}`, `"analysis":{"type":"modal","modes":2}`, 1)
		}), `{}`, `an analysis "modal" is not a point`},
		"animation": {caseList([]map[string]float64{{"P": 100}}, beam), `{"animation": true}`, "is not used in a parametric model"},
	} {
		if _, err := exportParametric(t, study, c.points, c.options); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", what, err, c.want)
		}
	}
}

// Load_Pressure of each point is that of its own loads, not that of the model drawn
func TestParametricPressures(t *testing.T) {
	study := `{"name": "evolution", "play": "t", "parameters": [{"name": "t", "units": "s"}], "families": [{"name": "time", "grid": {"t": [0, 0.5, 1]}}]}`
	model := func(c map[string]float64) string {
		return fmt.Sprintf(`{"problem": "structural", "elemType": "SHELL3D", "nodes": [[0,0,3],[4,0,3],[4,4,3],[0,4,3]], "elements": [[0,1,2],[0,2,3]],
			"materials": {"m": {"E": 3e10, "nu": 0.2}}, "sections": {"s": {"t": 0.2}}, "properties": [{"elements": "all", "material": "m", "section": "s"}],
			"supports": [{"nodes": {"x": 0}, "fix": "fixed"}], "loads": [{"elements": [0], "p": %g}, {"elements": [1], "p": 100}]}`, -1000*(1+c["t"]))
	}
	points, err := Points(testStudy(t, study))
	if err != nil {
		t.Fatal(err)
	}
	x, err := exportParametric(t, study, caseList(points, model), `{}`)
	if err != nil {
		t.Fatal(err)
	}
	for _, mesh := range parametricView(t, x).Results.MeshResults {
		f, ok := mesh.ResultFields[loadPressure]
		if !ok {
			continue
		}
		for k, want := range []float64{1000, 1500, 2000} {
			if lo, hi := rangeOfList(f.ModalValues[fmt.Sprintf("%s__%d", loadPressure, k+1)].Array); hi != want || lo != -100 {
				t.Errorf("point %d: from %g to %g, not %g", k, lo, hi, want)
			}
		}
		return
	}
	t.Error("no " + loadPressure)
}
