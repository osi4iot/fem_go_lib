package fem

import (
	"math"
	"slices"
	"strconv"
)

// The report of a calculation (fem/FORMAT.md §7.9): the lowest and the highest of each result, in the whole model and in
// each of its groups, the reactions among them, and the histories of a transient analysis. It is small, whatever the size
// of the model: what a program reads to know whether the structure holds, without the results themselves. femgo job writes
// it as report.json.

// ReportFormat is the version of the report.
const ReportFormat = 1

// the most numbers that the histories of a report have
const maxReportSeries = 400_000

// Report is what a calculation gave, in short.
type Report struct {
	Format   int    `json:"format"`
	Problem  string `json:"problem"`
	Analysis string `json:"analysis"`
	// whether it reached all its loads (nonlinear analyses), and the part of them that it reached
	Converged *bool    `json:"converged,omitempty"`
	Load      *float64 `json:"load,omitempty"`
	// the lowest and the highest of each result: those of the summary (ux, vonMises, My, shell vonMises…) and the
	// reactions ("reaction fz"), the sum of those of the model or of the group
	Fields         map[string]ReportRange  `json:"fields"`
	Groups         map[string]*ReportGroup `json:"groups,omitempty"`
	Frequencies    []float64               `json:"frequencies,omitempty"`    // the natural frequencies of a modal analysis, Hz
	CriticalFactor *float64                `json:"criticalFactor,omitempty"` // the load factor of the buckling
	// the histories of a transient analysis (output.history): the kept steps, and each of them
	Time   []float64      `json:"time,omitempty"`
	Series []ReportSeries `json:"series,omitempty"`
	// a study: what each point gave; the fields and the groups above are then those of all of them
	Points []ReportPoint `json:"points,omitempty"`
	Notes  []string      `json:"notes,omitempty"` // what the report leaves out
}

// ReportGroup is a group, or a set, of the model.
type ReportGroup struct {
	Nodes    int                    `json:"nodes"`
	Elements int                    `json:"elements,omitempty"`
	Fields   map[string]ReportRange `json:"fields"`
}

// ReportRange is the lowest and the highest of a result.
type ReportRange struct {
	Min ReportValue `json:"min"`
	Max ReportValue `json:"max"`
}

// ReportValue is a value, and where and when it is.
type ReportValue struct {
	Value       float64  `json:"value"`
	Node        *int     `json:"node,omitempty"`
	Element     *int     `json:"element,omitempty"`
	X           *float64 `json:"x,omitempty"`           // along the bar
	Time        *float64 `json:"time,omitempty"`        // of a transient analysis
	Combination string   `json:"combination,omitempty"` // of loads
	Point       *int     `json:"point,omitempty"`       // of a study
}

// ReportSeries is a result at some nodes or elements over the time of the report: [step][node or element].
type ReportSeries struct {
	Group    string      `json:"group,omitempty"`
	Field    string      `json:"field"`
	Nodes    []int       `json:"nodes,omitempty"`
	Elements []int       `json:"elements,omitempty"`
	Values   [][]float64 `json:"values"`
}

// ReportPoint is a point of a study.
type ReportPoint struct {
	Parameters map[string]float64      `json:"parameters"`
	Label      string                  `json:"label,omitempty"`
	Problem    string                  `json:"problem,omitempty"` // why it has no results
	Fields     map[string]ReportRange  `json:"fields,omitempty"`
	Groups     map[string]*ReportGroup `json:"groups,omitempty"`
}

func addReport(to map[string]ReportRange, name string, lo, hi ReportValue) {
	if math.IsNaN(lo.Value+hi.Value) || math.IsInf(lo.Value, 0) || math.IsInf(hi.Value, 0) {
		return
	}
	r, ok := to[name]
	if !ok {
		r = ReportRange{lo, hi}
	}
	if lo.Value < r.Min.Value {
		r.Min = lo
	}
	if hi.Value > r.Max.Value {
		r.Max = hi
	}
	to[name] = r
}

// reportPart is the whole model (all) or a group of it.
type reportPart struct {
	all      bool
	nodes    []int
	elements []int
	corners  [][2]int // the shells and the bars on the nodes of a group without elements: the element and its corner
	centre   vec3
	to       map[string]ReportRange
}

