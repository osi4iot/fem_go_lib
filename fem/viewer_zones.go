package fem

import (
	"cmp"
	"math"
	"slices"
)

// The zones of the arrows of the loads on surfaces (viewer_pressures.go). The loaded faces are divided into smooth pieces
// by their creases, and each piece is flattened: a flat one on its plane, and one of revolution (the wall of a tank, a
// vault, a cone, a dome) by the angle around its axis and the length along its generatrix. The rows and columns of the
// zones are of that flat drawing, so that they go around a tank whole and level.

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
}

func (a *surfaceArrow) pressure() float64 { return pressureOf(a.f, a.normal, a.within) }

// surfacePiece is some faces joined smoothly, and how they are flattened.
type surfacePiece struct {
	faces []int
	// a point of the surface, flattened
	flat func(p vec3) [2]float64
	// the first coordinate is an angle: its points are taken near those of the middle of their face
	turns bool
	// it goes around whole
	whole bool
	lo    [2]float64
	hi    [2]float64
	// the size of the piece along each coordinate, with a zone of revolution at its mean radius
	size [2]float64
	// of a piece of revolution: how far a face is from the axis
	radius func(f *pressedFace) float64
}

// smoothPieces divides the faces into pieces: flat, or of revolution, or, of another shape, parts that are almost flat.
func smoothPieces(faces []pressedFace) []surfacePiece {
	all := make([]int, len(faces))
	for k := range all {
		all[k] = k
	}
	var out []surfacePiece
	// from each face to the next: what bends little by little is one piece
	for _, list := range piecesOf(faces, all, true) {
		if n, flat := meanNormal(faces, list); flat {
			out = append(out, flatPiece(faces, list, n))
		} else if p, ok := revolvedPiece(faces, list); ok {
			out = append(out, p)
		} else {
			for _, part := range piecesOf(faces, list, false) {
				n, _ := meanNormal(faces, part)
				out = append(out, flatPiece(faces, part, n))
			}
		}
	}
	return out
}

