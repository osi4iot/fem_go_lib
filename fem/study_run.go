package fem

// A study calculated point by point: the models of a parametric model (ExportParametric) or the cases of a reduced
// model (ExportReduced), one call each, so that a long calculation can stop and go on. Each model solved gives a
// checkpoint, the state that the export needs of it, which Restore puts back without solving it again: a calculation
// that stopped (a replica of OSI4IOT's fem_runner that went down) solves only the models left. A parametric model can
// also be exported with the points done so far.
//
//	run, err := fem.NewParametricRun(study, points, options)
//	for i := range run.Len() {
//		checkpoint, err := run.Solve(ctx, i, opt) // or run.Restore(i, checkpoint)
//	}
//	export, err := run.Parametric()

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/gob"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// the version of the checkpoints: one of another version is not restored (its model is solved again)
const studyCheckpointVersion = 1

// StudyRun is a parametric or reduced model being calculated, one model at a time. It is not safe for concurrent use.
type StudyRun struct {
	reduced  bool
	membrane bool
	study    *Study
	p        *viewerOptions
	red      *reductionOptions
	rom      *ReducedModel
	net      *reducedNet
	models   []*Model
	labels   []string
	points   [][]float64 // parametric: the point of each model
	keys     []string    // what a checkpoint must be of
	states   []*studyState
	// the bars of the model solved last, which the exports draw: those of a single state are exact only when they are
	// of its own analysis (exactForces)
	frames   map[int]*frameBar
	framesOf int
}

// studyState is what a model gave.
type studyState struct {
	problem string // parametric: why the point is left out
	st      viewerState
}

// studyCheckpoint is a model solved, as it is kept.
type studyCheckpoint struct {
	Version        int
	Key            string
	Problem        string
	Result         *Result
	U, Temp        []float64
	SlopeY, SlopeZ map[int][]float64
}

// NewParametricRun reads a parametric model as ExportParametric does, without solving it.
func NewParametricRun(study, points any, options any) (*StudyRun, error) {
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
	r := &StudyRun{study: s, p: p, membrane: in[0].m.mem != nil, framesOf: -1}
	if !r.membrane {
		if err := in[0].m.drawAs(p); err != nil {
			return nil, err
		}
	} else if p.thickness || p.revolve > 0 {
		p.thickness, p.revolve = false, 0
	}
	for i, c := range in {
		r.models, r.labels, r.points = append(r.models, c.m), append(r.labels, c.label), append(r.points, c.point)
		r.keys = append(r.keys, r.key(i, "parametric", pointKey(c.point)))
	}
	r.states = make([]*studyState, len(in))
	return r, nil
}

// NewReducedRun reads the cases of a reduced model as ExportReduced does, without solving them.
func NewReducedRun(cases any, options any) (*StudyRun, error) {
	p, red, err := readReduction(options)
	if err != nil {
		return nil, err
	}
	in, names, err := readReducedCases(cases)
	if err != nil {
		return nil, err
	}
	rom := &ReducedModel{Parameters: names}
	for i, c := range in {
		label := c.label
		if label == "" {
			var parts []string
			for _, k := range names {
				parts = append(parts, fmt.Sprintf("%s = %.4g", k, c.param[k]))
			}
			label = strings.Join(parts, ", ")
		}
		rom.Cases = append(rom.Cases, ReducedCase{Name: fmt.Sprintf("case_%d", i+1), Label: label, Parameters: c.param})
	}
	if red.show != "" && !slices.ContainsFunc(rom.Cases, func(c ReducedCase) bool { return c.Name == red.show }) {
		return nil, &ValidationError{[]FieldError{{"options.reduction.show", fmt.Sprintf("there is no case %q: they are case_1 to case_%d", red.show, len(in))}}}
	}
	// the interpolation, before the analyses: it tells whether the cases are enough
	net, err := newReducedNet(rom)
	if err != nil {
		return nil, err
	}
	if err := in[0].m.drawAs(p); err != nil {
		return nil, err
	}
	r := &StudyRun{reduced: true, p: p, red: red, rom: rom, net: net, framesOf: -1}
	for i, c := range in {
		r.models, r.labels = append(r.models, c.m), append(r.labels, rom.Cases[i].Label)
		var values []float64
		for _, k := range names {
			values = append(values, c.param[k])
		}
		r.keys = append(r.keys, r.key(i, "reduced", pointKey(values)))
	}
	sameCuts(r.models)
	r.states = make([]*studyState, len(in))
	return r, nil
}

