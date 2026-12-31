package fem

import (
	"cmp"
	"math"
	"slices"
	"strings"
)

// The loads on surfaces in the viewer: those of the shells and of the faces of the 3D continuum. The surface is divided
// into flat pieces and these into zones of about the same size, whatever the mesh; each zone has an arrow with its mean
// load, outside the structure: towards the surface (red, <name>_loads) where it pushes, leaving it (blue,
// <name>_suctions) where it sucks. What pushes from inside a tank, a liquid, leaves it too, in red. A line joins the outer ends of those of neighbouring zones. The result Load_Pressure
// is the same load, element by element, as a colour.

const (
	loadPressure = "Load_Pressure"
	// how far a face may turn from the first one of its piece of surface
	pieceAngle = 20 * math.Pi / 180
	// the most triangles that the rays that look for the inside of the shells go through
	maxRayTests = 100_000_000
)

// pressedFace is a loaded face.
type pressedFace struct {
	elem   int
	key    [4]int // of a face of the continuum (pressedKey)
	nodes  []int  // its corners
	points []vec3
	centre vec3
	area   float64
	normal vec3 // unit, towards the outside
	// the load per unit area at each corner
	f []vec3
	// the arrows of the suctions leave the surface: it has an inside, where they would not be seen
	closed bool
	// a liquid inside, which pushes outwards
	within bool
}

// pressureOf is a load per unit area as a pressure: positive pushing on the outside, or that of a liquid within.
func pressureOf(f, normal vec3, within bool) float64 {
	if within {
		return f.dot(normal)
	}
	return -f.dot(normal)
}

// sheared tells whether the load has a part along the face.
func (f *pressedFace) sheared() bool {
	for _, q := range f.f {
		if q.sub(f.normal.scale(q.dot(f.normal))).norm() > 1e-6*q.norm() {
			return true
		}
	}
	return false
}

func (f *pressedFace) mean() vec3 {
	var sum vec3
	for _, q := range f.f {
		sum = sum.add(q)
	}
	return sum.scale(1 / float64(len(f.f)))
}

func pressedKey(corners []int) [4]int {
	k := [4]int{-1, -1, -1, -1}
	copy(k[:], corners)
	n := min(len(corners), 4)
	slices.Sort(k[:n])
	return k
}

// faceNormal is the normal of a flat face by its corners, twice its area long.
func faceNormal(p []vec3) vec3 {
	var n vec3
	for i := 1; i+1 < len(p); i++ {
		n = n.add(p[i].sub(p[0]).cross(p[i+1].sub(p[0])))
	}
	return n
}

// pressedFaces are the faces with a load in the load case that the model has now (loadCase).
func (x *viewerExporter) pressedFaces() []pressedFace {
	m := x.m
	var out []pressedFace
	add := func(f pressedFace) {
		loaded := false
		for _, q := range f.f {
			loaded = loaded || q.norm() > 0
		}
		if !loaded {
			return
		}
		for _, n := range f.nodes {
			f.points = append(f.points, m.Nodes[n])
			f.centre = f.centre.add(m.Nodes[n].scale(1 / float64(len(f.nodes))))
		}
		out = append(out, f)
	}
	for k, el := range m.elems {
		if el.shell == nil {
			continue
		}
		g := el.shell
		f := pressedFace{elem: k, nodes: el.nodes[:3], area: g.area}
		side, closed := x.outside(k)
		f.normal, f.closed = g.axes[2].scale(side), closed
		liquid := false
		for _, p := range el.loads.corners {
			f.f = append(f.f, g.toGlobal(el.loads.surface.add(vec3{0, 0, p})))
			liquid = liquid || p != 0
		}
		if liquid && f.mean().dot(f.normal) > 0 {
			// a liquid pushes from its side
			if f.within = closed; !closed {
				f.normal = f.normal.scale(-1)
			}
		}
		add(f)
	}
	for _, e := range m.edges {
		if !e.face || e.flux != 0 || e.conv != nil {
			continue
		}
		f := pressedFace{elem: e.elem, nodes: e.nodes[:faceCorners(e.edge)], closed: true}
		f.key = pressedKey(f.nodes)
		var p []vec3
		for _, n := range f.nodes {
			p = append(p, m.Nodes[n])
		}
		n := faceNormal(p)
		if n.norm() == 0 {
			continue
		}
		f.area, f.normal = n.norm()/2, n.scale(1/n.norm())
		for i := range f.nodes {
			p := e.p
			if e.pn != nil {
				p += e.pn[i]
			}
			f.f = append(f.f, e.q.sub(f.normal.scale(p)))
		}
		add(f)
	}
	return out
}

