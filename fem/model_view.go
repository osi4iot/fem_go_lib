package fem

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
)

// The view of a model that has not been calculated, for those who define it (docs/modelos_fem.md of OSI4IOT): its mesh as
// drawn (of a solid, its outside), the elements and nodes of each of its sets and of each of its data (the ones a load
// acts on), its shape quality and the symbols of its loads and supports. It is made of a model with errors too, as long as
// its mesh can be read: the view is where they are seen.

// ModelView is the drawing of a model. Its lists of numbers are little endian in base64: float32 the points, uint32 the
// others. The coordinates are those of the model (z = 0 in 2D).
type ModelView struct {
	Version int `json:"version"`
	Dim     int `json:"dim"`
	// the points drawn, and the node of each
	Points string `json:"points"`
	Nodes  string `json:"nodes"`
	// the triangles, three points each, the element of each and its shape quality (0 to 1, float32)
	Triangles        string `json:"triangles,omitempty"`
	TriangleElements string `json:"triangleElements,omitempty"`
	TriangleQuality  string `json:"triangleQuality,omitempty"`
	// the geometry that was meshed, if there is one, without its mesh, and the number of its face that each triangle is on (0: none)
	Geometry      map[string]any `json:"geometry,omitempty"`
	TriangleFaces string         `json:"triangleFaces,omitempty"`
	// and what its edges were meshed with, two points each, with the number of the edge of each one; and its points
	GeometryLines string `json:"geometryLines,omitempty"`
	// the triangles of its faces without elements, nor solids with them, and the number of the face of each
	BareTriangles    string `json:"bareTriangles,omitempty"`
	BareFaces        string `json:"bareFaces,omitempty"`
	GeometryLineTags string `json:"geometryLineTags,omitempty"`
	GeometryPoints   string `json:"geometryPoints,omitempty"`
	GeometryTags     string `json:"geometryPointTags,omitempty"`
	// the sides of the elements drawn, two points each
	Edges string `json:"edges,omitempty"`
	// the bars, two points each, and the element of each
	Lines        string `json:"lines,omitempty"`
	LineElements string `json:"lineElements,omitempty"`
	// what each set and each datum of the model selects, by its path: "sets.base", "elementSets.walls",
	// "groups.deck", "loads[2]"
	Selections map[string]ViewSelection `json:"selections"`
	Symbols    []ViewSymbols            `json:"symbols"`
}

// ViewSelection is some nodes or elements, or the free sides (2D) or faces (3D) whose nodes are all among those of
// Boundary. Each list is of runs: a first number and how many follow, from it.
type ViewSelection struct {
	Nodes    []int `json:"nodes,omitempty"`
	Elements []int `json:"elements,omitempty"`
	Boundary []int `json:"boundary,omitempty"`
	// the lines that are not elements, in 3D: two nodes each
	Lines []int `json:"lines,omitempty"`
}

// ViewSymbols are the arrows of the loads of a case ("" those without cases) or the supports.
type ViewSymbols struct {
	Kind   string `json:"kind"` // loads, suctions or supports
	Case   string `json:"case,omitempty"`
	Points string `json:"points"`
	// the points of each triangle, and what each symbol is: of each point, 1 + its label (0 none)
	Triangles string   `json:"triangles"`
	Labels    []string `json:"labels"`
	LabelOf   string   `json:"labelOf"`
}

// ModelSummary is what a model has, in a few numbers.
type ModelSummary struct {
	Problem  string `json:"problem"`
	Analysis string `json:"analysis"`
	Dim      int    `json:"dim"`
	// the directions in which some node moves or turns (ux … rz); none in a thermal or electrical problem
	DOFs     []string       `json:"dofs,omitempty"`
	Nodes    int            `json:"nodes"`
	Elements int            `json:"elements"`
	Types    map[string]int `json:"types"`
	Box      [2][3]float64  `json:"box"`
	// of the elements of the whole model, and those of each set
	Measure Measure            `json:"measure"`
	Sets    map[string]int     `json:"sets"` // its nodes
	Groups  map[string]Measure `json:"groups"`
	// the groups of the model (groups.go), which are not among its sets
	ModelGroups map[string]GroupSummary `json:"modelGroups,omitempty"`
	Quality     *MeshQuality            `json:"quality,omitempty"`
	Cases       []string                `json:"cases,omitempty"`
	// the unknowns, but for the sides of contacts and other links
	Equations int       `json:"equations,omitempty"`
	Estimate  *Estimate `json:"estimate,omitempty"`
	// why it has no estimate
	NoEstimate string `json:"noEstimate,omitempty"`
}

// Measure is how much some elements are: the bars, the surfaces and the solids apart, each one if there are any.
type Measure struct {
	Elements int     `json:"elements"`
	Length   float64 `json:"length,omitempty"`
	Area     float64 `json:"area,omitempty"`
	Volume   float64 `json:"volume,omitempty"`
}

// GroupSummary is what a group has: its nodes, its elements, and its lines and faces that are not elements.
type GroupSummary struct {
	Measure
	Nodes int `json:"nodes"`
	Lines int `json:"lines,omitempty"`
	Faces int `json:"faces,omitempty"`
	// those of its nodes
	DOFs []string `json:"dofs,omitempty"`
}

