package results

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// testGidStep is one step of an analysis of RamSeries: every node of testGidMesh moved disp along x.
type testGidStep struct {
	analysis string
	step     float64
	disp     float64
}

func testGidStepsResults(steps []testGidStep) string {
	var b strings.Builder
	b.WriteString("GiD Post Results File 1.0\n")
	for _, s := range steps {
		fmt.Fprintf(&b, "Result \"Displacements\" %q %g Vector OnNodes\nComponentNames \"Disp_X\" \"Disp_Y\" \"Disp_Z\"\nUnit \"m\"\nValues\n", s.analysis, s.step)
		for _, node := range []int{1, 2, 5, 9} {
			fmt.Fprintf(&b, "%d %g 0 0\n", node, s.disp)
		}
		b.WriteString("End Values\n")
	}
	return b.String()
}

// processGidStates converts the results of some steps with a states.json of the project "hangar"
func processGidStates(t *testing.T, steps []testGidStep, states string) (string, testManifest, error) {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{"hangar.post.msh": testGidMesh, "hangar.post.res": testGidStepsResults(steps), "hangar.states.json": states}
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	at := func(name string) string { return filepath.Join(dir, name) }
	var m testManifest
	err := NewFemResultsProcessor(dir, "hangar.zip", "today").ProcessGiDProject(at("hangar.post.msh"), at("hangar.post.res"), at("hangar.states.json"))
	if err != nil {
		return dir, m, err
	}
	raw, err := os.ReadFile(filepath.Join(dir, FemManifest))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	return dir, m, nil
}

// the displacement of a point of the study
func testGidDisp(p_int, w_front, w_lat float64) float64 { return p_int/100 + w_front/10 + w_lat/5 }

// An inflated membrane under frontal or lateral wind, calculated by RamSeries in four nonlinear analyses, and its self
// weight alone (linear): the analyses are named as RamSeries does, and the states.json says what each one is.
var testGidStudy = []testGidStep{
	{"Inflation", 1, testGidDisp(200, 0, 0)},
	{"Inflation", 2, testGidDisp(300, 0, 0)},
	{"Frontal_200", 100, testGidDisp(200, 100, 0)},
	{"Frontal_300", 0.5, 999}, // a load step that is not a point: not used
	{"Frontal_300", 1, testGidDisp(300, 100, 0)},
	{"Lateral", 1, testGidDisp(200, 0, 100)},
	{"Lateral", 2, testGidDisp(300, 0, 100)},
	{"Self_weight", 1, -1},
}

const testGidStudyStates = `{
  "label": "Inflation and wind", "play": "w_front",
  "parameters": [ { "name": "p_int", "units": "Pa", "default": 300 }, { "name": "w_front", "units": "Pa" }, { "name": "w_lat", "units": "Pa" } ],
  "families": [
    { "name": "frontal", "grid": { "p_int": [200, 300], "w_front": [0, 100] } },
    { "name": "lateral", "grid": { "p_int": [200, 300], "w_lat": [0, 100] } }
  ],
  "points": [
    { "analysis": "Inflation", "stepAs": "p_int", "stepValues": [200, 300] },
    { "analysis": "Frontal_200", "parameters": { "p_int": 200, "w_front": 100 } },
    { "analysis": "Frontal_300", "parameters": { "p_int": 300, "w_front": 100 } },
    { "analysis": "Lateral", "parameters": { "w_lat": 100 }, "stepAs": "p_int", "stepValues": [200, 300] }
  ],
  "states": [ { "analysis": "Self_weight", "name": "G", "label": "Self weight", "kind": "load" } ]
}`