// outside gives the side of a shell element that is outside the structure (1 that of its local z, −1 the other) and
// whether the other one is inside: a building or a tank encloses it. A surface that encloses nothing (a slab, a canopy)
// has its upper side outside, and a wall by itself the side its loads push.
func (x *viewerExporter) outside(k int) (side float64, closed bool) {
	if x.outsides == nil {
		x.findOutside()
	}
	if s := x.outsides[k]; s != 0 {
		return math.Copysign(1, float64(s)), s == 2 || s == -2
	}
	return 1, false
}

func (x *viewerExporter) findOutside() {
	m := x.m
	x.outsides = map[int]int8{}
	var shells []int
	edges := map[[2]int][]int{}
	for k, el := range m.elems {
		if el.shell == nil {
			continue
		}
		shells = append(shells, k)
		for i := range 3 {
			a, b := el.nodes[i], el.nodes[(i+1)%3]
			edges[[2]int{min(a, b), max(a, b)}] = append(edges[[2]int{min(a, b), max(a, b)}], k)
		}
	}
	if len(shells) == 0 {
		return
	}
	// along tells whether the element goes from a to b around its normal
	along := func(k, a, b int) bool {
		n := m.elems[k].nodes
		for i := range 3 {
			if n[i] == a && n[(i+1)%3] == b {
				return true
			}
		}
		return false
	}
	// the surfaces: elements joined two by two, all of them looking to the same side
	var surfaces [][]int
	side := map[int]int8{}
	for _, first := range shells {
		if side[first] != 0 {
			continue
		}
		side[first] = 1
		list := []int{first}
		for i := 0; i < len(list); i++ {
			k := list[i]
			n := m.elems[k].nodes
			for j := range 3 {
				a, b := n[j], n[(j+1)%3]
				around := edges[[2]int{min(a, b), max(a, b)}]
				if len(around) != 2 {
					continue // the edge of the surface, or where three meet
				}
				o := around[0] + around[1] - k
				if side[o] != 0 {
					continue
				}
				side[o] = side[k]
				if along(o, a, b) {
					side[o] = -side[k]
				}
				list = append(list, o)
			}
		}
		surfaces = append(surfaces, list)
	}
	area := func(list []int) (sum float64) {
		for _, k := range list {
			sum += m.elems[k].shell.area
		}
		return
	}
	slices.SortStableFunc(surfaces, func(a, b []int) int { return cmp.Compare(area(b), area(a)) })
	in := x.newEnclosure(shells)
	const rays = 24
	tests := maxRayTests / (2 * rays * len(shells))
	each := max(1, min(9, tests/len(surfaces)))
	for _, list := range surfaces {
		// how much of what is around each side is closed, from some of its elements
		var up, down, shut float64
		samples := min(each, len(list), tests)
		tests -= samples
		for i := range samples {
			k := list[(2*i+1)*len(list)/(2*samples)]
			g := m.elems[k].shell
			n := g.axes[2].scale(float64(side[k]))
			c := centroid(m, k)
			a, walls := in.closed(c, n, rays)
			b, others := in.closed(c, n.scale(-1), rays)
			up, down, shut = up+a/float64(samples), down+b/float64(samples), shut+max(walls, others)/float64(samples)
		}
		turn, closed := 1.0, false
		switch {
		case shut >= 0.1 && max(up, down) >= 0.6 && // (not the ground alone: a canopy)
			math.Abs(up-down) >= 0.25:
			closed = true
			if up > down {
				turn = -1
			}
		default:
			// open: its upper side; upright, the side that its loads push
			var level, pushed float64
			for _, k := range list {
				el := m.elems[k]
				n := el.shell.axes[2].scale(float64(side[k]))
				level -= n.dot(x.down()) * el.shell.area
				for c := range max(1, len(m.cases)) {
					l := el.loads
					if c < len(m.cases) && c != m.current && k < len(m.cases[c].elems) {
						l = m.cases[c].elems[k]
					}
					pushed -= (l.surface[2] + (l.corners[0]+l.corners[1]+l.corners[2])/3) * float64(side[k]) * el.shell.area
				}
			}
			if math.Abs(level) < 0.1*area(list) {
				level = pushed
			}
			if level < 0 {
				turn = -1
			}
		}
		for _, k := range list {
			s := side[k] * int8(turn)
			if closed {
				s *= 2
			}
			x.outsides[k] = s
		}
	}
}

