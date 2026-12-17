package fem

// A parametric model for the viewer (docs/formato_resultados_fem.md of OSI4IOT, 14.7): the same mesh analysed for each
// point of some variables (an inflation pressure and the wind, the position of a load on a nonlinear structure), each
// result whole. Nothing is added up: the viewer shows the point asked for, or interpolates between those around it.
//
//	study: {name, label, play, parameters: [{name, label, units, default, tolerance}],
//	        families: [{name, label, grid: {p: [...]} | points: [{p: 1}], fixed, interpolate, order}]}
//
// A family is the variables that change together, the actions that may be concomitant; the others keep their fixed
// value. Points gives the points of the families, each once; ExportParametric analyses the model of each one and writes
// them as the steps of a sequence with the axis "parameters".

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
)

const (
	maxParametricPoints = 500
	maxStudyVariables   = 6 // of a family: interpolating in it reads 2ⁿ steps
	maxStudyPoints      = 100_000
)

var studyName = regexp.MustCompile(`^[A-Za-z0-9_-]{1,60}$`)

// StudyParameter is a variable that the results depend on.
type StudyParameter struct {
	Name    string  `json:"name"`
	Label   string  `json:"label,omitempty"`
	Units   string  `json:"units,omitempty"`
	Default float64 `json:"default,omitempty"` // its value when nobody says it
	// the difference with a fixed value that does not count: the noise of a sensor
	Tolerance float64 `json:"tolerance,omitempty"`
}

// StudyFamily is the variables that change together: every crossing of the values of Grid, or some Points.
type StudyFamily struct {
	Name        string               `json:"name"`
	Label       string               `json:"label,omitempty"`
	Grid        map[string][]float64 `json:"grid,omitempty"`
	Points      []map[string]float64 `json:"points,omitempty"`
	Fixed       map[string]float64   `json:"fixed,omitempty"` // of the other variables (their default, when it is missing)
	Interpolate *bool                `json:"interpolate,omitempty"`
	Order       []string             `json:"order,omitempty"` // in which the actions are applied: for who reads the results
}

// Study is the variables of a parametric model and the families of their values.
type Study struct {
	Name       string           `json:"name,omitempty"` // of the sequence ("study" by default)
	Label      string           `json:"label,omitempty"`
	Play       string           `json:"play,omitempty"` // the variable that the animation bar goes along
	Parameters []StudyParameter `json:"parameters"`
	Families   []StudyFamily    `json:"families"`
}

// ParametricPoint is what a point gave: its step in the file, or why it is not there.
type ParametricPoint struct {
	Parameters map[string]float64 `json:"parameters"`
	Label      string             `json:"label,omitempty"`
	Step       *int               `json:"step,omitempty"` // from 0
	Problem    string             `json:"problem,omitempty"`
}

// ParametricExport is a parametric model with its files for the viewer.
type ParametricExport struct {
	GLB     string            `json:"glb"` // base64
	Results *ViewerResults    `json:"results"`
	Layout  ViewerLayout      `json:"layout"`
	Points  []ParametricPoint `json:"points"`
}

// ReadStudy reads and checks a study.
func ReadStudy(v any) (*Study, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, &ValidationError{[]FieldError{{"study", "is not an object"}}}
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	var s Study
	if err := d.Decode(&s); err != nil {
		return nil, &ValidationError{[]FieldError{{"study", fmt.Sprintf("must be {parameters: [{name, units, default}], families: [{name, grid: {...}}]}: %v", err)}}}
	}
	if s.Name == "" {
		s.Name = "study"
	}
	if err := s.check(); err != nil {
		return nil, err
	}
	return &s, nil
}

func (s *Study) parameter(name string) int {
	return slices.IndexFunc(s.Parameters, func(p StudyParameter) bool { return p.Name == name })
}

func finiteNumber(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }

