package femmodel

import (
	"cmp"
	"fmt"
	"maps"
	"math"
	"os"
	"slices"
	"strings"

	"github.com/osi4iot/fem_go_lib/fem"
)

// A scene (a glb) is a geometry too: what its objects are taken as, the line of a bar, the middle surface of a plate or a
// shell, the volume of a solid and the point of a rigid block. Its surfaces end where they turn sharply, its lines where
// surfaces end or meet, and at their corners. They are found in its mesh, the first time and each time that it is meshed
// again, and the groups that people made of them are found by their places. Until it is asked for, the mesh is only to
// draw it.

// meshScene makes the model of a scene, or its geometry alone. o is changed: its references are those of this geometry.
func meshScene(file string, o *SceneMeshing, alone bool) (map[string]any, []string, error) {
	glb, err := os.ReadFile(file)
	if err != nil {
		return nil, nil, err
	}
	options := o.SceneOptions
	options.DefaultMaterial = defaultMaterial
	m, err := fem.FromScene(glb, options)
	if err != nil {
		return nil, nil, refuse("the scene could not be meshed: %v", err)
	}
	// a scene of blocks alone: as rigid ones there would be nothing to calculate
	if m.Report.Elements == 0 && !o.Solids {
		options.Solids = true
		solid, err := fem.FromScene(glb, options)
		if err != nil {
			return nil, nil, refuse("the scene could not be meshed: %v", err)
		}
		if solid.Report.Elements > 0 {
			m, o.Solids = solid, true
			m.Report.Warnings = append(m.Report.Warnings, "the scene only has blocks: they are taken as solids, not as rigid ones")
		}
	}
	if m.Report.Elements == 0 {
		return nil, nil, refuse("no object of the scene is a bar, a shell or a solid, so there is nothing to calculate: %s", strings.Join(m.Report.Warnings, "; "))
	}
	if m.Model["analysis"] == nil {
		m.Model["analysis"] = map[string]any{"type": "static"}
	}
	_, made := Split(m.Model)
	delete(made, "scene")
	// (how it was meshed is kept with the version, and not in its data)
	delete(m.Model, "scene")
	g := partsOfScene(m)
	g.Unmeshed, g.Made = alone, made
	g.Objects, g.Missing = m.Report.Objects, m.Report.Missing
	there := groupNames(m.Model)
	for name := range o.Groups {
		if there[name] {
			return nil, nil, refuse("there is already a group %s in the geometry: give another name", name)
		}
	}
	groups := map[string]any{}
	for _, group := range g.given(o.Groups, nil) {
		g.Groups[group.name] = group.parts(true)
		if entry := g.entry(&group); entry != nil {
			groups[group.name] = entry
		}
	}
	if len(groups) > 0 {
		m.Model["groups"] = groups
	}
	m.Model["geometry"] = g.Geometry
	model, err := plain(m.Model)
	return model, append(m.Report.Warnings, g.warnings...), err
}

// sceneParts finds the parts of the mesh of a scene.
type sceneParts struct {
	*probed
	nodes [][3]float64
	// the triangles at each side: the number of their object, and that of their face
	sides map[[2]int][][2]int
	order [][2]int // the sides, as they were found
	solid map[int]bool
	point map[int]bool // the nodes that are points
}

func sideOf(a, b int) [2]int { return [2]int{min(a, b), max(a, b)} }

func length(a [3]float64) float64 { return math.Sqrt(dot(a, a)) }