func centroid(m *Model, k int) vec3 {
	n := m.elems[k].nodes
	return m.Nodes[n[0]].add(m.Nodes[n[1]]).add(m.Nodes[n[2]]).scale(1.0 / 3)
}

// enclosure tells how closed the space at a point is, by the triangles of the shells and the ground under them.
type enclosure struct {
	a, u, v []vec3 // a corner of each triangle and its sides from it
	lo, hi  vec3
	down    vec3
	size    float64
}

func (x *viewerExporter) newEnclosure(shells []int) *enclosure {
	e := &enclosure{lo: vec3{math.Inf(1), math.Inf(1), math.Inf(1)}, hi: vec3{math.Inf(-1), math.Inf(-1), math.Inf(-1)}, down: x.down()}
	for _, k := range shells {
		n := x.m.elems[k].nodes
		p := [3]vec3{x.m.Nodes[n[0]], x.m.Nodes[n[1]], x.m.Nodes[n[2]]}
		e.a, e.u, e.v = append(e.a, p[0]), append(e.u, p[1].sub(p[0])), append(e.v, p[2].sub(p[0]))
		for _, q := range p {
			for c := range 3 {
				e.lo[c], e.hi[c] = math.Min(e.lo[c], q[c]), math.Max(e.hi[c], q[c])
			}
		}
	}
	e.size = e.hi.sub(e.lo).norm()
	return e
}

// closed is the part of the rays from p, spread around the direction n, that meet the shells or the ground under them,
// and of those that meet the shells.
func (e *enclosure) closed(p, n vec3, rays int) (all, shells float64) {
	a, b := across(n)
	for i := range rays {
		// evenly on the half sphere
		h := (float64(i) + 0.5) / float64(rays)
		sin, cos := math.Sincos(float64(i) * math.Pi * (3 - math.Sqrt(5)))
		r := math.Sqrt(1 - h*h)
		d := n.scale(h).add(a.scale(r * cos)).add(b.scale(r * sin))
		switch {
		case e.meets(p, d):
			all, shells = all+1, shells+1
		case e.meetsGround(p, d):
			all++
		}
	}
	return all / float64(rays), shells / float64(rays)
}

// meetsGround: a level plane under the shells, as large as they are.
func (e *enclosure) meetsGround(p, d vec3) bool {
	least := 1e-6 * e.size
	s := d.dot(e.down)
	if s < 1e-9 {
		return false
	}
	t := (math.Max(e.lo.dot(e.down), e.hi.dot(e.down)) - p.dot(e.down)) / s
	if t <= least {
		return false
	}
	q := p.add(d.scale(t))
	for c := range 3 {
		if q[c] < e.lo[c]-least || q[c] > e.hi[c]+least {
			return false
		}
	}
	return true
}

