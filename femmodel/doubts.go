package femmodel

import (
	"cmp"
	"fmt"
	"maps"
	"slices"

	"github.com/osi4iot/fem_go_lib/fem"
)

// doubts are what the validation lets pass and is most often a mistake: values that are not in SI units, no loads, and
// materials and sections that no element has.
func doubts(model map[string]any, s *fem.ModelSummary) []Problem {
	var out []Problem
	add := func(path, format string, a ...any) {
		out = append(out, Problem{"warning", path, fmt.Sprintf(format, a...)})
	}
	object := func(v any) map[string]any { o, _ := v.(map[string]any); return o }
	list := func(v any) []any { l, _ := v.([]any); return l }
	materials, sections := object(model["materials"]), object(model["sections"])

	for _, name := range slices.Sorted(maps.Keys(materials)) {
		m := object(materials[name])
		if E, ok := m["E"].(float64); ok && E > 0 && E < 1e6 {
			add("materials."+name+".E", "it is %g Pa, softer than rubber: the models are in SI units (steel, 2.1e11 Pa)", E)
		}
	}
	size := 0.0
	for i := range 3 {
		size = max(size, s.Box[1][i]-s.Box[0][i])
	}
	if size > 5000 {
		add("nodes", "the model is %.4g m long: the coordinates are in metres", size)
	}

	usedMaterials, usedSections := map[string]bool{}, map[string]bool{}
	held, properties := false, list(model["properties"])
	for _, p := range properties {
		p := object(p)
		if name, ok := p["material"].(string); ok {
			usedMaterials[name] = true
		}
		if name, ok := p["section"].(string); ok {
			usedSections[name] = true
		}
		held = held || p["prestress"] != nil
	}
	for _, name := range slices.Sorted(maps.Keys(sections)) {
		if len(properties) > 0 && len(sections) > 1 && !usedSections[name] {
			add("sections."+name, "no element has it")
			continue
		}
		for _, l := range list(object(sections[name])["layers"]) {
			if name, ok := object(l)["material"].(string); ok {
				usedMaterials[name] = true
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(materials)) {
		if len(properties) > 0 && len(materials) > 1 && !usedMaterials[name] {
			add("materials."+name, "no element has it")
		}
	}

	// (a support that moves loads the model too)
	for _, support := range list(model["supports"]) {
		held = held || object(object(support)["fix"]) != nil
	}
	problem, _ := model["problem"].(string)
	if problem == "structural" && cmp.Or(s.Analysis, "static") == "static" && !held && len(list(model["loads"])) == 0 {
		add("loads", "the model has no loads")
	}
	return out
}