func (s *Study) check() error {
	e := &errorList{}
	if !studyName.MatchString(s.Name) {
		e.add("study.name", "has 1 to 60 letters, digits, _ or -")
	}
	if len(s.Parameters) == 0 {
		e.add("study.parameters", "is required: [{name: \"p_int\", units: \"Pa\", default: 300}]")
	}
	for i, p := range s.Parameters {
		at := fmt.Sprintf("study.parameters[%d]", i)
		if !studyName.MatchString(p.Name) || s.parameter(p.Name) != i {
			e.add(at+".name", "has 1 to 60 letters, digits, _ or -, and is not repeated")
		}
		if !finiteNumber(p.Default) || !finiteNumber(p.Tolerance) || p.Tolerance < 0 {
			e.add(at, "its default or its tolerance is not valid")
		}
	}
	if s.Play != "" && s.parameter(s.Play) < 0 {
		e.add("study.play", "there is no parameter %q", s.Play)
	}
	if len(s.Families) == 0 {
		e.add("study.families", "is required: [{name: \"frontal\", grid: {p_int: [200, 300], w_front: [0, 100]}}]")
	}
	names := map[string]bool{}
	for i := range s.Families {
		f := &s.Families[i]
		at := fmt.Sprintf("study.families[%d]", i)
		if !studyName.MatchString(f.Name) || names[f.Name] {
			e.add(at+".name", "has 1 to 60 letters, digits, _ or -, and is not repeated")
		}
		names[f.Name] = true
		if (len(f.Grid) == 0) == (len(f.Points) == 0) {
			e.add(at, "has a grid or a list of points")
			continue
		}
		known := func(where, name string) bool {
			if s.parameter(name) < 0 {
				e.add(where, "there is no parameter %q", name)
				return false
			}
			return true
		}
		points := 1.0
		for _, name := range stringKeys(f.Grid) {
			values := f.Grid[name]
			where := at + ".grid." + name
			if !known(where, name) {
				continue
			}
			points *= float64(len(values))
			if len(values) == 0 {
				e.add(where, "has no values")
			}
			for k, v := range values {
				if !finiteNumber(v) || k > 0 && !(v > values[k-1]) {
					e.add(where, "its values go from the least to the greatest")
					break
				}
			}
		}
		if points > maxStudyPoints {
			e.add(at+".grid", "has more than %d points", maxStudyPoints)
		}
		for k, p := range f.Points {
			for _, name := range stringKeys(p) {
				if known(fmt.Sprintf("%s.points[%d].%s", at, k, name), name) && !finiteNumber(p[name]) {
					e.add(fmt.Sprintf("%s.points[%d].%s", at, k, name), "is not a number")
				}
			}
			if !slices.Equal(stringKeys(p), stringKeys(f.Points[0])) {
				e.add(fmt.Sprintf("%s.points[%d]", at, k), "gives the same variables as the first point")
			}
		}
		variables := s.variables(f)
		if len(variables) > maxStudyVariables {
			e.add(at, "has %d variables, more than %d", len(variables), maxStudyVariables)
		}
		in := func(name string) bool {
			return slices.ContainsFunc(variables, func(i int) bool { return s.Parameters[i].Name == name })
		}
		for _, name := range stringKeys(f.Fixed) {
			if known(at+".fixed."+name, name) && (in(name) || !finiteNumber(f.Fixed[name])) {
				e.add(at+".fixed."+name, "cannot be fixed: it changes in the family, or it is not a number")
			}
		}
		for _, name := range f.Order {
			if !in(name) {
				e.add(at+".order", "%q is not one of its variables", name)
			}
		}
	}
	return e.err()
}

// variables are those of a family, in the order of the parameters.
func (s *Study) variables(f *StudyFamily) []int {
	var out []int
	for i, p := range s.Parameters {
		_, in := f.Grid[p.Name]
		for _, point := range f.Points {
			_, has := point[p.Name]
			in = in || has
		}
		if in {
			out = append(out, i)
		}
	}
	return out
}