// MeshQuality is the shape of the surface and solid elements, from 0 (flat) to 1 (equal sides, or right corners).
type MeshQuality struct {
	Min  float64 `json:"min"`
	Mean float64 `json:"mean"`
	// how many are below poorQuality, and the worst ones
	Poor  int   `json:"poor"`
	Worst []int `json:"worst"`
}

const (
	poorQuality = 0.2
	// what is selected by more data than these is not in the view (a load for each element of a mesh)
	maxViewSelections = 5000
	maxViewCases      = 30
	// numbering the equations of a larger model takes gigabytes for a while
	maxEstimatedElements = 100_000
	maxViewSymbols       = 2_000_000 // points
)

// ViewModel reads a model already decoded from JSON and gives its view, its summary and what is wrong or doubtful in it.
// The error is that of a model whose mesh cannot be read, and then there is no view.
func ViewModel(v any, opt Options) (view *ModelView, sum *ModelSummary, problems []FieldError, warnings []string, err error) {
	defer caught(&err, nil)
	o, ok := v.(map[string]any)
	if !ok {
		return nil, nil, nil, nil, &ValidationError{[]FieldError{{"model", "must be an object"}}}
	}
	if o, err = expandMesh(o); err != nil {
		return nil, nil, nil, nil, err
	}
	mesh, err := meshAlone(o)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	quality := make([]float64, len(mesh.elems))
	faces := facesOfGeometry(o)
	// (of a geometry without a mesh, its data are checked and drawn all the same)
	unmeshed := isUnmeshed(o)
	view, sum = mesh.view(o, quality, faces), mesh.summary(o, quality)
	view.Geometry = geometryAlone(o)
	mesh.viewSelections(o, view, sum)
	if unmeshed {
		o = maps.Clone(o)
		o["geometry"] = map[string]any{"drawn": true}
	}
	if unmeshed && len(mesh.elems) == 0 {
		return view, sum, []FieldError{{"properties", "no part of the geometry has its Properties: give them to its solids, its surfaces or its lines"}}, nil, nil
	}
	m, err := Parse(o)
	if err != nil {
		if invalid, ok := errors.AsType[*ValidationError](err); ok {
			return view, sum, invalid.Errors, nil, nil
		}
		return view, sum, []FieldError{{"model", err.Error()}}, nil, nil
	}
	warnings = slices.Clone(m.warnings)
	sum.Analysis, sum.Cases = m.Analysis, stringKeys(m.caseNames)
	if m.mem == nil {
		sum.Equations = m.equations()
	}
	if unmeshed {
		// (it is that of the mesh that there will be)
	} else if len(m.elems) > maxEstimatedElements {
		sum.NoEstimate = "a model this large is estimated when it is calculated"
	} else if sum.Estimate, err = EstimateModel(m, opt); err != nil {
		sum.NoEstimate = err.Error()
	}
	if view.Symbols, err = m.viewSymbols(); err != nil {
		view.Symbols = []ViewSymbols{}
		warnings = append(warnings, "the loads and supports could not be drawn: "+err.Error())
	}
	return view, sum, []FieldError{}, warnings, nil
}

// isUnmeshed tells of a geometry that has no mesh yet: its elements are only to draw it (package femmodel).
func isUnmeshed(o map[string]any) bool {
	geometry, _ := o["geometry"].(map[string]any)
	return geometry["unmeshed"] == true
}

// equations counts the unknowns of the nodes: the directions in which they move, or their temperatures, that are not held.
func (m *Model) equations() int {
	n := 0
	if m.structural() {
		for _, has := range m.nodeDOFs() {
			for _, is := range has {
				if is {
					n++
				}
			}
		}
	} else {
		used := map[int]bool{}
		for _, el := range m.elems {
			for _, k := range el.nodes {
				used[k] = true
			}
		}
		n = len(used)
	}
	for _, held := range m.fixed {
		n -= len(held)
	}
	return max(0, n)
}

// meshAlone reads the nodes, the elements, with their types, and the sets of a model, and nothing else of it.
func meshAlone(o map[string]any) (*Model, error) {
	e := &errorList{}
	m := &Model{}
	reader := newObject("", o, e)
	if isMembraneModel(o) {
		typ := memTypes[fmt.Sprint(o["elemType"])]
		if typ == nil {
			return nil, &ValidationError{[]FieldError{{"elemType", "the membrane analysis takes MEMBRANE3 and CABLE3D"}}}
		}
		// (it reads the same mesh, with names of its own)
		plain := map[string]any{"problem": "structural", "elemType": typ.name, "nodes": o["nodes"], "elements": o["elements"]}
		m.readMesh(newObject("", plain, e))
	} else {
		m.readMesh(reader)
	}
	if len(e.list) > 0 {
		return nil, e.err()
	}
	m.sel = m.selectorOf(reader)
	properties, _ := o["properties"].([]any)
	for _, p := range properties {
		p, _ := p.(map[string]any)
		name, _ := p["elemType"].(string)
		if a, ok := typeAlias[name]; ok {
			name = a
		}
		typ := elemTypes[name]
		if typ == nil {
			typ = memTypes[name]
		}
		if typ == nil {
			continue
		}
		for _, k := range m.sel.resolve("properties", p["elements"], &errorList{}, false) {
			m.elems[k].typ = typ
		}
	}
	for k, el := range m.elems {
		if len(el.nodes) != el.typ.nodes {
			e.add(fmt.Sprintf("elements[%d]", k), "has %d nodes; %s needs %d", len(el.nodes), el.typ.name, el.typ.nodes)
		}
	}
	return m, e.err()
}