// key is what a checkpoint of the model i must say: its place, its point and the model itself (as it was given), so that
// one of another study is not taken.
func (r *StudyRun) key(i int, kind, point string) string {
	h := sha256.New()
	fmt.Fprintf(h, "%d|%s|%d|%s|", studyCheckpointVersion, kind, i, point)
	if print, ok := r.models[i].fingerprint(); ok { // the model as it was given
		h.Write(print[:])
	} else if data, err := gobBytes(r.models[i].Nodes); err == nil {
		h.Write(data)
	}
	return hex.EncodeToString(h.Sum(nil)[:16])
}

// Len is the number of models.
func (r *StudyRun) Len() int { return len(r.models) }

// Has tells whether the model i is solved (or restored).
func (r *StudyRun) Has(i int) bool { return i >= 0 && i < len(r.states) && r.states[i] != nil }

// Done is the number of models solved or restored.
func (r *StudyRun) Done() int {
	n := 0
	for _, s := range r.states {
		if s != nil {
			n++
		}
	}
	return n
}

// Converged is the number of models solved or restored that converged: the steps of a parametric model.
func (r *StudyRun) Converged() int {
	n := 0
	for _, s := range r.states {
		if s != nil && s.problem == "" {
			n++
		}
	}
	return n
}

// Problem is why the point i of a parametric model is left out: "" when it converged or is not done yet.
func (r *StudyRun) Problem(i int) string {
	if !r.Has(i) {
		return ""
	}
	return r.states[i].problem
}

// Label is how the model i is told in the messages: its label, or its point.
func (r *StudyRun) Label(i int) string {
	if r.labels[i] != "" {
		return r.labels[i]
	}
	if r.reduced {
		return r.rom.Cases[i].Label
	}
	return r.study.pointText(r.points[i])
}

// Solve analyses the model i and returns its checkpoint. A point of a parametric model that does not converge is left
// out (Parametric tells why), and its checkpoint says so; a case of a reduced model must converge.
func (r *StudyRun) Solve(ctx context.Context, i int, opt Options) (checkpoint []byte, err error) {
	if i < 0 || i >= len(r.models) {
		return nil, fmt.Errorf("there is no model %d: there are %d", i, len(r.models))
	}
	opt.Budget = opt.Budget.scoped()
	defer caught(&err, opt.Budget)
	m := r.models[i]
	var at string
	if r.reduced {
		at = fmt.Sprintf("cases[%d] (%s)", i, r.rom.Cases[i].Label)
	} else {
		at = fmt.Sprintf("points[%d] (%s)", i, r.study.pointText(r.points[i]))
	}
	one := &studyState{}
	if r.membrane {
		res, err := Solve(ctx, m, opt)
		var failed *SolveError
		switch {
		case ctx.Err() != nil:
			return nil, ctx.Err()
		case err != nil && errors.As(err, &failed):
			one.problem = err.Error()
		case err != nil:
			return nil, fmt.Errorf("%s: %w", at, err)
		case res.Convergence != nil && res.Convergence.TimedOut:
			return nil, &SolveError{fmt.Sprintf("the time ran out in %s: calculate fewer points in each call", at)}
		case res.Convergence != nil && !res.Convergence.Converged:
			one.problem = fmt.Sprintf("did not converge: it reached %.3g of its loads", res.Convergence.Load)
		}
		if one.problem == "" {
			one.st = viewerState{r: res}
		}
		return r.keep(i, one)
	}
	sys, res, err := run(ctx, m, opt)
	if sys != nil {
		defer sys.release()
	}
	var failed *SolveError
	switch {
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case r.reduced && err != nil:
		return nil, fmt.Errorf("%s: %w", at, err)
	case r.reduced && res.Convergence != nil && !res.Convergence.Converged:
		return nil, &SolveError{fmt.Sprintf("%s did not converge: it reached %.3g of its loads", at, res.Convergence.Load)}
	case err != nil && errors.As(err, &failed):
		one.problem = err.Error()
	case err != nil:
		return nil, fmt.Errorf("%s: %w", at, err)
	case res.Convergence != nil && res.Convergence.TimedOut:
		return nil, &SolveError{fmt.Sprintf("the time ran out in %s: calculate fewer points in each call", at)}
	case res.Convergence != nil && !res.Convergence.Converged:
		one.problem = fmt.Sprintf("did not converge: it reached %.3g of its loads", res.Convergence.Load)
	}
	if one.problem == "" {
		x := &viewerExporter{m: r.models[0], s: sys, p: r.p}
		x.addState(res)
		one.st = x.states[0]
		if sys.per != 1 && one.st.temp != nil {
			one.st.temp = slices.Clone(one.st.temp) // (the system's own)
		}
		r.frames, r.framesOf = sys.frames, i
	}
	return r.keep(i, one)
}

