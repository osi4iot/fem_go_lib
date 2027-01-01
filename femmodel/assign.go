package femmodel

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// The elements of a CAD file are those that its data ask for, as in GiD: the solids with properties are meshed with
// tetrahedra, the surfaces with them as shells (or membranes) and the lines with them as bars, all in the same model and
// with the same nodes where they touch. A part without properties has no elements, and is only seen.

// Parts are the parts of a geometry that have elements, by their numbers.
type Parts struct {
	Solids []int `json:"solids,omitempty"`
	Faces  []int `json:"faces,omitempty"`
	Edges  []int `json:"edges,omitempty"`
	// Whole are the edges that are one bar from end to end: the trusses, which could not hold joints along them
	Whole []int `json:"whole,omitempty"`
	// Surfaces: the properties of "all" are of the surfaces, though there are solids (Element SHELL3D)
	Surfaces bool `json:"surfaces,omitempty"`
}

func (p *Parts) none() bool { return len(p.Solids)+len(p.Faces)+len(p.Edges) == 0 }

func (p *Parts) same(q *Parts) bool {
	return slices.Equal(p.Solids, q.Solids) && slices.Equal(p.Faces, q.Faces) && slices.Equal(p.Edges, q.Edges) && slices.Equal(p.Whole, q.Whole)
}

const noProperties = "no part of the geometry has its Properties: give them to its solids, its surfaces or its lines"

// namedIn are the names of a selection of elements, or of several put together.
func namedIn(v any) (out []string) {
	switch v := v.(type) {
	case string:
		return []string{v}
	case []any:
		for _, x := range v {
			out = append(out, namedIn(x)...)
		}
	case map[string]any:
		return append(namedIn(v["union"]), namedIn(v["elements"])...)
	}
	return out
}

// assign tells the parts that have elements by the properties of a model; groups are those of the geometry.
func (g *Geometry) assign(groups map[string]GroupParts, properties any, surfaces bool) *Parts {
	tagsOf := func(list []GeometryEntity) (out []int) {
		for _, e := range list {
			out = append(out, e.Tag)
		}
		return out
	}
	type edge struct{ whole bool }
	solids, faces, edges := map[int]bool{}, map[int]bool{}, map[int]edge{}
	take := func(kind string, tags []int, elemType string) {
		for _, tag := range tags {
			switch kind {
			case "solids":
				solids[tag] = true
			case "faces":
				faces[tag] = true
			case "edges":
				// (one that does not say its type keeps it)
				if _, there := edges[tag]; !there || elemType != "" {
					edges[tag] = edge{strings.HasPrefix(elemType, "TRUSS")}
				}
			}
		}
	}
	list, _ := properties.([]any)
	for _, p := range list {
		p := object(p)
		elemType, _ := p["elemType"].(string)
		for _, name := range namedIn(p["elements"]) {
			if name != "all" {
				take(groups[name].Kind, groups[name].Tags, elemType)
				continue
			}
			switch {
			case len(g.Solids) > 0 && !surfaces:
				take("solids", tagsOf(g.Solids), elemType)
			case len(g.Faces) > 0:
				take("faces", tagsOf(g.Faces), elemType)
			default:
				take("edges", tagsOf(g.Edges), elemType)
			}
		}
	}
	out := &Parts{Surfaces: surfaces}
	out.Solids, out.Faces, out.Edges = slices.Sorted(maps.Keys(solids)), slices.Sorted(maps.Keys(faces)), slices.Sorted(maps.Keys(edges))
	for _, tag := range out.Edges {
		if edges[tag].whole {
			out.Whole = append(out.Whole, tag)
		}
	}
	return out
}

func partsOfGroups(groups []cadGroup, c *CADMeshing) map[string]GroupParts {
	out := map[string]GroupParts{}
	for _, group := range groups {
		out[group.name] = group.parts(has(c.Groups, group.name))
	}
	return out
}