func packUint32(v []uint32) string {
	data := make([]byte, 0, 4*len(v))
	for _, x := range v {
		data = binary.LittleEndian.AppendUint32(data, x)
	}
	return base64.StdEncoding.EncodeToString(data)
}

// facesDrawn calls draw with the outline of each face that is seen: the free ones of the solids, and the 2D elements and
// the shells. Its corners and the middles of its sides go in order around it.
func (m *Model) facesDrawn(draw func(elem int, outline []int)) {
	around := func(nodes []int, corners int) []int {
		if len(nodes) < 2*corners {
			return nodes[:corners]
		}
		out := make([]int, 0, 2*corners)
		for i := range corners {
			out = append(out, nodes[i], nodes[corners+i])
		}
		return out
	}
	for _, f := range m.freeFaces() {
		draw(f.elem, around(f.nodes, faceCorners(f)))
	}
	for k, el := range m.elems {
		if el.typ.corners > 0 && solid3Types[el.typ.name] == nil {
			draw(k, around(el.nodes, el.typ.corners))
		}
	}
}

// cornersKey names a face by its corners.
func cornersKey(nodes []int) (k [4]int) {
	k = [4]int{-1, -1, -1, -1}
	copy(k[:], nodes)
	slices.Sort(k[:])
	return k
}

// facesOfGeometry are the numbers of the faces of the geometry of a model ("geometry", package femmodel) by the corners of
// what each one was meshed with: a list of nodes a triangle, its corners first.
func facesOfGeometry(o map[string]any) map[[4]int]uint32 {
	geometry, _ := o["geometry"].(map[string]any)
	faces, _ := geometry["faces"].([]any)
	out := map[[4]int]uint32{}
	for _, f := range faces {
		f, _ := f.(map[string]any)
		tag, _ := toIndex(f["tag"])
		mesh, _ := f["mesh"].([]any)
		for _, t := range mesh {
			list, _ := t.([]any)
			if len(list) < 3 {
				continue
			}
			corners := make([]int, 3)
			for i := range corners {
				corners[i], _ = toIndex(list[i])
			}
			out[cornersKey(corners)] = uint32(tag)
			if len(list) == 6 { // (the shells on it are of its parts)
				nodes := make([]int, 6)
				for i := range nodes {
					nodes[i], _ = toIndex(list[i])
				}
				for _, t := range splitPart(nodes, false) {
					out[cornersKey(t)] = uint32(tag)
				}
			}
		}
	}
	return out
}

// bareParts are the faces, the edges and the points of a geometry that were not meshed, to draw them: their points, which
// are not nodes, and the triangles, the lines or the point of each.
type bareParts struct {
	points []vec3
	parts  map[string][]barePart
}

type barePart struct {
	tag    uint32
	pieces [][]int
}

func readBare(o map[string]any) (out bareParts) {
	geometry, _ := o["geometry"].(map[string]any)
	bare, _ := geometry["bare"].(map[string]any)
	out.parts = map[string][]barePart{}
	at, _ := bare["at"].([]any)
	for _, p := range at {
		v, ok := toVector(p)
		if !ok || len(v) != 3 {
			return bareParts{}
		}
		out.points = append(out.points, vec3{v[0], v[1], v[2]})
	}
	for key, corners := range map[string]int{"faces": 3, "edges": 2, "points": 1} {
		list, _ := bare[key].([]any)
		for _, x := range list {
			x, _ := x.(map[string]any)
			tag, _ := toIndex(x["tag"])
			part := barePart{tag: uint32(tag)}
			mesh, _ := x["mesh"].([]any)
			for _, piece := range mesh {
				piece, _ := piece.([]any)
				nodes := make([]int, 0, corners)
				for _, n := range piece {
					if k, ok := toIndex(n); ok && k >= 0 && k < len(out.points) {
						nodes = append(nodes, k)
					}
				}
				if len(nodes) == corners {
					part.pieces = append(part.pieces, nodes)
				}
			}
			out.parts[key] = append(out.parts[key], part)
		}
	}
	return out
}

// bareFace is a face of a geometry that has no elements, nor the solids beside it: its triangles, to draw it.
type bareFace struct {
	tag       uint32
	triangles [][]int
}

