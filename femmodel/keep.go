package femmodel

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"
)

// A model whose mesh is made again, or that comes from a corrected file, keeps the data that it had: they name the groups
// of the mesh, so they are those of the new one where its groups have the same names.

// Kept is what came of the data of a model in its new mesh, for the platform to say it.
type Kept struct {
	// Missing are the groups that the data name and the new mesh has not, with the paths of those data
	Missing []MissingGroup `json:"missing,omitempty"`
	// Added are the groups that the earlier mesh had not
	Added []string `json:"added,omitempty"`
}

// MissingGroup is a group that is not in the mesh any more. ByNumber: the data said some nodes or elements by their
// numbers, which are of the earlier mesh, and now name a group that does not exist.
type MissingGroup struct {
	Name     string   `json:"name"`
	Paths    []string `json:"paths"`
	ByNumber bool     `json:"byNumber,omitempty"`
}

// the keys of a datum that say where it acts
var targets = []string{"elements", "nodes", "boundary", "on"}

func object(v any) map[string]any { o, _ := v.(map[string]any); return o }

// groupNames are the names that a mesh has for its parts.
func groupNames(mesh map[string]any) map[string]bool {
	out := map[string]bool{"all": true}
	for _, key := range []string{"groups", "sets", "elementSets"} {
		for name := range object(mesh[key]) {
			out[name] = true
		}
	}
	return out
}

// keepData gives the data of an earlier model (old) to the mesh of model. made are the data that the mesher gave the
// earlier one, and those that people did not change are taken from the new one; nil when the mesh does not come from a
// geometry: all are the earlier ones. It changes model.
func keepData(model, oldMesh, old, made map[string]any) *Kept {
	mesh, data := Split(model)
	kept := &Kept{}
	names := groupNames(mesh)
	now := object(clone(old))
	if made != nil {
		for key, v := range data {
			switch before := made[key]; {
			case key == "scene" || !has(now, key) && !has(made, key):
				now[key] = v
			case reflect.DeepEqual(now[key], before):
				now[key] = v
			case object(v) != nil && object(before) != nil && object(now[key]) != nil:
				now[key] = mergeObjects(object(before), object(now[key]), object(v))
			case isList(v) && isList(before) && isList(now[key]):
				now[key] = mergeLists(before.([]any), now[key].([]any), v.([]any))
			}
		}
		for key, before := range made {
			if !has(data, key) && reflect.DeepEqual(now[key], before) {
				delete(now, key)
			}
		}
	}
	missing := map[string]*MissingGroup{}
	lose := func(name, path string, byNumber bool) {
		if missing[name] == nil {
			missing[name] = &MissingGroup{Name: name, ByNumber: byNumber}
		}
		missing[name].Paths = append(missing[name].Paths, path)
	}
	fresh := newEntries(data)
	var target func(v any, path string) any
	target = func(v any, path string) any {
		byNumber := func(n int, what string) any {
			name := fmt.Sprintf("%d %s of the earlier mesh", n, what)
			if n == 1 {
				name = fmt.Sprintf("1 %s of the earlier mesh", strings.TrimSuffix(what, "s"))
			}
			lose(name, path, true)
			return name
		}
		what := "nodes"
		if strings.HasSuffix(path, ".elements") {
			what = "elements"
		}
		switch v := v.(type) {
		case string:
			if !names[v] {
				lose(v, path, false)
			}
		case float64, int:
			return byNumber(1, what)
		case []any:
			text := 0
			for _, x := range v {
				if name, ok := x.(string); ok {
					text++
					if !names[name] {
						lose(name, path, false)
					}
				}
			}
			if text == 0 && len(v) > 0 {
				return byNumber(len(v), what)
			}
		case map[string]any:
			if from, ok := v["from"].(float64); ok {
				to, _ := v["to"].(float64)
				return byNumber(max(1, int(to-from)+1), what)
			}
			for _, key := range []string{"union", "minus"} {
				if list, ok := v[key].([]any); ok {
					for i, x := range list {
						list[i] = target(x, path)
					}
				}
			}
			for _, key := range []string{"nodes", "boundary", "elements"} {
				if has(v, key) {
					v[key] = target(v[key], path)
				}
			}
		}
		return v
	}
	var walk func(v any, path string)
	walk = func(v any, path string) {
		switch v := v.(type) {
		case []any:
			for i, x := range v {
				walk(x, path+"["+strconv.Itoa(i)+"]")
			}
		case map[string]any:
			if fresh(path, v) {
				return // of the new mesh: its numbers are those of now
			}
			for _, key := range slices.Sorted(maps.Keys(v)) {
				if at := path + "." + key; slices.Contains(targets, key) {
					v[key] = target(v[key], at)
				} else {
					walk(v[key], at)
				}
			}
			if node, ok := v["node"].(float64); ok && strings.HasSuffix(path, ".monitor") {
				lose(fmt.Sprintf("node %d of the earlier mesh", int(node)), path, true)
				v["node"] = float64(-1) // (it is said to be wrong until another one is given)
			}
		}
	}
	for _, key := range slices.Sorted(maps.Keys(now)) {
		if !slices.Contains([]string{"materials", "sections", "functions", "scene", "problem"}, key) {
			walk(now[key], key)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(missing)) {
		kept.Missing = append(kept.Missing, *missing[name])
	}
	before := groupNames(oldMesh)
	for name := range names {
		if !before[name] {
			kept.Added = append(kept.Added, name)
		}
	}
	slices.Sort(kept.Added)
	for key := range data {
		delete(model, key)
	}
	maps.Copy(model, now)
	return kept
}

func has[V any](m map[string]V, key string) bool { _, ok := m[key]; return ok }
func isList(v any) bool                          { _, ok := v.([]any); return ok }

func clone(v any) any {
	switch v := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(v))
		for key, x := range v {
			out[key] = clone(x)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, x := range v {
			out[i] = clone(x)
		}
		return out
	}
	return v
}

