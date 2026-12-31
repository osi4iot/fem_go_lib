package femmodel

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/osi4iot/fem_go_lib/fem"
)

var limits = Limits{MaxBytes: 1 << 30, MaxElements: 5_000_000, MaxMemoryMB: 8000}

const box = `{"problem":"structural","mesh":{"brick":{"lx":2,"ly":1,"lz":1,"nx":4,"ny":2,"nz":2}},"materials":{"m":{"E":2.1e11,"nu":0.3,"rho":7850}},
	"supports":[{"nodes":{"x":0},"fix":"fixed"}],"loads":[{"boundary":{"x":2},"p":1000,"case":"P"},{"boundary":{"z":1},"p":-500,"case":"W"}],
	"loadCases":{"P":{"type":"permanent"},"W":{"type":"variable"}},"combinations":[{"name":"C","factors":{"P":1.35,"W":1.5}}]}`

func prepared(t *testing.T, text string) *Prepared {
	t.Helper()
	file := filepath.Join(t.TempDir(), "model.json")
	if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	model, origin, warnings, err := Read(file, limits)
	if err != nil {
		t.Fatal(err)
	}
	p, err := Prepare(model, origin, warnings, limits)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestPrepare(t *testing.T) {
	p := prepared(t, box)
	if !p.Valid || p.Summary.Elements != 16 || p.Summary.Nodes != 45 || math.Abs(p.Summary.Measure.Volume-2) > 1e-9 {
		t.Fatalf("%v %+v %+v", p.Valid, p.Problems, p.Summary.ModelSummary)
	}
	if q := p.Summary.Quality; math.Abs(q.Min-1) > 1e-9 {
		t.Errorf("the quality of bricks %+v", q)
	}
	if p.Summary.Estimate == nil || p.Summary.Estimate.Equations != 108 || p.Summary.Equations != 108 {
		t.Errorf("estimate %+v", p.Summary.Estimate)
	}
	var v fem.ModelView
	if err := json.Unmarshal(p.View, &v); err != nil {
		t.Fatal(err)
	}
	if s := v.Selections["loads[0]"]; len(s.Boundary) == 0 {
		t.Errorf("selections %v", v.Selections)
	}
	kinds := map[string]int{}
	for _, s := range v.Symbols {
		kinds[s.Kind+" "+s.Case] += len(s.Labels)
	}
	if kinds["supports "] == 0 || kinds["loads P"] == 0 || kinds["suctions W"] == 0 || kinds["loads W"] != 0 || kinds["suctions P"] != 0 {
		t.Errorf("symbols %v", kinds)
	}
	// the outside: 2·(4·2 + 4·2 + 2·2) faces of two triangles
	if n := len(v.TriangleElements) * 3 / 4 / 4; n < 80 || n > 81 {
		t.Errorf("%d triangles", n)
	}
	// put together again, it gives the same
	whole, err := Join(p.Mesh, p.Data)
	if err != nil {
		t.Fatal(err)
	}
	same(t, []byte(box), whole)
}

func same(t *testing.T, a, b []byte) {
	t.Helper()
	var u [2]float64
	for i, text := range [][]byte{a, b} {
		m, err := fem.ParseJSON(text)
		if err != nil {
			t.Fatal(err)
		}
		r, err := fem.Solve(context.Background(), m, fem.Options{})
		if err != nil {
			t.Fatal(err)
		}
		u[i] = r.Summary.Reactions["fx"]
	}
	if u[0] == 0 || math.Abs(u[0]-u[1]) > 1e-12*math.Abs(u[0]) {
		t.Errorf("displacements %v", u)
	}
}

// A model with errors is seen too, with what is wrong; one without a mesh is refused.
func TestPrepareWrong(t *testing.T) {
	p := prepared(t, strings.Replace(box, `"E":2.1e11,`, "", 1))
	if p.Valid || len(p.Problems) == 0 || p.Problems[0].Level != "error" || p.Summary.Elements != 16 || len(p.View) == 0 {
		t.Errorf("%v %+v", p.Valid, p.Problems)
	}
	if _, err := Prepare(map[string]any{"problem": "structural"}, JSON, nil, limits); err == nil {
		t.Error("a model without a mesh")
	}
	file := filepath.Join(t.TempDir(), "x.json")
	_ = os.WriteFile(file, []byte(`{"study":{},"points":[]}`), 0o600)
	if _, _, _, err := Read(file, limits); err == nil || !strings.Contains(err.Error(), "study") {
		t.Error(err)
	}
	_ = os.WriteFile(file, []byte(box), 0o600)
	model, _, _, err := Read(file, limits)
	if err != nil {
		t.Fatal(err)
	}
	few := limits
	few.MaxElements = 10
	if _, err := Prepare(model, JSON, nil, few); err == nil {
		t.Error("too many elements")
	}
}