func (e *enclosure) meets(p, d vec3) bool {
	least := 1e-6 * e.size
	for i, u := range e.u {
		v := e.v[i]
		w := d.cross(v)
		det := u.dot(w)
		if det == 0 {
			continue
		}
		s := p.sub(e.a[i])
		l1 := s.dot(w) / det
		if l1 < 0 || l1 > 1 {
			continue
		}
		q := s.cross(u)
		if l2 := d.dot(q) / det; l2 < 0 || l1+l2 > 1 {
			continue
		}
		if v.dot(q)/det > least {
			return true
		}
	}
	return false
}

// surfaceArrow is the load of a zone.
type surfaceArrow struct {
	at      vec3 // on the surface
	f       vec3
	normal  vec3
	closed  bool
	within  bool
	sheared bool // it has a part along the surface
	nodes   []int
	label   string
	side    float64 // of its zone
	next    []int   // the arrows of the zones beside it
}

func (a *surfaceArrow) pressure() float64 { return pressureOf(a.f, a.normal, a.within) }

// flatPieces divides the faces into pieces of surface that are almost flat, by the edges they share.
func flatPieces(faces []pressedFace) [][]int {
	edges := map[[2]int][]int{}
	edge := func(f *pressedFace, i int) [2]int {
		a, b := f.nodes[i], f.nodes[(i+1)%len(f.nodes)]
		return [2]int{min(a, b), max(a, b)}
	}
	for k := range faces {
		for i := range faces[k].nodes {
			e := edge(&faces[k], i)
			edges[e] = append(edges[e], k)
		}
	}
	var out [][]int
	taken := make([]bool, len(faces))
	least := math.Cos(pieceAngle)
	for first := range faces {
		if taken[first] {
			continue
		}
		taken[first] = true
		list := []int{first}
		for i := 0; i < len(list); i++ {
			f := &faces[list[i]]
			for j := range f.nodes {
				for _, o := range edges[edge(f, j)] {
					if !taken[o] && faces[o].closed == faces[first].closed && faces[o].within == faces[first].within && faces[o].normal.dot(faces[first].normal) > least {
						taken[o] = true
						list = append(list, o)
					}
				}
			}
		}
		out = append(out, list)
	}
	return out
}

