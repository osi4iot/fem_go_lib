package fem

import (
	"slices"
	"strconv"
)

// Groups (fem/FORMAT.md §3.1): a group is a part of the mesh with a name, as those of a mesher: its nodes, its elements,
// and the lines and the faces of the mesh in it that are not elements of the model. What is done to the structure names
// the group, whichever of them it acts on, so that its data are found, and changed, by the group.

// part is a line or a surface that a group holds something on: a bar, a shell or an element of the 2D continuum of the
// model (elem), or a line or a face of a group (elem −1).
type part struct {
	elem  int
	nodes []int // its ends or corners, then the middles
	line  bool
}

// selectorOf reads the sets and the groups of a model whose mesh is read.
func (m *Model) selectorOf(o *object) *selector {
	s := newSelector(m, readSets(o, "sets"), readSets(o, "elementSets"))
	s.groups = readSets(o, "groups")
	s.partLists = map[string][]part{}
	for _, name := range stringKeys(s.groups) {
		g := newObject("groups."+name, s.groups[name], o.e)
		if g.m == nil {
			continue
		}
		if name == "all" {
			o.e.add(g.path, `"all" is every node or element: give the group another name`)
		}
		s.partLists[name] = append(m.readParts(g, "lines", 2, 3), m.readParts(g, "faces", 3, 4, 6, 8, 9)...)
		g.used["nodes"], g.used["elements"] = true, true
		g.done()
	}
	return s
}

// readParts reads the lines or the faces of a group, which have one of those numbers of nodes.
func (m *Model) readParts(g *object, key string, sizes ...int) (out []part) {
	for i, v := range g.array(key) {
		path := g.at(key) + "[" + strconv.Itoa(i) + "]"
		list, ok := v.([]any)
		if !ok || !slices.Contains(sizes, len(list)) {
			g.e.add(path, "must be its nodes, the corners first: %v of them", sizes)
			continue
		}
		nodes := make([]int, len(list))
		for j, x := range list {
			if nodes[j], ok = toIndex(x); !ok || nodes[j] < 0 || nodes[j] >= len(m.Nodes) {
				g.e.add(path, "%v is not a node of the model (%d, from 0)", x, len(m.Nodes))
				break
			}
		}
		if ok {
			out = append(out, part{-1, nodes, key == "lines"})
		}
	}
	return out
}

// group is a group by its name, nil if there is none.
func (s *selector) group(name string) map[string]any {
	g, _ := s.groups[name].(map[string]any)
	return g
}

// ofGroup are the nodes or the elements of a group; its nodes are those of its elements, lines and faces when it has none given.
func (s *selector) ofGroup(path, name string, e *errorList, nodes bool) []int {
	g := s.group(name)
	if !nodes {
		if g["elements"] == nil {
			e.add(path, "the group %q has no elements of the model", name)
			return nil
		}
		return s.resolve(path, g["elements"], e, false)
	}
	if g["nodes"] != nil {
		return s.resolve(path, g["nodes"], e, true)
	}
	out := []int{}
	if g["elements"] != nil {
		for _, k := range s.resolve(path, g["elements"], e, false) {
			out = append(out, s.m.elems[k].nodes...)
		}
	}
	for _, p := range s.partLists[name] {
		out = append(out, p.nodes...)
	}
	return unique(out)
}

// names are those of a selection that is one or several names, nil if it is not.
func names(v any) []string {
	switch v := v.(type) {
	case string:
		return []string{v}
	case []any:
		out := make([]string, 0, len(v))
		for _, x := range v {
			name, ok := x.(string)
			if !ok {
				return nil
			}
			out = append(out, name)
		}
		return out
	}
	return nil
}

// lined are the names of a selection when all of them are groups with lines or faces of their own.
func (s *selector) lined(v any) []string {
	list := names(v)
	for _, name := range list {
		if s.sets[name] != nil || len(s.partLists[name]) == 0 {
			return nil
		}
	}
	return list
}

