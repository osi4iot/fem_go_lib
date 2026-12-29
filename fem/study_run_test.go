package fem

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"testing"
)

func testRun(t *testing.T, study, points, options string) *StudyRun {
	t.Helper()
	c, err := decodeJSON([]byte(points))
	if err != nil {
		t.Fatal(err)
	}
	o, err := decodeJSON([]byte(options))
	if err != nil {
		t.Fatal(err)
	}
	r, err := NewParametricRun(testStudy(t, study), c, o)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func testReducedRun(t *testing.T, cases, options string) *StudyRun {
	t.Helper()
	c, err := decodeJSON([]byte(cases))
	if err != nil {
		t.Fatal(err)
	}
	o, err := decodeJSON([]byte(options))
	if err != nil {
		t.Fatal(err)
	}
	r, err := NewReducedRun(c, o)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// exported is what an export writes, to compare two of them
func exported(t *testing.T) func(x any, err error) string {
	return func(x any, err error) string {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		data, err := json.Marshal(x)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
}

// sameButRounding compares two exports whose models were solved apart: MUMPS with several threads does not add always in the
// same order, and the last digits change from one time to another.
func sameButRounding(t *testing.T, got, want string) bool {
	t.Helper()
	var a, b any
	if json.Unmarshal([]byte(got), &a) != nil || json.Unmarshal([]byte(want), &b) != nil {
		t.Fatal("an export is not JSON")
	}
	var same func(a, b any) bool
	same = func(a, b any) bool {
		switch x := a.(type) {
		case float64:
			y, ok := b.(float64)
			return ok && math.Abs(x-y) <= 1e-9*max(1, math.Abs(x))
		case []any:
			y, ok := b.([]any)
			return ok && slices.EqualFunc(x, y, same)
		case map[string]any:
			y, ok := b.(map[string]any)
			return ok && maps.EqualFunc(x, y, same)
		}
		return a == b
	}
	return same(a, b)
}

// solveAll solves the models of a run that are not done, and returns their checkpoints.
func solveAll(t *testing.T, r *StudyRun) map[int][]byte {
	t.Helper()
	out := map[int][]byte{}
	for i := range r.Len() {
		if r.Has(i) {
			continue
		}
		c, err := r.Solve(context.Background(), i, Options{})
		if err != nil {
			t.Fatal(err)
		}
		out[i] = c
	}
	return out
}

// A study that stops and goes on from the checkpoints of its points gives what it gives calculated at once: those
// restored are not solved again, and the export is the same, byte by byte.
func TestStudyRunRestored(t *testing.T) {
	study := `{"name": "cantilever", "play": "P", "parameters": [{"name": "E", "default": 2}, {"name": "P"}],
		"families": [{"name": "all", "grid": {"E": [2, 3], "P": [0, 200, 400]}}]}`
	points, err := Points(testStudy(t, study))
	if err != nil {
		t.Fatal(err)
	}
	list := caseList(points, bigDeflection)
	whole := testRun(t, study, list, `{}`)
	checkpoints := solveAll(t, whole)
	want := exported(t)(whole.Parametric())
	direct, err := exportParametric(t, study, list, `{}`)
	if got := exported(t)(direct, err); got != want {
		t.Fatal("ExportParametric differs from the run")
	}

	// four restored, two solved
	half := testRun(t, study, list, `{}`)
	for i := range 4 {
		if err := half.Restore(i, checkpoints[i]); err != nil {
			t.Fatal(err)
		}
	}
	if half.Done() != 4 || !half.Has(3) || half.Has(4) {
		t.Fatalf("%d done", half.Done())
	}
	if solved := solveAll(t, half); len(solved) != 2 {
		t.Fatalf("%d solved, want 2", len(solved))
	}
	if got := exported(t)(half.Parametric()); got != want {
		t.Error("restored in part: the export differs")
	}
	// all restored: nothing solved in this process
	all := testRun(t, study, list, `{}`)
	for i, c := range checkpoints {
		if err := all.Restore(i, c); err != nil {
			t.Fatal(err)
		}
	}
	if got := exported(t)(all.Parametric()); got != want {
		t.Error("all restored: the export differs")
	}

	// the points done so far: the others are in Points without a step
	some := testRun(t, study, list, `{}`)
	if _, err := some.Parametric(); err == nil || !strings.Contains(err.Error(), "no point has been calculated yet") {
		t.Errorf("none done: %v", err)
	}
	for _, i := range []int{0, 4} {
		if err := some.Restore(i, checkpoints[i]); err != nil {
			t.Fatal(err)
		}
	}
	x, err := some.Parametric()
	if err != nil {
		t.Fatal(err)
	}
	s := x.Results.Metadata.Sequences[0]
	if len(x.Points) != 6 || x.Points[1].Step != nil || x.Points[1].Problem != "" || x.Points[4].Step == nil || *x.Points[4].Step != 1 ||
		fmt.Sprint(s.Entries, s.Points) != fmt.Sprint([]int{1, 2}, []map[string]float64{points[0], points[4]}) {
		t.Errorf("points %+v, sequence %v %v", x.Points, s.Entries, s.Points)
	}
	parametricView(t, x)

	// what is not of this model is refused
	other := testRun(t, study, list, `{}`)
	for what, c := range map[string]struct {
		i    int
		data []byte
		want string
	}{
		"another point": {1, checkpoints[0], "not of the model 1"},
		"not one":       {0, []byte("nothing"), "cannot be read"},
		"no model":      {6, checkpoints[0], "there is no model 6"},
	} {
		if err := other.Restore(c.i, c.data); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", what, err, c.want)
		}
	}
	changed := testRun(t, study, caseList(points, func(p map[string]float64) string {
		return strings.Replace(bigDeflection(p), `"nu":0.3`, `"nu":0.31`, 1)
	}), `{}`)
	if err := changed.Restore(0, checkpoints[0]); err == nil || !strings.Contains(err.Error(), "not of the model 0") {
		t.Errorf("another model: %v", err)
	}
}

// A point left out is so in its checkpoint too.
func TestStudyRunLeftOut(t *testing.T) {
	study := `{"parameters": [{"name": "P"}], "families": [{"name": "f", "grid": {"P": [100, 200, 300]}}]}`
	model := func(p map[string]float64) string {
		m := bigDeflection(map[string]float64{"E": 2, "P": p["P"]})
		if p["P"] == 200 {
			m = strings.Replace(m, `"supports":[{"nodes":"left","fix":"fixed"}]`, `"supports":[]`, 1)
		}
		return m
	}
	list := caseList([]map[string]float64{{"P": 100}, {"P": 200}, {"P": 300}}, model)
	whole := testRun(t, study, list, `{}`)
	checkpoints := solveAll(t, whole)
	want := exported(t)(whole.Parametric())
	again := testRun(t, study, list, `{}`)
	for i, c := range checkpoints {
		if err := again.Restore(i, c); err != nil {
			t.Fatal(err)
		}
	}
	x, err := again.Parametric()
	if got := exported(t)(x, err); got != want || x.Points[1].Problem == "" {
		t.Errorf("restored: %+v", x.Points)
	}
}

// Membranes and reduced models are restored too.
func TestStudyRunMembraneAndReduced(t *testing.T) {
	study := `{"parameters": [{"name": "p", "units": "Pa"}], "families": [{"name": "inflation", "grid": {"p": [1000, 2000]}}]}`
	var points []string
	for _, p := range []float64{1000, 2000} {
		data, _ := json.Marshal(sphereModel(1, 1e6, 0.3, p, false, 0))
		points = append(points, fmt.Sprintf(`{"parameters": {"p": %g}, "model": %s}`, p, data))
	}
	list := "[" + strings.Join(points, ",") + "]"
	whole := testRun(t, study, list, `{}`)
	checkpoints := solveAll(t, whole)
	want := exported(t)(whole.Parametric())
	again := testRun(t, study, list, `{}`)
	if err := again.Restore(1, checkpoints[1]); err != nil {
		t.Fatal(err)
	}
	solveAll(t, again)
	if got := exported(t)(again.Parametric()); !sameButRounding(t, got, want) {
		t.Error("membrane: the export differs")
	}

	model := func(p map[string]float64) string {
		return fmt.Sprintf(`{"problem":"structural","elemType":"FRAME2D","nodes":[[0,0],[0,4],[6,4],[6,0]],"elements":[[0,1],[1,2],[2,3]],
			"materials":{"s":{"E":2.1e11}},"sections":{"s":{"A":0.01,"Iz":1e-4}},"supports":[{"nodes":[0,3],"fix":"fixed"}],
			"loads":[{"nodes":[1],"fx":%g},{"elements":1,"qy":%g}]}`, p["H"], p["q"])
	}
	cases := caseList([]map[string]float64{{"H": 0, "q": -1e4}, {"H": 2e4, "q": -1e4}, {"H": 0, "q": -3e4}, {"H": 2e4, "q": -3e4}}, model)
	rom := testReducedRun(t, cases, `{}`)
	romCheckpoints := solveAll(t, rom)
	wantROM := exported(t)(rom.Reduced(context.Background()))
	direct, err := exportReduced(t, cases, `{}`)
	if got := exported(t)(direct, err); got != wantROM {
		t.Error("ExportReduced differs from the run")
	}
	romAgain := testReducedRun(t, cases, `{}`)
	if _, err := romAgain.Reduced(context.Background()); err == nil || !strings.Contains(err.Error(), "4 of the 4 cases are not solved yet") {
		t.Errorf("none done: %v", err)
	}
	for i, c := range romCheckpoints {
		if err := romAgain.Restore(i, c); err != nil {
			t.Fatal(err)
		}
	}
	if got := exported(t)(romAgain.Reduced(context.Background())); got != wantROM {
		t.Error("reduced: the export differs")
	}
	// a checkpoint of a parametric point is not one of a case
	if err := romAgain.Restore(0, checkpoints[0]); err == nil {
		t.Error("a checkpoint of a membrane taken by a reduced model")
	}
}