// zones are the arrows of a piece of surface, one for each zone of a grid of cells of about the size h.
func zones(faces []pressedFace, piece []int, h float64) []surfaceArrow {
	var n vec3
	for _, k := range piece {
		n = n.add(faces[k].normal.scale(faces[k].area))
	}
	n = n.scale(1 / n.norm())
	// the grid is level
	u := vec3{0, 0, 1}.cross(n)
	if u.norm() < 0.1 {
		u = vec3{1, 0, 0}
		u = u.sub(n.scale(u.dot(n)))
	}
	u = u.scale(1 / u.norm())
	v := n.cross(u)
	flat := func(p vec3) [2]float64 { return [2]float64{p.dot(u), p.dot(v)} }
	lo, hi := [2]float64{math.Inf(1), math.Inf(1)}, [2]float64{math.Inf(-1), math.Inf(-1)}
	for _, k := range piece {
		for _, p := range faces[k].points {
			for c, q := range flat(p) {
				lo[c], hi[c] = math.Min(lo[c], q), math.Max(hi[c], q)
			}
		}
	}
	var count [2]int
	var step [2]float64
	for c := range 2 {
		count[c] = max(1, int(math.Round((hi[c]-lo[c])/h)))
		step[c] = math.Max((hi[c]-lo[c])/float64(count[c]), 1e-12)
	}
	cell := func(q [2]float64) (c [2]int) {
		for a := range 2 {
			c[a] = max(0, min(count[a]-1, int((q[a]-lo[a])/step[a])))
		}
		return
	}
	type zone struct {
		area   float64
		sum    vec3
		centre vec3
		faces  []int // the faces whose centre is in it
		over   int   // 1 + the face over its middle
		at     vec3
	}
	grid := map[[2]int]*zone{}
	at := func(c [2]int) *zone {
		if grid[c] == nil {
			grid[c] = &zone{}
		}
		return grid[c]
	}
	for _, k := range piece {
		f := &faces[k]
		z := at(cell(flat(f.centre)))
		z.area += f.area
		z.sum, z.centre = z.sum.add(f.mean().scale(f.area)), z.centre.add(f.centre.scale(f.area))
		z.faces = append(z.faces, k)
		// the zones whose middle it covers
		a, b := [2]float64{math.Inf(1), math.Inf(1)}, [2]float64{math.Inf(-1), math.Inf(-1)}
		for _, p := range f.points {
			for c, q := range flat(p) {
				a[c], b[c] = math.Min(a[c], q), math.Max(b[c], q)
			}
		}
		from, to := cell(a), cell(b)
		for i := from[0]; i <= to[0]; i++ {
			for j := from[1]; j <= to[1]; j++ {
				q := [2]float64{lo[0] + (float64(i)+0.5)*step[0], lo[1] + (float64(j)+0.5)*step[1]}
				if t := f.normal.dot(n); t > 1e-6 && f.covers(q, flat) {
					p := u.scale(q[0]).add(v.scale(q[1]))
					p = p.add(n.scale(f.centre.sub(p).dot(f.normal) / t))
					z := at([2]int{i, j})
					z.over, z.at = k+1, p
				}
			}
		}
	}
	index := map[[2]int]int{}
	var out []surfaceArrow
	put := func(c [2]int, z *zone) {
		a := surfaceArrow{side: math.Min(step[0], step[1])}
		var f *pressedFace
		if z.over > 0 {
			f, a.at = &faces[z.over-1], z.at
		} else {
			// (a corner of the piece, or a hole: the middle of what there is, on the nearest face)
			middle := z.centre.scale(1 / z.area)
			f = &faces[z.faces[0]]
			for _, k := range z.faces {
				if faces[k].centre.sub(middle).norm() < f.centre.sub(middle).norm() {
					f = &faces[k]
				}
			}
			a.at = f.centre
		}
		a.normal, a.closed, a.within, a.nodes = f.normal, f.closed, f.within, f.nodes
		if len(z.faces) > 1 {
			a.f = z.sum.scale(1 / z.area)
			a.normal = vec3{}
			for _, k := range z.faces {
				a.normal = a.normal.add(faces[k].normal.scale(faces[k].area))
			}
			a.normal = a.normal.scale(1 / a.normal.norm())
			along := 0.0
			for _, k := range z.faces {
				a.sheared = a.sheared || faces[k].sheared()
				along += faces[k].mean().dot(faces[k].normal) * faces[k].area / z.area
			}
			if !a.sheared { // (a pressure, also where the surface is curved)
				a.f = a.normal.scale(along)
			}
		} else {
			a.f, a.sheared = f.at(a.at), f.sheared()
		}
		index[c] = len(out) + 1
		out = append(out, a)
	}
	whole := step[0] * step[1]
	for i := range count[0] {
		for j := range count[1] {
			c := [2]int{i, j}
			if z := grid[c]; z != nil && (z.over > 0 || z.area > 0.3*whole) {
				put(c, z)
			}
		}
	}
	if len(out) == 0 { // thin or ragged: one
		var best *zone
		var where [2]int
		for i := range count[0] {
			for j := range count[1] {
				if z := grid[[2]int{i, j}]; z != nil && (best == nil || z.area > best.area) {
					best, where = z, [2]int{i, j}
				}
			}
		}
		put(where, best)
	}
	for c, i := range index {
		for _, o := range [][2]int{{c[0] + 1, c[1]}, {c[0], c[1] + 1}} {
			if k := index[o]; k > 0 {
				out[i-1].next = append(out[i-1].next, k-1)
			}
		}
	}
	return out
}