// partKey is the same for the sides or the faces with the same corners.
func partKey(nodes []int, line bool) [4]int {
	corners := len(nodes)
	switch {
	case line:
		corners = 2
	case corners == 6:
		corners = 3
	case corners > 4:
		corners = 4
	}
	k := [4]int{-1, -1, -1, -1}
	copy(k[:], nodes[:corners])
	slices.Sort(k[:])
	return k
}

// parts are the lines or the surfaces of what key selects: of a group, its lines and faces and its elements that are
// bars, shells or of the 2D continuum; of any other selection (nodes, or a group with none of them), the free sides and
// faces of the continuum on its nodes. per is "length" (the lines), "area" (the surfaces) or "" (the surfaces if there are
// any, else the lines).
func (s *selector) parts(o *object, key, per string) []part {
	v := o.get(key)
	var all []part
	free := func(v any) {
		c := &object{path: o.path, m: map[string]any{key: v}, used: map[string]bool{}, e: o.e}
		for _, x := range s.boundary(c, key) {
			all = append(all, part{-1, x.nodes, !x.face})
		}
	}
	list := names(v)
	if list == nil {
		free(v)
	}
	for _, name := range list {
		if s.sets[name] != nil || s.group(name) == nil {
			free(name) // (it tells that there is none)
			continue
		}
		before := len(all)
		all = append(all, s.partLists[name]...)
		if elements := s.group(name)["elements"]; elements != nil {
			for _, k := range s.resolve(o.at(key), elements, o.e, false) {
				if el := s.m.elems[k]; solid3Types[el.typ.name] == nil {
					all = append(all, part{k, el.nodes, el.typ.corners == 0})
				}
			}
		}
		if len(all) == before {
			free(name)
		}
	}
	if per == "" {
		per = "length"
		if slices.ContainsFunc(all, func(p part) bool { return !p.line }) {
			per = "area"
		}
	}
	// (a quadratic line or face of a solid that bars or shells lie on is what they are: these are its halves or its four parts)
	keys := map[[4]int]bool{}
	for _, p := range all {
		keys[partKey(p.nodes, p.line)] = true
	}
	covered := func(p part) bool {
		small := splitPart(p.nodes, p.line)
		return p.elem < 0 && small != nil && !slices.ContainsFunc(small, func(nodes []int) bool { return !keys[partKey(nodes, p.line)] })
	}
	seen := map[[4]int]bool{}
	var out []part
	for _, p := range all {
		if k := partKey(p.nodes, p.line); p.line == (per == "length") && !seen[k] && !covered(p) {
			seen[k] = true
			out = append(out, p)
		}
	}
	if len(out) == 0 && len(all) > 0 {
		o.fail(key, "has no %s", map[string]string{"length": "lines", "area": "surfaces"}[per])
	}
	return out
}

// splitPart gives the linear pieces of a quadratic line (3 nodes) or triangle (6), nil of any other.
func splitPart(n []int, line bool) [][]int {
	switch {
	case line && len(n) == 3:
		return [][]int{{n[0], n[2]}, {n[2], n[1]}}
	case !line && len(n) == 6:
		return [][]int{{n[0], n[3], n[5]}, {n[3], n[1], n[4]}, {n[5], n[4], n[2]}, {n[3], n[4], n[5]}}
	}
	return nil
}