// reportState is what an instant, or the envelope of the combinations, has.
type reportState struct {
	nodes     map[string][]float64
	reactions []map[string]map[string]float64 // {component: {node: value}}
	elements  *ElementResults
	gauss     map[string][][]float64
	shells    *ShellResults
	membranes *MembraneResults
	time      *float64
}

// Report is the report of a result of the model (Solve, or the Result of ExportViewer).
func (m *Model) Report(r *Result) *Report {
	out := &Report{Format: ReportFormat, Problem: r.Problem, Analysis: r.Analysis, Fields: map[string]ReportRange{}}
	if r.Convergence != nil {
		out.Converged, out.Load = &r.Convergence.Converged, &r.Convergence.Load
	}
	if r.Summary != nil {
		out.CriticalFactor = r.Summary.CriticalFactor
	}
	for _, mode := range r.Modes {
		out.Frequencies = append(out.Frequencies, mode.F)
	}

	parts := []*reportPart{{all: true, to: out.Fields}}
	groups := m.reportGroups()
	if len(groups) > 0 {
		out.Groups = map[string]*ReportGroup{}
	}
	for _, name := range keysOf(groups) {
		p := groups[name]
		out.Groups[name] = &ReportGroup{Nodes: len(p.nodes), Elements: len(p.elements), Fields: p.to}
		parts = append(parts, p)
	}
	for _, st := range m.reportStates(r) {
		for _, p := range parts {
			m.reportState(p, &st)
		}
	}
	if r.Summary != nil {
		for name, x := range r.Summary.Range { // the forces of the frames between their stations too
			value := func(p Peak) ReportValue {
				return ReportValue{Value: p.Value, Node: p.Node, Element: p.Element, X: p.X}
			}
			addReport(out.Fields, name, value(x.Min), value(x.Max))
		}
		if len(r.Snapshots) == 0 && len(r.Combinations) == 0 {
			for name, v := range r.Summary.Reactions {
				addReport(out.Fields, "reaction "+name, ReportValue{Value: v}, ReportValue{Value: v})
			}
		}
	}
	if r.Envelope != nil {
		m.reportEnvelope(r, parts)
	}
	m.reportHistories(r, out)
	return out
}

// reportGroups are the groups and the sets of the model.
func (m *Model) reportGroups() map[string]*reportPart {
	s := m.sel
	if s == nil {
		return nil
	}
	out := map[string]*reportPart{}
	part := func(name string) *reportPart {
		if out[name] == nil {
			out[name] = &reportPart{to: map[string]ReportRange{}}
		}
		return out[name]
	}
	e := &errorList{} // what cannot be read was told when the model was, if it is used
	for _, name := range stringKeys(s.groups) {
		p := part(name)
		p.nodes = s.ofGroup(name, name, e, true)
		if s.group(name)["elements"] != nil {
			p.elements = s.ofGroup(name, name, e, false)
		}
	}
	for _, name := range stringKeys(s.sets) {
		if s.groups[name] == nil {
			p := part(name)
			p.nodes = s.resolve(name, s.sets[name], e, true)
		}
	}
	for _, name := range stringKeys(s.elemSets) {
		if s.groups[name] != nil {
			continue
		}
		p := part(name)
		p.elements = s.resolve(name, s.elemSets[name], e, false)
		if len(p.nodes) == 0 {
			for _, k := range p.elements {
				p.nodes = append(p.nodes, m.elems[k].nodes...)
			}
		}
	}
	on := map[int][]*reportPart{}
	for name, p := range out {
		p.nodes, p.elements = unique(p.nodes), unique(p.elements)
		if len(p.nodes) == 0 {
			delete(out, name)
			continue
		}
		for _, n := range p.nodes {
			p.centre = p.centre.add(m.pos(n).scale(1 / float64(len(p.nodes))))
			if len(p.elements) == 0 {
				on[n] = append(on[n], p)
			}
		}
	}
	if len(on) > 0 {
		for k, el := range m.elems {
			if el.typ.kind == kindSolid {
				continue
			}
			for i, n := range el.nodes {
				for _, p := range on[n] {
					p.corners = append(p.corners, [2]int{k, i})
				}
			}
		}
	}
	return out
}