// Bare are parts of a geometry by points of their own, which are not nodes of the mesh.
type Bare struct {
	At     [][3]float64 `json:"at"`
	Faces  []BarePart   `json:"faces,omitempty"`
	Edges  []BarePart   `json:"edges,omitempty"`
	Points []BarePart   `json:"points,omitempty"`
}

// BarePart is one of them: its triangles, its lines or its point.
type BarePart struct {
	Tag  int     `json:"tag"`
	Mesh [][]int `json:"mesh"`
}

// bare takes the nodes without elements out of a mesh, and keeps apart the parts of the geometry that have them.
func (g *Geometry) bare(nodes [][3]float64, elements [][]int) [][3]float64 {
	now := make([]int, len(nodes))
	for _, e := range elements {
		for _, n := range e {
			now[n] = 1
		}
	}
	var out [][3]float64
	for n, used := range now {
		if now[n] = -1; used == 1 {
			now[n] = len(out)
			out = append(out, nodes[n])
		}
	}
	renumbered := func(list []int) []int {
		out := make([]int, len(list))
		for i, n := range list {
			out[i] = now[n]
		}
		return out
	}
	for k, e := range elements { // (they share their lists with the faces and the edges)
		elements[k] = renumbered(e)
	}
	g.Bare = nil
	apart := map[int]int{}
	take := func(list []GeometryEntity, line bool) (bare []BarePart) {
		for i := range list {
			e := &list[i]
			if !slices.ContainsFunc(e.Mesh, func(piece []int) bool { return slices.ContainsFunc(piece, func(n int) bool { return now[n] < 0 }) }) {
				for k, piece := range e.Mesh {
					e.Mesh[k] = renumbered(piece)
				}
				continue
			}
			part := BarePart{Tag: e.Tag}
			for _, piece := range e.Mesh {
				for _, small := range split(piece, line) {
					corners := make([]int, len(small))
					for j, n := range small {
						k, there := apart[n]
						if !there {
							if k = len(apart); g.Bare == nil {
								g.Bare = &Bare{}
							}
							apart[n] = k
							g.Bare.At = append(g.Bare.At, nodes[n])
						}
						corners[j] = k
					}
					part.Mesh = append(part.Mesh, corners)
				}
			}
			bare, e.Mesh = append(bare, part), nil
		}
		return bare
	}
	faces, edges, points := take(g.Faces, false), take(g.Edges, true), take(g.Points, true)
	if g.Bare != nil {
		g.Bare.Faces, g.Bare.Edges, g.Bare.Points = faces, edges, points
	}
	return out
}

// split gives the linear pieces of a triangle or a line of a quadratic mesh, which have the nodes of the solids beside them.
func split(n []int, line bool) [][]int {
	switch {
	case !line && len(n) == 6:
		return [][]int{{n[0], n[3], n[5]}, {n[3], n[1], n[4]}, {n[5], n[4], n[2]}, {n[3], n[4], n[5]}}
	case line && len(n) == 3:
		return [][]int{{n[0], n[2]}, {n[2], n[1]}}
	}
	return [][]int{n}
}

