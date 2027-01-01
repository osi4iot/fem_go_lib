package femmodel

import (
	"fmt"
	"maps"
	"math"
	"slices"

	"github.com/osi4iot/fem_go_lib/fem"
)

// A CAD file is first a geometry without a mesh, on which its data are given: it is meshed afterwards, when it is asked to.
// Until then it is kept as a model like the others, so that it is seen, its parts are chosen and its data are checked, but
// it cannot be calculated: its surfaces are of a few triangles, only to be drawn, and each solid is a crust of tetrahedra
// with almost no height, one on the inner side of each triangle. So the free faces of its elements, and the side from which
// a pressure acts, are those of the mesh that there will be.

const (
	drawnAround    = 24     // triangles around a whole circle
	drawnTriangles = 60_000 // at most, about
	maxCrustHeight = 1e-3   // of the size of the geometry
)

// drawingScript meshes the surfaces to draw them.
func (g *probed) drawingScript(unit float64) string {
	diagonal := g.diagonal()
	least := max(diagonal/400, math.Sqrt(2.3*g.area/drawnTriangles))
	return fmt.Sprintf("Delete Physicals;\nMesh.MeshSizeMax = %.17g;\nMesh.MeshSizeMin = %.17g;\nMesh.MeshSizeFromPoints = 0;\nMesh.MeshSizeFromCurvature = %d;\n",
		max(diagonal/15, least)/unit, least/unit, drawnAround) + "Mesh.SaveAll = 1;\nMesh.MshFileVersion = 2.2;\nMesh.Binary = 0;\n"
}

type point3 = [3]float64

func minus(a, b point3) point3 { return point3{a[0] - b[0], a[1] - b[1], a[2] - b[2]} }
func dot(a, b point3) float64  { return a[0]*b[0] + a[1]*b[1] + a[2]*b[2] }
func cross(a, b point3) point3 {
	return point3{a[1]*b[2] - a[2]*b[1], a[2]*b[0] - a[0]*b[2], a[0]*b[1] - a[1]*b[0]}
}

// crust gives some solids of a mesh of surfaces their tetrahedra.
func (m *cadMesh) crust(g *Geometry, solids []int) {
	height := maxCrustHeight * g.diagonal()
	for _, s := range g.Solids {
		if !slices.Contains(solids, s.Tag) {
			continue
		}
		var triangles [][]int
		for _, f := range g.Faces {
			if slices.Contains(f.Solids, s.Tag) {
				triangles = append(triangles, m.faces[f.Tag]...)
			}
		}
		for _, t := range m.outwards(triangles) {
			a, b, c := m.nodes[t[0]], m.nodes[t[1]], m.nodes[t[2]]
			n := cross(minus(b, a), minus(c, a))
			size := math.Sqrt(dot(n, n)) // twice its area
			if size <= 1e-12*height*height {
				continue
			}
			h := min(height, 0.2*math.Sqrt(size)) / size
			var apex point3
			for k := range 3 {
				apex[k] = (a[k]+b[k]+c[k])/3 - h*n[k]
			}
			m.tetras, m.solids = append(m.tetras, []int{t[0], t[2], t[1], len(m.nodes)}), append(m.solids, s.Tag)
			m.nodes = append(m.nodes, apex)
		}
	}
}