// point puts some values in the order of the parameters; the others, those of the family (nil: by default).
func (s *Study) point(f *StudyFamily, values map[string]float64) []float64 {
	out := make([]float64, len(s.Parameters))
	for i, p := range s.Parameters {
		out[i] = p.Default
		if v, ok := f.fixedValue(p.Name); ok {
			out[i] = v
		}
		if v, ok := values[p.Name]; ok {
			out[i] = v
		}
	}
	return out
}

func (f *StudyFamily) fixedValue(name string) (float64, bool) {
	if f == nil {
		return 0, false
	}
	v, ok := f.Fixed[name]
	return v, ok
}

// familyPoints are the points of a family, in the order of the parameters: those of its grid with the last variable
// changing fastest.
func (s *Study) familyPoints(f *StudyFamily) [][]float64 {
	if len(f.Points) > 0 {
		var out [][]float64
		for _, p := range f.Points {
			out = append(out, s.point(f, p))
		}
		return out
	}
	out := [][]float64{s.point(f, nil)}
	for _, i := range s.variables(f) {
		var next [][]float64
		for _, p := range out {
			for _, v := range f.Grid[s.Parameters[i].Name] {
				q := slices.Clone(p)
				q[i] = v
				next = append(next, q)
			}
		}
		out = next
	}
	return out
}

// pointKey is a point as text, but for the rounding: two points with the same key are the same.
func pointKey(p []float64) string {
	parts := make([]string, len(p))
	for i, v := range p {
		parts[i] = fmt.Sprintf("%.9g", v+0)
	}
	return strings.Join(parts, " ")
}

func (s *Study) pointText(p []float64) string {
	parts := make([]string, len(p))
	for i, v := range p {
		parts[i] = strings.TrimSpace(fmt.Sprintf("%s = %.6g %s", s.Parameters[i].Name, v, s.Parameters[i].Units))
	}
	return strings.Join(parts, ", ")
}

func (s *Study) values(p []float64) map[string]float64 {
	out := map[string]float64{}
	for i, v := range p {
		out[s.Parameters[i].Name] = v
	}
	return out
}

// Points are those of all the families, each once (a point of several families is calculated once), with the value of
// every parameter.
func (s *Study) Points() []map[string]float64 {
	seen := map[string]bool{}
	var out []map[string]float64
	for i := range s.Families {
		for _, p := range s.familyPoints(&s.Families[i]) {
			if key := pointKey(p); !seen[key] {
				seen[key] = true
				out = append(out, s.values(p))
			}
		}
	}
	return out
}

// Points reads a study and gives its points (Study.Points), each once.
func Points(study any) ([]map[string]float64, error) {
	s, err := ReadStudy(study)
	if err != nil {
		return nil, err
	}
	points := s.Points()
	if len(points) > maxParametricPoints {
		return nil, &ValidationError{[]FieldError{{"study.families", fmt.Sprintf("give %d points, and a parametric model takes at most %d", len(points), maxParametricPoints)}}}
	}
	return points, nil
}

type parametricInput struct {
	m     *Model
	label string
	point []float64
}

// notParametric tells why a model cannot be a point of a parametric model.
func (m *Model) notParametric() string {
	switch {
	case m.mem != nil && m.mem.dyn != nil:
		return "the membrane dynamics is not a point of a parametric model: each point is one equilibrium (the transients with variables come later)"
	case m.mem != nil:
		return ""
	case m.Analysis != "static":
		return fmt.Sprintf("an analysis %q is not a point of a parametric model: each point is one static equilibrium, linear or not", m.Analysis)
	case len(m.combos) > 0:
		return "goes without combinations: each point is one analysis"
	}
	return ""
}

// sameMembrane: the same fabric and cables
func (m *Model) sameMembrane(o *Model) bool {
	if len(m.Nodes) != len(o.Nodes) || len(m.mem.el) != len(o.mem.el) {
		return false
	}
	lo, hi := o.bounds()
	tol := 1e-9 * hi.sub(lo).norm()
	for i, a := range m.Nodes {
		if a.sub(o.Nodes[i]).norm() > tol {
			return false
		}
	}
	for k, el := range m.mem.el {
		if el.cable != o.mem.el[k].cable || el.n != o.mem.el[k].n {
			return false
		}
	}
	return true
}