// covers tells whether a point is on a (convex) face, both flattened.
func (f *pressedFace) covers(q [2]float64, flat func(vec3) [2]float64) bool {
	var plus, minus bool
	for i := range f.points {
		a, b := flat(f.points[i]), flat(f.points[(i+1)%len(f.points)])
		d := (b[0]-a[0])*(q[1]-a[1]) - (b[1]-a[1])*(q[0]-a[0])
		tiny := 1e-9 * f.area
		plus, minus = plus || d > tiny, minus || d < -tiny
	}
	return !(plus && minus)
}

// at is the load at a point of the face, linear between its corners.
func (f *pressedFace) at(p vec3) vec3 {
	for i := 1; i+1 < len(f.points); i++ {
		a, b, c := f.points[0], f.points[i], f.points[i+1]
		n := b.sub(a).cross(c.sub(a))
		d := n.dot(n)
		if d == 0 {
			continue
		}
		l1, l2 := p.sub(a).cross(c.sub(a)).dot(n)/d, b.sub(a).cross(p.sub(a)).dot(n)/d
		if l1 >= -1e-6 && l2 >= -1e-6 && l1+l2 <= 1+1e-6 {
			return f.f[0].scale(1 - l1 - l2).add(f.f[i].scale(l1)).add(f.f[i+1].scale(l2))
		}
	}
	return f.mean()
}

// surfaceArrows are the arrows of the faces of a load case: at most maxShellSymbols, of zones as large as that needs.
func (x *viewerExporter) surfaceArrows(size float64) []surfaceArrow {
	faces := x.pressedFaces()
	if len(faces) == 0 {
		return nil
	}
	pieces := flatPieces(faces)
	total := 0.0
	for _, f := range faces {
		total += f.area
	}
	h := math.Max(math.Sqrt(total/maxShellSymbols), 0.06*size)
	areas := make([]float64, len(pieces))
	order := make([]int, len(pieces))
	for i, piece := range pieces {
		order[i] = i
		for _, k := range piece {
			areas[i] += faces[k].area
		}
	}
	if len(pieces) > maxShellSymbols { // (as many surfaces as arrows: the largest)
		slices.SortStableFunc(order, func(a, b int) int { return cmp.Compare(areas[b], areas[a]) })
		order = order[:maxShellSymbols]
	}
	var out []surfaceArrow
	for {
		out = out[:0]
		for _, i := range order {
			first := len(out)
			out = append(out, zones(faces, pieces[i], h)...)
			for k := first; k < len(out); k++ {
				for j := range out[k].next {
					out[k].next[j] += first
				}
			}
		}
		if len(out) <= maxShellSymbols {
			break
		}
		h *= 1.05
	}
	for i := range out {
		a := &out[i]
		if a.sheared {
			a.label = components("q", a.f, "Pa", x.m.Dim)
		} else {
			a.label = "p = " + siValue(a.pressure(), "Pa")
		}
	}
	return out
}