// shares are the parts of the length or the area of a part that go to each of its nodes: those of its shape functions,
// and where these give a negative part (the quadrilateral of 8 nodes), those of the diagonal of its mass matrix (Hinton,
// Rock and Zienkiewicz).
func (m *Model) shares(p part) []float64 {
	at := func(i int) vec3 { return m.pos(p.nodes[i]) }
	area := func(i, j, k int) float64 {
		return at(j).add(at(i).scale(-1)).cross(at(k).add(at(i).scale(-1))).norm() / 2
	}
	var parts []float64
	size := 0.0
	switch n := len(p.nodes); {
	case p.line:
		size = at(1).add(at(0).scale(-1)).norm()
		parts = []float64{1. / 2, 1. / 2}
		if n == 3 {
			parts = []float64{1. / 6, 1. / 6, 2. / 3}
		}
	case n == 3:
		size, parts = area(0, 1, 2), []float64{1. / 3, 1. / 3, 1. / 3}
	case n == 6:
		size, parts = area(0, 1, 2), []float64{0, 0, 0, 1. / 3, 1. / 3, 1. / 3}
	case n == 4: // the areas of the four triangles of its sides at each corner, also of one that is not a parallelogram
		out := make([]float64, 4)
		for i := range 4 {
			next, before := (i+1)%4, (i+3)%4
			a := area(before, i, next)
			for _, k := range []int{i, next, before} {
				out[k] += a / 6
			}
		}
		return out
	case n == 8:
		size, parts = area(0, 1, 2)+area(0, 2, 3), []float64{1. / 36, 1. / 36, 1. / 36, 1. / 36, 2. / 9, 2. / 9, 2. / 9, 2. / 9}
	default:
		size, parts = area(0, 1, 2)+area(0, 2, 3), []float64{1. / 36, 1. / 36, 1. / 36, 1. / 36, 1. / 9, 1. / 9, 1. / 9, 1. / 9, 4. / 9}
	}
	out := make([]float64, len(parts))
	for i, f := range parts {
		out[i] = f * size
	}
	return out
}

// readPer reads what a value on a group is per: "length" or "area", or "" when it is not given.
func readPer(c *object) string {
	return c.oneOf("per", "", "length", "area")
}

// readGround reads the springs over a group ({"on": …}): k of each degree of freedom per unit length of its lines or per
// unit area of its surfaces. Along the frames it is a foundation where that is possible (displacements in global axes that
// hold both ways, and small); all else are springs at the nodes, each with its share.
func (m *Model) readGround(c *object, s *selector, has [][6]bool, held map[string]map[int]float64, seen map[[4]int]bool) {
	if m.axisymmetric() {
		c.fail("on", "is per unit length or area, which a body of revolution does not take: give the springs to nodes, for the whole turn")
	}
	values := readStiffness(c, false)
	turned, isTurned := m.readAxes(c)
	if !isTurned {
		c.oneOf("axes", "global", "global")
	}
	signs := readOneWay(c)
	if isTurned && signs != [6]float64{} {
		c.fail("unilateral", "one-way springs are in global axes")
	}
	per := readPer(c)
	ground := s.parts(c, "on", per)
	if len(ground) == 0 || len(values) == 0 {
		return
	}
	per = map[bool]string{true: "length", false: "area"}[ground[0].line]
	at := map[int]float64{}          // of the pieces that are not frames
	onFrames := map[int]float64{}    // and of the frames
	alongFrames := map[int]float64{} // what the frames take along them
	for d, v := range values {
		if d < 3 && !isTurned && signs[d] == 0 && !m.geo.on {
			alongFrames[d] = v
		}
	}
	for _, p := range ground {
		to := at
		if p.elem >= 0 && m.elems[p.elem].typ.kind == kindFrame {
			to = onFrames
			if len(alongFrames) > 0 {
				m.addFoundation(c, p.elem, alongFrames, false)
			}
		}
		key := partKey(p.nodes, p.line)
		for i, v := range m.shares(p) {
			if v != 0 {
				to[p.nodes[i]] += v
				if !seen[key] {
					held[per][p.nodes[i]] += v
				}
			}
		}
		seen[key] = true
	}
	var axes *mat3
	if isTurned {
		axes = &turned
	}
	missing := map[int]bool{}
	for _, frames := range []bool{false, true} {
		shares := map[bool]map[int]float64{false: at, true: onFrames}[frames]
		nodes := make([]int, 0, len(shares))
		for n := range shares {
			nodes = append(nodes, n)
		}
		slices.Sort(nodes)
		for _, n := range nodes {
			for _, d := range dofOrder(values) {
				if _, along := alongFrames[d]; frames && along || values[d] == 0 {
					continue
				}
				if !has[n][d] {
					if !missing[d] {
						c.fail("k", "node %d has no %s", n, dofNames[d])
						missing[d] = true
					}
					continue
				}
				// (length or area: that of all the ground at the node, when the rest is read)
				sp := nodeSpring{node: n, dof: d, k: values[d] * shares[n], axes: axes, sign: signs[d]}
				if per == "length" {
					sp.length = -1
				} else {
					sp.area = -1
				}
				m.springs = append(m.springs, sp)
			}
		}
	}
}

