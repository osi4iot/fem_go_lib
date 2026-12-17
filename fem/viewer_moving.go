package fem

// Moving loads with options.superposition (docs/formato_resultados_fem.md of OSI4IOT, 14.6): each position of a load is
// a state, and a history with a parameter gives the coefficients of those states by the value of a variable, the
// position, which a pipeline sends in femResultsParameters. Between two values the states of both act in part.
//
//	moving: [{name, label, parameter, units, default, tolerance, values,
//	          cases: ["pos_1", "", …]                                    // a case of the model for each value, or
//	          path: [[x, y, z], …], loads: [{offset, fx, fy, fz, mx, my, mz}]}] // a case made for each value
//
//   - cases: "" where nothing acts (the vehicle is off the bridge).
//   - path and loads: the value is the distance along the path from its first point, and offset that of each load from
//     there (an axle behind is negative). Each load is a point load at its place (§5.2: on the node there or in the
//     span of the frame that passes by); one off the path does not act. The case of each value is "<name>_<k>", in a
//     group of its own (EN 1990: one position at a time).
//   - Two vehicles are two entries over the same cases, with two variables.

import (
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
)

const maxMovingValues = 500

// movingLoad is an entry of options.superposition.moving.
type movingLoad struct {
	name, label string
	path        string // of the entry, for the errors
	param       StudyParameter
	values      []float64
	cases       []string // of each value ("": none)
	route       [][]float64
	loads       []map[string]any // offset, and the forces and moments
}

func readMoving(d *object, name string) movingLoad {
	x := movingLoad{name: name, label: d.str("label"), path: d.path}
	x.param = StudyParameter{Name: d.str("parameter"), Units: d.str("units")}
	if !studyName.MatchString(x.param.Name) {
		d.fail("parameter", `is required: the variable that places the load ("x_truck"), 1 to 60 letters, digits, _ and -`)
	}
	for i, v := range d.array("values") {
		f, ok := toNumber(v)
		if !ok || i > 0 && !(f > x.values[i-1]) {
			d.fail("values", "must be numbers from the least to the greatest")
			x.values = nil
			break
		}
		x.values = append(x.values, f)
	}
	if !d.has("values") {
		d.fail("values", "is required: the values of %s where the load is calculated, [0, 2, 4, …]", x.param.Name)
	} else if len(x.values) > maxMovingValues {
		d.fail("values", "must be at most %d", maxMovingValues)
	}
	first := 0.0
	if len(x.values) > 0 {
		first = x.values[0]
	}
	x.param.Default = d.numOr("default", first)
	if x.param.Tolerance = d.numOr("tolerance", 0); x.param.Tolerance < 0 {
		d.fail("tolerance", "must not be negative")
	}
	switch hasCases, hasPath := d.has("cases"), d.has("path") || d.has("loads"); {
	case hasCases && hasPath:
		d.fail("cases", "gives the states, and path and loads make them: one or the other")
	case hasCases:
		for _, v := range d.array("cases") {
			s, ok := v.(string)
			if !ok {
				d.fail("cases", `must be the load cases of the model, one for each value, or "" where nothing acts`)
				return x
			}
			x.cases = append(x.cases, s)
		}
		if len(x.cases) != len(x.values) {
			d.fail("cases", "must be one for each value: %d, not %d", len(x.values), len(x.cases))
		}
	case hasPath:
		for _, v := range d.array("path") {
			p, ok := toVector(v)
			if !ok || len(p) < 2 || len(p) > 3 || len(x.route) > 0 && len(p) != len(x.route[0]) {
				d.fail("path", "must be points [x, y, z] (or [x, y] in 2D)")
				x.route = nil
				break
			}
			x.route = append(x.route, p)
		}
		if len(x.route) < 2 && d.has("path") {
			d.fail("path", "must have two points at least")
		}
		d.objects("loads", func(l *object) {
			one := map[string]any{"offset": l.numOr("offset", 0)}
			some := false
			for _, k := range []string{"fx", "fy", "fz", "mx", "my", "mz"} {
				if v, ok := l.num(k); ok {
					one[k], some = v, some || v != 0
				}
			}
			if !some {
				l.fail("fz", "a load needs a force or a moment: fx, fy, fz, mx, my or mz")
			}
			x.loads = append(x.loads, one)
		})
		if !d.has("path") {
			d.fail("path", "is required with loads: the points of the line that the load goes along")
		}
		if !d.has("loads") {
			d.fail("loads", `is required with path: [{"fz": -100000}], or [{"fz": -100000}, {"offset": -4, "fz": -100000}] for two axles`)
		}
	default:
		d.fail("cases", `is required, or path and loads: the load case of each value, or the line and the loads that go along it`)
	}
	return x
}