// reportStates are the instants that a result has whole: its own, and its snapshots.
func (m *Model) reportStates(r *Result) []reportState {
	reactions := func(r map[string]map[string]float64) map[string]map[string]float64 {
		if m.mem == nil {
			return r
		}
		by := map[string]map[string]float64{} // the membranes give them by node
		for node, comps := range r {
			for c, v := range comps {
				if by[c] == nil {
					by[c] = map[string]float64{}
				}
				by[c][node] = v
			}
		}
		return by
	}
	state := func(r *Result, t *float64) reportState {
		return reportState{nodes: r.Nodes, reactions: []map[string]map[string]float64{reactions(r.Reactions), r.SpringReactions},
			elements: r.Elements, gauss: r.Gauss, shells: r.Shells, membranes: r.Membranes, time: t}
	}
	var out []reportState
	if r.Envelope == nil { // (that of the combinations has them all)
		out = append(out, state(r, nil))
	}
	for i := range r.Snapshots {
		x := &r.Snapshots[i]
		out = append(out, reportState{nodes: x.Nodes, reactions: []map[string]map[string]float64{x.Reactions}, elements: x.Elements,
			gauss: x.Gauss, shells: x.Shells, time: &x.Time})
	}
	for i, x := range r.frames {
		if i < len(r.frameTimes) {
			out = append(out, state(x, &r.frameTimes[i]))
		}
	}
	return out
}

// beats tells whether a value is the lowest or the highest so far: most are not, and cost nothing more.
func (p *reportPart) beats(name string, v float64) bool {
	r, ok := p.to[name]
	return !ok || v < r.Min.Value || v > r.Max.Value
}

func (p *reportPart) add(name string, v float64, at ReportValue) {
	at.Value = v
	addReport(p.to, name, at, at)
}

// table takes the values of the elements of the part; along tells where each one is in the bar.
func (p *reportPart) table(name string, v [][]float64, along [][]float64, at ReportValue) {
	row := func(k int) {
		for j, x := range v[k] {
			if !p.beats(name, x) {
				continue
			}
			elem, value := k, at
			value.Element = &elem
			if k < len(along) && j < len(along[k]) {
				value.X = &along[k][j]
			}
			p.add(name, x, value)
		}
	}
	if p.all {
		for k := range v {
			row(k)
		}
		return
	}
	for _, k := range p.elements {
		if k < len(v) {
			row(k)
		}
	}
}

func (p *reportPart) list(name string, v []*float64, at ReportValue) {
	one := func(k int) {
		if v[k] != nil && p.beats(name, *v[k]) {
			elem, value := k, at
			value.Element = &elem
			p.add(name, *v[k], value)
		}
	}
	if p.all {
		for k := range v {
			one(k)
		}
		return
	}
	for _, k := range p.elements {
		if k < len(v) {
			one(k)
		}
	}
}

// reportState adds to a part what it has in a state.
func (m *Model) reportState(p *reportPart, st *reportState) {
	at := ReportValue{Time: st.time}
	for name, v := range st.nodes {
		if p.all {
			for i, x := range v {
				if p.beats(name, x) {
					node, value := i, at
					value.Node = &node
					p.add(name, x, value)
				}
			}
			continue
		}
		for _, i := range p.nodes {
			if i < len(v) && p.beats(name, v[i]) {
				node, value := i, at
				value.Node = &node
				p.add(name, v[i], value)
			}
		}
	}
	m.reportReactions(p, st)
	if e := st.elements; e != nil {
		for name, v := range barForces(e) {
			p.table(name, v, e.X, at)
			for _, c := range p.corners { // at the end of the bar that is on the node
				k, end := c[0], c[1]
				if k >= len(v) || len(v[k]) == 0 || end > 1 || m.elems[k].typ.sheet() {
					continue
				}
				j := end * (len(v[k]) - 1)
				value := at
				value.Element = &k
				if k < len(e.X) && j < len(e.X[k]) {
					value.X = &e.X[k][j]
				}
				p.add(name, v[k][j], value)
			}
		}
		p.list("q", e.Q, at)
		p.list("I", e.I, at)
	}
	for name, v := range st.gauss {
		if st.nodes[name] == nil {
			p.table(name, v, nil, at)
		}
	}
	if sh := st.shells; sh != nil {
		for c, v := range [6][][]float64{sh.Nx, sh.Ny, sh.Nxy, sh.Mx, sh.My, sh.Mxy} {
			p.table("shell "+shellNames[c], v, nil, at)
		}
		for _, f := range []*ShellStress{sh.Top, sh.Mid, sh.Bottom} {
			if f == nil {
				continue
			}
			v := f.VonMises
			if v == nil { // an instant of the explicit method has only these
				v = f.Smoothed
			}
			p.table("shell vonMises", v, nil, at)
			for _, c := range p.corners {
				if k, i := c[0], c[1]; k < len(f.Smoothed) && i < len(f.Smoothed[k]) {
					value := at
					value.Node, value.Element = &m.elems[k].nodes[i], &k
					p.add("shell vonMises", f.Smoothed[k][i], value)
				}
			}
		}
	}
	if x := st.membranes; x != nil {
		p.list("N1", x.N1, at)
		p.list("N2", x.N2, at)
		p.list("strain", x.Strain, at)
	}
}