func TestGiDStates(t *testing.T) {
	dir, m, err := processGidStates(t, testGidStudy, testGidStudyStates)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Warnings) > 0 {
		t.Errorf("warnings %q", m.Warnings)
	}
	if len(m.States) != 1 || m.States[0].Name != "G" || m.States[0].Kind != "load" || m.States[0].Label != "Self weight" {
		t.Errorf("states %+v", m.States)
	}
	// one sequence of the six points, named as the project, and the load step 0.5 left out
	if len(m.Sequences) != 1 || m.NumberOfSteps != 6 {
		t.Fatalf("sequences %+v, %d steps", m.Sequences, m.NumberOfSteps)
	}
	s := m.Sequences[0]
	if s.Name != "hangar" || s.Label != "Inflation and wind" || s.Axis != "parameters" || s.Play != "w_front" || len(s.Families) != 2 || len(m.Parameters) != 3 {
		t.Errorf("sequence %+v, parameters %+v", s, m.Parameters)
	}
	db := testDB(t)
	steps := fmt.Sprintf("read_parquet('%s/steps.parquet')", filepath.Join(dir, m.Path))
	got := query(t, db, "SELECT param__p_int AS p, param__w_front AS f, param__w_lat AS l, round(Disp_X__max, 6) AS u FROM "+steps+" ORDER BY step")
	var want []string
	for _, p := range [][3]float64{{200, 0, 0}, {300, 0, 0}, {200, 100, 0}, {300, 100, 0}, {200, 0, 100}, {300, 0, 100}} {
		want = append(want, fmt.Sprintf("{p: %.1f, f: %.1f, l: %.1f, u: %.1f}", p[0], p[1], p[2], testGidDisp(p[0], p[1], p[2])))
	}
	if w := "[" + strings.Join(want, ", ") + "]"; got != w {
		t.Errorf("steps\n%s, want\n%s", got, w)
	}

	// the values between the points are interpolated, as with the results of go.fem
	// (the points are in steps.parquet, not in the manifest)
	c := m.FemContent
	c.Sequences[0].Points = []map[string]float64{{"p_int": 200}, {"p_int": 300}, {"p_int": 200, "w_front": 100}, {"p_int": 300, "w_front": 100},
		{"p_int": 200, "w_lat": 100}, {"p_int": 300, "w_lat": 100}}
	mix, err := c.Mix(FemCombination{Name: "hangar", Factors: map[string]float64{"hangar": 1}}, nil, map[string]float64{"p_int": 250, "w_front": 50}, femGivenAxes{&c})
	if err != nil || mix.Place == nil || mix.Place.Kind != "interpolated" || mix.Place.Family != "frontal" || fmt.Sprint(mix.Steps) != "map[0:0.25 1:0.25 2:0.25 3:0.25]" {
		t.Errorf("mix %+v, %v", mix, err)
	}
}

func TestGiDStatesWithoutFamilies(t *testing.T) {
	// the points are one family; the analyses that are not named follow the rules without the file
	steps := []testGidStep{{"A", 1, 1}, {"B", 1, 2}, {"C", 1, 3}, {"Wind", 1, 4}, {"Wind", 2, 5}}
	_, m, err := processGidStates(t, steps, `{ "name": "study", "parameters": [ { "name": "x", "default": 1 }, { "name": "y" } ],
	  "points": [ { "analysis": "A", "parameters": { "x": 0 } }, { "analysis": "B", "parameters": { "x": 2, "y": 1 } } ] }`)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.States) != 1 || m.States[0].Name != "C" || len(m.Sequences) != 2 || m.Sequences[0].Name != "study" || m.Sequences[1].Name != "Wind" || m.NumberOfSteps != 4 {
		t.Fatalf("states %+v, sequences %+v", m.States, m.Sequences)
	}
	f := m.Sequences[0].Families
	if len(f) != 1 || f[0].Name != "points" || fmt.Sprint(f[0].Points) != "[map[x:0 y:0] map[x:2 y:1]]" {
		t.Errorf("families %+v", f)
	}
}

func TestGiDStatesMovingLoad(t *testing.T) {
	// a linear problem: three positions of a truck, and the history that moves it along x
	steps := []testGidStep{{"Mode_1", 1, 1}, {"Mode_2", 1, 2}, {"Mode_3", 1, 3}, {"Mode_4", 1, 10}}
	_, m, err := processGidStates(t, steps, `{
	  "parameters": [ { "name": "x_truck", "units": "m" } ],
	  "states": [
	    { "analysis": "Mode_1", "name": "pos_1", "kind": "position", "at": [0, 0, 0] },
	    { "analysis": "Mode_2", "name": "pos_2", "kind": "position" },
	    { "analysis": "Mode_3", "name": "pos_3", "kind": "position" },
	    { "analysis": "Mode_4", "name": "G", "kind": "load" }
	  ],
	  "histories": [ { "name": "truck", "parameter": "x_truck", "units": "m", "states": ["pos_1", "pos_2", "pos_3"], "values": [0, 5, 10] } ],
	  "combinations": [ { "name": "ULS", "factors": { "G": 1.35, "truck": 1.5 } } ],
	  "defaultCombination": "ULS"
	}`)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.States) != 4 || len(m.Histories) != 1 || fmt.Sprint(m.Histories[0].States) != "[1 2 3]" || m.DefaultCombination != "ULS" {
		t.Fatalf("%+v", m.FemContent)
	}
	c := m.FemContent
	mix, err := c.Mix(FemCombination{Name: "ULS", Factors: map[string]float64{"G": 1.35, "truck": 1.5}}, nil, map[string]float64{"x_truck": 7}, testMovingAxes{&c})
	if err != nil || fmt.Sprintf("%.4f %.4f %.4f", mix.States[2], mix.States[3], mix.States[4]) != "0.9000 0.6000 1.3500" {
		t.Errorf("%+v %v", mix, err)
	}
}