// outwards gives the triangles around a solid with their corners counter-clockwise seen from outside of it.
func (m *cadMesh) outwards(triangles [][]int) [][]int {
	out := make([][]int, len(triangles))
	sides := map[[2]int][]int{}
	for i, t := range triangles {
		out[i] = slices.Clone(t[:3])
		for k := range 3 {
			a, b := t[k], t[(k+1)%3]
			key := [2]int{min(a, b), max(a, b)}
			sides[key] = append(sides[key], i)
		}
	}
	goes := func(t []int, a, b int) bool {
		return t[0] == a && t[1] == b || t[1] == a && t[2] == b || t[2] == a && t[0] == b
	}
	flip := func(t []int) { t[1], t[2] = t[2], t[1] }
	// its closed surfaces: the outer one and those of its voids, each with its triangles turned as their neighbours
	part := make([]int, len(out))
	var parts [][]int
	for first := range out {
		if part[first] != 0 {
			continue
		}
		list := []int{first}
		part[first] = len(parts) + 1
		for k := 0; k < len(list); k++ {
			t := out[list[k]]
			for j := range 3 {
				a, b := t[j], t[(j+1)%3]
				beside := sides[[2]int{min(a, b), max(a, b)}]
				if len(beside) != 2 {
					continue
				}
				for _, i := range beside {
					if part[i] != 0 {
						continue
					}
					if goes(out[i], a, b) {
						flip(out[i])
					}
					part[i] = len(parts) + 1
					list = append(list, i)
				}
			}
		}
		parts = append(parts, list)
	}
	for p, list := range parts {
		volume, from := 0.0, m.nodes[out[list[0]][0]]
		for _, i := range list {
			t := out[i]
			volume += dot(minus(m.nodes[t[0]], from), cross(minus(m.nodes[t[1]], from), minus(m.nodes[t[2]], from)))
		}
		// (that of a void is inside another one, and its outer side is the void)
		if inside := m.inside(from, out, part, p+1); (volume < 0) != inside {
			for _, i := range list {
				flip(out[i])
			}
		}
	}
	return out
}

// inside tells whether a point is inside the closed surfaces that are not its own.
func (m *cadMesh) inside(p point3, triangles [][]int, part []int, own int) bool {
	along := point3{0.5377, 0.6411, 0.5477} // (along no edge of what is usually drawn)
	crossed := false
	for i, t := range triangles {
		if part[i] == own {
			continue
		}
		a := m.nodes[t[0]]
		u, v := minus(m.nodes[t[1]], a), minus(m.nodes[t[2]], a)
		h := cross(along, v)
		det := dot(u, h)
		if det == 0 {
			continue
		}
		s := minus(p, a)
		x := dot(s, h) / det
		q := cross(s, u)
		y := dot(along, q) / det
		if x >= 0 && y >= 0 && x+y <= 1 && dot(v, q)/det > 0 {
			crossed = !crossed
		}
	}
	return crossed
}

// asGeometry makes what is told of a model that has no mesh yet be of its geometry, and not of the elements it is drawn with.
func (g *Geometry) asGeometry(view *fem.ModelView, s *fem.ModelSummary) {
	view.Edges, view.TriangleQuality = "", ""
	s.Nodes, s.Elements, s.Equations = 0, 0, 0
	s.Quality, s.Estimate, s.NoEstimate = nil, nil, ""
	if g.From == Scene {
		return // (its elements are of the types that there will be, and measure what it does)
	}
	s.Types = map[string]int{}
	sum := func(list []GeometryEntity, of func(tag int) bool) (out float64) {
		for _, e := range list {
			if of(e.Tag) {
				out += e.Measure
			}
		}
		return out
	}
	p := g.Meshed
	if p == nil { // (drawn before they were told)
		p = &Parts{}
		for _, e := range g.Solids {
			p.Solids = append(p.Solids, e.Tag)
		}
	}
	among := func(tags []int) func(int) bool { return func(tag int) bool { return slices.Contains(tags, tag) } }
	s.Measure = fem.Measure{Volume: sum(g.Solids, among(p.Solids)), Area: sum(g.Faces, among(p.Faces)), Length: sum(g.Edges, among(p.Edges))}
	for name, group := range g.Groups {
		has, ok := s.ModelGroups[name]
		if !ok {
			continue
		}
		of := among(group.Tags)
		has.Measure = fem.Measure{Elements: has.Elements}
		switch group.Kind {
		case "solids":
			has.Volume = sum(g.Solids, of)
		case "faces":
			has.Area = sum(g.Faces, of)
		case "edges":
			has.Length = sum(g.Edges, of)
		}
		s.ModelGroups[name] = has
	}
}

// GroupParts is what a group of the mesh is of its geometry.
type GroupParts struct {
	Kind string `json:"kind"` // points, edges, faces or solids
	Tags []int  `json:"tags"`
	// Given: people named it here (CADMeshing.Groups); otherwise it is of the file
	Given bool `json:"given,omitempty"`
}

// parts tells of a group; the file may give one with parts of several kinds: those of the largest.
func (c *cadGroup) parts(given bool) GroupParts {
	for kind, tags := range [][]int{c.solids, c.faces, c.edges, c.points} {
		if len(tags) > 0 {
			return GroupParts{Kind: kinds[3-kind], Tags: tags, Given: given}
		}
	}
	return GroupParts{}
}