// elements gives the parts p of a geometry their elements, from the mesh of its solids (tetras, and the solid of each), its
// faces and its edges, and tells each part which they are. They go by types: the solids, the shells and the bars.
func (g *Geometry) elements(tetras [][]int, solids []int, p *Parts) (elements [][]int, elemType string, types map[string][]int) {
	g.Meshed = p
	ofSolid := map[int][]int{}
	for i, t := range tetras {
		if slices.Contains(p.Solids, solids[i]) {
			ofSolid[solids[i]] = append(ofSolid[solids[i]], len(elements))
			elements = append(elements, t)
		}
	}
	for i := range g.Solids {
		g.Solids[i].Elements = runsOf(ofSolid[g.Solids[i].Tag])
	}
	types = map[string][]int{}
	close := func(name string, from int) {
		if n := len(elements) - from; n > 0 {
			types[name] = []int{from, n}
			if elemType == "" {
				elemType = name
			}
		}
	}
	if len(elements) > 0 && len(elements[0]) == 10 {
		close("TETRA10", 0)
	} else {
		close("TETRA4", 0)
	}
	first := len(elements)
	for i := range g.Faces {
		f := &g.Faces[i]
		f.Elements = nil
		if !slices.Contains(p.Faces, f.Tag) {
			continue
		}
		from := len(elements)
		for _, t := range f.Mesh {
			elements = append(elements, split(t, false)...)
		}
		if n := len(elements) - from; n > 0 {
			f.Elements = []int{from, n}
		}
	}
	close("SHELL3D", first)
	first = len(elements)
	for i := range g.Edges {
		e := &g.Edges[i]
		e.Elements = nil
		if !slices.Contains(p.Edges, e.Tag) {
			continue
		}
		from := len(elements)
		if a, b, ok := ends(e.Mesh); ok && slices.Contains(p.Whole, e.Tag) {
			elements = append(elements, []int{a, b})
		} else {
			for _, l := range e.Mesh {
				elements = append(elements, split(l, true)...)
			}
		}
		if n := len(elements) - from; n > 0 {
			e.Elements = []int{from, n}
		}
	}
	close("FRAME3D", first)
	if elemType == "" {
		elemType = "TETRA4"
	}
	return elements, elemType, types
}

// ends are the two ends of a line, by its pieces; a closed one has none.
func ends(pieces [][]int) (a, b int, ok bool) {
	times := map[int]int{}
	var order []int
	for _, l := range pieces {
		for _, n := range l[:2] {
			if times[n]++; times[n] == 1 {
				order = append(order, n)
			}
		}
	}
	var out []int
	for _, n := range order {
		if times[n] == 1 {
			out = append(out, n)
		}
	}
	if len(out) != 2 {
		return 0, 0, false
	}
	return out[0], out[1], true
}

// put writes the elements and the groups of a geometry in a model.
func (g *Geometry) put(model map[string]any, tetras [][]int, solids []int, p *Parts, groups []cadGroup) {
	elements, elemType, types := g.elements(tetras, solids, p)
	if elements == nil {
		elements = [][]int{}
	}
	if !g.Unmeshed {
		model["nodes"] = g.bare(model["nodes"].([][3]float64), elements)
	}
	model["elements"], model["elemType"] = elements, elemType
	delete(model, "elemTypes")
	if len(types) > 1 {
		model["elemTypes"] = types
	}
	named := map[string]any{}
	for _, group := range groups {
		if entry := g.entry(&group); entry != nil {
			named[group.name] = entry
		}
	}
	model["groups"] = named
}

// reassign gives a geometry that is only drawn the elements that its data ask for now, and tells of one that is meshed
// whether its mesh is not that of its data any more.
func reassign(model map[string]any, g *Geometry) (changed bool, problem *Problem, err error) {
	if g.Groups == nil || g.Meshed == nil && !g.Unmeshed {
		return false, nil, nil
	}
	surfaces := model["elemType"] == "SHELL3D" && len(g.Solids) > 0
	if g.Meshed != nil {
		surfaces = g.Meshed.Surfaces
	}
	p := g.assign(g.Groups, model["properties"], surfaces)
	if g.Meshed != nil && p.same(g.Meshed) {
		return false, nil, nil
	}
	if !g.Unmeshed {
		return false, &Problem{"error", "properties", "they are of other parts of the geometry than those that were meshed: mesh it again" + g.newParts(p)}, nil
	}
	mesh := &cadMesh{faces: map[int][][]int{}}
	text, err := json.Marshal(model["nodes"])
	if err == nil {
		err = json.Unmarshal(text, &mesh.nodes)
	}
	if err != nil {
		return false, nil, err
	}
	// (after the nodes of its faces, edges and points go those of the crust)
	last := -1
	for _, list := range [][]GeometryEntity{g.Faces, g.Edges, g.Points} {
		for _, e := range list {
			for _, piece := range e.Mesh {
				last = max(last, slices.Max(piece))
			}
		}
	}
	if last >= len(mesh.nodes) {
		return false, nil, refuse("the geometry cannot be read: a node is missing")
	}
	mesh.nodes = mesh.nodes[:last+1]
	for _, f := range g.Faces {
		mesh.faces[f.Tag] = f.Mesh
	}
	mesh.crust(g, p.Solids)
	var groups []cadGroup
	for _, name := range slices.Sorted(maps.Keys(g.Groups)) {
		of := g.Groups[name]
		var tags [4][]int
		if k := slices.Index(kinds[:], of.Kind); k >= 0 {
			tags[k] = of.Tags
		}
		groups = append(groups, groupOf(name, tags))
	}
	model["nodes"] = mesh.nodes
	g.put(model, mesh.tetras, mesh.solids, p, groups)
	model["geometry"] = *g
	return true, nil, nil
}