// settleGround gives each spring that is a share of the ground the whole length or area that its node holds.
func (m *Model) settleGround(held map[string]map[int]float64) {
	for i := range m.springs {
		sp := &m.springs[i]
		if sp.length < 0 {
			sp.length = held["length"][sp.node]
		}
		if sp.area < 0 {
			sp.area = held["area"][sp.node]
		}
	}
}

func dofOrder(values map[int]float64) []int {
	out := make([]int, 0, len(values))
	for d := range values {
		out = append(out, d)
	}
	slices.Sort(out)
	return out
}

// readSpreadMass reads a mass over a group ({"on": …}): mPerLength of its lines (the bars have it along them) or mPerArea of
// its surfaces, each node the share of its pieces.
func (m *Model) readSpreadMass(c *object, s *selector) {
	if m.axisymmetric() {
		c.fail("on", "is per unit length or area, which a body of revolution does not take: give the mass to nodes, for the whole turn")
	}
	line, isLine := c.num("mPerLength")
	area, isArea := c.num("mPerArea")
	if isLine == isArea {
		c.fail("mPerArea", "a mass on a group has mPerLength (of its lines) or mPerArea (of its surfaces)")
		return
	}
	value, per := line+area, map[bool]string{true: "length", false: "area"}[isLine]
	if value < 0 {
		c.fail(map[bool]string{true: "mPerLength", false: "mPerArea"}[isLine], "must not be negative")
	}
	for _, p := range s.parts(c, "on", per) {
		if p.elem >= 0 && m.elems[p.elem].bar != nil {
			m.massLine[p.elem] += value
			continue
		}
		for i, v := range m.shares(p) {
			m.nodeMass[p.nodes[i]].m += v * value
		}
	}
}

// readSpreadLoad reads a force over a group ({"on": …}): qx, qy and qz per unit length of its lines or per unit area of its
// surfaces, in global axes, each node the share of its pieces.
func (m *Model) readSpreadLoad(c *object, s *selector, has [][6]bool) {
	if m.axisymmetric() {
		c.fail("on", "is per unit length or area, which a body of revolution does not take: give the load to its boundary, or to nodes for the whole turn")
	}
	var q [3]float64
	for k, name := range []string{"qx", "qy", "qz"} {
		q[k] = c.numOr(name, 0)
	}
	if q == [3]float64{} {
		c.e.add(c.path, "has no force (qx, qy, qz)")
	}
	at := map[int]float64{}
	for _, p := range s.parts(c, "on", readPer(c)) {
		if p.elem >= 0 && m.elems[p.elem].bar != nil {
			c.fail("on", "element %d is a bar: give its load to elements, which bends it between its nodes too", p.elem)
			return
		}
		for i, v := range m.shares(p) {
			at[p.nodes[i]] += v
		}
	}
	lacks := lacking{}
	nodes := make([]int, 0, len(at))
	for n := range at {
		nodes = append(nodes, n)
	}
	slices.Sort(nodes)
	for _, n := range nodes {
		var f [6]float64
		for k, v := range q {
			if v != 0 && !has[n][k] {
				lacks.add(n, k)
				continue
			}
			f[k] = v * at[n]
			m.nodal[n][k] += f[k]
		}
		m.notePoint(m.Nodes[n], "node", f)
	}
	lacks.fail(c, func(k int) string { return []string{"qx", "qy", "qz", "", "", ""}[k] })
}