// entry is a group of the mesh, as fem reads it: nil when nothing of it was meshed. The elements of a part are in its entity:
// those of a surface or a line without them are only its faces and lines.
func (g *Geometry) entry(c *cadGroup) map[string]any {
	solid := map[int]bool{}
	for _, e := range g.Solids {
		solid[e.Tag] = len(e.Elements) > 0
	}
	meshed := func(of []int) bool { return slices.ContainsFunc(of, func(tag int) bool { return solid[tag] }) }
	of := func(list []GeometryEntity, tags []int, take func(e *GeometryEntity)) {
		at := make(map[int]int, len(list))
		for i := range list {
			at[list[i].Tag] = i
		}
		for _, tag := range tags {
			if i, ok := at[tag]; ok {
				take(&list[i])
			}
		}
	}
	var elements, nodes []int
	var faces, lines [][]int
	all := func(e *GeometryEntity) {
		for i := 0; i+1 < len(e.Elements); i += 2 {
			for k := range e.Elements[i+1] {
				elements = append(elements, e.Elements[i]+k)
			}
		}
	}
	of(g.Solids, c.solids, func(e *GeometryEntity) {
		if all(e); len(e.Elements) > 0 {
			return
		}
		for _, f := range g.Faces {
			if slices.Contains(f.Solids, e.Tag) {
				for _, t := range f.Mesh {
					nodes = append(nodes, t...)
				}
			}
		}
	})
	of(g.Faces, c.faces, func(e *GeometryEntity) {
		if all(e); len(e.Elements) == 0 || meshed(e.Solids) {
			faces = append(faces, e.Mesh...)
		}
	})
	of(g.Edges, c.edges, func(e *GeometryEntity) {
		if all(e); len(e.Elements) == 0 {
			lines = append(lines, e.Mesh...)
		}
	})
	of(g.Points, c.points, func(e *GeometryEntity) {
		for _, n := range e.Mesh {
			nodes = append(nodes, n...)
		}
	})
	out := map[string]any{}
	if len(elements) > 0 {
		slices.Sort(elements)
		out["elements"] = slices.Compact(elements)
	}
	if len(faces) > 0 {
		out["faces"] = faces
	}
	if len(lines) > 0 {
		out["lines"] = lines
	}
	if len(nodes) > 0 && len(elements) == 0 {
		slices.Sort(nodes)
		out["nodes"] = slices.Compact(nodes)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// runsOf are some numbers in ascending order as runs: a first one and how many follow, from it.
func runsOf(list []int) (out []int) {
	for _, n := range list {
		if k := len(out); k > 0 && out[k-2]+out[k-1] == n {
			out[k-1]++
		} else {
			out = append(out, n, 1)
		}
	}
	return out
}

// regroup gives a model that comes from a geometry the groups that people name in it, whose references are brought up to
// date, in place of those they had named: its mesh is the same. changed: they are others.
func regroup(model map[string]any, g *Geometry, named map[string]GeometryGroup, sizes map[string]LocalSize) (warnings []string, changed bool, err error) {
	before := map[string]any{}
	maps.Copy(before, object(model["groups"]))
	p := &probed{Geometry: *g}
	old := map[string][]int{}
	now := map[string]GroupParts{}
	for name, of := range g.Groups {
		if of.Given {
			old[name] = of.Tags
			delete(before, name)
		} else {
			now[name] = of
		}
	}
	taken := groupNames(model)
	for name := range named {
		if g.Groups == nil {
			// meshed before the geometry told its groups: one with that name is this one
			delete(before, name)
		} else if _, given := old[name]; !given && (taken[name] || has(now, name)) {
			return nil, false, refuse("there is already a group %s in the geometry: give another name", name)
		}
	}
	for _, group := range p.given(named, sizes) {
		of := group.parts(true)
		now[group.name] = of
		changed = changed || !slices.Equal(old[group.name], of.Tags)
		delete(old, group.name)
		// (one of parts that were not meshed is of the geometry only)
		if entry := p.entry(&group); entry != nil {
			before[group.name] = entry
		}
	}
	if changed = changed || len(old) > 0; changed {
		g.Groups = now
		model["groups"], model["geometry"] = before, *g
	}
	return p.warnings, changed, nil
}