func partsOfScene(m *fem.SceneModel) *probed {
	s := &sceneParts{probed: &probed{Geometry: Geometry{From: Scene, Groups: map[string]GroupParts{}}}, sides: map[[2]int][][2]int{}, solid: map[int]bool{}, point: map[int]bool{}}
	for _, p := range m.Model["nodes"].([][]float64) {
		s.nodes = append(s.nodes, [3]float64{p[0], p[1], p[2]})
	}
	elements := m.Model["elements"].([][]int)
	sets, _ := m.Model["sets"].(map[string]any)
	elementSets, _ := m.Model["elementSets"].(map[string]any)
	// (the box of what was drawn, which does not change with what the objects are taken as)
	s.Box = &[2][3]float64{{math.Inf(1), math.Inf(1), math.Inf(1)}, {math.Inf(-1), math.Inf(-1), math.Inf(-1)}}
	for _, o := range m.Report.Objects {
		for k := range 3 {
			s.Box[0][k], s.Box[1][k] = math.Min(s.Box[0][k], o.Box[0][k]), math.Max(s.Box[1][k], o.Box[1][k])
		}
	}
	ends := map[string]int{}
	times := map[int]int{} // of the nodes of the bars, in how many bars they are
	for number, o := range m.Report.Objects {
		own, _ := elementSets[o.Name].([]int)
		switch o.Role {
		case "frame":
			if len(own) == 0 {
				continue
			}
			e := GeometryEntity{Tag: len(s.Edges) + 1, Name: o.Name, Group: o.Name, Elements: runsOf(own)}
			there := map[int]bool{}
			for _, k := range own {
				e.Mesh = append(e.Mesh, slices.Clone(elements[k][:2]))
				for _, n := range elements[k][:2] {
					there[n] = true
				}
			}
			for n := range there {
				if times[n]++; times[n] > 1 {
					s.point[n] = true
				}
			}
			e.Centre, e.Measure = s.along(e.Mesh)
			s.Edges = append(s.Edges, e)
			s.Groups[o.Name] = GroupParts{Kind: "edges", Tags: []int{e.Tag}}
			for _, end := range []string{o.Name + ".start", o.Name + ".end"} {
				if n, ok := sets[end].(int); ok {
					s.point[n], ends[end] = true, n
				}
			}
		case "shell":
			if len(own) == 0 {
				continue
			}
			triangles := make([][3]int, len(own))
			for i, k := range own {
				triangles[i] = [3]int(elements[k][:3])
			}
			tags := s.surfaces(number, o.Name, triangles, fem.SmoothSurfaces(s.nodes, triangles), own, 0)
			s.Groups[o.Name] = GroupParts{Kind: "faces", Tags: tags}
			for part := range o.Parts {
				s.partOf(o.Name+"."+part, tags, elementSets[o.Name+"."+part])
			}
		case "solid":
			e := GeometryEntity{Tag: len(s.Solids) + 1, Name: o.Name, Group: o.Name, Elements: runsOf(own)}
			var volume float64
			for _, k := range own {
				p := elements[k]
				a := s.nodes[p[0]]
				v := math.Abs(dot(minus(s.nodes[p[1]], a), cross(minus(s.nodes[p[2]], a), minus(s.nodes[p[3]], a)))) / 6
				volume += v
				for i := range 3 {
					e.Centre[i] += v * (a[i] + s.nodes[p[1]][i] + s.nodes[p[2]][i] + s.nodes[p[3]][i]) / 4
				}
			}
			if volume > 0 {
				for i := range 3 {
					e.Centre[i] /= volume
				}
			}
			e.Measure = volume
			s.Solids = append(s.Solids, e)
			skin := m.Skins[o.Name]
			triangles, of := make([][3]int, len(skin)), make([]int, len(skin))
			for i, t := range skin {
				triangles[i], of[i] = t.Nodes, t.Surface
			}
			s.surfaces(number, o.Name, triangles, of, nil, e.Tag)
			s.Groups[o.Name] = GroupParts{Kind: "solids", Tags: []int{e.Tag}}
		case "rigid":
			if n, ok := sets[o.Name].(int); ok {
				s.point[n], ends[o.Name] = true, n
			}
		}
	}
	s.lines()
	at := map[int]int{}
	for _, n := range slices.Sorted(maps.Keys(s.point)) {
		at[n] = len(s.Points) + 1
		s.Points = append(s.Points, GeometryEntity{Tag: at[n], Centre: s.nodes[n], Mesh: [][]int{{n}}})
	}
	for name, n := range ends {
		s.Groups[name] = GroupParts{Kind: "points", Tags: []int{at[n]}}
	}
	s.Meshed = &Parts{}
	for kind, list := range s.lists() {
		for _, e := range *list {
			if len(e.Elements) > 0 {
				of := []*[]int{nil, &s.Meshed.Edges, &s.Meshed.Faces, &s.Meshed.Solids}[kind]
				*of = append(*of, e.Tag)
			}
		}
	}
	s.place()
	return s.probed
}