// readParametricPoints reads [{parameters, model, label}]: each a point of a family, once.
func readParametricPoints(s *Study, v any) ([]parametricInput, error) {
	e := &errorList{}
	list, ok := asPlain(v).([]any)
	if !ok || len(list) == 0 || len(list) > maxParametricPoints {
		return nil, &ValidationError{[]FieldError{{"points", fmt.Sprintf("must be a list of 1 to %d points: [{parameters: {p_int: 300}, model}] (fem.Points gives them)", maxParametricPoints)}}}
	}
	inFamily := map[string]bool{}
	for i := range s.Families {
		for _, p := range s.familyPoints(&s.Families[i]) {
			inFamily[pointKey(p)] = true
		}
	}
	seen := map[string]int{}
	var in []parametricInput
	for i, c := range list {
		o := newObject(fmt.Sprintf("points[%d]", i), asPlain(c), e)
		if o.m == nil {
			return nil, e.err()
		}
		one := parametricInput{label: o.str("label")}
		ps := newObject(o.at("parameters"), asPlain(o.get("parameters")), e)
		given := map[string]float64{}
		for _, k := range stringKeys(ps.m) {
			if s.parameter(k) < 0 {
				ps.fail(k, "there is no such parameter in the study")
				continue
			}
			given[k], _ = ps.num(k)
		}
		one.point = s.point(nil, given)
		key := pointKey(one.point)
		if before, again := seen[key]; again {
			o.fail("parameters", "is that of points[%d] (%s)", before, s.pointText(one.point))
		} else if !inFamily[key] {
			o.fail("parameters", "%s is of no family of the study", s.pointText(one.point))
		}
		seen[key] = i
		m, err := Parse(o.get("model"))
		o.done()
		if bad, ok := err.(*ValidationError); ok {
			for _, f := range bad.Errors {
				e.add(o.at("model")+"."+f.Path, "%s", f.Message)
			}
		} else if err != nil {
			return nil, err
		}
		if err := e.err(); err != nil { // the first point with mistakes: the others often have the same
			return nil, err
		}
		if why := m.notParametric(); why != "" {
			o.fail("model", "%s", why)
		} else if i > 0 && (m.mem == nil) != (in[0].m.mem == nil) {
			o.fail("model", "must be of the kind of the first point: all membranes, or none")
		} else if i > 0 && (m.mem != nil && !m.sameMembrane(in[0].m) || m.mem == nil && !m.sameMesh(in[0].m)) {
			o.fail("model", "must have the nodes and elements of the first point: the variables are its loads, materials, sections or supports, not its shape")
		}
		one.m = m
		in = append(in, one)
		if err := e.err(); err != nil {
			return nil, err
		}
	}
	return in, nil
}