// partsOfGeometry tells the faces of the geometry of a model that have shells of their own, and those that have nothing.
func partsOfGeometry(o map[string]any) (own map[uint32]bool, bare []bareFace) {
	geometry, _ := o["geometry"].(map[string]any)
	if geometry["from"] != "cad" {
		return nil, nil
	}
	list := func(key string) (out []map[string]any) {
		parts, _ := geometry[key].([]any)
		for _, x := range parts {
			if x, ok := x.(map[string]any); ok {
				out = append(out, x)
			}
		}
		return out
	}
	has := func(x map[string]any) bool { runs, _ := x["elements"].([]any); return len(runs) > 0 }
	solid := map[int]bool{}
	for _, x := range list("solids") {
		if tag, ok := toIndex(x["tag"]); ok && has(x) {
			solid[tag] = true
		}
	}
	own = map[uint32]bool{}
	for _, f := range list("faces") {
		tag, _ := toIndex(f["tag"])
		if has(f) {
			own[uint32(tag)] = true
			continue
		}
		of, _ := f["solids"].([]any)
		if slices.ContainsFunc(of, func(x any) bool { s, _ := toIndex(x); return solid[s] }) {
			continue
		}
		face := bareFace{tag: uint32(tag)}
		mesh, _ := f["mesh"].([]any)
		for _, t := range mesh {
			t, _ := t.([]any)
			nodes := make([]int, len(t))
			for i, n := range t {
				nodes[i], _ = toIndex(n)
			}
			if small := splitPart(nodes, false); small != nil {
				face.triangles = append(face.triangles, small...)
			} else if len(nodes) == 3 {
				face.triangles = append(face.triangles, nodes)
			}
		}
		bare = append(bare, face)
	}
	return own, bare
}

// linesOfGeometry are the pieces of the edges ("edges") or the nodes of the points ("points") of the geometry of a model, two
// nodes or one each, and the number of the edge or the point of each.
func (m *Model) linesOfGeometry(o map[string]any, key string) (nodes []int, tags []uint32) {
	geometry, _ := o["geometry"].(map[string]any)
	list, _ := geometry[key].([]any)
	for _, x := range list {
		x, _ := x.(map[string]any)
		tag, _ := toIndex(x["tag"])
		mesh, _ := x["mesh"].([]any)
		for _, piece := range mesh {
			piece, _ := piece.([]any)
			at := make([]int, len(piece))
			ok := len(at) > 0
			for i, n := range piece {
				var is bool
				at[i], is = toIndex(n)
				ok = ok && is && at[i] >= 0 && at[i] < len(m.Nodes)
			}
			switch {
			case !ok:
			case key == "points":
				nodes, tags = append(nodes, at[0]), append(tags, uint32(tag))
			case len(at) == 2:
				nodes, tags = append(nodes, at...), append(tags, uint32(tag))
			case len(at) == 3: // (its middle goes the last)
				nodes, tags = append(nodes, at[0], at[2], at[2], at[1]), append(tags, uint32(tag), uint32(tag))
			}
		}
	}
	return nodes, tags
}

// dofsIn are the names of the degrees of freedom that some of these nodes have.
func dofsIn(has [][6]bool, nodes []int) (out []string) {
	var some [6]bool
	for _, n := range nodes {
		if n < 0 || n >= len(has) {
			continue
		}
		for d, is := range has[n] {
			some[d] = some[d] || is
		}
	}
	for d, is := range some {
		if is {
			out = append(out, dofNames[d])
		}
	}
	return out
}

// geometryAlone is the geometry of a model without its mesh and what the mesher gave, nil if there is none.
func geometryAlone(o map[string]any) map[string]any {
	geometry, _ := o["geometry"].(map[string]any)
	if geometry == nil {
		return nil
	}
	out := map[string]any{}
	for key, v := range geometry {
		list, _ := v.([]any)
		if key == "made" || key == "bare" {
			continue
		}
		if key == "solids" || key == "faces" || key == "edges" || key == "points" {
			alone := make([]any, 0, len(list))
			for _, f := range list {
				f, _ := f.(map[string]any)
				face := map[string]any{}
				for key, v := range f {
					if key != "mesh" && key != "elements" {
						face[key] = v
					}
				}
				alone = append(alone, face)
			}
			v = alone
		}
		out[key] = v
	}
	return out
}

