package gidmodel

import (
	"fmt"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// Model makes the model of fem from the mesh and the data tree, with what the problemtype asks of the run, and the
// warnings of what it left out.
func Model(mesh *Mesh, tree *Node) (model map[string]any, run Run, warnings []string, err error) {
	b := &builder{mesh: mesh, tree: tree, model: map[string]any{}}
	defer func() {
		if r := recover(); r != nil {
			e, ok := r.(modelError)
			if !ok {
				panic(r)
			}
			err = e
		}
	}()
	b.build()
	run = b.run()
	run.NodeIDs, run.ElementIDs = b.nodeIDs, b.elemIDs
	return b.model, run, b.warnings, nil
}

// Run is what the tree asks of the calculation.
type Run struct {
	MaxMemoryMB int     // 0: 80 % of the memory available
	TimeoutMin  float64 // 0: no limit
	ResultsSet  bool    // also the set of results of OSI4IOT (results.zip)
	// what the postprocess has (Output results): one of every so many load steps (0: all) and the results left out, by
	// the names of fem.GiDResults
	Every   int
	Without []string
	// the numbers in GiD of the nodes and the elements of the model, in its order: for the postprocess
	NodeIDs, ElementIDs []int
}

type modelError struct{ msg string }

func (e modelError) Error() string { return e.msg }

func fail(format string, a ...any) { panic(modelError{fmt.Sprintf(format, a...)}) }

type builder struct {
	mesh       *Mesh
	tree       *Node
	model      map[string]any
	warnings   []string
	dim        int
	problem    string
	kind       string // of the analysis
	revolution bool   // a body of revolution: the section in the plane xy
	large      bool   // geometry nonlinear (static or transient, and the explicit method)
	explicit   bool   // transient by the explicit method
	tensile    bool   // it has cables or membranes
	plastic    bool   // it has plastic hinges or plasticity, which the static analysis follows by steps
	moved      bool   // a support has a displacement given
	// the nodes and the elements of the model, by their numbers in GiD
	nodeIndex, elemIndex     map[int]int
	nodeIDs, elemIDs         []int          // the numbers in GiD of the nodes and the elements of the model, in its order
	elemType                 map[int]string // of each element of GiD in the model
	nodeSets, elemSets       map[string][]int
	loads                    []any
	cases, usedCases         map[string]bool
	functions, usedFunctions map[string]bool
}

func (b *builder) warn(format string, a ...any) {
	b.warnings = append(b.warnings, fmt.Sprintf(format, a...))
}

func (b *builder) build() {
	general := b.tree.find("container", "general")
	b.problem = or(general.value("problem"), "structural")
	b.dim = 3
	switch general.value("dimension") {
	case "2D":
		b.dim = 2
		b.revolution = general.value("planeType") == "axisymmetric" // of projects before 0.23
	case "revolution":
		b.dim, b.revolution = 2, true
	}
	b.model["problem"] = b.problem
	if a := b.tree.find("container", "analysis"); a != nil {
		b.kind = or(a.value("type"), "static")
		b.explicit = b.problem == "structural" && b.kind == "transient" && a.value("method") == "explicit"
		b.large = b.problem == "structural" && (b.kind == "static" || b.kind == "transient") && a.value("geometry") == "nonlinear" || b.explicit
	} else {
		b.kind = "static"
	}
	b.usedCases, b.usedFunctions = map[string]bool{}, map[string]bool{}
	b.functions = map[string]bool{}
	for _, f := range b.blocks("function") {
		b.functions[f.Attrs["name"]] = true
	}
	b.cases = map[string]bool{}
	for _, c := range b.blocks("case") {
		b.cases[c.Attrs["name"]] = true
	}
	b.elements(general)
	b.lineHinges()
	b.supports()
	b.structuralLoads()
	b.thermalLoads()
	b.contacts()
	b.loadCases()
	if a := b.tree.find("container", "analysis"); b.explicit && a != nil {
		if f := strings.TrimSpace(a.value("motion")); f != "" {
			if !b.functions[f] {
				fail("the motion of the supports names the function %q, which is not among the time functions", f)
			}
			b.usedFunctions[f] = true
		}
	}
	b.timeFunctions()
	b.analysis()
	if len(b.loads) > 0 {
		b.model["loads"] = b.loads
	}
	sets := map[string]any{}
	for name, nodes := range b.nodeSets {
		sets[name] = nodes
	}
	if len(sets) > 0 {
		b.model["sets"] = sets
	}
	esets := map[string]any{}
	for name, elems := range b.elemSets {
		esets[name] = elems
	}
	if len(esets) > 0 {
		b.model["elementSets"] = esets
	}
}

// blocks are the blockdata of a kind (material, section, case, combination, function).
func (b *builder) blocks(kind string) []*Node {
	var out []*Node
	for _, n := range b.tree.all("blockdata", kind) {
		if n.Attrs["state"] == "hidden" {
			continue
		}
		out = append(out, n)
	}
	return out
}

func or(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

// number is a value of the tree as a number; "" is def.
func number(n *Node, name string, def float64) float64 {
	v := n.value(name)
	if v == "" {
		return def
	}
	f, err := strconv.ParseFloat(strings.ReplaceAll(v, ",", "."), 64)
	if err != nil {
		fail("%s of %s is not a number: %q", name, where(n), v)
	}
	return f
}

func flag(n *Node, name string) bool {
	v := strings.ToLower(n.value(name))
	return v == "1" || v == "yes" || v == "true"
}

// where says what part of the tree n is, for the messages.
func where(n *Node) string {
	switch n.Tag {
	case "group":
		return fmt.Sprintf("the group %q", n.Attrs["n"])
	case "blockdata":
		return fmt.Sprintf("%s %q", n.Attrs["n"], n.Attrs["name"])
	}
	return or(n.Attrs["pn"], n.Attrs["n"])
}

// groups are the groups of a condition of the tree, in their order.
func (b *builder) groups(condition string) []*Node {
	c := b.tree.find("condition", condition)
	if c == nil {
		return nil
	}
	var out []*Node
	for _, g := range c.Children {
		if g.Tag == "group" && g.Attrs["state"] != "hidden" {
			out = append(out, g)
		}
	}
	return out
}

// groupsOn are those given on points, lines or surfaces, of a condition that takes several.
func (b *builder) groupsOn(condition, entity string) []*Node {
	var out []*Node
	for _, g := range b.groups(condition) {
		if or(g.Attrs["ov"], "point") == entity {
			out = append(out, g)
		}
	}
	return out
}

func (b *builder) group(g *Node) *Group {
	name := g.Attrs["n"]
	group := b.mesh.Groups[name]
	if group == nil {
		fail("the group %q is in the data but not in the mesh: generate the mesh again", name)
	}
	return group
}

// kinds of the properties and the elements of fem they make, by the type of GiD and its nodes
var propertyKinds = []string{"bars", "shells", "membranes", "plane", "revolution", "solids"}

func (b *builder) fem(kind string, g *Node, e Element) string {
	key := fmt.Sprintf("%s %d", e.Type, len(e.Nodes))
	switch kind {
	case "bars":
		if key != "Linear 2" {
			fail("the bars of %s must be lines of 2 nodes (they are %s): mesh the lines as linear elements", where(g), key)
		}
		kind := or(g.value("type"), "frame")
		if kind == "cable" && b.problem != "thermal" { // in a thermal problem the tree hides the type: all conduct alike
			b.onlyTensile("the cables", g)
			return "CABLE3D"
		}
		t := map[bool]string{true: "FRAME", false: "TRUSS"}[kind == "frame"]
		return t + map[int]string{2: "2D", 3: "3D"}[b.dim]
	case "shells":
		if b.dim != 3 {
			fail("the shells (%s) are in 3D models", where(g))
		}
		if key != "Triangle 3" {
			fail("the shells of %s must be triangles of 3 nodes (they are %s): mesh their surfaces with linear triangles", where(g), key)
		}
		return "SHELL3D"
	case "membranes":
		b.onlyTensile("the membranes", g)
		if key != "Triangle 3" {
			fail("the membranes of %s must be triangles of 3 nodes (they are %s): mesh their surfaces with linear triangles", where(g), key)
		}
		return "MEMBRANE3"
	case "plane", "revolution":
		if kind == "revolution" && !b.revolution {
			fail("%s is in models of revolution: choose Revolution solids in Problem, Model", where(g))
		}
		if b.dim != 2 {
			fail("the 2D continuum (%s) is in 2D models: choose 2D in Problem", where(g))
		}
		t := map[string]string{"Triangle 3": "TR03", "Triangle 6": "TR06", "Quadrilateral 4": "QU04", "Quadrilateral 8": "QU08", "Quadrilateral 9": "QU09"}[key]
		if t == "" {
			fail("the surfaces of %s cannot be meshed with %s", where(g), key)
		}
		return t
	default:
		if b.dim != 3 {
			fail("the solids (%s) are in 3D models", where(g))
		}
		t := map[string]string{"Tetrahedra 4": "TETRA4", "Tetrahedra 10": "TETRA10", "Hexahedra 8": "HEXA8", "Prism 6": "WEDGE6", "Pyramid 5": "PYRA5"}[key]
		if t == "" {
			fail("the solids of %s cannot be of %s", where(g), key)
		}
		return t
	}
}

// onlyTensile refuses the cables and the membranes where fem does not take them.
func (b *builder) onlyTensile(what string, g *Node) {
	if b.dim != 3 {
		fail("%s (%s) are in 3D models", what, where(g))
	}
	if b.problem != "structural" || b.kind != "static" || !b.large {
		fail("%s (%s) need a static structural analysis with geometry nonlinear: choose it in Analysis", what, where(g))
	}
	b.tensile = true
}

// assigned is the group that gives an element its properties, and their kind.
type assigned struct {
	g    *Node
	kind string
}

// elements makes the nodes, the elements and the properties: the elements are those of the groups of the properties
// (a group given twice: the last), numbered in the order of GiD, and the nodes those of the elements.
func (b *builder) elements(general *Node) {
	of := map[int]assigned{}
	for _, kind := range propertyKinds {
		for _, g := range b.groups(kind) {
			for _, id := range b.group(g).Elements {
				if _, ok := b.mesh.Elements[id]; !ok {
					fail("element %d of the group %q is not in the mesh", id, g.Attrs["n"])
				}
				of[id] = assigned{g, kind}
			}
		}
	}
	if len(of) == 0 {
		fail("no element has properties: assign Bars, Shells, 2D continuum, Revolution solids or Solids to the groups of the model, and mesh it")
	}
	ids := make([]int, 0, len(of))
	for id := range of {
		ids = append(ids, id)
	}
	sort.Ints(ids)
	b.elemIndex, b.elemType, b.nodeIndex = map[int]int{}, map[int]string{}, map[int]int{}
	var nodeIDs []int
	for _, id := range ids {
		for _, n := range b.mesh.Elements[id].Nodes {
			if _, ok := b.nodeIndex[n]; !ok {
				if _, ok := b.mesh.Nodes[n]; !ok {
					fail("node %d of element %d is not in the mesh", n, id)
				}
				b.nodeIndex[n] = -1
				nodeIDs = append(nodeIDs, n)
			}
		}
	}
	sort.Ints(nodeIDs)
	nodes := make([][]float64, len(nodeIDs))
	for i, n := range nodeIDs {
		b.nodeIndex[n] = i
		p := b.mesh.Nodes[n]
		if b.dim == 2 {
			if p[2] != 0 {
				fail("node %d is not in the plane z = 0: a 2D model is drawn in the plane XY", n)
			}
			if b.revolution && p[0] < 0 {
				if p[0] < -1e-9*b.span() {
					fail("node %d has x = %g: a body of revolution turns about the axis Y, and its section is drawn with x ≥ 0", n, p[0])
				}
				p[0] = 0
			}
			nodes[i] = []float64{p[0], p[1]}
		} else {
			nodes[i] = []float64{p[0], p[1], p[2]}
		}
	}
	elements := make([][]int, len(ids))
	for k, id := range ids {
		b.elemIndex[id] = k
		e := b.mesh.Elements[id]
		a := of[id]
		b.elemType[id] = b.fem(a.kind, a.g, e)
		conn := make([]int, len(e.Nodes))
		for i, n := range e.Nodes {
			conn[i] = b.nodeIndex[n]
		}
		elements[k] = conn
	}
	b.model["nodes"] = nodes
	b.model["elements"] = elements
	b.nodeIDs, b.elemIDs = nodeIDs, ids
	switch {
	case b.revolution:
		b.model["planeType"] = "axisymmetric"
	case b.dim == 2 && b.groups("plane") != nil:
		b.model["planeType"] = or(general.value("planeType"), "planeStress")
	}
	b.nodeSets, b.elemSets = map[string][]int{}, map[string][]int{}
	b.properties(of)
}

// span is the largest side of the box of the mesh.
func (b *builder) span() float64 {
	low, high := [3]float64{math.Inf(1), math.Inf(1), math.Inf(1)}, [3]float64{math.Inf(-1), math.Inf(-1), math.Inf(-1)}
	for _, p := range b.mesh.Nodes {
		for c := range 3 {
			low[c], high[c] = min(low[c], p[c]), max(high[c], p[c])
		}
	}
	return max(high[0]-low[0], high[1]-low[1], high[2]-low[2])
}

// properties: an entry for each group and type of element, after the materials and the sections.
func (b *builder) properties(of map[int]assigned) {
	materials, sections := map[string]any{}, map[string]any{}
	usedMaterial, usedSection := map[string]bool{}, map[string]bool{}
	var props []any
	first := ""
	for _, kind := range propertyKinds {
		for _, g := range b.groups(kind) {
			byType := map[string][]int{}
			var types []string
			for _, id := range b.group(g).Elements {
				if a := of[id]; a.g != g {
					continue // given later to another group
				}
				t := b.elemType[id]
				if byType[t] == nil {
					types = append(types, t)
				}
				byType[t] = append(byType[t], b.elemIndex[id])
			}
			if len(types) == 0 {
				b.warn("the group %q of %s has no elements of its own (mesh it, or another group took them)", g.Attrs["n"], kind)
				continue
			}
			for _, t := range types {
				name := g.Attrs["n"]
				if len(types) > 1 {
					name += " (" + t + ")"
				}
				elems := byType[t]
				sort.Ints(elems)
				b.elemSets[name] = elems
				p := map[string]any{"elements": name, "elemType": t}
				if first == "" {
					first = t
				}
				mat := g.value("material")
				if mat == "" {
					fail("%s has no material", where(g))
				}
				p["material"] = mat
				usedMaterial[mat] = true
				switch kind {
				case "bars":
					sec := g.value("section")
					if sec == "" {
						fail("%s has no section", where(g))
					}
					p["section"] = sec
					usedSection[sec] = true
					if t == "FRAME3D" {
						if o := direction(g); o != nil {
							p["orientation"] = o
						}
					}
					if n := number(g, "prestress", 0); n != 0 && b.problem != "thermal" && !strings.HasPrefix(t, "FRAME") {
						b.prestressed(g)
						p["prestress"] = n
					}
					if d := number(g, "divisions", 0); d > 0 && strings.HasPrefix(t, "FRAME") {
						p["divisions"] = int(d)
					}
					if strings.HasPrefix(t, "FRAME") {
						if r := b.releases(g); r != nil {
							p["releases"] = r
						}
					}
					b.plasticHinges(g, t, p)
					if only := g.value("only"); strings.HasPrefix(t, "TRUSS") && (only == "tension" || only == "compression") {
						p["only"] = only
					}
				case "shells", "membranes", "plane":
					thickness := number(g, "thickness", 0)
					if thickness <= 0 && kind != "plane" {
						fail("the %s of %s need a thickness", kind, where(g))
					}
					if thickness > 0 && !b.revolution {
						sec := fmt.Sprintf("t=%g", thickness)
						sections[sec] = map[string]any{"t": thickness}
						p["section"] = sec
					}
					if kind != "plane" {
						if o := direction(g); o != nil {
							p["orientation"] = o
						}
					}
					if warp, weft := number(g, "prestress_warp", 0), number(g, "prestress_weft", 0); kind == "membranes" && (warp != 0 || weft != 0) {
						p["prestress"] = []float64{warp, weft}
					}
				}
				if kind != "bars" && kind != "membranes" {
					b.plasticity(mat, p)
				}
				props = append(props, p)
			}
		}
	}
	b.model["elemType"] = first
	b.model["properties"] = props
	for _, m := range b.blocks("material") {
		name := m.Attrs["name"]
		if !usedMaterial[name] {
			continue
		}
		delete(usedMaterial, name)
		// what the tree shows of the Material and its Type is what is read: it keeps the values of the others hidden
		if usual := usualName(m.value("usual")); usual != "" {
			if m.value("rho") == "" {
				materials[name] = usual
			} else { // a mass scaled, say
				materials[name] = map[string]any{"usual": usual, "rho": number(m, "rho", 0)}
			}
			continue
		}
		keys := []string{"E", "nu", "rho", "alpha", "k", "c", "fy"}
		switch kind := m.value("kind"); {
		case b.dim != 3: // the tree hides Type and E2 in 2D
		case kind == "orthotropic":
			keys = append(keys, "E2", "G")
		case kind == "fabric": // of membranes: no plasticity
			keys = []string{"E", "E2", "nu", "G", "rho", "alpha", "k", "c"}
		case kind == "": // a tree from before Type: what it has
			keys = append(keys, "E2", "G")
		}
		mat := map[string]any{}
		for _, k := range keys {
			if v := m.value(k); v != "" {
				mat[k] = number(m, k, 0)
			}
		}
		materials[name] = mat
	}
	for name := range usedMaterial {
		fail("the material %q is not among the materials", name)
	}
	b.model["materials"] = materials
	for _, s := range b.blocks("section") {
		name := s.Attrs["name"]
		if !usedSection[name] {
			continue
		}
		delete(usedSection, name)
		sec := map[string]any{}
		switch shape := or(s.value("shape"), "none"); shape {
		case "rect":
			sec["shape"] = map[string]any{"rect": []float64{positive(s, "b"), positive(s, "h")}}
		case "profile":
			profile := s.value("profile")
			if profile == "" {
				fail("the section %q has no steel profile: choose it", name)
			}
			sec["shape"] = map[string]any{"profile": profile}
		case "circle":
			sec["shape"] = map[string]any{"circle": positive(s, "d")}
		case "tube":
			sec["shape"] = map[string]any{"tube": []float64{positive(s, "d"), positive(s, "t")}}
		}
		for _, k := range []string{"A", "Iz", "Iy", "J", "Zz", "Zy"} {
			if v := number(s, k, 0); v != 0 {
				sec[k] = v
			}
		}
		if len(sec) == 0 {
			fail("the section %q has neither a shape nor an area", name)
		}
		sections[name] = sec
	}
	for name := range usedSection {
		fail("the section %q is not among the sections", name)
	}
	if len(sections) > 0 {
		b.model["sections"] = sections
	}
}

func positive(n *Node, name string) float64 {
	v := number(n, name, 0)
	if v <= 0 {
		fail("%s of %s must be greater than 0", name, where(n))
	}
	return v
}

// vector is a value "x,y,z" (or "x y z"), nil when it is empty or zero.
func vector(n *Node, name string) []float64 {
	v := n.value(name)
	if v == "" {
		return nil
	}
	parts := strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == ' ' || r == ';' })
	if len(parts) != 3 {
		fail("%s of %s must be three numbers: %q", name, where(n), v)
	}
	out := make([]float64, 3)
	zero := true
	for i, p := range parts {
		f, err := strconv.ParseFloat(p, 64)
		if err != nil {
			fail("%s of %s must be three numbers: %q", name, where(n), v)
		}
		out[i] = f
		zero = zero && f == 0
	}
	if zero {
		return nil
	}
	return out
}