// newParts tells the groups with properties that have no elements yet.
func (g *Geometry) newParts(p *Parts) string {
	var names []string
	for _, name := range slices.Sorted(maps.Keys(g.Groups)) {
		of := g.Groups[name]
		now, before := map[string][]int{"solids": p.Solids, "faces": p.Faces, "edges": p.Edges}[of.Kind], map[string][]int{"solids": g.Meshed.Solids, "faces": g.Meshed.Faces, "edges": g.Meshed.Edges}[of.Kind]
		if slices.ContainsFunc(of.Tags, func(tag int) bool { return slices.Contains(now, tag) && !slices.Contains(before, tag) }) {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return ""
	}
	return fmt.Sprintf(" (%s without elements)", strings.Join(names[:min(5, len(names))], ", "))
}

// joints warns of the shells and the bars that reach a solid at a line or a point, where they turn as on a hinge.
func joints(model map[string]any) []Problem {
	types := object(model["elemTypes"])
	runs := func(names ...string) (out [][]any) {
		elements, _ := model["elements"].([]any)
		for _, name := range names {
			if r, _ := types[name].([]any); len(r) == 2 {
				first, _ := r[0].(float64)
				n, _ := r[1].(float64)
				for _, e := range elements[min(int(first), len(elements)):min(int(first+n), len(elements))] {
					nodes, _ := e.([]any)
					out = append(out, nodes)
				}
			}
		}
		return out
	}
	solid := map[any]bool{}
	for _, e := range runs("TETRA4", "TETRA10") {
		for _, n := range e {
			solid[n] = true
		}
	}
	if len(solid) == 0 {
		return nil
	}
	// (those that lie on it are held by all their nodes, and hold those beside them)
	held := map[any]bool{}
	shells, bars := runs("SHELL3D"), runs("FRAME3D")
	touches := func(e []any) (n int) {
		for _, x := range e {
			if solid[x] {
				n++
			}
		}
		return n
	}
	for _, e := range slices.Concat(shells, bars) {
		if touches(e) == len(e) {
			for _, n := range e {
				held[n] = true
			}
		}
	}
	hinged := func(list [][]any) bool {
		return slices.ContainsFunc(list, func(e []any) bool {
			return touches(e) < len(e) && slices.ContainsFunc(e, func(n any) bool { return solid[n] && !held[n] })
		})
	}
	var what []string
	if hinged(shells) {
		what = append(what, "shells")
	}
	if hinged(bars) {
		what = append(what, "bars")
	}
	if what == nil {
		return nil
	}
	return []Problem{{"warning", "properties", "the " + strings.Join(what, " and the ") + " that reach a solid turn there as on a hinge, for its nodes do not turn. To clamp them, give Shells to the surface of the solid on which they stand too"}}
}