// drawSurfaceArrows draws them: s those that push, and out those that suck. top is the largest load.
func (x *viewerExporter) drawSurfaceArrows(s, out symbolMesh, list []surfaceArrow, size, top float64) {
	most := 0.07 * size
	ends := make([]vec3, len(list)) // the outer end of each
	joined := make([]int, len(list))
	labels := make([]int, len(list))
	for i := range list {
		a := &list[i]
		load := a.f.norm()
		if load < 0.01*top {
			continue
		}
		mesh, leaves := s, a.f.dot(a.normal) > 0
		if a.pressure() < 0 {
			mesh = out
		}
		l := most * math.Max(0.12, load/top)
		dir := a.f.scale(1 / load)
		tail, tip := a.at.sub(dir.scale(l)), a.at
		ends[i] = tail
		switch {
		case beside(a):
			// along the surface: beside it, and not longer than its zone
			l = math.Min(l, 0.9*a.side)
			centre := a.at.add(a.normal.scale(0.15*l + 0.005*size))
			tail, tip = centre.sub(dir.scale(0.5*l)), centre.add(dir.scale(0.5*l))
		case leaves && a.closed:
			tail, tip = a.at, a.at.add(dir.scale(l))
			ends[i] = tip
			joined[i] = 2
		case leaves:
			joined[i] = 3
		default:
			joined[i] = 1
		}
		mesh.label(a.label)
		labels[i] = mesh.v.tag
		mesh.thickArrow(tail, tip, most, a.nodes)
	}
	// each end of a line is of the arrow it touches: it moves as it does. Where the load changes its sense, or there is
	// none, the lines come down to the surface, at the point where it is zero
	line := func(i int, p, q vec3, k int) {
		mesh := s
		if list[i].pressure() < 0 {
			mesh = out
		}
		if k < 0 {
			mesh.link(p, q, 0.0018*size, [2]int{labels[i], labels[i]}, [2][]int{list[i].nodes, list[i].nodes})
			return
		}
		mesh.link(p, q, 0.0018*size, [2]int{labels[i], labels[k]}, [2][]int{list[i].nodes, list[k].nodes})
	}
	for i := range list {
		for _, k := range list[i].next {
			a, b := &list[i], &list[k]
			if a.within != b.within || joined[i] == 0 && joined[k] == 0 || beside(a) || beside(b) {
				continue
			}
			if joined[i] != 0 && joined[i] == joined[k] {
				line(i, ends[i], ends[k], k)
				continue
			}
			t := math.Abs(a.pressure()) / (math.Abs(a.pressure()) + math.Abs(b.pressure()))
			zero := a.at.add(b.at.sub(a.at).scale(t))
			// (just off the surface, on the side of each arrow)
			for _, e := range [2]int{i, k} {
				if joined[e] != 0 {
					off := ends[e].sub(list[e].at)
					line(e, ends[e], zero.add(off.scale(0.002*size/off.norm())), -1)
				}
			}
		}
	}
}

// beside tells whether a load goes along its surface, more than across it: its arrow is beside it, without lines.
func beside(a *surfaceArrow) bool {
	return math.Abs(a.f.dot(a.normal)) < 0.7*a.f.norm()
}

// thickArrow adds an arrow as thick as one of length most: only its length tells how large the load is.
func (s symbolMesh) thickArrow(tail, tip vec3, most float64, nodes []int) {
	d := tip.sub(tail)
	l := d.norm()
	if l == 0 {
		return
	}
	head, r, shaft := 0.28*most, 0.1*most, 0.032*most
	if k := l / (1.4 * head); k < 1 {
		head, r, shaft = k*head, k*r, k*shaft
	}
	base := tip.sub(d.scale(head / l))
	s.prism(tail, base, shaft, nodes)
	s.cone(base, tip, r, nodes)
}

// link adds a thin line of three sides between two symbols, whose ends move with them.
func (s symbolMesh) link(p, q vec3, r float64, labels [2]int, nodes [2][]int) {
	d := q.sub(p)
	if d.norm() == 0 {
		return
	}
	a, b := across(d.scale(1 / d.norm()))
	var ring [2][3]int
	for e, c := range [2]vec3{p, q} {
		s.v.tag = labels[e]
		for k := range 3 {
			sin, cos := math.Sincos(2 * math.Pi * float64(k) / 3)
			ring[e][k] = s.at(c.add(a.scale(r*cos)).add(b.scale(r*sin)), nodes[e])
		}
	}
	for k := range 3 {
		n := (k + 1) % 3
		s.v.triangle(ring[0][k], ring[0][n], ring[1][n])
		s.v.triangle(ring[0][k], ring[1][n], ring[1][k])
	}
}