// along gives the point at a distance from the start of a path, and whether it is on it.
func along(route [][]float64, s float64) ([]float64, bool) {
	const tiny = 1e-9
	if s < -tiny {
		return nil, false
	}
	for i := 1; i < len(route); i++ {
		a, b := route[i-1], route[i]
		length := 0.0
		for k := range a {
			length += (b[k] - a[k]) * (b[k] - a[k])
		}
		length = math.Sqrt(length)
		if s <= length || i == len(route)-1 && s <= length+tiny*max(1, length) {
			t := 0.0
			if length > 0 {
				t = min(1, max(0, s/length))
			}
			p := make([]float64, len(a))
			for k := range a {
				p[k] = a[k] + t*(b[k]-a[k])
			}
			return p, true
		}
		s -= length
	}
	return nil, false
}

// withMoving gives the model with the load cases of the moving loads that go along a path; the same model when none
// does.
func (m *Model) withMoving(list []movingLoad) (*Model, error) {
	if !slices.ContainsFunc(list, func(x movingLoad) bool { return x.route != nil }) {
		return m, nil
	}
	fail := func(path, format string, a ...any) error {
		return &ValidationError{[]FieldError{{path, fmt.Sprintf(format, a...)}}}
	}
	src, ok := m.source.(map[string]any)
	if !ok || isSopy(src) {
		return nil, fail(list[0].path, "a load along a path needs the model given as an object of go.fem")
	}
	given := maps.Clone(src)
	own, _ := src["loads"].([]any)
	loads := slices.Clone(own)
	if len(loads) > 0 && len(m.caseNames) == 0 {
		return nil, fail("loads", `a moving load is a load case of its own: give each load of the model its case ("case": "G")`)
	}
	cases := map[string]any{}
	if c, ok := src["loadCases"].(map[string]any); ok {
		cases = maps.Clone(c)
	}
	type made struct {
		path  string
		value float64
	}
	var origin []made // of each load added
	for i := range list {
		x := &list[i]
		if x.route == nil {
			continue
		}
		if len(x.route[0]) != m.Dim {
			return nil, fail(x.path+".path", "must have points of %d coordinates, as the model", m.Dim)
		}
		x.cases = make([]string, len(x.values))
		for k, v := range x.values {
			name := fmt.Sprintf("%s_%d", x.name, k+1)
			for _, l := range x.loads {
				p, on := along(x.route, v+l["offset"].(float64))
				if !on {
					continue
				}
				point := make([]any, len(p))
				for i, v := range p {
					point[i] = v
				}
				e := map[string]any{"point": point, "case": name}
				for key, f := range l {
					if key != "offset" {
						e[key] = f
					}
				}
				loads, origin = append(loads, e), append(origin, made{x.path, v})
				x.cases[k] = name
			}
			if x.cases[k] == "" {
				continue
			}
			if m.caseNames[name] || cases[name] != nil {
				return nil, fail(x.path+".name", "the model has a load case %q: give the moving load another name", name)
			}
			label := x.label
			if label == "" {
				label = x.name
			}
			cases[name] = map[string]any{"label": strings.TrimSpace(fmt.Sprintf("%s, %s = %.6g %s", label, x.param.Name, v, x.param.Units)), "group": x.name}
		}
	}
	given["loads"], given["loadCases"] = loads, cases
	out, err := Parse(given)
	if bad, ok := err.(*ValidationError); ok {
		e := &ValidationError{}
		for _, f := range bad.Errors {
			var k int
			if _, scan := fmt.Sscanf(f.Path, "loads[%d]", &k); scan == nil && k >= len(own) && k-len(own) < len(origin) {
				o := origin[k-len(own)]
				f = FieldError{o.path + ".loads", fmt.Sprintf("at %.6g: %s: %s", o.value, strings.TrimPrefix(f.Path[strings.Index(f.Path, "]")+1:], "."), f.Message)}
			}
			e.Errors = append(e.Errors, f)
		}
		return nil, e
	}
	if err != nil {
		return nil, err
	}
	out.Stations = m.Stations
	return out, nil
}