// keep stores what the model i gave and writes its checkpoint.
func (r *StudyRun) keep(i int, one *studyState) ([]byte, error) {
	r.states[i] = one
	c := studyCheckpoint{Version: studyCheckpointVersion, Key: r.keys[i], Problem: one.problem, Result: one.st.r,
		U: one.st.u, Temp: one.st.temp, SlopeY: one.st.slopeY, SlopeZ: one.st.slopeZ}
	return gobBytes(c)
}

// Restore puts back the model i from its checkpoint, without solving it. A checkpoint of another model, of another
// study or of another version of this library is refused: that model is solved again.
func (r *StudyRun) Restore(i int, checkpoint []byte) error {
	if i < 0 || i >= len(r.models) {
		return fmt.Errorf("there is no model %d: there are %d", i, len(r.models))
	}
	var c studyCheckpoint
	if err := gob.NewDecoder(bytes.NewReader(checkpoint)).Decode(&c); err != nil {
		return fmt.Errorf("the checkpoint of the model %d cannot be read: %w", i, err)
	}
	switch {
	case c.Version != studyCheckpointVersion:
		return fmt.Errorf("the checkpoint of the model %d is of another version (%d, not %d)", i, c.Version, studyCheckpointVersion)
	case c.Key != r.keys[i]:
		return fmt.Errorf("the checkpoint is not of the model %d of this study", i)
	case c.Problem == "" && c.Result == nil:
		return fmt.Errorf("the checkpoint of the model %d has no result", i)
	case r.reduced && c.Problem != "":
		return fmt.Errorf("the checkpoint of the case %d says it failed: %s", i, c.Problem)
	}
	one := &studyState{problem: c.Problem}
	if c.Problem == "" {
		one.st = viewerState{r: c.Result, u: c.U, temp: c.Temp, slopeY: c.SlopeY, slopeZ: c.SlopeZ}
		if one.st.slopeY == nil {
			one.st.slopeY = map[int][]float64{}
		}
		if one.st.slopeZ == nil {
			one.st.slopeZ = map[int][]float64{}
		}
	}
	r.states[i] = one
	return nil
}

// structure is the system that an export draws: the bars of the model solved last, or of a new one.
func (r *StudyRun) structure(m *Model) *system {
	s := newSystem(m)
	if r.frames != nil {
		s.frames = r.frames
	}
	return s
}