func barForces(e *ElementResults) map[string][][]float64 {
	return map[string][][]float64{"N": e.N, "Vy": e.Vy, "Vz": e.Vz, "T": e.T, "My": e.My, "Mz": e.Mz}
}

// reportReactions adds the resultant of the reactions of a part: of a group, with the moments at the centre of its nodes.
func (m *Model) reportReactions(p *reportPart, st *reportState) {
	if p.all && st.time == nil {
		return // (the summary has them)
	}
	sum := map[string]float64{}
	for _, by := range st.reactions {
		for name, v := range by {
			if p.all {
				for _, x := range v {
					sum[name] += x
				}
				continue
			}
			for _, n := range p.nodes {
				x, ok := v[strconv.Itoa(n)]
				if !ok {
					continue
				}
				sum[name] += x
				if c := slices.Index(forceKeys[:3], name); c >= 0 && m.structural() && len(p.nodes) > 1 {
					var f vec3
					f[c] = x
					moment := m.pos(n).sub(p.centre).cross(f)
					for d, mname := range forceKeys[3:] {
						if moment[d] != 0 {
							sum[mname] += moment[d]
						}
					}
				}
			}
		}
	}
	for name, x := range sum {
		if p.all && slices.Contains(forceKeys[3:], name) {
			continue // the moments at different nodes are not added
		}
		p.add("reaction "+name, x, ReportValue{Time: st.time})
	}
}

// reportEnvelope adds the lowest and the highest of the load combinations.
func (m *Model) reportEnvelope(r *Result, parts []*reportPart) {
	combination := func(i int) ReportValue {
		if i < 0 || i >= len(r.Combinations) {
			return ReportValue{}
		}
		return ReportValue{Combination: r.Combinations[i].Name}
	}
	env := r.Envelope
	for _, p := range parts {
		node := func(name string, l *EnvelopeList, i int) {
			lo, hi := combination(l.MinBy[i]), combination(l.MaxBy[i])
			lo.Value, lo.Node, hi.Value, hi.Node = l.Min[i], &i, l.Max[i], &i
			addReport(p.to, name, lo, hi)
		}
		for name, l := range env.Nodes {
			if p.all {
				for i := range l.Min {
					node(name, l, i)
				}
			} else {
				for _, i := range p.nodes {
					if i < len(l.Min) {
						node(name, l, i)
					}
				}
			}
		}
		value := func(name string, t *EnvelopeTable, k, j int) {
			lo, hi := combination(t.MinBy[k][j]), combination(t.MaxBy[k][j])
			lo.Value, lo.Element, hi.Value, hi.Element = t.Min[k][j], &k, t.Max[k][j], &k
			addReport(p.to, name, lo, hi)
		}
		table := func(name string, t *EnvelopeTable) {
			if p.all {
				for k := range t.Min {
					for j := range t.Min[k] {
						value(name, t, k, j)
					}
				}
				return
			}
			for _, k := range p.elements {
				if k < len(t.Min) {
					for j := range t.Min[k] {
						value(name, t, k, j)
					}
				}
			}
		}
		for name, t := range env.Elements {
			if slices.Contains([]string{"ux", "uy", "uz"}, name) {
				continue // in the axes of each bar
			}
			table(name, t)
			for _, c := range p.corners {
				if k, end := c[0], c[1]; k < len(t.Min) && len(t.Min[k]) > 0 && end <= 1 && !m.elems[k].typ.sheet() {
					value(name, t, k, end*(len(t.Min[k])-1))
				}
			}
		}
		for name, t := range env.Shells {
			table(reportField(name, true), t)
		}
		for name, t := range env.Gauss {
			if env.Nodes[name] == nil {
				table(name, t)
			}
		}
		if p.all {
			for i, c := range r.Combinations {
				for name, v := range c.Reactions {
					x := combination(i)
					x.Value = v
					addReport(p.to, "reaction "+name, x, x)
				}
			}
			continue
		}
		// of a group of one node: the lowest and the highest of several are not of the same combination
		if len(p.nodes) == 1 {
			for name, by := range env.Reactions {
				if v := by[strconv.Itoa(p.nodes[0])]; v != nil {
					lo, hi := combination(v.MinBy), combination(v.MaxBy)
					lo.Value, hi.Value = v.Min, v.Max
					addReport(p.to, "reaction "+name, lo, hi)
				}
			}
		}
	}
}

