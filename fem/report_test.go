package fem

import (
	"context"
	"encoding/json"
	"math"
	"testing"
)

func reportOf(t *testing.T, text string) (*Result, *Report) {
	t.Helper()
	v, err := decodeJSON([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	m, err := Parse(v)
	if err != nil {
		t.Fatal(err)
	}
	r, err := Solve(context.Background(), m, Options{})
	if err != nil {
		t.Fatal(err)
	}
	rep := m.Report(r)
	if _, err := json.Marshal(rep); err != nil {
		t.Fatal(err)
	}
	return r, rep
}

const reportBeam = `{"problem": "structural", "elemType": "FRAME3D", "nodes": [[0,0,0],[1,0,0],[2,0,0]], "elements": [[0,1],[1,2]],
  "materials": {"steel": {"E": 210e9, "nu": 0.3, "rho": 7850}}, "sections": {"s": {"A": 1e-2, "Iy": 1e-5, "Iz": 1e-5, "J": 1e-5}},
  "properties": [{"elements": "all", "material": "steel", "section": "s"}],
  "groups": {"foot": {"nodes": [0]}, "tip": {"nodes": [2]}, "outer": {"elements": [1]}},
  "supports": [{"nodes": "foot", "fix": "fixed"}], `

func TestReport(t *testing.T) {
	_, rep := reportOf(t, reportBeam+`"loads": [{"nodes": "tip", "fz": -2000}]}`)
	is := func(what string, got, want float64) {
		t.Helper()
		if math.Abs(got-want) > 1e-6*math.Abs(want)+1e-12 {
			t.Errorf("%s: %g, not %g", what, got, want)
		}
	}
	uz := -2000 * 8 / (3 * 210e9 * 1e-5)
	tip, foot := rep.Groups["tip"].Fields, rep.Groups["foot"].Fields
	is("uz of the model", rep.Fields["uz"].Min.Value, uz)
	is("uz of the tip", tip["uz"].Max.Value, uz)
	if n := rep.Fields["uz"].Min.Node; n == nil || *n != 2 {
		t.Errorf("the lowest uz is at the node 2: %v", n)
	}
	is("the reaction of the foot", foot["reaction fz"].Max.Value, 2000)
	is("the reaction of the model", rep.Fields["reaction fz"].Max.Value, 2000)
	is("the moment of the foot", math.Abs(foot["reaction my"].Max.Value), 4000)
	bending := func(of map[string]ReportRange) (most float64) { // whichever axis of the bar is the vertical one
		for _, name := range []string{"My", "Mz"} {
			most = math.Max(most, math.Max(of[name].Max.Value, -of[name].Min.Value))
		}
		return most
	}
	is("the moment of the bar at the foot", bending(foot), 4000)
	is("the moment of the outer bar", bending(rep.Groups["outer"].Fields), 2000)
	if _, ok := tip["reaction fz"]; ok {
		t.Error("the tip has no reactions")
	}
}

func TestReportCombinations(t *testing.T) {
	_, rep := reportOf(t, reportBeam+`"loads": [{"nodes": "tip", "fz": -1000, "case": "down"}, {"nodes": "tip", "fz": 3000, "case": "up"}],
  "combinations": [{"name": "A", "factors": {"down": 1}}, {"name": "B", "factors": {"up": 1}}]}`)
	tip, foot := rep.Groups["tip"].Fields["uz"], rep.Groups["foot"].Fields["reaction fz"]
	if math.Abs(tip.Max.Value+3*tip.Min.Value) > 1e-9 || tip.Max.Combination != "B" || tip.Min.Combination != "A" {
		t.Errorf("uz of the tip: %+v", tip)
	}
	if math.Abs(foot.Max.Value-1000) > 1e-6 || foot.Max.Combination != "A" || math.Abs(rep.Fields["reaction fz"].Min.Value+3000) > 1e-6 {
		t.Errorf("reactions: %+v %+v", foot, rep.Fields["reaction fz"])
	}
}

func TestReportTransient(t *testing.T) {
	r, rep := reportOf(t, reportBeam+`"functions": {"step": {"type": "table", "t": [0, 1], "v": [1, 1]}},
  "loads": [{"nodes": "tip", "fz": -2000, "function": "step"}],
  "analysis": {"type": "transient", "method": "direct", "dt": 0.001, "steps": 60},
  "output": {"history": [{"nodes": "tip", "fields": ["uz"]}, {"elements": "outer", "fields": ["My"]}], "fields": [0.02, 0.06]}}`)
	if len(rep.Series) != 2 || rep.Series[0].Group != "tip" || rep.Series[1].Group != "outer" || len(rep.Time) != 61 || len(rep.Series[0].Values) != 61 {
		t.Fatalf("series: %d, %d times, %+v", len(rep.Series), len(rep.Time), r.History[0].Group)
	}
	static := -2000 * 8 / (3 * 210e9 * 1e-5)
	low := rep.Groups["tip"].Fields["uz"].Min
	if low.Time == nil || low.Value > 1.5*static || low.Value != r.History[0].Min[0] {
		t.Errorf("a load put at once: %+v, the static %g", low, static)
	}
	if x := rep.Groups["foot"].Fields["reaction fz"]; x.Max.Time == nil || x.Max.Value == x.Min.Value {
		t.Errorf("the reactions of the instants: %+v", x)
	}
}

func TestReportSolid(t *testing.T) {
	r, rep := reportOf(t, `{"problem": "structural", "mesh": {"brick": {"lx": 2, "ly": 1, "lz": 1, "nx": 4, "ny": 2, "nz": 2}},
  "materials": {"m": {"E": 1e9, "nu": 0, "rho": 1000}}, "properties": [{"elements": "all", "material": "m"}],
  "supports": [{"nodes": "bottom", "fix": "fixed"}], "loads": [{"boundary": "top", "p": 1000}]}`)
	_ = r
	got := rep.Fields["vonMises"].Max
	if math.Abs(got.Value-1000) > 1 || got.Node == nil {
		t.Errorf("a compression of 1000 Pa: %+v", got)
	}
}