// along gives the centre and the length of some pieces of a line.
func (s *sceneParts) along(pieces [][]int) (centre [3]float64, sum float64) {
	for _, l := range pieces {
		a, b := s.nodes[l[0]], s.nodes[l[1]]
		d := length(minus(b, a))
		sum += d
		for k := range 3 {
			centre[k] += d * (a[k] + b[k]) / 2
		}
	}
	if sum == 0 {
		return s.nodes[pieces[0][0]], 0
	}
	for k := range 3 {
		centre[k] /= sum
	}
	return centre, sum
}

// surfaces adds the faces of an object: its triangles, the surface on which each one is, and the element that it is, of a
// shell. solid is the one that they bound, 0 if there is none. It gives the numbers of the faces.
func (s *sceneParts) surfaces(object int, name string, triangles [][3]int, of, elements []int, solid int) (tags []int) {
	of = s.joinSmall(triangles, of)
	face := map[int]int{} // by its surface, its place among the faces
	own := map[int][]int{}
	for i, t := range triangles {
		k, there := face[of[i]]
		if !there {
			k = len(s.Faces)
			face[of[i]] = k
			e := GeometryEntity{Tag: k + 1}
			if solid > 0 {
				e.Solids = []int{solid}
				s.solid[e.Tag] = true
			}
			tags = append(tags, e.Tag)
			s.Faces = append(s.Faces, e)
		}
		e := &s.Faces[k]
		a, b, c := s.nodes[t[0]], s.nodes[t[1]], s.nodes[t[2]]
		area := length(cross(minus(b, a), minus(c, a))) / 2
		e.Measure += area
		for i := range 3 {
			e.Centre[i] += area * (a[i] + b[i] + c[i]) / 3
		}
		e.Mesh = append(e.Mesh, t[:])
		if elements != nil {
			own[k] = append(own[k], elements[i])
		}
		for j := range 3 {
			side := sideOf(t[j], t[(j+1)%3])
			if s.sides[side] == nil {
				s.order = append(s.order, side)
			}
			s.sides[side] = append(s.sides[side], [2]int{object, e.Tag})
		}
	}
	for _, tag := range tags {
		e := &s.Faces[tag-1]
		if e.Measure > 0 {
			for i := range 3 {
				e.Centre[i] /= e.Measure
			}
		}
		slices.Sort(own[tag-1])
		e.Elements = runsOf(own[tag-1])
		// (a shell with one surface only is that surface)
		if solid == 0 && len(tags) == 1 {
			e.Name, e.Group = name, name
		}
	}
	return tags
}

// leastSurface is the share of its object under which a surface is not one: what a coarse mesh leaves at a rounded rim.
const leastSurface = 2e-4

// joinSmall gives the triangles of the surfaces that are too small to the one beside them along more length.
func (s *sceneParts) joinSmall(triangles [][3]int, of []int) []int {
	of = slices.Clone(of)
	area := map[int]float64{}
	total := 0.0
	sides := map[[2]int][]int{}
	for i, t := range triangles {
		a := s.nodes[t[0]]
		x := length(cross(minus(s.nodes[t[1]], a), minus(s.nodes[t[2]], a))) / 2
		area[of[i]] += x
		total += x
		for j := range 3 {
			side := sideOf(t[j], t[(j+1)%3])
			sides[side] = append(sides[side], i)
		}
	}
	for _, small := range slices.SortedFunc(maps.Keys(area), func(a, b int) int { return cmp.Or(cmp.Compare(area[a], area[b]), a-b) }) {
		if area[small] >= leastSurface*total {
			break
		}
		beside := map[int]float64{}
		for i, t := range triangles {
			if of[i] != small {
				continue
			}
			for j := range 3 {
				side := sideOf(t[j], t[(j+1)%3])
				for _, k := range sides[side] {
					if of[k] != small {
						beside[of[k]] += length(minus(s.nodes[side[0]], s.nodes[side[1]]))
					}
				}
			}
		}
		if len(beside) == 0 { // (it touches the others at a corner only)
			corner := map[int]bool{}
			for i, t := range triangles {
				if of[i] == small {
					corner[t[0]], corner[t[1]], corner[t[2]] = true, true, true
				}
			}
			for i, t := range triangles {
				if of[i] != small && (corner[t[0]] || corner[t[1]] || corner[t[2]]) {
					beside[of[i]] = area[of[i]]
				}
			}
		}
		to, most := small, 0.0
		for _, k := range slices.Sorted(maps.Keys(beside)) {
			if beside[k] > most {
				to, most = k, beside[k]
			}
		}
		for i := range of {
			if of[i] == small {
				of[i] = to
			}
		}
		area[to] += area[small]
	}
	return of
}