// prestressed refuses a prestress where fem does not take it.
func (b *builder) prestressed(g *Node) {
	if b.problem != "structural" || b.kind != "static" || !b.large {
		fail("the prestress of %s needs a static structural analysis with geometry nonlinear: choose it in Analysis", where(g))
	}
}

// releases of the ends of the frames: hinge (all the bending moments), hinge_y, hinge_z (one), semirigid (the stiffness
// of each rotation given), or none.
func (b *builder) releases(g *Node) map[string]any {
	out := map[string]any{}
	for _, end := range []string{"start", "end"} {
		var dofs []string
		switch g.value("release_" + end) {
		case "hinge":
			dofs = []string{"rz"}
			if b.dim == 3 {
				dofs = []string{"ry", "rz"}
			}
		case "hinge_y":
			dofs = []string{"ry"}
		case "hinge_z":
			dofs = []string{"rz"}
		case "semirigid":
			k := map[string]any{}
			for _, d := range b.dofsOf([]string{"rx", "ry", "rz"}) {
				if name := "k" + d[1:] + "_" + end; g.value(name) != "" { // empty: rigid
					v := number(g, name, 0)
					if v < 0 {
						fail("%s of %s must be 0 or more", name, where(g))
					}
					k[d] = v
				}
			}
			if len(k) == 0 {
				fail("the semi-rigid %s of %s has no stiffness: give that of some rotation", end, where(g))
			}
			out[end] = k
		}
		if b.dim == 2 && slices.Contains(dofs, "ry") {
			fail("%s: in 2D a frame turns only about z (hinge or hinge_z)", where(g))
		}
		if dofs != nil {
			out[end] = dofs
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// nodes is the set of the nodes of a group in the model, by its name; those that are in no element are left out,
// with a warning.
func (b *builder) nodes(g *Node) string {
	name := g.Attrs["n"]
	if _, ok := b.nodeSets[name]; ok {
		return name
	}
	var list []int
	left := 0
	for _, id := range b.group(g).Nodes {
		if i, ok := b.nodeIndex[id]; ok {
			list = append(list, i)
		} else {
			left++
		}
	}
	if left > 0 {
		b.warn("%d nodes of the group %q are in no element with properties: left out", left, name)
	}
	if len(list) == 0 {
		fail("the group %q has no nodes of the elements of the model (mesh it, or assign its condition to entities that are meshed)", name)
	}
	sort.Ints(list)
	b.nodeSets[name] = slices.Compact(list)
	return name
}

// elements is the set of the elements of a group in the model, by its name.
func (b *builder) elems(g *Node) string {
	name := "elements of " + g.Attrs["n"]
	if _, ok := b.elemSets[name]; ok {
		return name
	}
	var list []int
	for _, id := range b.group(g).Elements {
		if i, ok := b.elemIndex[id]; ok {
			list = append(list, i)
		}
	}
	if len(list) == 0 {
		fail("the group %q has no elements of the model (mesh it, and give it properties)", g.Attrs["n"])
	}
	sort.Ints(list)
	b.elemSets[name] = slices.Compact(list)
	return name
}

var dofs = []string{"ux", "uy", "uz", "rx", "ry", "rz"}

// dofsOf are those of the dimension (and a body of revolution has no rotations).
func (b *builder) dofsOf(names []string) []string {
	if b.dim == 3 {
		return names
	}
	var out []string
	for _, n := range names {
		if n != "uz" && n != "rx" && n != "ry" && n != "fz" && n != "mx" && n != "my" && n != "qz" && n != "gz" && !(b.revolution && (n == "rz" || n == "mz")) {
			out = append(out, n)
		}
	}
	return out
}

// supports: those of the structure and the temperatures held, each only when the problem has it (the tree hides the
// others, and what it hides is ignored).
func (b *builder) supports() {
	var supports, springs, temperatures []any
	mechanics, heat := b.problem != "thermal", b.problem != "structural"
	for _, g := range b.groups("supports") {
		if !mechanics {
			break
		}
		fixed := map[string]float64{}
		for _, d := range b.dofsOf(dofs) {
			if flag(g, "fix_"+d) {
				fixed[d] = number(g, d, 0)
				b.moved = b.moved || fixed[d] != 0
			}
		}
		if len(fixed) == 0 {
			b.warn("the support of the group %q holds nothing", g.Attrs["n"])
			continue
		}
		s := map[string]any{"nodes": b.nodes(g), "fix": fix(fixed, b.dofsOf(dofs))}
		if b.axes(g, s) {
			for d, v := range fixed {
				if v != 0 {
					fail("%s is inclined and gives %s a value: an inclined support only holds at 0", where(g), d)
				}
			}
		}
		supports = append(supports, s)
	}
	for _, g := range b.groupsOn("springs", "point") {
		if !mechanics {
			break
		}
		k := map[string]any{}
		for _, d := range b.dofsOf(dofs) {
			if v := number(g, "k"+d, 0); v != 0 {
				k[d] = v
			}
		}
		if len(k) > 0 {
			s := map[string]any{"nodes": b.nodes(g), "k": k}
			b.axes(g, s)
			springs = append(springs, b.oneWay(g, s)...)
		}
	}
	if mechanics {
		springs = append(springs, b.foundations()...)
	}
	for _, g := range b.groups("temperatures") {
		if !heat {
			break
		}
		t := map[string]any{"nodes": b.nodes(g), "T": number(g, "T", 0)}
		b.function(g, t)
		temperatures = append(temperatures, t)
	}
	if supports != nil {
		b.model["supports"] = supports
	}
	if springs != nil {
		b.model["springs"] = springs
	}
	if temperatures != nil {
		b.model["temperatures"] = temperatures
	}
}

// axes gives a support or a spring its local axes, if the group has them: in 3D two vectors, or the angle about z.
func (b *builder) axes(g *Node, s map[string]any) bool {
	chosen := g.value("axes")
	if chosen == "global" {
		return false
	}
	if b.dim == 3 && chosen != "angle" {
		x, y := vector(g, "axis_x"), vector(g, "axis_y")
		if (x == nil) != (y == nil) {
			fail("%s has only one of its two local axes: give Local x and Local y", where(g))
		}
		if x == nil && chosen == "vectors" {
			fail("%s has its axes by vectors, which are not given: Local x and Local y", where(g))
		}
		if x != nil {
			s["axes"] = map[string]any{"x": x, "y": y}
			return true
		}
	}
	if a := number(g, "angle", 0); a != 0 && chosen != "vectors" {
		s["angle"] = a
		return true
	}
	return false
}

// direction is the orientation given to a bar, a shell or a membrane (nil: the automatic one).
func direction(g *Node) []float64 {
	chosen := g.value("axes")
	if chosen == "automatic" {
		return nil
	}
	o := vector(g, "orientation")
	if o == nil && chosen == "direction" {
		fail("%s has its axes by a direction, which is not given: a vector x,y,z", where(g))
	}
	return o
}

// lineHinges are the lines along which the shells turn.
func (b *builder) lineHinges() {
	var out []any
	for _, g := range b.groups("line_hinges") {
		if b.dim != 3 || b.problem == "thermal" {
			break
		}
		h := map[string]any{"nodes": b.nodes(g)}
		if k := number(g, "k", 0); k < 0 {
			fail("k of %s must be 0 or more", where(g))
		} else if k > 0 {
			h["k"] = k
		}
		if leaf := g.value("leaf"); leaf != "" {
			if b.mesh.Groups[leaf] == nil {
				fail("the shells that turn of %s, %q, are not a group with a condition (give it the properties of its shells)", where(g), leaf)
			}
			h["elements"] = b.elems(&Node{Tag: "group", Attrs: map[string]string{"n": leaf}})
		}
		out = append(out, h)
	}
	if out != nil {
		b.model["lineHinges"] = out
	}
}

// fix is "fixed" or "pinned" when it is so, or the DOFs with their values.
func fix(fixed map[string]float64, all []string) any {
	zero := true
	for _, v := range fixed {
		zero = zero && v == 0
	}
	translations, allTranslations := 0, 0 // held, and of the dimension (2 in 2D, where all is ux uy rz)
	for _, d := range all {
		if d[0] != 'u' {
			continue
		}
		allTranslations++
		if _, ok := fixed[d]; ok {
			translations++
		}
	}
	if zero && len(fixed) == len(all) {
		return "fixed"
	}
	if zero && translations == len(fixed) && translations == allTranslations {
		return "pinned"
	}
	if zero {
		var list []string
		for _, d := range all {
			if _, ok := fixed[d]; ok {
				list = append(list, d)
			}
		}
		return list
	}
	out := map[string]any{}
	for d, v := range fixed {
		out[d] = v
	}
	return out
}

// function adds to a load its time function and its case, if the group gives them.
// varies: the analysis follows the loads in time.
func (b *builder) varies() bool {
	return b.kind == "transient" || b.kind == "thermalTransient" || b.kind == "thermomechanical"
}

// function names the time function of a load, in an analysis that follows time (in the others the tree hides it).
func (b *builder) function(g *Node, load map[string]any) {
	if f := g.value("function"); f != "" && b.varies() {
		if !b.functions[f] {
			fail("%s names the function %q, which is not among the time functions", where(g), f)
		}
		load["function"] = f
		b.usedFunctions[f] = true
	}
}

func (b *builder) caseOf(g *Node, load map[string]any) {
	if c := g.value("case"); c != "" {
		if !b.cases[c] {
			fail("%s names the load case %q, which is not among the load cases", where(g), c)
		}
		load["case"] = c
		b.usedCases[c] = true
	}
	b.function(g, load)
	if flag(g, "follower") && b.large { // as the tree: only with large displacements
		load["follower"] = true
	}
	if flag(g, "fixed") && (b.kind == "static" && (b.large || b.plastic) || b.kind == "buckling") { // as the tree
		load["fixed"] = true
	}
}

// components are the values of those names that are not 0.
func components(g *Node, names []string) map[string]any {
	out := map[string]any{}
	for _, k := range names {
		if v := number(g, k, 0); v != 0 {
			out[k] = v
		}
	}
	return out
}

// alike names the case, the function and whether it is constant of a load of self weight.
func alike(load map[string]any) string {
	return fmt.Sprint(load["case"], "\x00", load["function"], "\x00", load["fixed"])
}

// selfWeight is the weight of the elements of its groups, with the gravity of Problem; nodal tells that there are masses on
// nodes, which weigh when it is of all the elements.
func (b *builder) selfWeight(nodal bool) {
	if b.problem == "thermal" {
		return
	}
	general := b.tree.find("container", "general")
	g, to := number(general, "gravity", 9.81), []float64{number(general, "gravity_nx", 0), number(general, "gravity_ny", 0), number(general, "gravity_nz", 0)}
	if b.dim == 2 {
		to[2] = 0 // hidden
	}
	l := math.Sqrt(to[0]*to[0] + to[1]*to[1] + to[2]*to[2])
	if l == 0 { // downwards
		to[b.dim-1], l = -1, 1
	}
	weighed, all := map[string]bool{}, false
	// the loads of groups that make up the whole model, between them, are one: with the masses of the nodes
	type part struct {
		loads []map[string]any
		n     int
		twice bool
	}
	parts := map[string]*part{}
	for _, group := range b.groups("self_weight") {
		if g == 0 {
			break
		}
		acceleration := make([]float64, b.dim)
		for i := range acceleration {
			if to[i] != 0 {
				acceleration[i] = g * to[i] / l
			}
		}
		load := map[string]any{"gravity": acceleration}
		b.caseOf(group, load)
		name := b.elems(group)
		for _, k := range b.elemSets[name] {
			key := fmt.Sprintf("%v %d", load["case"], k)
			if weighed[key] {
				if p := parts[alike(load)]; p != nil {
					p.twice = true
				}
				b.warn("elements of the group %q have their self weight twice: it is added up", group.Attrs["n"])
				break
			}
		}
		for _, k := range b.elemSets[name] {
			weighed[fmt.Sprintf("%v %d", load["case"], k)] = true
		}
		if len(b.elemSets[name]) == len(b.elemIDs) {
			all = true // with the masses of the nodes
		} else {
			key := alike(load)
			if parts[key] == nil {
				parts[key] = &part{}
			}
			p := parts[key]
			p.loads, p.n = append(p.loads, load), p.n+len(b.elemSets[name])
			load["elements"] = name
		}
		b.loads = append(b.loads, load)
	}
	for _, p := range parts {
		if p.n != len(b.elemIDs) || p.twice {
			continue
		}
		all = true
		delete(p.loads[0], "elements")
		b.loads = slices.DeleteFunc(b.loads, func(l any) bool {
			m, ok := l.(map[string]any)
			return ok && slices.ContainsFunc(p.loads[1:], func(o map[string]any) bool {
				return m["elements"] == o["elements"] && m["gravity"] != nil && alike(m) == alike(o)
			})
		})
	}
	if len(weighed) == 0 {
		return
	}
	if nodal && !all {
		b.warn("the weight of Masses (but of those on bars) is not in the self weight, which is not of all the elements: give it to all of them, or give that weight as loads")
	}
	if gravity := b.tree.find("container", "gravity"); gravity != nil && flag(gravity, "active") {
		b.warn("the model has both Self weight and Gravity: the weight is added up")
	}
}

func (b *builder) add(load map[string]any, g *Node) {
	b.caseOf(g, load)
	b.loads = append(b.loads, load)
}

func (b *builder) structuralLoads() {
	if b.problem == "thermal" {
		return
	}
	for _, g := range b.groups("point_loads") {
		if c := components(g, b.dofsOf([]string{"fx", "fy", "fz", "mx", "my", "mz"})); len(c) > 0 {
			c["nodes"] = b.nodes(g)
			b.add(c, g)
		}
	}
	for _, g := range b.groups("bar_loads") {
		if c := components(g, b.dofsOf([]string{"qx", "qy", "qz"})); len(c) > 0 {
			c["elements"] = b.elems(g)
			if g.value("axes") == "local" {
				c["axes"] = "local"
			}
			b.add(c, g)
		}
	}
	for _, g := range b.groups("shell_loads") {
		if g.value("kind") == "hydrostatic" {
			b.add(map[string]any{"elements": b.elems(g), "hydrostatic": b.hydrostatic(g, true)}, g)
			continue
		}
		if p := number(g, "p", 0); p != 0 {
			b.add(map[string]any{"elements": b.elems(g), "p": p}, g)
		}
		if c := components(g, []string{"qx", "qy", "qz"}); len(c) > 0 {
			c["elements"] = b.elems(g)
			b.add(c, g)
		}
	}
	for _, g := range b.groups("boundary_loads") {
		if g.value("kind") == "hydrostatic" {
			b.add(map[string]any{"boundary": b.nodes(g), "hydrostatic": b.hydrostatic(g, false)}, g)
			continue
		}
		if p := number(g, "p", 0); p != 0 {
			b.add(map[string]any{"boundary": b.nodes(g), "p": p}, g)
		}
		if c := components(g, b.dofsOf([]string{"qx", "qy", "qz"})); len(c) > 0 {
			c["boundary"] = b.nodes(g)
			b.add(c, g)
		}
	}
	for _, g := range b.groups("temperature_change") {
		if c := components(g, []string{"dT", "dTy", "dTz"}); len(c) > 0 {
			c["elements"] = b.elems(g)
			b.add(c, g)
		}
	}
	for _, g := range b.groups("rotation") {
		if !b.revolution || b.problem != "structural" || b.kind != "static" { // as the tree
			break
		}
		if rpm := number(g, "rpm", 0); rpm != 0 {
			b.add(map[string]any{"spin": rpm * math.Pi / 30, "elements": b.elems(g)}, g)
		} else {
			b.warn("the rotation of the group %q has no speed", g.Attrs["n"])
		}
	}
	b.selfWeight(b.masses())
	if gravity := b.tree.find("container", "gravity"); gravity != nil && flag(gravity, "active") {
		g := []float64{number(gravity, "gx", 0), number(gravity, "gy", 0), number(gravity, "gz", 0)}[:b.dim]
		load := map[string]any{"gravity": g}
		b.caseOf(gravity, load)
		b.loads = append(b.loads, load)
	}
}

func (b *builder) thermalLoads() {
	if b.problem == "structural" {
		return
	}
	for _, g := range b.groups("nodal_heat") {
		if q := number(g, "Q", 0); q != 0 {
			b.add(map[string]any{"nodes": b.nodes(g), "Q": q}, g)
		}
	}
	for _, g := range b.groups("heat_flux") {
		if q := number(g, "q", 0); q != 0 {
			b.add(map[string]any{"boundary": b.nodes(g), "q": q}, g)
		}
	}
	for _, g := range b.groups("convection") {
		h := number(g, "h", 0)
		if h <= 0 {
			fail("the convection of %s needs h > 0", where(g))
		}
		b.add(map[string]any{"boundary": b.nodes(g), "h": h, "Tinf": number(g, "Tinf", 0)}, g)
	}
	for _, g := range b.groups("heat_generation") {
		if q := number(g, "qv", 0); q != 0 {
			b.add(map[string]any{"elements": b.elems(g), "qv": q}, g)
		}
	}
}

func (b *builder) loadCases() {
	// the combinations first: the cases they name are used
	var combos []any
	if c := b.tree.find("container", "combinations"); c != nil {
		for _, rule := range []string{"ULS", "SLS", "SLSfrequent", "SLSquasiPermanent"} {
			if flag(c, rule) {
				combos = append(combos, map[string]any{"rule": rule})
			}
		}
	}
	for _, c := range b.blocks("combination") {
		if !flag(c, "active") {
			continue
		}
		factors := map[string]any{}
		for _, part := range strings.FieldsFunc(c.value("factors"), func(r rune) bool { return r == ',' || r == ';' || r == '\n' }) {
			name, value, ok := strings.Cut(part, ":")
			if !ok {
				name, value, ok = strings.Cut(part, "=")
			}
			name = strings.TrimSpace(name)
			f, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
			if !ok || err != nil || name == "" {
				fail("the factors of the combination %q are written case: factor, separated by commas (G: 1.35, Q: 1.5): %q", c.Attrs["name"], part)
			}
			if !b.usedCases[name] {
				fail("the combination %q names the load case %q, which no load has", c.Attrs["name"], name)
			}
			factors[name] = f
		}
		if len(factors) == 0 {
			fail("the combination %q has no factors", c.Attrs["name"])
		}
		combos = append(combos, map[string]any{"name": c.Attrs["name"], "factors": factors})
	}
	if combos != nil {
		b.model["combinations"] = combos
	}
	cases := map[string]any{}
	for _, c := range b.blocks("case") {
		if !b.usedCases[c.Attrs["name"]] {
			continue
		}
		kind := or(c.value("type"), "permanent")
		entry := map[string]any{"type": kind}
		if kind == "variable" {
			for _, k := range []string{"psi0", "psi1", "psi2"} {
				if c.value(k) != "" {
					entry[k] = number(c, k, 0)
				}
			}
		}
		if g := c.value("group"); g != "" {
			entry["group"] = g
		}
		cases[c.Attrs["name"]] = entry
	}
	if len(cases) > 0 {
		b.model["loadCases"] = cases
	}
}

func (b *builder) timeFunctions() {
	out := map[string]any{}
	for _, f := range b.blocks("function") {
		name := f.Attrs["name"]
		if !b.usedFunctions[name] {
			continue
		}
		switch kind := or(f.value("type"), "table"); kind {
		case "table":
			var t, v []float64
			for _, row := range strings.FieldsFunc(f.value("table"), func(r rune) bool { return r == ';' || r == '\n' }) {
				nums := strings.FieldsFunc(row, func(r rune) bool { return r == ' ' || r == ',' || r == '\t' })
				if len(nums) == 0 {
					continue
				}
				if len(nums) != 2 {
					fail("each row of the table of the function %q is a time and a value: %q", name, row)
				}
				a, err1 := strconv.ParseFloat(nums[0], 64)
				c, err2 := strconv.ParseFloat(nums[1], 64)
				if err1 != nil || err2 != nil {
					fail("the table of the function %q has %q, which is not two numbers", name, row)
				}
				t, v = append(t, a), append(v, c)
			}
			if len(t) < 2 {
				fail("the table of the function %q needs two rows at least (time value; time value)", name)
			}
			out[name] = map[string]any{"type": "table", "t": t, "v": v}
		case "harmonic":
			out[name] = map[string]any{"type": "harmonic", "frequency": number(f, "frequency", 1), "phase": number(f, "phase", 0)}
		case "step":
			out[name] = map[string]any{"type": "step", "t0": number(f, "t0", 0)}
		case "ramp":
			out[name] = map[string]any{"type": "ramp", "t0": number(f, "t0", 0), "t1": number(f, "t1", 1)}
		default:
			fail("the function %q has the type %q", name, kind)
		}
	}
	if len(out) > 0 {
		b.model["functions"] = out
	}
}

func (b *builder) analysis() {
	a := b.tree.find("container", "analysis")
	kind := or(a.value("type"), "static")
	out := map[string]any{"type": kind}
	set := func(key string, def float64) {
		if v := a.value(key); v != "" {
			if x := number(a, key, def); x != def {
				out[key] = x
			}
		}
	}
	integer := func(key string) {
		if v := number(a, key, 0); v > 0 {
			out[key] = int(v)
		}
	}
	structural := b.problem == "structural"
	if structural {
		integer("frameDivisions")
		if flag(a, "shearDeformation") {
			out["shearDeformation"] = true
		}
	}
	if s := or(a.value("solver"), "auto"); s != "auto" {
		out["solver"] = s
	}
	if (b.large || b.plastic) && !b.explicit { // (the explicit method has no iterations)
		if b.tensile {
			out["maxIterations"] = 400
		}
		integer("maxIterations")
		if t := number(a, "tolerance", 0); t > 0 {
			out["tolerance"] = t
		}
	}
	switch kind {
	case "static":
		if structural && a.value("geometry") == "nonlinear" {
			out["geometry"] = "nonlinear"
		}
		if b.large || b.plastic {
			integer("increments")
			collapse := b.plastic && flag(a, "collapse")
			if collapse {
				out["collapse"] = true
			}
			switch control := or(a.value("control"), "auto"); {
			case control == "arcLength":
				out["control"] = "arcLength"
			case control == "load" && collapse:
				fail("Up to collapse follows the path by arc length: choose Control auto or arcLength in Analysis")
			case b.plastic && (control == "load" || !collapse && (b.moved || b.model["contacts"] != nil)):
				out["control"] = "load"
			}
		}
	case "modal", "buckling":
		integer("modes")
		if kind == "modal" && a.value("mass") == "lumped" {
			out["mass"] = "lumped"
		}
	case "transient", "thermalTransient", "thermomechanical":
		dt, steps := number(a, "dt", 0), number(a, "steps", 0)
		if dt <= 0 || steps < 1 {
			fail("a %s analysis needs a time step dt > 0 and steps ≥ 1", kind)
		}
		out["dt"], out["steps"] = dt, int(steps)
		switch kind {
		case "transient":
			if a.value("geometry") == "nonlinear" {
				out["geometry"] = "nonlinear"
			}
			switch a.value("method") {
			case "modal":
				out["method"] = "modal"
				integer("modes")
			case "explicit": // central differences, which follow the geometry nonlinear only, with the mass lumped
				out["method"], out["geometry"] = "explicit", "nonlinear"
				if f := strings.TrimSpace(a.value("motion")); f != "" {
					out["motion"] = f
				}
			}
			if a.value("mass") == "lumped" && a.value("method") != "explicit" {
				out["mass"] = "lumped"
			}
			b.damping(a, out)
		default:
			out["T0"] = number(a, "T0", 20)
			set("theta", 1)
			if kind == "thermomechanical" {
				out["Tref"] = number(a, "Tref", 20)
				if a.value("mechanics") == "dynamic" {
					out["mechanics"] = "dynamic"
				}
			}
		}
		every := b.every()
		if every == 0 {
			every = max(1, int(steps)/20) // twenty states
		}
		var times []float64
		for k := every; k <= int(steps); k += every {
			times = append(times, round(float64(k)*dt))
		}
		if int(steps)%every != 0 { // and the last
			times = append(times, round(float64(int(steps))*dt))
		}
		b.model["output"] = map[string]any{"fields": times}
	default:
		fail("the analysis %q cannot be calculated from GiD", kind)
	}
	if c := a.value("combination"); c != "" && kind == "static" {
		out["combination"] = c
	}
	b.imperfection(a, out)
	b.model["analysis"] = out
}

func (b *builder) damping(a *Node, out map[string]any) {
	switch a.value("damping") {
	case "ratio":
		out["damping"] = map[string]any{"ratio": number(a, "ratio", 0.02)}
	case "rayleigh":
		out["damping"] = map[string]any{"rayleigh": map[string]any{"f1": number(a, "f1", 1), "xi1": number(a, "xi1", 0.02),
			"f2": number(a, "f2", 10), "xi2": number(a, "xi2", 0.02)}}
	}
}

// round takes the noise of k·dt away (0.30000000000000004 → 0.3).
func round(t float64) float64 {
	r, _ := strconv.ParseFloat(strconv.FormatFloat(t, 'g', 12, 64), 64)
	if math.IsNaN(r) {
		return t
	}
	return r
}

// every is Results every (steps), in Output results, or in Analysis in projects before 0.23; 0: automatic.
func (b *builder) every() int {
	for _, container := range []string{"output", "analysis"} {
		if c := b.tree.find("container", container); c.value("results_every") != "" {
			return max(0, int(number(c, "results_every", 0)))
		}
	}
	return 0
}

// without are the results that Output results leaves out: its values out_… that are No. Those hidden have nothing to
// leave out.
func (b *builder) without() []string {
	var out []string
	if c := b.tree.find("container", "output"); c != nil {
		for _, v := range c.all("value", "") {
			if name, ok := strings.CutPrefix(v.Attrs["n"], "out_"); ok && v.Attrs["v"] == "0" {
				out = append(out, name)
			}
		}
	}
	return out
}

func (b *builder) run() Run {
	out := Run{Every: b.every(), Without: b.without()}
	if r := b.tree.find("container", "run"); r != nil {
		out.MaxMemoryMB, out.TimeoutMin, out.ResultsSet = int(number(r, "max_memory", 0)), number(r, "timeout", 0), flag(r, "results_set")
	}
	return out
}

// contacts makes the pairs of contact: the groups of Contact surfaces of each pair, by their role, as its slave and
// master (or its self surface), with the values of the pair. A surface of shells is their elements; one of the
// continuum the free sides or faces on its nodes, of the elements of its body if one is given.
func (b *builder) contacts() {
	roles := map[string]map[string][]*Node{} // pair → role → groups
	var order []string
	for _, g := range b.groups("contact_surfaces") {
		pair, role := g.value("pair"), or(g.value("role"), "slave")
		if pair == "" {
			fail("%s has no contact pair: create one in Contact ▸ Pairs", where(g))
		}
		if roles[pair] == nil {
			roles[pair] = map[string][]*Node{}
			order = append(order, pair)
		}
		roles[pair][role] = append(roles[pair][role], g)
	}
	if len(order) == 0 {
		return
	}
	pairs := map[string]*Node{}
	for _, p := range b.blocks("pair") {
		pairs[p.Attrs["name"]] = p
	}
	var out []any
	for _, name := range order {
		p := pairs[name]
		if p == nil {
			fail("the contact pair %q of the contact surfaces is not among the pairs of Contact", name)
		}
		r := roles[name]
		c := map[string]any{}
		switch {
		case len(r["self"]) > 0 && (len(r["slave"]) > 0 || len(r["master"]) > 0):
			fail("the contact pair %q has a self surface and slave or master ones: self contact is of one surface alone", name)
		case len(r["self"]) > 0:
			c["self"] = b.contactSurface(name, "self", r["self"])
		case len(r["slave"]) == 0 || len(r["master"]) == 0:
			fail("the contact pair %q needs a slave surface and a master one (or a self surface)", name)
		default:
			c["slave"] = b.contactSurface(name, "slave", r["slave"])
			c["master"] = b.contactSurface(name, "master", r["master"])
		}
		if m := or(p.value("method"), "auto"); m != "auto" && !b.explicit { // (the tree hides it: the explicit method has its own penalty)
			c["method"] = m
		}
		if f := number(p, "friction", 0); f != 0 {
			if f < 0 {
				fail("the friction of the contact pair %q must be 0 or more", name)
			}
			c["friction"] = f
		}
		for _, k := range []string{"search", "penalty", "wear", "gapConductivity"} {
			if k == "penalty" && b.explicit {
				continue
			}
			if v := number(p, k, 0); v != 0 {
				if v < 0 {
					fail("%s of the contact pair %q must be positive", k, name)
				}
				c[k] = v
			}
		}
		if h := b.conductance(p); h != nil {
			c["conductance"] = h
		} else if b.problem == "thermal" {
			fail("in a thermal problem the contact pair %q needs a conductance: the heat that goes through it", name)
		}
		if b.problem == "thermal" {
			delete(c, "friction")
			delete(c, "wear")
		}
		out = append(out, c)
	}
	b.model["contacts"] = out
}

// surfaceElements are the elements of a group of a contact surface. GiD gives only its nodes (the condition is on
// nodes): the shells are then those whose nodes are all in it, the surface itself. The faces of solids and the sides of
// the 2D continuum are found by femgo from the nodes.
func (b *builder) surfaceElements(g *Group) []int {
	if len(g.Elements) > 0 || len(g.Nodes) == 0 {
		return g.Elements
	}
	in := make(map[int]bool, len(g.Nodes))
	for _, id := range g.Nodes {
		in[id] = true
	}
	var out []int
	for id, e := range b.mesh.Elements {
		if b.elemType[id] != "SHELL3D" {
			continue
		}
		all := len(e.Nodes) > 0
		for _, n := range e.Nodes {
			all = all && in[n]
		}
		if all {
			out = append(out, id)
		}
	}
	sort.Ints(out)
	return out
}

// imperfection is the shape of linear buckling added to the geometry of a static or transient analysis with geometry
// nonlinear (the explicit method included), as the tree shows it.
func (b *builder) imperfection(a *Node, out map[string]any) {
	if b.problem != "structural" || !b.large || b.kind != "static" && b.kind != "transient" {
		return
	}
	mode := number(a, "imperfectionMode", 0)
	if mode <= 0 {
		return
	}
	if mode != math.Trunc(mode) {
		fail("the mode of the imperfection is a whole number (1 the first shape of buckling): %g", mode)
	}
	amp := number(a, "imperfectionAmplitude", 0)
	if amp == 0 {
		fail("the imperfection of mode %d needs its amplitude: the largest translation of the shape (L/1000 of a column, say)", int(mode))
	}
	imp := map[string]any{"mode": int(mode), "amplitude": amp}
	if a.value("imperfectionOn") == "zone" {
		groups := b.groups("imperfection_zone")
		if len(groups) == 0 {
			fail("the imperfection is on the elements of Imperfection zone (Analysis), which has none: assign it the lines, surfaces or volumes where it goes, or choose The whole model")
		}
		var elems []int
		for _, g := range groups {
			for _, id := range b.group(g).Elements {
				if k, ok := b.elemIndex[id]; ok {
					elems = append(elems, k)
				}
			}
		}
		if len(elems) == 0 {
			fail("Imperfection zone has no elements of the model: its lines, surfaces or volumes are not meshed, or have no properties")
		}
		sort.Ints(elems)
		b.elemSets["imperfection zone"] = slices.Compact(elems)
		imp["elements"] = "imperfection zone"
	}
	out["imperfection"] = imp
}

// contactSurface is the surface of a role of a pair, from its groups.
func (b *builder) contactSurface(pair, role string, groups []*Node) map[string]any {
	name := fmt.Sprintf("contact %s %s", pair, role)
	var shells, others []int
	var bodies []*Node
	for _, g := range groups {
		for _, id := range b.surfaceElements(b.group(g)) {
			k, ok := b.elemIndex[id]
			if !ok {
				continue
			}
			if b.elemType[id] == "SHELL3D" {
				shells = append(shells, k)
			} else {
				others = append(others, k)
			}
		}
		if body := g.value("body"); body != "" {
			bodies = append(bodies, &Node{Tag: "group", Attrs: map[string]string{"n": body}})
		}
	}
	if len(shells) > 0 {
		if len(bodies) > 0 {
			fail("the %s surface of the contact pair %q is of shells: it has no body", role, pair)
		}
		sort.Ints(shells)
		b.elemSets[name] = slices.Compact(shells)
		return map[string]any{"elements": name}
	}
	var list []int
	for _, g := range groups {
		for _, id := range b.group(g).Nodes {
			if i, ok := b.nodeIndex[id]; ok {
				list = append(list, i)
			}
		}
	}
	if len(list) == 0 {
		fail("the %s surface of the contact pair %q has no nodes of the elements of the model (mesh it)", role, pair)
	}
	sort.Ints(list)
	b.nodeSets[name] = slices.Compact(list)
	out := map[string]any{"boundary": name}
	if len(bodies) > 0 {
		var elems []int
		for _, g := range bodies {
			if b.mesh.Groups[g.Attrs["n"]] == nil {
				fail("the body %q of the %s surface of the contact pair %q is not a group with a condition (give it the properties of its elements)", g.Attrs["n"], role, pair)
			}
			for _, id := range b.group(g).Elements {
				if k, ok := b.elemIndex[id]; ok {
					elems = append(elems, k)
				}
			}
		}
		if len(elems) == 0 {
			fail("the body of the %s surface of the contact pair %q has no elements of the model", role, pair)
		}
		sort.Ints(elems)
		set := name + " body"
		b.elemSets[set] = slices.Compact(elems)
		out["elements"] = set
	}
	return out
}

// conductance is that of a pair: a number, or a table "pressure h; pressure h; …"; nil when not given.
func (b *builder) conductance(p *Node) any {
	v := strings.TrimSpace(p.value("conductance"))
	if v == "" {
		return nil
	}
	if f, err := strconv.ParseFloat(strings.ReplaceAll(v, ",", "."), 64); err == nil {
		if f <= 0 {
			fail("the conductance of the contact pair %q must be positive", p.Attrs["name"])
		}
		return f
	}
	var table []any
	for _, row := range strings.FieldsFunc(v, func(r rune) bool { return r == ';' || r == '\n' }) {
		f := strings.Fields(row)
		if len(f) != 2 {
			fail("each row of the conductance of the contact pair %q is a pressure and h: %q", p.Attrs["name"], row)
		}
		pr, e1 := strconv.ParseFloat(f[0], 64)
		h, e2 := strconv.ParseFloat(f[1], 64)
		if e1 != nil || e2 != nil {
			fail("the conductance of the contact pair %q has %q, which is not two numbers", p.Attrs["name"], row)
		}
		table = append(table, []float64{pr, h})
	}
	return table
}
