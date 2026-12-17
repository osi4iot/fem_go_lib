package results

// <project>.states.json: what the analyses of a project of GiD are (docs/formato_resultados_fem.md of OSI4IOT, 14.8).
//
// The files of GiD only have the name of each analysis and the number of each step. This third file, chosen with them,
// says which values of some variables each one was calculated with (a nonlinear study: the steps of a sequence with the
// axis "parameters", and the families of the variables that change together), and the names and kinds of the load
// states of a linear problem, with the histories that move them along a variable (a moving load) and some combinations.
// The analyses that it does not name follow the rules of ProcessGiDFiles.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// GidStatesSuffix ends the name of the file that says what the analyses of a project of GiD are.
const GidStatesSuffix = ".states.json"

type gidStatesFile struct {
	// of the sequence that the points make (the name of the project, by default)
	Name  string `json:"name"`
	Label string `json:"label"`
	Play  string `json:"play"`

	Parameters []FemParameter  `json:"parameters"`
	Families   []FemFamily     `json:"families"` // none: the points are one family
	Points     []gidStudyPoint `json:"points"`

	States             []gidNamedState  `json:"states"`
	Histories          []gidHistory     `json:"histories"`
	Combinations       []FemCombination `json:"combinations"`
	DefaultCombination string           `json:"defaultCombination"`
}

// gidStudyPoint is a step of an analysis (the last, if Step is missing), a point of the variables; or, with StepAs, every step
// of the analysis, whose steps (or StepValues) are the values of that variable.
type gidStudyPoint struct {
	Analysis   string             `json:"analysis"`
	Step       *float64           `json:"step"`
	Parameters map[string]float64 `json:"parameters"`
	StepAs     string             `json:"stepAs"`
	StepValues []float64          `json:"stepValues"`
}

// gidNamedState gives a name and a kind to the state of an analysis (of a step of it: the last, if Step is missing).
type gidNamedState struct {
	Analysis string   `json:"analysis"`
	Step     *float64 `json:"step"`
	Name     string   `json:"name"`
	Label    string   `json:"label"`
	Kind     string   `json:"kind"`
	At       any      `json:"at"`
}

// gidHistory is a FemHistory whose states are given by their names.
type gidHistory struct {
	Name         string      `json:"name"`
	Label        string      `json:"label"`
	Axis         string      `json:"axis"`
	Parameter    string      `json:"parameter"`
	Units        string      `json:"units"`
	States       []string    `json:"states"`
	Values       []float64   `json:"values"`
	Coefficients [][]float64 `json:"coefficients"`
	Interpolate  *bool       `json:"interpolate"`
	Duration     float64     `json:"duration"`
	Loop         bool        `json:"loop"`
}