// view draws the mesh. quality takes the shape of each element; faces are those of its geometry.
func (m *Model) view(o map[string]any, quality []float64, faces map[[4]int]uint32) *ModelView {
	var points []float64
	var nodes, triangles, triangleElements, triangleFaces, edges, lines, lineElements []uint32
	var shapes []float64
	index := make([]int32, len(m.Nodes))
	at := func(n int) uint32 {
		if index[n] == 0 {
			p := m.Nodes[n]
			points, nodes = append(points, p[0], p[1], p[2]), append(nodes, uint32(n))
			index[n] = int32(len(nodes))
		}
		return uint32(index[n] - 1)
	}
	for k, el := range m.elems {
		quality[k] = m.shapeQuality(el)
		if el.typ.corners == 0 && solid3Types[el.typ.name] == nil && len(el.nodes) >= 2 {
			lines, lineElements = append(lines, at(el.nodes[0]), at(el.nodes[1])), append(lineElements, uint32(k))
		}
	}
	seen := map[[2]uint32]bool{}
	unmeshed := isUnmeshed(o)
	own, bare := partsOfGeometry(o)
	m.facesDrawn(func(elem int, outline []int) {
		if unmeshed && len(outline) == 3 && faces[cornersKey(outline)] == 0 {
			return // the inner side of what it is drawn with
		}
		face := uint32(0)
		if len(faces) > 0 && (len(outline) == 3 || len(outline) == 6) {
			step := len(outline) / 3
			face = faces[cornersKey([]int{outline[0], outline[step], outline[2*step]})]
		}
		if own[face] && solid3Types[m.elems[elem].typ.name] != nil {
			return // the shells on it are seen
		}
		p := make([]uint32, len(outline))
		for i, n := range outline {
			p[i] = at(n)
		}
		add := func(a, b, c int) {
			if len(faces) > 0 {
				triangleFaces = append(triangleFaces, face)
			}
			triangles = append(triangles, p[a], p[b], p[c])
			triangleElements, shapes = append(triangleElements, uint32(elem)), append(shapes, quality[elem])
		}
		switch len(p) {
		case 3:
			add(0, 1, 2)
		case 4:
			add(0, 1, 2)
			add(0, 2, 3)
		case 6:
			add(0, 1, 5)
			add(1, 2, 3)
			add(3, 4, 5)
			add(1, 3, 5)
		case 8:
			add(0, 1, 7)
			add(1, 2, 3)
			add(3, 4, 5)
			add(5, 6, 7)
			add(1, 3, 5)
			add(1, 5, 7)
		}
		for i := range p {
			a, b := p[i], p[(i+1)%len(p)]
			key := [2]uint32{min(a, b), max(a, b)}
			if !seen[key] {
				seen[key] = true
				edges = append(edges, a, b)
			}
		}
	})
	var bareTriangles, bareFaces []uint32
	// (those of the parts that were not meshed are not nodes of the model)
	first := uint32(len(nodes))
	loose := readBare(o)
	for _, p := range loose.points {
		points, nodes = append(points, p[0], p[1], p[2]), append(nodes, math.MaxUint32)
	}
	for _, f := range loose.parts["faces"] {
		for _, t := range f.pieces {
			bareTriangles, bareFaces = append(bareTriangles, first+uint32(t[0]), first+uint32(t[1]), first+uint32(t[2])), append(bareFaces, f.tag)
		}
	}
	for _, f := range bare {
		for _, t := range f.triangles {
			if slices.ContainsFunc(t, func(n int) bool { return n < 0 || n >= len(m.Nodes) }) {
				continue
			}
			bareTriangles, bareFaces = append(bareTriangles, at(t[0]), at(t[1]), at(t[2])), append(bareFaces, f.tag)
		}
	}
	drawn := func(nodes []int) []uint32 {
		out := make([]uint32, len(nodes))
		for i, n := range nodes {
			out[i] = at(n)
		}
		return out
	}
	edgeNodes, edgeTags := m.linesOfGeometry(o, "edges")
	pointNodes, pointTags := m.linesOfGeometry(o, "points")
	lineEnds, vertices := drawn(edgeNodes), drawn(pointNodes)
	for _, e := range loose.parts["edges"] {
		for _, l := range e.pieces {
			lineEnds, edgeTags = append(lineEnds, first+uint32(l[0]), first+uint32(l[1])), append(edgeTags, e.tag)
		}
	}
	for _, p := range loose.parts["points"] {
		for _, n := range p.pieces {
			vertices, pointTags = append(vertices, first+uint32(n[0])), append(pointTags, p.tag)
		}
	}
	geometryLines, geometryPoints := packUint32(lineEnds), packUint32(vertices)
	return &ModelView{BareTriangles: packUint32(bareTriangles), BareFaces: packUint32(bareFaces), GeometryLines: geometryLines, GeometryLineTags: packUint32(edgeTags), GeometryPoints: geometryPoints, GeometryTags: packUint32(pointTags),
		Version: 1, Dim: m.Dim, Points: packFloats(points), Nodes: packUint32(nodes), Triangles: packUint32(triangles),
		TriangleElements: packUint32(triangleElements), TriangleQuality: packFloats(shapes), Edges: packUint32(edges), Lines: packUint32(lines),
		LineElements: packUint32(lineElements), TriangleFaces: packUint32(triangleFaces), Selections: map[string]ViewSelection{}, Symbols: []ViewSymbols{}}
}