// newEntries tells the entries of a list that the mesher has just given.
func newEntries(data map[string]any) func(path string, entry map[string]any) bool {
	return func(path string, entry map[string]any) bool {
		root, _, isEntry := strings.Cut(path, "[")
		if !isEntry {
			return false
		}
		list, _ := data[root].([]any)
		return slices.ContainsFunc(list, func(x any) bool { return reflect.DeepEqual(x, any(entry)) })
	}
}

// mergeObjects gives the materials or the sections: of those that nobody changed, the ones that the mesher gives now.
func mergeObjects(before, now, next map[string]any) map[string]any {
	out := maps.Clone(next)
	for name, v := range now {
		if !has(before, name) || !reflect.DeepEqual(v, before[name]) {
			out[name] = v
		}
	}
	for name := range before {
		if !has(now, name) {
			delete(out, name) // somebody took it out
		}
	}
	return out
}

// entryKey tells what an entry of a list is of: where it acts and what it gives.
func entryKey(v any) string {
	o := object(v)
	keys := slices.Sorted(maps.Keys(o))
	where := ""
	for _, key := range targets {
		if has(o, key) {
			where += fmt.Sprintf("%s=%v;", key, o[key])
		}
	}
	return where + strings.Join(keys, ",")
}

// mergeLists gives the properties or the masses: what the mesher gives now, but for what somebody changed or took out
// of what it gave before, and after it what they added.
func mergeLists(before, now, next []any) []any {
	in := func(list []any, v any) bool {
		return slices.ContainsFunc(list, func(x any) bool { return reflect.DeepEqual(x, v) })
	}
	gone := map[string]bool{}
	for _, v := range before {
		if !in(now, v) {
			gone[entryKey(v)] = true
		}
	}
	out := []any{}
	for _, v := range next {
		if !gone[entryKey(v)] {
			out = append(out, v)
		}
	}
	for _, v := range now {
		if !in(before, v) {
			out = append(out, v)
		}
	}
	return out
}
