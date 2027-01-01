package fem

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
)

// The parameters of a model: values of its data that change from one calculation to another, as the speed of the wind.
//
//	"parameters": {"wind_speed": {"label": "Wind speed", "unit": "m/s", "default": 25, "min": 0, "max": 60},
//	               "wave":       {"unit": "N", "default": {"t": [0, 1, 2], "v": [0, 1e5, 0]}}}
//
// "{{param.wind_speed}}" stands in the data where the value goes: "qz": "{{param.wind_speed}}". A table (a value with t, or
// dt, and v) stands for a whole time function: "functions": {"wave": "{{param.wave}}"}. They do not change the mesh.

// Parameter is a parameter of a model.
type Parameter struct {
	Label   string   `json:"label,omitempty"`
	Unit    string   `json:"unit,omitempty"`
	Default any      `json:"default"` // a number (float64) or a table
	Min     *float64 `json:"min,omitempty"`
	Max     *float64 `json:"max,omitempty"`
}

// Table tells whether the values of the parameter are tables in time.
func (p *Parameter) Table() bool { _, is := p.Default.(map[string]any); return is }

const maxParameters = 100

var (
	parameterName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{0,39}$`)
	parameterUse  = regexp.MustCompile(`^\{\{\s*param\.([A-Za-z0-9_]+)\s*\}\}$`)
)

// ReadParameters reads the parameters of a model; the error is a *ValidationError.
func ReadParameters(model map[string]any) (map[string]*Parameter, error) {
	e := &errorList{}
	out := readParameters(model, e)
	return out, e.err()
}

func readParameters(model map[string]any, e *errorList) map[string]*Parameter {
	if model["parameters"] == nil {
		return nil
	}
	list, ok := model["parameters"].(map[string]any)
	if !ok {
		e.add("parameters", "must be an object: {name: {label, unit, default, min, max}}")
		return nil
	}
	if len(list) > maxParameters {
		e.add("parameters", "there are %d: at most %d", len(list), maxParameters)
		return nil
	}
	out := map[string]*Parameter{}
	for _, name := range slices.Sorted(maps.Keys(list)) {
		path := "parameters." + name
		if !parameterName.MatchString(name) {
			e.add(path, "the name must be of letters, digits and _, beginning with a letter, at most 40")
			continue
		}
		o, ok := list[name].(map[string]any)
		if !ok {
			e.add(path, "must be an object: {label, unit, default, min, max}")
			continue
		}
		p := &Parameter{}
		for _, key := range slices.Sorted(maps.Keys(o)) {
			switch v := o[key]; key {
			case "label", "unit":
				text, ok := v.(string)
				if !ok || len(text) > 190 {
					e.add(path+"."+key, "must be a text, of at most 190 letters")
				} else if key == "label" {
					p.Label = text
				} else {
					p.Unit = text
				}
			case "min", "max":
				x, ok := toNumber(v)
				if !ok {
					e.add(path+"."+key, "must be a number")
				} else if key == "min" {
					p.Min = &x
				} else {
					p.Max = &x
				}
			case "default":
			default:
				e.add(path+"."+key, "is not of a parameter: label, unit, default, min, max")
			}
		}
		out[name] = p
		if p.Min != nil && p.Max != nil && *p.Min > *p.Max {
			e.add(path+".max", "must not be less than min")
			continue
		}
		if o["default"] == nil {
			e.add(path+".default", "is required: a number, or a table {t, v}")
			continue
		}
		value, problem := p.take(o["default"])
		if problem != "" {
			e.add(path+".default", "%s", problem)
			continue
		}
		p.Default = value
	}
	return out
}

// take reads a value of the parameter: a number, or a table as a time function takes it, within its limits.
func (p *Parameter) take(v any) (any, string) {
	within := func(x float64) string {
		switch {
		case p.Min != nil && x < *p.Min:
			return fmt.Sprintf("%g is less than its minimum, %g", x, *p.Min)
		case p.Max != nil && x > *p.Max:
			return fmt.Sprintf("%g is greater than its maximum, %g", x, *p.Max)
		}
		return ""
	}
	if x, ok := toNumber(v); ok {
		return x, within(x)
	}
	o, ok := v.(map[string]any)
	if !ok {
		return nil, "must be a number, or a table {t, v}"
	}
	out := map[string]any{"type": "table"}
	for key, x := range o {
		if !slices.Contains([]string{"type", "t", "dt", "v", "after"}, key) || key == "type" && x != "table" {
			return nil, fmt.Sprintf("a table has t (or dt) and v, and not %s", key)
		}
		out[key] = x
	}
	values, ok := toVector(o["v"])
	if !ok || len(values) < 2 {
		return nil, "v must be an array of two or more numbers"
	}
	for _, x := range values {
		if problem := within(x); problem != "" {
			return nil, problem
		}
	}
	if o["dt"] != nil {
		if dt, ok := toNumber(o["dt"]); !ok || dt <= 0 || o["t"] != nil {
			return nil, "dt must be greater than 0, and given instead of t"
		}
		return out, ""
	}
	t, ok := toVector(o["t"])
	if !ok || len(t) != len(values) {
		return nil, "t must have as many numbers as v (or give dt)"
	}
	for i := 1; i < len(t); i++ {
		if t[i] <= t[i-1] {
			return nil, "t must increase"
		}
	}
	return out, ""
}

// FillParameters gives a model with the values of its parameters in their places, those not given by their defaults, and
// without its parameters. The model given does not change: what has no parameter is shared with it. used are the
// parameters that its data have. The error is a *ValidationError.
func FillParameters(model map[string]any, values map[string]any) (filled map[string]any, used []string, err error) {
	e := &errorList{}
	parameters := readParameters(model, e)
	now := map[string]any{}
	for name, p := range parameters {
		now[name] = p.Default
	}
	for _, name := range slices.Sorted(maps.Keys(values)) {
		p, path := parameters[name], "parameters."+name
		if p == nil {
			e.add(path, "the model has no such parameter%s", ofParameters(parameters))
			continue
		}
		value, problem := p.take(values[name])
		if problem == "" {
			if _, table := value.(map[string]any); table != p.Table() {
				problem = map[bool]string{true: "must be a table {t, v}, as its default", false: "must be a number, as its default"}[p.Table()]
			}
		}
		if problem != "" {
			e.add(path, "%s", problem)
			continue
		}
		now[name] = value
	}
	found := map[string]bool{}
	// (the value, and whether it is another one)
	var fill func(path string, v any) (any, bool)
	fill = func(path string, v any) (any, bool) {
		switch v := v.(type) {
		case string:
			if !strings.Contains(v, "{{") {
				return v, false
			}
			m := parameterUse.FindStringSubmatch(v)
			if m == nil {
				e.add(path, "%q is not a parameter: write {{param.name}} alone, in place of the value", v)
				return v, false
			}
			value, there := now[m[1]]
			if !there {
				e.add(path, "the model has no parameter %s%s", m[1], ofParameters(parameters))
				return v, false
			}
			found[m[1]] = true
			return value, true
		case []any:
			var out []any
			for i, x := range v {
				if next, other := fill(fmt.Sprintf("%s[%d]", path, i), x); other {
					if out == nil {
						out = slices.Clone(v)
					}
					out[i] = next
				}
			}
			if out != nil {
				return out, true
			}
		case map[string]any:
			var out map[string]any
			for _, key := range slices.Sorted(maps.Keys(v)) {
				if next, other := fill(path+"."+key, v[key]); other {
					if out == nil {
						out = maps.Clone(v)
					}
					out[key] = next
				}
			}
			if out != nil {
				return out, true
			}
		}
		return v, false
	}
	filled = make(map[string]any, len(model))
	for _, key := range slices.Sorted(maps.Keys(model)) {
		switch {
		case key == "parameters":
		case IsMesh(key):
			filled[key] = model[key]
		default:
			filled[key], _ = fill(key, model[key])
		}
	}
	return filled, slices.Sorted(maps.Keys(found)), e.err()
}

func ofParameters(parameters map[string]*Parameter) string {
	if len(parameters) == 0 {
		return " (it has none)"
	}
	return " (it has " + strings.Join(slices.Sorted(maps.Keys(parameters)), ", ") + ")"
}