// shapeQuality is 1 for the best shape of an element and 0 for one without area or volume, by its corners; 1 for a bar.
func (m *Model) shapeQuality(el *element) float64 {
	p := make([]vec3, 0, 8)
	corners := el.typ.corners
	solid := solid3Types[el.typ.name] != nil
	if solid {
		if corners = 8; len(el.nodes) == 4 || len(el.nodes) == 10 {
			corners = 4
		}
	}
	for _, n := range el.nodes[:min(corners, len(el.nodes))] {
		p = append(p, m.Nodes[n])
	}
	sides := func() float64 { // the squares of all the sides of a triangle or a tetrahedron
		sum := 0.0
		for i := range p {
			for j := range i {
				d := p[i].sub(p[j])
				sum += d.dot(d)
			}
		}
		return sum
	}
	switch {
	case corners == 3:
		if l := sides(); l > 0 {
			return 2 * math.Sqrt(3) * p[1].sub(p[0]).cross(p[2].sub(p[0])).norm() / l
		}
		return 0
	case solid && corners == 4:
		if l := sides(); l > 0 {
			v := math.Max(0, p[1].sub(p[0]).cross(p[2].sub(p[0])).dot(p[3].sub(p[0]))) / 6
			return 12 * math.Pow(3*v, 2.0/3) / l
		}
		return 0
	case corners == 4: // the least sine of its angles
		n := p[2].sub(p[0]).cross(p[3].sub(p[1]))
		if n.norm() == 0 {
			return 0
		}
		n = n.scale(1 / n.norm())
		least := 1.0
		for i := range 4 {
			a, b := p[(i+1)%4].sub(p[i]), p[(i+3)%4].sub(p[i])
			least = math.Min(least, corner(a.cross(b).dot(n), a.norm()*b.norm()))
		}
		return least
	case solid && len(el.nodes) == 5: // the same, those of its base with its apex: one of equal sides is the best
		least := 1.0
		for i := range 4 {
			a, b, c := p[(i+1)%4].sub(p[i]), p[(i+3)%4].sub(p[i]), p[4].sub(p[i])
			least = math.Min(least, math.Sqrt2*corner(a.cross(b).dot(c), a.norm()*b.norm()*c.norm()))
		}
		return least
	case solid && len(el.nodes) == 6:
		least := 1.0
		for i := range 6 {
			base := i / 3 * 3
			a, b, c := p[base+(i+1)%3].sub(p[i]), p[base+(i+2)%3].sub(p[i]), p[(i+3)%6].sub(p[i])
			if base == 3 {
				a, b = b, a
			}
			least = math.Min(least, 2/math.Sqrt(3)*corner(a.cross(b).dot(c), a.norm()*b.norm()*c.norm()))
		}
		return least
	case solid: // the least volume of its corners, of sides of one
		least := 1.0
		for i := range 8 {
			base := i / 4 * 4
			next, before, over := base+(i+1)%4, base+(i+3)%4, (i+4)%8
			a, b, c := p[next].sub(p[i]), p[before].sub(p[i]), p[over].sub(p[i])
			if base == 4 {
				a, b = b, a
			}
			least = math.Min(least, corner(a.cross(b).dot(c), a.norm()*b.norm()*c.norm()))
		}
		return least
	}
	return 1
}

func corner(x, size float64) float64 {
	if size == 0 {
		return 0
	}
	return math.Max(0, x/size)
}

// measure adds up the length, the area or the volume of some elements (by their corners).
func (m *Model) measure(elems []int) Measure {
	out := Measure{Elements: len(elems)}
	tetra := func(a, b, c, d vec3) float64 { return math.Abs(b.sub(a).cross(c.sub(a)).dot(d.sub(a))) / 6 }
	for _, k := range elems {
		el := m.elems[k]
		p := func(i int) vec3 { return m.Nodes[el.nodes[i]] }
		switch {
		case solid3Types[el.typ.name] != nil && len(el.nodes) == 8:
			for _, t := range [][4]int{{0, 1, 2, 6}, {0, 2, 3, 6}, {0, 3, 7, 6}, {0, 7, 4, 6}, {0, 4, 5, 6}, {0, 5, 1, 6}} {
				out.Volume += tetra(p(t[0]), p(t[1]), p(t[2]), p(t[3]))
			}
		case solid3Types[el.typ.name] != nil && len(el.nodes) == 5:
			out.Volume += tetra(p(0), p(1), p(2), p(4)) + tetra(p(0), p(2), p(3), p(4))
		case solid3Types[el.typ.name] != nil && len(el.nodes) == 6:
			out.Volume += tetra(p(0), p(1), p(2), p(3)) + tetra(p(1), p(2), p(3), p(4)) + tetra(p(2), p(3), p(4), p(5))
		case solid3Types[el.typ.name] != nil:
			out.Volume += tetra(p(0), p(1), p(2), p(3))
		case el.typ.corners == 3:
			out.Area += p(1).sub(p(0)).cross(p(2).sub(p(0))).norm() / 2
		case el.typ.corners == 4:
			out.Area += p(2).sub(p(0)).cross(p(3).sub(p(1))).norm() / 2
		case len(el.nodes) >= 2: // (its ends go first)
			out.Length += p(1).sub(p(0)).norm()
		}
	}
	return out
}

func (m *Model) summary(o map[string]any, quality []float64) *ModelSummary {
	all := sequence(0, len(m.elems)-1, 1)
	problem, _ := o["problem"].(string)
	lo, hi := m.bounds()
	s := &ModelSummary{Problem: problem, Dim: m.Dim, Nodes: len(m.Nodes), Elements: len(m.elems), Types: map[string]int{},
		Box: [2][3]float64{lo, hi}, Measure: m.measure(all), Sets: map[string]int{}, Groups: map[string]Measure{}}
	analysis, _ := o["analysis"].(map[string]any)
	if s.Analysis, _ = analysis["type"].(string); s.Analysis == "" {
		s.Analysis = "static"
	}
	q := &MeshQuality{Min: 1, Worst: []int{}}
	var shaped []int
	for k, el := range m.elems {
		s.Types[el.typ.name]++
		if el.typ.corners == 0 && solid3Types[el.typ.name] == nil {
			continue
		}
		shaped = append(shaped, k)
		q.Mean += quality[k]
		q.Min = math.Min(q.Min, quality[k])
		if quality[k] < poorQuality {
			q.Poor++
		}
	}
	if len(shaped) > 0 {
		q.Mean /= float64(len(shaped))
		slices.SortStableFunc(shaped, func(a, b int) int {
			if quality[a] < quality[b] {
				return -1
			} else if quality[a] > quality[b] {
				return 1
			}
			return 0
		})
		q.Worst = slices.Clone(shaped[:min(20, len(shaped))])
		s.Quality = q
	}
	return s
}