// piecesOf divides some faces into pieces by the edges they share: those that turn less than pieceAngle from the next one
// (bends), or from the first one of the piece.
func piecesOf(faces []pressedFace, among []int, bends bool) [][]int {
	edges := map[[2]int][]int{}
	edge := func(f *pressedFace, i int) [2]int {
		a, b := f.nodes[i], f.nodes[(i+1)%len(f.nodes)]
		return [2]int{min(a, b), max(a, b)}
	}
	for _, k := range among {
		for i := range faces[k].nodes {
			e := edge(&faces[k], i)
			edges[e] = append(edges[e], k)
		}
	}
	var out [][]int
	taken := map[int]bool{}
	least := math.Cos(pieceAngle)
	for _, first := range among {
		if taken[first] {
			continue
		}
		taken[first] = true
		list := []int{first}
		for i := 0; i < len(list); i++ {
			f := &faces[list[i]]
			from := &faces[first]
			if bends {
				from = f
			}
			for j := range f.nodes {
				for _, o := range edges[edge(f, j)] {
					if !taken[o] && faces[o].closed == f.closed && faces[o].within == f.within && faces[o].normal.dot(from.normal) > least {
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

// meanNormal is the mean normal of some faces, and whether none is far from it.
func meanNormal(faces []pressedFace, list []int) (vec3, bool) {
	var n vec3
	for _, k := range list {
		n = n.add(faces[k].normal.scale(faces[k].area))
	}
	if n.norm() == 0 {
		return faces[list[0]].normal, false
	}
	n = n.scale(1 / n.norm())
	least := math.Cos(pieceAngle)
	for _, k := range list {
		if faces[k].normal.dot(n) < least {
			return n, false
		}
	}
	return n, true
}

// flatPiece is a piece flattened on the plane of a normal, its first direction level.
func flatPiece(faces []pressedFace, list []int, n vec3) surfacePiece {
	u := vec3{0, 0, 1}.cross(n)
	if u.norm() < 0.1 {
		u = vec3{1, 0, 0}
		u = u.sub(n.scale(u.dot(n)))
	}
	u = u.scale(1 / u.norm())
	v := n.cross(u)
	p := surfacePiece{faces: list, flat: func(p vec3) [2]float64 { return [2]float64{p.dot(u), p.dot(v)} }}
	p.bounds(faces)
	p.size = [2]float64{p.hi[0] - p.lo[0], p.hi[1] - p.lo[1]}
	return p
}

// bounds finds the limits of the points of the piece, flattened.
func (p *surfacePiece) bounds(faces []pressedFace) {
	p.lo, p.hi = [2]float64{math.Inf(1), math.Inf(1)}, [2]float64{math.Inf(-1), math.Inf(-1)}
	for _, k := range p.faces {
		for _, q := range p.corners(&faces[k]) {
			for c := range 2 {
				p.lo[c], p.hi[c] = math.Min(p.lo[c], q[c]), math.Max(p.hi[c], q[c])
			}
		}
	}
}

// turned is an angle taken to within half a turn of another.
func turned(a, near float64) float64 { return a - 2*math.Pi*math.Round((a-near)/(2*math.Pi)) }

// middle is the middle of a face, flattened.
func (p *surfacePiece) middle(f *pressedFace) [2]float64 {
	q := p.flat(f.centre)
	if p.turns && !p.whole {
		q[0] = turned(q[0], (p.lo[0]+p.hi[0])/2)
	}
	return q
}

// corners are those of a face, flattened.
func (p *surfacePiece) corners(f *pressedFace) [][2]float64 {
	c := p.flat(f.centre)
	if p.turns && !p.whole && p.hi[0] > p.lo[0] {
		c = p.middle(f)
	}
	out := make([][2]float64, len(f.points))
	for i, x := range f.points {
		out[i] = p.flat(x)
		if p.turns {
			out[i][0] = turned(out[i][0], c[0])
		}
	}
	return out
}

// revolvedPiece finds the axis of a piece that is a surface of revolution, or a part of one: the normals of all its faces
// meet it.
func revolvedPiece(faces []pressedFace, list []int) (surfacePiece, bool) {
	var none surfacePiece
	area := 0.0
	var mean vec3
	for _, k := range list {
		area += faces[k].area
		mean = mean.add(faces[k].normal.scale(faces[k].area))
	}
	mean = mean.scale(1 / area)
	var spread [3][3]float64
	for _, k := range list {
		d := faces[k].normal.sub(mean)
		for i := range 3 {
			for j := range 3 {
				spread[i][j] += faces[k].area * d[i] * d[j]
			}
		}
	}
	// around a cylinder or a cone the normals do not change along the axis; a dome is told by trying: upright first
	axes := eigenvectors3(spread)
	best, off := axisLine{}, 0.04
	for _, a := range append([]vec3{{0, 0, 1}}, axes[:]...) {
		if l, o, ok := meetingAxis(faces, list, a); ok && o < 0.9*off {
			best, off = l, o
		}
	}
	if best.a == (vec3{}) {
		return none, false
	}
	// how the normal goes along the generatrix: it turns in a dome, and not in a cylinder nor a cone
	lo, hi := math.Inf(1), math.Inf(-1)
	var slope, level, weight, sign float64
	for _, k := range list {
		r, n := best.across(faces[k].centre)
		sign += faces[k].area * faces[k].normal.dot(n) * r
	}
	sign = math.Copysign(1, sign)
	for _, k := range list {
		f := &faces[k]
		r, n := best.across(f.centre)
		out, up := sign*f.normal.dot(n), sign*f.normal.dot(best.a)
		phi := math.Atan2(up, out)
		lo, hi = math.Min(lo, phi), math.Max(hi, phi)
		slope += f.area * phi / area
		if out > 0.2 { // where its normal meets the axis
			w := f.area * out
			level, weight = level+w*(best.along(f.centre)-r*up/out), weight+w
		}
	}
	p := surfacePiece{faces: list, turns: true}
	angle := func(x vec3) float64 {
		d := x.sub(best.at)
		return math.Atan2(d.dot(best.v), d.dot(best.u))
	}
	if hi-lo > pieceAngle && weight > 0 {
		level /= weight
		p.flat = func(x vec3) [2]float64 {
			r, _ := best.across(x)
			return [2]float64{angle(x), math.Atan2(best.along(x)-level, r)}
		}
	} else {
		sin, cos := math.Sincos(slope)
		p.flat = func(x vec3) [2]float64 {
			r, _ := best.across(x)
			return [2]float64{angle(x), best.along(x)*cos - r*sin}
		}
	}
	p.radius = func(f *pressedFace) float64 {
		r, _ := best.across(f.centre)
		return r
	}
	// how much of a turn it takes: all but the largest gap between its faces
	type arc struct{ from, to float64 }
	var arcs []arc
	radius := 0.0
	for _, k := range list {
		radius += p.radius(&faces[k]) * faces[k].area / area
		from, to := math.Inf(1), math.Inf(-1)
		for _, q := range p.corners(&faces[k]) {
			from, to = math.Min(from, q[0]), math.Max(to, q[0])
		}
		if to-from > 2 { // on the axis: it looks everywhere
			continue
		}
		at := turned(from, 0)
		arcs = append(arcs, arc{at, at + to - from})
	}
	if len(arcs) == 0 || radius <= 0 {
		return none, false
	}
	slices.SortFunc(arcs, func(a, b arc) int { return cmp.Compare(a.from, b.from) })
	gap, start, reach := 0.0, 0.0, arcs[0].to
	for _, a := range arcs[1:] {
		if a.from-reach > gap {
			gap, start = a.from-reach, a.from
		}
		reach = math.Max(reach, a.to)
	}
	if g := arcs[0].from + 2*math.Pi - reach; g > gap {
		gap, start = g, arcs[0].from
	}
	if p.whole = gap < 1e-6; p.whole {
		start, gap = 0, 0
	}
	p.lo[0], p.hi[0] = start, start+2*math.Pi-gap
	ends := p
	ends.bounds(faces)
	p.lo[1], p.hi[1] = ends.lo[1], ends.hi[1]
	p.size[0] = radius * (p.hi[0] - p.lo[0])
	p.size[1] = area / p.size[0]
	return p, true
}

// axisLine is an axis: a point of it, its direction and two across it.
type axisLine struct{ at, a, u, v vec3 }

func (l axisLine) along(p vec3) float64 { return p.sub(l.at).dot(l.a) }

// across gives how far a point is from the axis, and towards where.
func (l axisLine) across(p vec3) (float64, vec3) {
	d := p.sub(l.at)
	d = d.sub(l.a.scale(d.dot(l.a)))
	r := d.norm()
	if r == 0 {
		return 0, l.u
	}
	return r, d.scale(1 / r)
}

// meetingAxis finds the axis of a direction that the normals of the faces meet, the nearest to all of them, and how far
// they pass from it, over its distance to the faces.
func meetingAxis(faces []pressedFace, list []int, a vec3) (axisLine, float64, bool) {
	l := axisLine{a: a}
	if l.a.norm() == 0 {
		return l, 0, false
	}
	l.a = l.a.scale(1 / l.a.norm())
	l.u = vec3{1, 0, 0}
	if math.Abs(l.a[0]) > 0.9 {
		l.u = vec3{0, 1, 0}
	}
	l.u = l.u.sub(l.a.scale(l.u.dot(l.a)))
	l.u = l.u.scale(1 / l.u.norm())
	l.v = l.a.cross(l.u)
	// Σ area · ((p − c) × n)² across the axis is the least
	var xx, xy, yy, bx, by, weight float64
	for _, k := range list {
		f := &faces[k]
		n0, n1, p0, p1 := f.normal.dot(l.u), f.normal.dot(l.v), f.centre.dot(l.u), f.centre.dot(l.v)
		c := p0*n1 - p1*n0
		xx, xy, yy = xx+f.area*n1*n1, xy-f.area*n1*n0, yy+f.area*n0*n0
		bx, by, weight = bx+f.area*n1*c, by-f.area*n0*c, weight+f.area
	}
	det := xx*yy - xy*xy
	if det < 1e-4*weight*weight {
		return l, 0, false // they all look the same way
	}
	l.at = l.u.scale((bx*yy - by*xy) / det).add(l.v.scale((by*xx - bx*xy) / det))
	var off, far float64
	for _, k := range list {
		f := &faces[k]
		r, n := l.across(f.centre)
		side := l.a.cross(n)
		off, far = off+f.area*sq(r*f.normal.dot(side)), far+f.area*r*r
	}
	if far == 0 {
		return l, 0, false
	}
	return l, math.Sqrt(off / far), true
}

// zones are the arrows of the piece, one for each zone of about the size h.
func (p *surfacePiece) zones(faces []pressedFace, h float64) []surfaceArrow {
	rows := max(1, int(math.Round(p.size[1]/h)))
	high := math.Max((p.hi[1]-p.lo[1])/float64(rows), 1e-12)
	rowOf := func(t float64) int { return max(0, min(rows-1, int(math.Floor((t-p.lo[1])/high)))) }
	// the columns: the same in all the rows, but where the piece narrows a lot (a dome, a cone), half of them, or half of
	// that…, so that they go on from one row to the next
	columns := make([]int, rows)
	if p.radius == nil {
		for r := range columns {
			columns[r] = max(1, int(math.Round(p.size[0]/h)))
		}
	} else {
		areas, radii := make([]float64, rows), make([]float64, rows)
		for _, k := range p.faces {
			r := rowOf(p.middle(&faces[k])[1])
			areas[r], radii[r] = areas[r]+faces[k].area, radii[r]+faces[k].area*p.radius(&faces[k])
		}
		most := 0.0
		for r := range radii {
			if areas[r] > 0 {
				radii[r] /= areas[r]
			}
			most = math.Max(most, radii[r])
		}
		arc := p.hi[0] - p.lo[0]
		n := max(1, int(math.Round(most*arc/h)))
		if p.whole {
			n = max(8, 8*int(math.Round(most*arc/h/8)))
		}
		for r := range columns {
			columns[r] = n
			for radii[r] > 0 && columns[r]%2 == 0 && columns[r] > 2 && radii[r]*arc/float64(columns[r]) < 0.6*h {
				columns[r] /= 2
			}
		}
	}
	wide := func(row int) float64 { return math.Max((p.hi[0]-p.lo[0])/float64(columns[row]), 1e-12) }
	// (not within the limits yet)
	columnOf := func(x float64, row int) int { return int(math.Floor((x - p.lo[0]) / wide(row))) }
	limit := func(c, row int) int {
		if p.whole {
			return ((c % columns[row]) + columns[row]) % columns[row]
		}
		return max(0, min(columns[row]-1, c))
	}
	type zone struct {
		area   float64
		sum    vec3
		centre vec3
		faces  []int // the faces whose centre is in it
		over   int   // 1 + the face over its middle
		at     vec3
		f      vec3 // the load there
	}
	grid := make([][]*zone, rows)
	for r := range grid {
		grid[r] = make([]*zone, columns[r])
	}
	at := func(c, r int) *zone {
		if grid[r][c] == nil {
			grid[r][c] = &zone{}
		}
		return grid[r][c]
	}
	for _, k := range p.faces {
		f := &faces[k]
		m := p.middle(f)
		row := rowOf(m[1])
		z := at(limit(columnOf(m[0], row), row), row)
		z.area += f.area
		z.sum, z.centre = z.sum.add(f.mean().scale(f.area)), z.centre.add(f.centre.scale(f.area))
		z.faces = append(z.faces, k)
		// the zones whose middle it covers
		corners := p.corners(f)
		a, b := corners[0], corners[0]
		for _, q := range corners[1:] {
			for c := range 2 {
				a[c], b[c] = math.Min(a[c], q[c]), math.Max(b[c], q[c])
			}
		}
		if p.turns && b[0]-a[0] > 2 {
			continue // on the axis
		}
		for r := rowOf(a[1]); r <= rowOf(b[1]); r++ {
			for c := columnOf(a[0], r); c <= columnOf(b[0], r); c++ {
				if !p.whole && (c < 0 || c >= columns[r]) {
					continue
				}
				q := [2]float64{p.lo[0] + (float64(c)+0.5)*wide(r), p.lo[1] + (float64(r)+0.5)*high}
				if x, load, ok := f.under(q, corners); ok {
					z := at(limit(c, r), r)
					z.over, z.at, z.f = k+1, x, load
				}
			}
		}
	}
	var out []surfaceArrow
	put := func(row int, z *zone) {
		a := surfaceArrow{side: math.Min(p.size[0]/float64(columns[row]), p.size[1]/float64(rows))}
		var f *pressedFace
		if z.over > 0 {
			f, a.at, a.f = &faces[z.over-1], z.at, z.f
		} else {
			// (a corner of the piece, or a hole: the middle of what there is, on the nearest face)
			middle := z.centre.scale(1 / z.area)
			f = &faces[z.faces[0]]
			for _, k := range z.faces {
				if faces[k].centre.sub(middle).norm() < f.centre.sub(middle).norm() {
					f = &faces[k]
				}
			}
			a.at, a.f = f.centre, f.mean()
		}
		a.normal, a.closed, a.within, a.nodes, a.sheared = f.normal, f.closed, f.within, f.nodes, f.sheared()
		if len(z.faces) > 1 {
			a.f = z.sum.scale(1 / z.area)
			a.normal = vec3{}
			along := 0.0
			for _, k := range z.faces {
				a.normal = a.normal.add(faces[k].normal.scale(faces[k].area))
				a.sheared = a.sheared || faces[k].sheared()
				along += faces[k].mean().dot(faces[k].normal) * faces[k].area / z.area
			}
			a.normal = a.normal.scale(1 / a.normal.norm())
			if !a.sheared { // (a pressure, also where the surface is curved)
				a.f = a.normal.scale(along)
			}
		}
		out = append(out, a)
	}
	var best *zone
	where := 0
	for r := range grid {
		whole := p.size[0] / float64(columns[r]) * p.size[1] / float64(rows)
		for _, z := range grid[r] {
			if z == nil {
				continue
			}
			if z.over > 0 || z.area > 0.5*whole {
				put(r, z)
			}
			if z.area > 0 && (best == nil || z.area > best.area) {
				best, where = z, r
			}
		}
	}
	if len(out) == 0 { // thin or ragged: one
		put(where, best)
	}
	return out
}

// under gives the point of a face at a place of its flat drawing, and the load there, linear between its corners; not when
// it is out of the face.
func (f *pressedFace) under(q [2]float64, corners [][2]float64) (vec3, vec3, bool) {
	a := corners[0]
	for i := 1; i+1 < len(corners); i++ {
		b, c := corners[i], corners[i+1]
		d := (b[0]-a[0])*(c[1]-a[1]) - (b[1]-a[1])*(c[0]-a[0])
		if d == 0 {
			continue
		}
		s := ((q[0]-a[0])*(c[1]-a[1]) - (q[1]-a[1])*(c[0]-a[0])) / d
		t := ((b[0]-a[0])*(q[1]-a[1]) - (b[1]-a[1])*(q[0]-a[0])) / d
		if s >= -1e-6 && t >= -1e-6 && s+t <= 1+1e-6 {
			mix := func(v []vec3) vec3 { return v[0].scale(1 - s - t).add(v[i].scale(s)).add(v[i+1].scale(t)) }
			return mix(f.points), mix(f.f), true
		}
	}
	return vec3{}, vec3{}, false
}