// Parametric exports the points done so far, as ExportParametric: Points has them all, those not done yet without
// a step and without a problem. At least one must have converged.
func (r *StudyRun) Parametric() (_ *ParametricExport, err error) {
	if r.reduced {
		return nil, errors.New("this is a reduced model: Reduced exports it")
	}
	defer caught(&err, nil)
	s := r.study
	out := &ParametricExport{}
	var results []*Result
	var kept []int
	for i, one := range r.states {
		point := ParametricPoint{Parameters: s.values(r.points[i]), Label: r.labels[i]}
		if one != nil && one.problem == "" {
			step := len(kept)
			point.Step = &step
			kept = append(kept, i)
			results = append(results, one.st.r)
		} else if one != nil {
			point.Problem = one.problem
		}
		out.Points = append(out.Points, point)
	}
	if len(kept) == 0 {
		for _, one := range r.states {
			if one != nil {
				return nil, &SolveError{fmt.Sprintf("no point could be calculated: %s", one.problem)}
			}
		}
		return nil, &SolveError{"no point has been calculated yet"}
	}

	first := r.models[kept[0]]
	var x *viewerExporter
	if r.membrane {
		if x, err = membraneExporter(first, r.p, results[len(results)-1], results); err != nil {
			return nil, err
		}
	} else {
		x = &viewerExporter{m: first, s: r.structure(first), p: r.p, parametric: true}
		for _, i := range kept {
			x.states = append(x.states, r.states[i].st)
			x.pointModels = append(x.pointModels, r.models[i])
		}
		if err := r.sameStations(x, "points.model.loads"); err != nil {
			return nil, err
		}
		if err := x.checkSize(); err != nil {
			return nil, err
		}
		x.inexact = len(kept) == 1 && r.framesOf != kept[0]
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
	for _, i := range kept {
		sequence.Points = append(sequence.Points, s.values(r.points[i]))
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

// sameStations checks that the bars have their results at the same places in all the states.
func (r *StudyRun) sameStations(x *viewerExporter, field string) error {
	for _, st := range x.states[1:] {
		for k, f := range x.s.frames {
			if f != nil && len(st.r.Elements.X[k]) != len(x.states[0].r.Elements.X[k]) {
				return &ValidationError{[]FieldError{{field, "the point loads inside the bars must be at the same places in all the " + map[bool]string{true: "cases", false: "points"}[r.reduced]}}}
			}
		}
	}
	return nil
}

// Reduced exports the reduced model, as ExportReduced: all its cases must be done.
func (r *StudyRun) Reduced(ctx context.Context) (_ *ReducedExport, err error) {
	if !r.reduced {
		return nil, errors.New("this is a parametric model: Parametric exports it")
	}
	defer caught(&err, nil)
	if n := r.Done(); n < len(r.states) {
		return nil, fmt.Errorf("%d of the %d cases are not solved yet", len(r.states)-n, len(r.states))
	}
	m := r.models[0]
	x := &viewerExporter{m: m, s: r.structure(m), p: r.p, reduced: true, content: &superposed{}}
	for _, one := range r.states {
		x.states = append(x.states, one.st)
	}
	if err := r.sameStations(x, "cases.model.loads"); err != nil {
		return nil, err
	}
	if err := x.checkSize(); err != nil {
		return nil, err
	}
	n := len(x.states)
	x.scales = ones(n)
	for i := range n {
		q := make([]float64, n)
		q[i] = 1
		x.combos = append(x.combos, q)
	}
	x.coefs = x.combos[n-1]
	x.build()
	rom := *r.rom
	rom.Cases = append([]ReducedCase(nil), r.rom.Cases...)
	if err := x.reduce(ctx, &rom, r.red, r.net); err != nil {
		return nil, err
	}
	res, err := x.write()
	if err != nil {
		return nil, err
	}
	glb, err := x.glb()
	if err != nil {
		return nil, err
	}
	return &ReducedExport{GLB: base64.StdEncoding.EncodeToString(glb), Results: res, ROM: &rom,
		Layout: ViewerLayout{Meshes: len(x.meshes), Fields: len(res.Metadata.ResultFields), ModeScales: res.Metadata.ModeScales}}, nil
}

func gobBytes(v any) ([]byte, error) {
	var b bytes.Buffer
	if err := gob.NewEncoder(&b).Encode(v); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}