// testMovingAxes reads the coefficients of the histories from the manifest, where they are not (they are in Parquet):
// those of one state for each value.
type testMovingAxes struct{ content *FemContent }

func (a testMovingAxes) Points(s *FemSequence) ([][]float64, error) { return nil, nil }
func (a testMovingAxes) AxisValues(t FemTimed) ([]float64, error) {
	return []float64{0, 5, 10}, nil
}
func (a testMovingAxes) HistoryFrame(h *FemHistory, frame int) (map[int]float64, error) {
	return map[int]float64{h.States[frame]: 1}, nil
}

func TestGiDStatesErrors(t *testing.T) {
	two := []testGidStep{{"A", 1, 1}, {"B", 1, 2}, {"C", 1, 3}, {"C", 2, 4}}
	params := `"parameters": [ { "name": "x" } ]`
	for _, c := range []struct{ what, states, want string }{
		{"not JSON", `{ "points": [`, "hangar.states.json is not valid"},
		{"an unknown word", `{ "case": [] }`, `unknown field "case"`},
		{"no analysis", `{ ` + params + `, "points": [ { "analysis": "D", "parameters": { "x": 1 } } ] }`, `there is no analysis "D" in the results: they are A, B, C`},
		{"no step", `{ ` + params + `, "points": [ { "analysis": "C", "step": 3, "parameters": { "x": 1 } } ] }`, `the analysis "C" has no step 3: it has 1, 2`},
		{"a step twice", `{ ` + params + `, "points": [ { "analysis": "A", "parameters": { "x": 1 } } ], "states": [ { "analysis": "A", "name": "a" } ] }`,
			"A and A are the same step of the results"},
		{"the same point", `{ ` + params + `, "points": [ { "analysis": "A", "parameters": { "x": 1 } }, { "analysis": "C", "step": 2, "parameters": { "x": 1 } } ] }`,
			"A and C, step 2 are the same point (x = 1)"},
		{"of no family", `{ ` + params + `, "families": [ { "name": "f", "grid": { "x": [1, 2] } } ],
		  "points": [ { "analysis": "A", "parameters": { "x": 1 } }, { "analysis": "B", "parameters": { "x": 3 } } ] }`, "B (x = 3) is of no family"},
		{"unknown variable", `{ ` + params + `, "points": [ { "analysis": "A", "parameters": { "y": 1 } } ] }`, `there is no parameter "y"`},
		{"stepValues", `{ ` + params + `, "points": [ { "analysis": "C", "stepAs": "x", "stepValues": [1, 2, 3] } ] }`, "it has 2 steps and 3 stepValues"},
		{"no state", `{ "states": [ { "analysis": "A", "name": "a" } ], "histories": [ { "name": "h", "states": ["b"], "axis": "time", "values": [0] } ] }`,
			`there is no state "b"`},
		{"families alone", `{ ` + params + `, "families": [ { "name": "f", "grid": { "x": [1, 2] } } ] }`, "there are none"},
	} {
		if _, _, err := processGidStates(t, two, c.states); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", c.what, err, c.want)
		}
	}
	// a point of a family without results is only a warning
	_, m, err := processGidStates(t, two, `{ `+params+`, "families": [ { "name": "f", "grid": { "x": [1, 2, 3] } } ],
	  "points": [ { "analysis": "A", "parameters": { "x": 1 } }, { "analysis": "B", "parameters": { "x": 3 } } ] }`)
	if err != nil || !strings.Contains(strings.Join(m.Warnings, " "), "no results of some points of its families: x = 2") {
		t.Errorf("%v %q", err, m.Warnings)
	}
}
