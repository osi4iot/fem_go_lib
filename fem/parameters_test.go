package fem

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"
)

const withParameters = `{"problem": "structural", "mesh": {"brick": {"lx": 2, "ly": 1, "lz": 1, "nx": 2, "ny": 1, "nz": 1}},
  "materials": {"m": {"E": "{{param.E}}", "nu": 0, "rho": 1000}}, "properties": [{"elements": "all", "material": "m"}],
  "parameters": {"E": {"default": 1e9}, "push": {"label": "Push", "unit": "Pa", "default": 1000, "min": 0, "max": 5000},
    "wave": {"default": {"t": [0, 1], "v": [0, 1]}}},
  "supports": [{"nodes": "bottom", "fix": "fixed"}], "loads": [{"boundary": "top", "p": "{{ param.push }}"}]%s}`

func modelWith(t *testing.T, more string) map[string]any {
	t.Helper()
	v, err := decodeJSON([]byte(strings.Replace(withParameters, "%s", more, 1)))
	if err != nil {
		t.Fatal(err)
	}
	return v.(map[string]any)
}

func TestParameters(t *testing.T) {
	model := modelWith(t, "")
	solve := func(v any) *Result {
		t.Helper()
		m, err := Parse(v)
		if err != nil {
			t.Fatal(err)
		}
		r, err := Solve(context.Background(), m, Options{})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	// without values, those by default; a model is not changed by being filled
	if fz := solve(model).Summary.Reactions["fz"]; math.Abs(fz-2000) > 1e-6 {
		t.Errorf("by default: %g", fz)
	}
	filled, used, err := FillParameters(model, map[string]any{"push": 3000, "E": 2e9})
	if err != nil || strings.Join(used, " ") != "E push" || filled["parameters"] != nil {
		t.Fatal(err, used)
	}
	soft, stiff := solve(model), solve(filled)
	if fz := stiff.Summary.Reactions["fz"]; math.Abs(fz-6000) > 1e-6 {
		t.Errorf("with 3000 Pa: %g", fz)
	}
	if a, b := soft.Summary.Max["displacement"].Value, stiff.Summary.Max["displacement"].Value; math.Abs(b/a-1.5) > 1e-9 {
		t.Errorf("three times the load on twice the stiffness: %g", b/a)
	}
	if model["loads"].([]any)[0].(map[string]any)["p"] != "{{ param.push }}" {
		t.Error("the model was changed")
	}
	// a table is a whole time function
	dynamic := modelWith(t, `, "functions": {"wave": "{{param.wave}}"}`)
	filled, _, err = FillParameters(dynamic, map[string]any{"wave": map[string]any{"dt": 0.5, "v": []any{1.0, 2.0, 0.0}}})
	if f, _ := filled["functions"].(map[string]any)["wave"].(map[string]any); err != nil || f["type"] != "table" || f["dt"] != 0.5 {
		t.Errorf("%v %v", err, filled["functions"])
	}
}

func TestParametersWrong(t *testing.T) {
	model := modelWith(t, "")
	for path, c := range map[string]struct {
		values map[string]any
		want   string
	}{
		"parameters.push": {map[string]any{"push": 6000.0}, "greater than its maximum, 5000"},
		"parameters.wind": {map[string]any{"wind": 1.0}, "no such parameter (it has E, push, wave)"},
		"parameters.E":    {map[string]any{"E": map[string]any{"t": []any{0.0, 1.0}, "v": []any{0.0, 1.0}}}, "must be a number, as its default"},
		"parameters.wave": {map[string]any{"wave": map[string]any{"t": []any{1.0, 1.0}, "v": []any{0.0, 1.0}}}, "t must increase"},
	} {
		_, _, err := FillParameters(model, c.values)
		bad, ok := errors.AsType[*ValidationError](err)
		if !ok || bad.Errors[0].Path != path || !strings.Contains(bad.Errors[0].Message, c.want) {
			t.Errorf("%s: %v", path, err)
		}
	}
	for text, want := range map[string]string{
		`, "initial": [{"nodes": "{{param.none}}"}]`:   "initial[0].nodes: the model has no parameter none",
		`, "initial": [{"nodes": "x {{param.push}}"}]`: "is not a parameter: write {{param.name}} alone",
		`, "output": {"a": ["{{push}}"]}`:              "output.a[0]",
	} {
		if _, _, err := FillParameters(modelWith(t, text), nil); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", text, err)
		}
	}
	for text, want := range map[string]string{
		`{"parameters": {"2x": {"default": 1}}}`:                    "the name must be",
		`{"parameters": {"x": {"unit": "m"}}}`:                      "parameters.x.default: is required",
		`{"parameters": {"x": {"default": 1, "min": 2}}}`:           "less than its minimum",
		`{"parameters": {"x": {"default": 1, "min": 2, "max": 1}}}`: "must not be less than min",
		`{"parameters": {"x": {"default": "a"}}}`:                   "must be a number, or a table",
		`{"parameters": {"x": {"default": 1, "value": 3}}}`:         "is not of a parameter",
		`{"parameters": [1]}`:                                       "must be an object",
	} {
		v, _ := decodeJSON([]byte(text))
		if _, err := ReadParameters(v.(map[string]any)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", text, err)
		}
	}
}