// reportField is the name in a report of a result of the histories and of the envelope.
func reportField(name string, shell bool) string {
	switch {
	case name == "vonMisesTop" || name == "vonMisesBottom":
		return "shell vonMises"
	case shell:
		return "shell " + name
	}
	return name
}

// reportHistories adds the histories, and their lowest and highest, which are those of all the steps.
func (m *Model) reportHistories(r *Result, out *Report) {
	total := 0
	for _, x := range r.History {
		shell := len(x.Elements) > 0 && m.elems[x.Elements[0]].typ.kind == kindShell
		name := reportField(x.Field, shell)
		for j := range x.Max {
			lo, hi := ReportValue{Value: x.Min[j]}, ReportValue{Value: x.Max[j]}
			if j < len(x.TMin) && j < len(x.TMax) {
				lo.Time, hi.Time = &x.TMin[j], &x.TMax[j]
			}
			if x.Nodes != nil {
				lo.Node, hi.Node = &x.Nodes[j], &x.Nodes[j]
			} else {
				lo.Element, hi.Element = &x.Elements[j], &x.Elements[j]
			}
			addReport(out.Fields, name, lo, hi)
			if g := out.Groups[x.Group]; g != nil {
				addReport(g.Fields, name, lo, hi)
			}
		}
		if len(x.Values) == 0 || len(r.Time) != len(x.Values) {
			continue
		}
		total += len(x.Values) * len(x.Values[0])
		out.Series = append(out.Series, ReportSeries{Group: x.Group, Field: x.Field, Nodes: x.Nodes, Elements: x.Elements, Values: x.Values})
	}
	if total > maxReportSeries {
		out.Series = nil
		out.Notes = append(out.Notes, "the histories have "+strconv.Itoa(total)+" values and the report takes "+strconv.Itoa(maxReportSeries)+
			": keep fewer steps (output.every), or fewer nodes and elements (output.history)")
	}
	if len(out.Series) > 0 {
		out.Time = r.Time
	}
}

// Report is the report of the points of a parametric model done so far.
func (r *StudyRun) Report() *Report {
	out := &Report{Format: ReportFormat, Fields: map[string]ReportRange{}}
	merge := func(to, from map[string]ReportRange, i int) {
		for name, x := range from {
			x.Min.Point, x.Max.Point = &i, &i
			addReport(to, name, x.Min, x.Max)
		}
	}
	for i, one := range r.states {
		m := r.models[i]
		out.Problem, out.Analysis = m.Problem, m.Analysis
		point := ReportPoint{Label: r.labels[i]}
		if r.reduced {
			point.Parameters = r.rom.Cases[i].Parameters
		} else {
			point.Parameters = r.study.values(r.points[i])
		}
		switch {
		case one == nil:
			point.Problem = "it has not been calculated"
		case one.problem != "":
			point.Problem = one.problem
		default:
			x := m.Report(one.st.r)
			point.Fields, point.Groups = x.Fields, x.Groups
			merge(out.Fields, x.Fields, i)
			for name, g := range x.Groups {
				if out.Groups == nil {
					out.Groups = map[string]*ReportGroup{}
				}
				if out.Groups[name] == nil {
					out.Groups[name] = &ReportGroup{Nodes: g.Nodes, Elements: g.Elements, Fields: map[string]ReportRange{}}
				}
				merge(out.Groups[name].Fields, g.Fields, i)
			}
		}
		out.Points = append(out.Points, point)
	}
	return out
}