// runs writes a list of numbers in order as pairs: a first one and how many follow.
func runs(list []int) []int {
	out := []int{}
	for i, x := range list {
		if n := len(out); i > 0 && list[i-1]+1 == x {
			out[n-1]++
		} else {
			out = append(out, x, 1)
		}
	}
	return out
}

// viewSelections finds what each set selects, and each datum of the model that names some nodes, elements or boundary.
func (m *Model) viewSelections(o map[string]any, view *ModelView, sum *ModelSummary) {
	quiet := func() *errorList { return &errorList{} }
	sorted := func(list []int) []int { return unique(slices.Clone(list)) }
	var dofs [][6]bool
	if m.Problem != "thermal" && m.Problem != "electrical" {
		dofs = m.nodeDOFs()
		sum.DOFs = dofsIn(dofs, sequence(0, len(dofs)-1, 1))
	}
	for _, name := range stringKeys(m.sel.sets) {
		list := sorted(m.sel.resolve("sets", name, quiet(), true))
		view.Selections["sets."+name] = ViewSelection{Nodes: runs(list)}
		sum.Sets[name] = len(list)
	}
	for _, name := range stringKeys(m.sel.elemSets) {
		list := sorted(m.sel.resolve("elementSets", name, quiet(), false))
		view.Selections["elementSets."+name] = ViewSelection{Elements: runs(list)}
		sum.Groups[name] = m.measure(list)
	}
	for _, name := range stringKeys(m.sel.groups) {
		g := m.sel.group(name)
		if g == nil {
			continue
		}
		itsNodes := sorted(m.sel.ofGroup("groups", name, quiet(), true))
		nodes := runs(itsNodes)
		var of ViewSelection
		has := GroupSummary{DOFs: dofsIn(dofs, itsNodes)}
		for i := 1; i < len(nodes); i += 2 {
			has.Nodes += nodes[i]
		}
		if g["elements"] != nil {
			list := sorted(m.sel.resolve("groups", g["elements"], quiet(), false))
			of.Elements, has.Measure = runs(list), m.measure(list)
		}
		for _, p := range m.sel.partLists[name] {
			size := 0.0
			for _, v := range m.shares(p) {
				size += v
			}
			if p.line {
				has.Lines, has.Length = has.Lines+1, has.Length+size
			} else {
				has.Faces, has.Area = has.Faces+1, has.Area+size
			}
		}
		if of.Lines = m.linesDrawn(m.sel.partLists[name]); has.Faces > 0 || has.Lines > 0 && of.Lines == nil {
			of.Boundary = nodes
		} else if len(of.Elements)+len(of.Lines) == 0 {
			of.Nodes = nodes
		}
		view.Selections["groups."+name] = of
		if sum.ModelGroups == nil {
			sum.ModelGroups = map[string]GroupSummary{}
		}
		sum.ModelGroups[name] = has
	}
	count := 0
	var walk func(path string, v any)
	walk = func(path string, v any) {
		switch v := v.(type) {
		case []any:
			for i, x := range v {
				walk(fmt.Sprintf("%s[%d]", path, i), x)
			}
		case map[string]any:
			var s ViewSelection
			found := false
			for _, key := range []string{"nodes", "elements", "boundary", "on"} {
				x, ok := v[key]
				if !ok || count >= maxViewSelections {
					continue
				}
				if key == "on" {
					s = m.onGroups(x)
					found = found || len(s.Nodes)+len(s.Elements)+len(s.Boundary)+len(s.Lines) > 0
					continue
				}
				list := runs(sorted(m.sel.resolve(path, x, quiet(), key != "elements")))
				found = found || len(list) > 0
				switch key {
				case "nodes":
					s.Nodes = list
				case "elements":
					s.Elements = list
				default:
					s.Boundary = list
				}
			}
			if found {
				count++
				view.Selections[path] = s
			}
			for _, key := range stringKeys(v) {
				if key != "nodes" && key != "elements" && key != "boundary" && key != "on" {
					walk(path+"."+key, v[key])
				}
			}
		}
	}
	for _, key := range stringKeys(o) {
		switch key {
		case "nodes", "elements", "elemTypes", "sets", "elementSets", "groups", "materials", "sections", "scene", "geometry", "mesh", "functions":
		default:
			walk(key, o[key])
		}
	}
}