// ExportParametric analyses the model of each point, [{parameters, model, label}], and writes them for the viewer as the
// steps of a sequence with the axis "parameters". A point that does not converge is left out (Points says why), and the
// file has no step of its point; the others go on.
func ExportParametric(ctx context.Context, study, points any, opt Options, options any) (_ *ParametricExport, err error) {
	opt.Budget = opt.Budget.scoped()
	defer caught(&err, opt.Budget)
	s, err := ReadStudy(study)
	if err != nil {
		return nil, err
	}
	if given, ok := options.(map[string]any); ok {
		for _, k := range []string{"superposition", "animation", "time", "frequency", "reduction"} {
			if _, ok := given[k]; ok {
				return nil, &ValidationError{[]FieldError{{"options." + k, "is not used in a parametric model"}}}
			}
		}
	}
	p, err := readViewerOptions(options)
	if err != nil {
		return nil, err
	}
	in, err := readParametricPoints(s, points)
	if err != nil {
		return nil, err
	}
	membrane := in[0].m.mem != nil
	if !membrane {
		if err := in[0].m.drawAs(p); err != nil {
			return nil, err
		}
	} else if p.thickness || p.revolve > 0 {
		p.thickness, p.revolve = false, 0
	}

	out := &ParametricExport{}
	var systems []*system
	defer func() {
		for _, sys := range systems {
			sys.release()
		}
	}()
	var results []*Result
	var kept []parametricInput
	for i, c := range in {
		one := ParametricPoint{Parameters: s.values(c.point), Label: c.label}
		at := fmt.Sprintf("points[%d] (%s)", i, s.pointText(c.point))
		var sys *system
		var r *Result
		var err error
		if membrane {
			r, err = Solve(ctx, c.m, opt)
		} else {
			sys, r, err = run(ctx, c.m, opt)
		}
		var failed *SolveError
		switch {
		case ctx.Err() != nil:
			return nil, ctx.Err()
		case err != nil && errors.As(err, &failed):
			one.Problem = err.Error()
		case err != nil:
			return nil, fmt.Errorf("%s: %w", at, err)
		case r.Convergence != nil && r.Convergence.TimedOut:
			if sys != nil {
				sys.release()
			}
			return nil, &SolveError{fmt.Sprintf("the time ran out in %s: calculate fewer points in each call", at)}
		case r.Convergence != nil && !r.Convergence.Converged:
			one.Problem = fmt.Sprintf("did not converge: it reached %.3g of its loads", r.Convergence.Load)
		}
		if one.Problem != "" {
			if sys != nil {
				sys.release()
			}
			out.Points = append(out.Points, one)
			continue
		}
		if sys != nil {
			systems = append(systems, sys)
		}
		step := len(kept)
		one.Step = &step
		out.Points = append(out.Points, one)
		kept = append(kept, c)
		results = append(results, r)
	}
	if len(kept) == 0 {
		return nil, &SolveError{fmt.Sprintf("no point could be calculated: %s", out.Points[0].Problem)}
	}

	var x *viewerExporter
	if membrane {
		if x, err = membraneExporter(kept[0].m, p, results[len(results)-1], results); err != nil {
			return nil, err
		}
	} else {
		x = &viewerExporter{m: kept[0].m, p: p, parametric: true}
		for i, r := range results {
			x.s = systems[i]
			x.addState(r)
			for k, f := range x.s.frames {
				if f != nil && len(r.Elements.X[k]) != len(x.states[0].r.Elements.X[k]) {
					return nil, &ValidationError{[]FieldError{{"points.model.loads", "the point loads inside the bars must be at the same places in all the points"}}}
				}
			}
		}
		if err := x.checkSize(); err != nil {
			return nil, err
		}
		n := len(x.states)
		x.scales, x.coefs = ones(n), make([]float64, n)
		for i := range n {
			q := make([]float64, n)
			q[i] = 1
			x.combos = append(x.combos, q)
		}
		x.coefs[n-1] = 1
		x.build()
	}
	// each point is a whole result, shown alone: the size of the displacement and von Mises are its own
	x.shots, x.plain = true, len(kept) == 1
	res, err := x.write()
	if err != nil {
		return nil, err
	}
	sequence := ViewerSequence{Name: s.Name, Label: s.Label, Axis: "parameters", Entries: []int{1, len(kept)}, Families: s.Families, Play: s.Play}
	for _, c := range kept {
		sequence.Points = append(sequence.Points, s.values(c.point))
	}
	res.Metadata.Parameters, res.Metadata.Sequences = s.Parameters, []ViewerSequence{sequence}
	glb, err := x.glb()
	if err != nil {
		return nil, err
	}
	out.GLB, out.Results = base64.StdEncoding.EncodeToString(glb), res
	out.Layout = ViewerLayout{Meshes: len(x.meshes), Fields: len(res.Metadata.ResultFields), ModeScales: res.Metadata.ModeScales}
	return out, nil
}

// asPlain is a value of Go ([]map[string]any, map[string]float64…) as a script gives it ([]any, map[string]any).
func asPlain(v any) any {
	if out, err := plain(reflectValue(v), 0); err == nil {
		return out
	}
	return v
}