// readGidStates reads a <project>.states.json; a word that it does not know is an error, not ignored.
func readGidStates(path string) (*gidStatesFile, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	d := json.NewDecoder(bytes.NewReader(bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf"))))
	d.DisallowUnknownFields()
	var spec gidStatesFile
	if err := d.Decode(&spec); err != nil {
		return nil, fmt.Errorf("%s is not valid: %w", filepath.Base(path), err)
	}
	if d.More() {
		return nil, fmt.Errorf("%s is not valid: it has something after its object", filepath.Base(path))
	}
	return &spec, nil
}

// gidContent makes the content of the frames of the files. Without spec: a state of each analysis with one step, and a
// sequence of each one with several. With it, first the states it names, then those of the other analyses, the sequence
// of its points and the sequences of the other analyses. entry is the k of each frame, as "<result>__<k>", or 0 for a step
// that is not used (one of an analysis named in spec, not chosen). steps say what each step of the points is, for the
// messages.
func gidContent(frames []gidFrame, spec *gidStatesFile, project string) (c FemContent, entry []int, steps []string, err error) {
	var order []string
	of := map[string][]int{}
	for i, f := range frames {
		if of[f.analysis] == nil {
			order = append(order, f.analysis)
		}
		of[f.analysis] = append(of[f.analysis], i)
	}
	for _, in := range of {
		slices.SortStableFunc(in, func(a, b int) int {
			if frames[a].step < frames[b].step {
				return -1
			}
			if frames[a].step > frames[b].step {
				return 1
			}
			return 0
		})
	}
	if spec == nil {
		spec = &gidStatesFile{}
	}

	used := map[string]bool{}
	for _, s := range spec.States {
		used[s.Name] = true
	}
	studyName := ""
	if len(spec.Points) > 0 {
		if studyName = spec.Name; studyName == "" {
			if studyName = gidClean(project); studyName == "" {
				studyName = "study"
			}
		}
		used[studyName] = true
	}
	name := func(analysis string) (string, string) {
		clean := gidClean(analysis)
		if clean == "" {
			clean = "state"
		}
		out := clean
		for n := 2; used[out]; n++ {
			out = fmt.Sprintf("%s_%d", clean, n)
		}
		used[out] = true
		if out == analysis {
			return out, ""
		}
		return out, analysis
	}

	// the frames that spec chooses
	find := func(analysis string) ([]int, error) {
		in, ok := of[analysis]
		if !ok {
			names := order
			if len(names) > 20 {
				names = append(slices.Clone(names[:20]), "…")
			}
			return nil, fmt.Errorf("there is no analysis %q in the results: they are %s", analysis, strings.Join(names, ", "))
		}
		return in, nil
	}
	pick := func(analysis string, step *float64) (int, error) {
		in, err := find(analysis)
		if err != nil {
			return 0, err
		}
		if step == nil {
			return in[len(in)-1], nil
		}
		var have []string
		for _, i := range in {
			if SameValue(frames[i].step, *step) {
				return i, nil
			}
			if len(have) < 20 {
				have = append(have, gidNumber(frames[i].step))
			}
		}
		return 0, fmt.Errorf("the analysis %q has no step %s: it has %s", analysis, gidNumber(*step), strings.Join(have, ", "))
	}
	claimed := map[int]string{}
	claim := func(frame int, what string) error {
		if before, ok := claimed[frame]; ok {
			return fmt.Errorf("%s and %s are the same step of the results", before, what)
		}
		claimed[frame] = what
		return nil
	}
	taken := map[string]bool{}
	what := func(analysis string, frame int) string {
		if len(of[analysis]) == 1 {
			return analysis
		}
		return fmt.Sprintf("%s, step %s", analysis, gidNumber(frames[frame].step))
	}

	var named []int // the frame of each state of spec
	for n, s := range spec.States {
		i, err := pick(s.Analysis, s.Step)
		if err == nil {
			err = claim(i, what(s.Analysis, i))
		}
		if err != nil {
			return c, nil, nil, fmt.Errorf("states[%d]: %w", n, err)
		}
		taken[s.Analysis] = true
		named = append(named, i)
	}
	type point struct {
		frame  int
		values map[string]float64
	}
	var points []point
	for n, k := range spec.Points {
		fail := func(format string, a ...any) error {
			return fmt.Errorf("points[%d] (%s): %s", n, k.Analysis, fmt.Sprintf(format, a...))
		}
		var in []int
		switch {
		case k.StepAs == "":
			if len(k.StepValues) > 0 {
				return c, nil, nil, fail("stepValues are the values of the variable of stepAs")
			}
			i, err := pick(k.Analysis, k.Step)
			if err != nil {
				return c, nil, nil, fail("%v", err)
			}
			in = []int{i}
		case k.Step != nil:
			return c, nil, nil, fail("step or stepAs, not both: stepAs takes every step")
		default:
			if _, both := k.Parameters[k.StepAs]; both {
				return c, nil, nil, fail("%s is in its parameters and is its stepAs", k.StepAs)
			}
			if in, err = find(k.Analysis); err != nil {
				return c, nil, nil, fail("%v", err)
			}
			if len(k.StepValues) > 0 && len(k.StepValues) != len(in) {
				return c, nil, nil, fail("it has %d steps and %d stepValues: one for each step", len(in), len(k.StepValues))
			}
		}
		taken[k.Analysis] = true
		for j, i := range in {
			if err := claim(i, what(k.Analysis, i)); err != nil {
				return c, nil, nil, fail("%v", err)
			}
			values := maps.Clone(k.Parameters)
			if values == nil {
				values = map[string]float64{}
			}
			if k.StepAs != "" {
				values[k.StepAs] = frames[i].step
				if len(k.StepValues) > 0 {
					values[k.StepAs] = k.StepValues[j]
				}
			}
			points = append(points, point{i, values})
		}
	}
	if len(spec.Points) == 0 && (len(spec.Families) > 0 || spec.Play != "") {
		return c, nil, nil, errors.New("families and play are for the points, and there are none")
	}

	entry = make([]int, len(frames))
	next := 1
	for n, s := range spec.States {
		c.States = append(c.States, FemState{ID: next, Name: s.Name, Label: s.Label, Kind: s.Kind, At: s.At})
		entry[named[n]] = next
		next++
	}
	var alone, several []string
	for _, analysis := range order {
		if taken[analysis] {
			continue
		}
		if len(of[analysis]) == 1 {
			alone = append(alone, analysis)
		} else {
			several = append(several, analysis)
		}
	}
	gidSortNumbered(alone)
	for _, analysis := range alone {
		s := FemState{ID: next}
		s.Name, s.Label = name(analysis)
		c.States = append(c.States, s)
		entry[of[analysis][0]] = next
		next++
	}
	if len(points) > 0 {
		s := FemSequence{Name: studyName, Label: spec.Label, Axis: "parameters", Families: spec.Families, Play: spec.Play,
			Entries: []int{next, next + len(points) - 1}}
		for _, p := range points {
			s.Points = append(s.Points, p.values)
			steps = append(steps, claimed[p.frame])
			entry[p.frame] = next
			next++
		}
		if len(s.Families) == 0 {
			s.Families = []FemFamily{gidPointsFamily(s.Points, spec.Parameters)}
		}
		c.Sequences = append(c.Sequences, s)
	}
	for _, analysis := range several {
		in := of[analysis]
		s := FemSequence{Axis: "time", Entries: []int{next, next + len(in) - 1}}
		s.Name, s.Label = name(analysis)
		for _, i := range in {
			s.Values = append(s.Values, frames[i].step)
			entry[i] = next
			next++
		}
		c.Sequences = append(c.Sequences, s)
	}

	c.Parameters, c.Combinations, c.DefaultCombination = spec.Parameters, spec.Combinations, spec.DefaultCombination
	ids := map[string]int{}
	for _, s := range c.States {
		ids[s.Name] = s.ID
	}
	for n, h := range spec.Histories {
		history := FemHistory{Name: h.Name, Label: h.Label, Axis: h.Axis, Parameter: h.Parameter, Units: h.Units, Values: h.Values,
			Coefficients: h.Coefficients, Interpolate: h.Interpolate, Duration: h.Duration, Loop: h.Loop}
		for _, state := range h.States {
			id, ok := ids[state]
			if !ok {
				return c, nil, nil, fmt.Errorf("histories[%d] (%s): there is no state %q", n, h.Name, state)
			}
			history.States = append(history.States, id)
		}
		c.Histories = append(c.Histories, history)
	}
	return c, entry, steps, nil
}

// gidPointsFamily is the family of the points when the file does not give any: each with every variable that some point
// gives (its default, when it does not).
func gidPointsFamily(points []map[string]float64, parameters []FemParameter) FemFamily {
	given := map[string]bool{}
	for _, p := range points {
		for name := range p {
			given[name] = true
		}
	}
	f := FemFamily{Name: "points"}
	for _, p := range points {
		q := maps.Clone(p)
		for _, parameter := range parameters {
			if _, ok := q[parameter.Name]; !ok && given[parameter.Name] {
				q[parameter.Name] = parameter.Default
			}
		}
		f.Points = append(f.Points, q)
	}
	return f
}

// gidCheckStates checks the content that a states.json gives, as the processor will read it, and names the analyses in
// its errors. warnings: the points of the families that have no results.
func gidCheckStates(metadata map[string]json.RawMessage, entries int, steps []string) (warnings []string, err error) {
	c, _, err := declaredContent(metadata, entries)
	if err != nil {
		return nil, err
	}
	for i := range c.Sequences {
		s := &c.Sequences[i]
		if s.Axis != "parameters" {
			continue
		}
		points, _ := femGivenAxes{c}.Points(s)
		missing, err := c.checkNamedPoints(s, points, func(k int) string { return steps[k] })
		if err != nil {
			return nil, err
		}
		if n := len(missing); n > 0 {
			if n > 5 {
				missing = append(missing[:5], fmt.Sprintf("and %d more", n-5))
			}
			warnings = append(warnings, fmt.Sprintf("the sequence %s has no results of some points of its families: %s", s.Name, strings.Join(missing, "; ")))
		}
	}
	return warnings, nil
}

// gidClean is a name made of what a name may have, of at most 50 characters.
func gidClean(s string) string {
	clean := strings.Trim(gidNotInName.ReplaceAllString(s, "_"), "_")
	return clean[:min(len(clean), 50)]
}

func gidNumber(v float64) string { return strconv.FormatFloat(v, 'g', -1, 64) }