// addMoving writes the history of a moving load, once its cases are states.
func (c *superposed) addMoving(x movingLoad) error {
	fail := func(path, format string, a ...any) error {
		return &ValidationError{[]FieldError{{path, fmt.Sprintf(format, a...)}}}
	}
	if _, ok := c.byGiven[x.name]; ok {
		return fail(x.path+".name", "%q is a load case of the model: give the moving load another name", x.name)
	}
	id := map[string]int{}
	for _, s := range c.states {
		id[s.Name] = s.ID
	}
	var states []int
	column := map[string]int{}
	for k, given := range x.cases {
		if given == "" {
			continue
		}
		name, ok := c.byGiven[given]
		if !ok {
			return fail(fmt.Sprintf("%s.cases[%d]", x.path, k), "there is no load case %q (they are %s)", given, strings.Join(c.cases, ", "))
		}
		if _, seen := column[given]; !seen {
			column[given] = len(states)
			states = append(states, id[name])
		}
	}
	if len(states) == 0 {
		return fail(x.path, "nothing acts at any of its values: the loads are off the path")
	}
	h := ViewerHistory{Name: x.name, Label: x.label, Axis: "parameter", Parameter: x.param.Name, Units: x.param.Units,
		States: states, Values: x.values, rest: x.param.Default}
	for _, given := range x.cases {
		row := make([]float64, len(states))
		if given != "" {
			row[column[given]] = 1
		}
		h.Coefficients = append(h.Coefficients, row)
	}
	c.histories = append(c.histories, h)
	for _, p := range c.parameters {
		if p.Name == x.param.Name {
			if p.Units != x.param.Units || p.Default != x.param.Default || p.Tolerance != x.param.Tolerance {
				return fail(x.path+".parameter", "%q is given before with other units, default or tolerance", p.Name)
			}
			return nil
		}
	}
	c.parameters = append(c.parameters, x.param)
	return nil
}

// placed are the histories with a parameter that act in a combination.
func (c *superposed) placed(b ViewerCombination) []*ViewerHistory {
	var out []*ViewerHistory
	for i := range c.histories {
		if h := &c.histories[i]; h.Parameter != "" && b.Factors[h.Name] != 0 {
			out = append(out, h)
		}
	}
	return out
}

// addAt adds the coefficients of a history at a value, by a factor: between two values in part, and before the first
// or after the last those of the end.
func (h *ViewerHistory) addAt(q []float64, f, t float64) {
	n := len(h.Values)
	i, found := slices.BinarySearch(h.Values, t)
	lo, hi, w := i, i, 0.0
	switch {
	case i >= n:
		lo, hi = n-1, n-1
	case !found && i > 0:
		lo = i - 1
		w = (t - h.Values[lo]) / (h.Values[hi] - h.Values[lo])
	}
	for k, id := range h.States {
		q[id-1] += f * lerp(h.Coefficients[lo][k], h.Coefficients[hi][k], w)
	}
}