// partOf makes a part of a shell be the faces that it is made of, if it is of whole ones.
func (s *sceneParts) partOf(name string, among []int, elements any) {
	list, _ := elements.([]int)
	in := map[int]bool{}
	for _, k := range list {
		in[k] = true
	}
	var tags []int
	n := 0
	for _, tag := range among {
		runs, all := s.Faces[tag-1].Elements, 0
		inside := 0
		for i := 0; i+1 < len(runs); i += 2 {
			all += runs[i+1]
			for k := range runs[i+1] {
				if in[runs[i]+k] {
					inside++
				}
			}
		}
		if all > 0 && inside == all {
			tags = append(tags, tag)
			n += all
		}
	}
	if len(tags) > 0 && n == len(list) {
		s.Groups[name] = GroupParts{Kind: "faces", Tags: tags}
	}
}

// lines finds the lines of the surfaces: where each one ends, turns sharply or meets another object.
func (s *sceneParts) lines() {
	kind := map[[2]int]string{}
	smooth := map[[2]int]bool{} // (those of solids only, whose lines follow their cubes: they have no corners)
	at := map[int][][2]int{}
	for _, side := range s.order {
		list := s.sides[side]
		perObject, faces := map[int][]int{}, []int{}
		for _, t := range list {
			perObject[t[0]] = append(perObject[t[0]], t[1])
			faces = append(faces, t[1])
		}
		line := len(perObject) > 1
		for _, of := range perObject {
			line = line || len(of) != 2 || of[0] != of[1]
		}
		if !line {
			continue
		}
		slices.Sort(faces)
		kind[side] = fmt.Sprint(faces)
		smooth[side] = !slices.ContainsFunc(faces, func(tag int) bool { return !s.solid[tag] })
		for _, n := range side {
			at[n] = append(at[n], side)
		}
	}
	other := func(side [2]int, n int) int { return side[0] + side[1] - n }
	// how much a line turns at a node (degrees)
	turn := func(n int) float64 {
		if len(at[n]) != 2 {
			return 0
		}
		u, v := minus(s.nodes[n], s.nodes[other(at[n][0], n)]), minus(s.nodes[other(at[n][1], n)], s.nodes[n])
		size := length(u) * length(v)
		if size == 0 {
			return 0
		}
		return math.Acos(max(-1, min(1, dot(u, v)/size))) * 180 / math.Pi
	}
	ends := func(n int) bool {
		sides := at[n]
		if len(sides) != 2 || kind[sides[0]] != kind[sides[1]] {
			return true
		}
		if smooth[sides[0]] {
			return false
		}
		t := turn(n)
		// (a small hole of a few sides turns as much at all of them)
		return t >= 80 || t > fem.SharpAngle && turn(other(sides[0], n)) < t/2 && turn(other(sides[1], n)) < t/2
	}
	done := map[[2]int]bool{}
	// from a node and along a side, to the end of the line
	follow := func(n int, side [2]int) (pieces [][]int) {
		for !done[side] {
			done[side] = true
			next := other(side, n)
			pieces = append(pieces, []int{n, next})
			if n = next; ends(n) {
				break
			}
			if side = at[n][0]; done[side] {
				side = at[n][1]
			}
		}
		return pieces
	}
	add := func(pieces [][]int) {
		e := GeometryEntity{Tag: len(s.Edges) + 1, Mesh: pieces}
		e.Centre, e.Measure = s.along(pieces)
		s.Edges = append(s.Edges, e)
	}
	for _, side := range s.order {
		for _, n := range side {
			if kind[side] != "" && !done[side] && ends(n) {
				s.point[n] = true
				pieces := follow(n, side)
				s.point[pieces[len(pieces)-1][1]] = true
				add(pieces)
			}
		}
	}
	for _, side := range s.order { // the closed ones, without corners
		if kind[side] != "" && !done[side] {
			add(follow(side[0], side))
		}
	}
}