// casePressures is the load of the surfaces that Load_Pressure shows: at the corners of each shell element, and at each
// corner of the faces of the 3D continuum.
type casePressures struct {
	shells map[int][3]float64
	faces  map[[4]int]map[int]float64
}

// loadPressures adds up the loads of the cases of the model, each times its factor.
func (x *viewerExporter) loadPressures(factor func(c *loadCase) float64) casePressures {
	m := x.m
	out := casePressures{map[int][3]float64{}, map[[4]int]map[int]float64{}}
	current := m.current
	defer m.loadCase(current)
	for c := range m.cases {
		by := factor(&m.cases[c])
		m.loadCase(c)
		for _, f := range x.pressedFaces() {
			if m.elems[f.elem].shell != nil {
				v := out.shells[f.elem]
				for i := range 3 {
					v[i] += by * pressureOf(f.f[i], f.normal, f.within)
				}
				out.shells[f.elem] = v
				continue
			}
			v := out.faces[f.key]
			if v == nil {
				v = map[int]float64{}
				out.faces[f.key] = v
			}
			for i, n := range f.nodes {
				v[n] += by * pressureOf(f.f[i], f.normal, f.within)
			}
		}
	}
	return out
}

// statePressures gives the loads of the surfaces in each state of the file; nil when they are not those of the model (the
// instants of a transient, the modes) or no surface is loaded. Each point of a parametric model has its own.
func (x *viewerExporter) statePressures() []casePressures {
	if x.pressuresDone {
		return x.pressures
	}
	x.pressuresDone = true
	m := x.m
	if !m.structural() || m.Dim != 3 || x.parametric && len(x.pointModels) != len(x.states) || x.reduced || m.varies() || len(x.states) == 0 {
		return nil
	}
	var out []casePressures
	switch {
	case x.parametric:
		for _, one := range x.pointModels { // of the same mesh
			if one.varies() {
				x.m = m
				return nil
			}
			x.m = one
			out = append(out, x.loadPressures(func(*loadCase) float64 { return 1 }))
		}
		x.m = m
	case x.content != nil:
		if len(x.content.states) != len(x.states) {
			return nil
		}
		given := map[string]string{}
		for _, g := range x.content.cases {
			given[x.content.byGiven[g]] = g
		}
		for _, st := range x.content.states {
			g, ok := given[st.Name]
			if !ok {
				out = append(out, casePressures{})
				continue
			}
			restore := m.combine(combination{factors: map[string]float64{g: 1}})
			out = append(out, x.loadPressures(func(*loadCase) float64 { return 1 }))
			restore()
		}
	case x.pathLoads != nil && len(x.pathLoads) == len(x.states):
		for _, l := range x.pathLoads {
			out = append(out, x.loadPressures(func(c *loadCase) float64 {
				if c.fixed {
					return 1
				}
				return l
			}))
		}
	case x.plain && len(x.states) == 1:
		out = append(out, x.loadPressures(func(*loadCase) float64 { return 1 }))
	}
	for _, p := range out {
		if len(p.shells)+len(p.faces) > 0 {
			x.pressures = out
			return out
		}
	}
	return nil
}

// edgeLines joins the outer ends of the arrows of the loads on the edges of the 2D continuum that share a node.
func edgeLines(list []arrowAt) [][2]int {
	at := map[int]int{}
	var out [][2]int
	for i, a := range list {
		for _, n := range a.nodes[:min(2, len(a.nodes))] {
			k, ok := at[n]
			if !ok {
				at[n] = i
				continue
			}
			b := list[k]
			if a.out.dot(b.out) > math.Cos(pieceAngle) && a.f.dot(b.f) > 0 && math.Abs(a.f.dot(a.out)) > 0.7*a.f.norm() && !strings.HasPrefix(a.label, "q") {
				out = append(out, [2]int{k, i})
			}
		}
	}
	return out
}