// linesDrawn are the pieces of the lines of a group, two nodes each: nil in 2D, where they are sides of the elements.
func (m *Model) linesDrawn(parts []part) (out []int) {
	for _, p := range parts {
		if m.Dim == 3 && p.line {
			out = append(out, p.nodes[0])
			if len(p.nodes) == 3 {
				out = append(out, p.nodes[2], p.nodes[2])
			}
			out = append(out, p.nodes[1])
		}
	}
	return out
}

// onGroups is what a datum on the lines or the surfaces of some groups selects.
func (m *Model) onGroups(v any) (out ViewSelection) {
	var elements, boundary []int
	for _, name := range names(v) {
		if g := m.sel.group(name); g != nil && m.sel.sets[name] == nil && (g["elements"] != nil || len(m.sel.partLists[name]) > 0) {
			if g["elements"] != nil {
				elements = append(elements, m.sel.resolve("groups", g["elements"], &errorList{}, false)...)
			}
			lines := m.linesDrawn(m.sel.partLists[name])
			out.Lines = append(out.Lines, lines...)
			for _, p := range m.sel.partLists[name] {
				if !p.line || lines == nil {
					boundary = append(boundary, p.nodes...)
				}
			}
			continue
		}
		boundary = append(boundary, m.sel.resolve("groups", name, &errorList{}, true)...)
	}
	if names(v) == nil {
		boundary = slices.Clone(m.sel.resolve("groups", v, &errorList{}, true))
	}
	if len(elements) > 0 {
		out.Elements = runs(unique(elements))
	}
	if len(boundary) > 0 {
		out.Boundary = runs(unique(boundary))
	}
	return out
}

// viewSymbols draws the loads and the supports of a structure: the same symbols as those of its results
// (viewer_symbols.go), without displacements. With several load cases, those of each one apart.
func (m *Model) viewSymbols() (_ []ViewSymbols, err error) {
	defer caught(&err, nil)
	out := []ViewSymbols{}
	if m.mem != nil || !m.structural() {
		return out, nil
	}
	x := &viewerExporter{m: m, s: &system{m: m, per: 1}, p: &viewerOptions{symbols: true}}
	x.symbols()
	size, _ := x.symbolSize()
	kinds := func(v *viewerMesh) string {
		if v.suction {
			return "suctions"
		}
		return v.symbols
	}
	total := 0
	add := func(v *viewerMesh, of string) {
		if v == nil || len(v.labels) == 0 || total+len(v.points) > maxViewSymbols {
			return
		}
		total += len(v.points)
		points := make([]float64, 0, 3*len(v.points))
		for _, p := range v.points {
			points = append(points, p[0], p[1], p[2])
		}
		triangles, labelOf := make([]uint32, len(v.vertices)), make([]uint32, len(v.points))
		for i, k := range v.vertices {
			triangles[i] = uint32(k)
		}
		for i := range min(len(v.labelOf), len(labelOf)) {
			labelOf[i] = uint32(v.labelOf[i])
		}
		out = append(out, ViewSymbols{Kind: kinds(v), Case: of, Points: packFloats(points), Triangles: packUint32(triangles),
			Labels: v.labels, LabelOf: packUint32(labelOf)})
	}
	cases := stringKeys(m.caseNames)
	apart := len(cases) > 0 && len(cases) <= maxViewCases
	for _, v := range x.meshes {
		if v.symbols == "supports" || v.symbols == "loads" && !apart {
			add(v, "")
		}
	}
	if apart {
		for _, name := range append([]string{""}, cases...) { // "": the loads of no case
			restore := m.combine(combination{factors: map[string]float64{name: 1}})
			loads := symbolMesh{x: x, v: x.mesh("_loads")}
			loads.v.symbols = "loads"
			suctions := x.suctionMesh("_suctions")
			x.loadArrows(loads, suctions, size)
			add(loads.v, name)
			add(suctions.v, name)
			restore()
		}
	}
	return out, nil
}

// IsMesh tells whether a key of a model is of its mesh (nodes, elements, their sets and the geometry they come from), and
// not of its data.
func IsMesh(key string) bool {
	return slices.Contains([]string{"elemType", "elemTypes", "nodes", "elements", "sets", "elementSets", "groups", "geometry"}, key)
}

// PlainModel gives a model written as nodes and elements: that of another format (sopy_fem) translated, and the mesh of its
// generator, if it has one ({"mesh": {"beam": …}}), made.
func PlainModel(model map[string]any) (_ map[string]any, err error) {
	defer caught(&err, nil)
	if isSopy(model) {
		if model, err = plainSopy(model); err != nil {
			return nil, err
		}
	}
	if model["mesh"] == nil {
		return model, nil
	}
	if model, err = expandMesh(model); err != nil {
		return nil, err
	}
	return plainJSON(model)
}

func plainSopy(model map[string]any) (map[string]any, error) {
	m, err := FromSopy(model)
	if err != nil {
		return nil, err
	}
	return plainJSON(m)
}

// plainJSON gives a value with the types of what is read from JSON.
func plainJSON(v any) (map[string]any, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	out, err := decodeJSON(data)
	if err != nil {
		return nil, err
	}
	m, _ := out.(map[string]any)
	return m, nil
}
