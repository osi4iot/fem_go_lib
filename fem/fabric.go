package fem

import (
	"fmt"
	"math"
)

// Membranes and cables among the bars, shells and solids of a static analysis with geometry nonlinear (geometric.go),
// with their prestress (FORMAT.md §6.1b). The membrane analysis (membrane_model.go) has the air of the chambers and the
// fabric cut without stress; this one, what a tensile structure needs: the frame that holds it, and the tension it is
// built with.
//   - CABLE3D: the total Lagrangian truss of geometric.go that only pulls, N = N₀ + EA·(ε − α·ΔT); below zero it is slack
//     and keeps residualStiffness of its stiffness.
//   - MEMBRANE3: the triangle of constant strain of the membrane analysis, total Lagrangian, S = S₀ + D·(E − α·ΔT), with
//     the same tension field when it wrinkles. The prestress enters as the strain that gives it, C·S₀.
//   - TRUSS3D takes a prestress too, and works both ways.
//
// The prestress is that of the geometry given, which it does not leave in equilibrium: the forces that it lacks there
// (pre) hold the structure at first and are let go as the loads come (holdPrestress). So the cables
// and the membranes are stiff across them from the first iteration.

// cableName is the cable of the nonlinear static analysis: a truss for everything that is not its law.
const cableName = "CABLE3D"

// slackTension is the least tension of a cable for its stiffness across it, over its EA, while the structure is far from
// the equilibrium (in the tangent alone: the forces do not know it): enough for one that hangs under its weight to find
// its shape in a few steps. It goes down with the root of the residual from slackResidual, so that at the end it does
// not hold back the cables that are nearly slack.
const (
	slackTension  = 1e-4
	slackResidual = 1e-3
)

// slackFloor is that least tension now, over EA.
func (p *geoProblem) slackFloor() float64 {
	return slackTension * math.Min(1, math.Sqrt(p.residual()/slackResidual))
}

func (el *element) cable() bool { return el.typ.kind == kindTruss && el.typ.name == cableName }

// sheet tells whether an element is a surface in space: a shell or a membrane.
func (t *elemType) sheet() bool { return t.kind == kindShell || t.kind == kindMembrane }

// prestress is that of an element: the axial force of a cable or truss (N), or the forces per width of a membrane along
// its warp and its weft (N/m).
type prestress struct {
	v    [2]float64
	both bool // two values were given
}

// readPrestress reads the key prestress of a property.
func readPrestress(c *object) *prestress {
	if !c.has("prestress") {
		c.used["prestress"] = true
		return nil
	}
	if v, ok := toNumber(c.m["prestress"]); ok {
		c.used["prestress"] = true
		return &prestress{v: [2]float64{v, v}}
	}
	if v := c.vector("prestress", 2); v != nil {
		return &prestress{v: [2]float64{v[0], v[1]}, both: true}
	}
	return nil
}

// settleFabric checks the membranes, the cables and the prestress of a model.
func (m *Model) settleFabric(e *errorList) {
	for k, el := range m.elems {
		path := fmt.Sprintf("elements[%d]", k)
		fabric := el.cable() || el.typ.kind == kindMembrane
		if !fabric && el.prestress == nil {
			continue
		}
		what := el.typ.name
		if !fabric {
			what = "the prestress"
		}
		if m.Problem != "structural" || m.coupled || m.Analysis != "static" || !m.geo.on {
			e.add(path, "%s is for the static analysis with geometry nonlinear (analysis.geometry \"nonlinear\")%s", what,
				map[bool]string{true: ", or for the membrane analysis"}[fabric])
			return
		}
		if fabric && el.only != 0 {
			e.add(path, "%s takes no only: it works in tension", what)
			return
		}
		if el.typ.kind == kindMembrane {
			switch {
			case len(el.sec.layers) > 0 || el.sec.angle != 0:
				e.add(path, "MEMBRANE3 takes no layers nor angle: orientation gives its warp")
				return
			case el.mat.isOrtho() && el.mat.Nu*el.mat.Nu >= el.mat.E/el.mat.E2:
				e.add(path, "material %s: nu² must be smaller than E/E2", el.matName)
				return
			}
		}
		ps := el.prestress
		if ps == nil {
			continue
		}
		switch {
		case el.typ.kind != kindTruss && el.typ.kind != kindMembrane:
			e.add(path, "%s takes no prestress: TRUSS3D, TRUSS2D, CABLE3D and MEMBRANE3 do", el.typ.name)
			return
		case el.typ.kind == kindTruss && ps.both:
			e.add(path, "the prestress of %s is a number, its axial force (N)", el.typ.name)
			return
		case fabric && (ps.v[0] < 0 || ps.v[1] < 0):
			e.add(path, "the prestress of %s must be a tension (not negative)", el.typ.name)
			return
		case el.only != 0:
			e.add(path, "a truss with only takes no prestress: CABLE3D is the one that only pulls")
			return
		}
	}
}

// prestressed tells whether some element has a prestress.
func (m *Model) prestressed() bool {
	for _, el := range m.elems {
		if el.prestress != nil && el.prestress.v != [2]float64{} {
			return true
		}
	}
	return false
}

// firstStage names what the first stage of the analysis applies.
func (m *Model) firstStage() string {
	fixed := false
	for _, lc := range m.cases {
		fixed = fixed || lc.fixed
	}
	switch {
	case !m.prestressed():
		return "the fixed loads"
	case fixed:
		return "the prestress and the fixed loads"
	}
	return "the forces of the prestress"
}

// fabricOf is the membrane element of the membrane analysis for a MEMBRANE3 of a structure: its stiffness per width in
// its axes (those of SHELL3D: x the warp), and its gradients.
func (m *Model) fabricOf(el *element) memElem {
	g, t := el.shell, el.sec.T
	e1, e2, nu := el.mat.E, el.mat.E, el.mat.Nu
	if el.mat.isOrtho() {
		e2 = el.mat.E2
	}
	d := 1 - nu*nu*e2/e1
	x := memElem{A0: g.area, axes: [2]vec3{g.axes[0], g.axes[1]}}
	x.D = [3][3]float64{{t * e1 / d, t * nu * e2 / d, 0}, {t * nu * e2 / d, t * e2 / d, 0}, {0, 0, t * el.mat.G}}
	x.C = invert3(x.D)
	dx, dy := g.gradients()
	for i := range 3 {
		x.g[i] = [2]float64{dx[i], dy[i]}
	}
	copy(x.n[:], el.nodes)
	return x
}

// prestrain is the strain that gives the prestress of a membrane, and the one its change of temperature frees.
func (m *Model) prestrain(el *element, x *memElem) (pre, hot [3]float64) {
	if ps := el.prestress; ps != nil {
		pre = mul3(x.C, [3]float64{ps.v[0], ps.v[1], 0})
	}
	if dT := el.loads.dT[0]; dT != 0 {
		a2 := el.mat.Alpha
		if el.mat.isOrtho() && el.mat.Alpha2 != 0 {
			a2 = el.mat.Alpha2
		}
		hot = [3]float64{el.mat.Alpha * dT, a2 * dT, 0}
	}
	return pre, hot
}

// membranePiece is the piece of a membrane in the system: its elastic stiffness with the geometry given (which gives the
// places of the matrix) and its loads, without those of its temperature (geoMembrane has them).
func (m *Model) membranePiece(el *element) *piece {
	g := el.shell
	x := m.fabricOf(el)
	p := newPiece(9)
	w := el.loads.body.scale(el.sec.T).add(g.toGlobal(el.loads.surface)).scale(g.area / 3)
	pc := el.loads.corners
	B := x.variation([2]vec3{g.axes[0], g.axes[1]})
	k := x.stiffness(B, x.D, [3]float64{}, nil)
	copy(p.k, k[:])
	for a, n := range el.nodes {
		f := w.add(g.axes[2].scale(g.area / 12 * (pc[a] + pc[0] + pc[1] + pc[2])))
		for c := range 3 {
			p.dofs[3*a+c], p.f[3*a+c] = 6*n+c, f[c]
		}
	}
	return p
}

// variation is B: that of E11, E22 and 2·E12 with the displacement of each node, F the gradient of the deformation.
func (x *memElem) variation(F [2]vec3) (B [3][3]vec3) {
	for a := range 3 {
		ga := x.g[a]
		B[a] = [3]vec3{F[0].scale(ga[0]), F[1].scale(ga[1]), F[1].scale(ga[0]).add(F[0].scale(ga[1]))}
	}
	return B
}

// stiffness is A₀·(Bᵀ·D·B + gᵀ·S·g·I), by rows (9 × 9), into k if it is not nil.
func (x *memElem) stiffness(B [3][3]vec3, D [3][3]float64, S [3]float64, k []float64) []float64 {
	if k == nil {
		k = make([]float64, 81)
	}
	for b := range 3 {
		var db [3]vec3
		for p := range 3 {
			db[p] = B[b][0].scale(D[p][0]).add(B[b][1].scale(D[p][1])).add(B[b][2].scale(D[p][2]))
		}
		gb := x.g[b]
		for a := range 3 {
			ga := x.g[a]
			geo := x.A0 * (ga[0]*(S[0]*gb[0]+S[2]*gb[1]) + ga[1]*(S[2]*gb[0]+S[1]*gb[1]))
			for i := range 3 {
				for j := range 3 {
					v := 0.0
					for p := range 3 {
						v += B[a][p][i] * db[p][j]
					}
					k[(3*a+i)*9+3*b+j] = x.A0 * v
				}
				k[(3*a+i)*9+3*b+i] += geo
			}
		}
	}
	return k
}

// geoMembrane is a membrane of the nonlinear analysis.
type geoMembrane struct {
	el       *element
	x        memElem
	pre, hot [3]float64 // the strains of its prestress and of its change of temperature at full load
	// of the last evaluation: the gradient of the deformation, the elastic strain, the forces per width, the state (0
	// taut, 1 wrinkled, 2 slack), the larger principal strain and the direction of the wrinkles
	F     [2]vec3
	E, S  [3]float64
	state int8
	e1    float64
	th    float64
}

func (c *geoMembrane) dofs() (d [9]int) {
	for i := range d {
		d[i] = 6*c.x.n[i/3] + i%3
	}
	return d
}

// membrane evaluates a membrane: its internal forces on the translations of its nodes.
func (p *geoProblem) membrane(c *geoMembrane, lam float64) []float64 {
	x := &c.x
	// H = Σ u_a ⊗ g_a: the strain from the displacements, without the rounding of the coordinates
	var H [2]vec3
	for a, n := range x.n {
		u := p.disp(n)
		H[0], H[1] = H[0].add(u.scale(x.g[a][0])), H[1].add(u.scale(x.g[a][1]))
	}
	t := x.axes
	c.F = [2]vec3{t[0].add(H[0]), t[1].add(H[1])}
	c.E = [3]float64{t[0].dot(H[0]) + H[0].dot(H[0])/2, t[1].dot(H[1]) + H[1].dot(H[1])/2,
		t[0].dot(H[1]) + t[1].dot(H[0]) + H[0].dot(H[1])}
	for i := range 3 {
		c.E[i] += c.pre[i] - lam*c.hot[i]
	}
	S, st, e1, th := x.stressHint(c.E, c.th)
	c.S, c.state, c.e1 = S, st, e1
	if st == 1 {
		c.th = th
	}
	P0 := c.F[0].scale(S[0]).add(c.F[1].scale(S[2]))
	P1 := c.F[0].scale(S[2]).add(c.F[1].scale(S[1]))
	f := make([]float64, 9)
	for a := range 3 {
		v := P0.scale(x.A0 * x.g[a][0]).add(P1.scale(x.A0 * x.g[a][1]))
		copy(f[3*a:], v[:])
	}
	return f
}

// The tangent of a model with cables, membranes or prestress is the mixed one: that of elements whose forces are unknowns
// of their own, which the step of Newton changes linearly (the "mixed integration points" of D. Magisano, L. Leonetti and
// G. Garcea, International Journal for Numerical Methods in Engineering 109 (2017)). A step across a cable stretches it
// by its square, EA·|Δu|²/2L², a force far larger than that of a cable that is nearly slack: with it in the stiffness
// the next step would be far too short, and a chain of short cables that sags would take Newton hundreds of them. So
// the tangent takes the strain without the square of the last step (from), which is the same at the equilibrium. The
// forces are always the exact ones.

// lastStep is what a node moved in the last step.
func (p *geoProblem) lastStep(n int) vec3 {
	return vec3{p.u[6*n] - p.from[6*n], p.u[6*n+1] - p.from[6*n+1], p.u[6*n+2] - p.from[6*n+2]}
}

// membraneTangent is the tangent of a membrane in the state of the last evaluation (9 × 9, by rows). The traces of
// compression of a slack or wrinkled one are left out of it: they would give it negative directions, as if it buckled.
func (p *geoProblem) membraneTangent(c *geoMembrane) []float64 {
	x := &c.x
	D, S, E, state := x.D, c.S, c.E, c.state
	if p.from != nil {
		var H [2]vec3
		for a, n := range x.n {
			d := p.lastStep(n)
			H[0], H[1] = H[0].add(d.scale(x.g[a][0])), H[1].add(d.scale(x.g[a][1]))
		}
		E[0] -= H[0].dot(H[0]) / 2
		E[1] -= H[1].dot(H[1]) / 2
		E[2] -= H[0].dot(H[1])
		S, state, _, _ = x.stressHint(E, c.th)
	}
	if state != 0 {
		D = x.dStressOf(E, c.th)
	}
	if h, r := (S[0]+S[1])/2, math.Hypot((S[0]-S[1])/2, S[2]); h-r < 0 {
		if h+r <= 0 {
			S = [3]float64{}
		} else { // σ₁ alone, along its direction
			cs, sn := math.Cos(math.Atan2(2*S[2], S[0]-S[1])/2), math.Sin(math.Atan2(2*S[2], S[0]-S[1])/2)
			S = [3]float64{(h + r) * cs * cs, (h + r) * sn * sn, (h + r) * cs * sn}
		}
	}
	return x.stiffness(x.variation(c.F), D, S, nil)
}

// newGeoMembrane is the membrane of an element.
func (m *Model) newGeoMembrane(el *element) *geoMembrane {
	c := &geoMembrane{el: el, x: m.fabricOf(el), th: math.NaN()}
	c.pre, c.hot = m.prestrain(el, &c.x)
	return c
}

// membraneForces evaluates the membranes, by parallelFor.
func (p *geoProblem) membraneForces(lam float64) [][]float64 {
	out := make([][]float64, len(p.membranes))
	parallelFor(len(p.membranes), 64, func(k int) { out[k] = p.membrane(p.membranes[k], lam) })
	return out
}

// holdPrestress sets the forces that hold the structure prestressed in the geometry given. They are let go as the fixed
// loads come, in the first stage, or with the load factor if there are none: a roof prestressed against its weight is
// never without it, and may be hard to find so. The arc length, whose load factor is a result, has the prestress
// whole before it: a first stage of its own.
func (p *geoProblem) holdPrestress() {
	if !p.s.m.prestressed() {
		return
	}
	p.pre = make([]float64, len(p.F))
	for _, t := range p.trusses {
		f := p.truss(t, 0, nil)
		for i, d := range trussDofs(t) {
			p.pre[d] += f[i]
		}
	}
	for k, f := range p.membraneForces(0) {
		for i, d := range p.membranes[k].dofs() {
			p.pre[d] += f[i]
		}
	}
	if g := p.s.m.geo; p.Ff == nil && (g.arc || g.push != nil || g.collapse || p.s.m.plasticRun()) {
		p.Ff, p.subF = make([]float64, len(p.F)), map[*subElement]*fixedSub{}
	}
}

// membraneResults adds the forces of the membranes and how many cables are slack to a result.
func (s *system) membraneResults(r *Result) {
	m := s.m
	var out MembraneSummary
	cables, area := 0, 0.0
	if s.geo == nil {
		return
	}
	for _, t := range s.geo.trusses {
		if t.el.cable() {
			cables++
			if t.N <= 0 {
				out.SlackCables++
			}
		}
	}
	if len(s.geo.membranes) > 0 {
		n := len(m.elems)
		mr := &MembraneResults{}
		lists := []*[]*float64{&mr.Nx, &mr.Ny, &mr.Nxy, &mr.N1, &mr.N2, &mr.Angle, &mr.State, &mr.Strain}
		for _, l := range lists {
			*l = make([]*float64, n)
		}
		for k, el := range m.elems {
			c := s.geo.membraneOf[el]
			if c == nil {
				continue
			}
			S := c.S
			h, rr := (S[0]+S[1])/2, math.Hypot((S[0]-S[1])/2, S[2])
			vals := []float64{S[0], S[1], S[2], h + rr, h - rr, math.Atan2(2*S[2], S[0]-S[1]) / 2 * 180 / math.Pi, float64(c.state), c.e1}
			for i := range vals {
				(*lists[i])[k] = &vals[i]
			}
			elem := k
			r.peak("N1", h+rr, Peak{Element: &elem})
			r.peak("N2", h-rr, Peak{Element: &elem})
			area += c.x.A0
			switch c.state {
			case 1:
				out.WrinkledArea += c.x.A0
			case 2:
				out.SlackArea += c.x.A0
			}
		}
		out.WrinkledArea /= area
		out.SlackArea /= area
		r.Membranes = mr
	}
	if cables > 0 || r.Membranes != nil {
		r.Summary.Membrane = &out
	}
}

// membranes draws the membranes: their displacements at the nodes, their forces and their state on each triangle.
func (x *viewerExporter) membranes(v *viewerMesh) {
	index := map[int]int{}
	for k, el := range x.m.elems {
		if el.typ.kind != kindMembrane {
			continue
		}
		var at [3]int
		for i, n := range el.nodes {
			j, ok := index[n]
			if !ok {
				j = v.point(x.place(x.m.Nodes[n]))
				index[n] = j
				for s := range x.states {
					v.displace(s, x.place(x.nodeDisp(&x.states[s], n)))
				}
			}
			at[i] = j
		}
		v.triangle(at[0], at[1], at[2])
		for s := range x.states {
			mr := x.states[s].r.Membranes
			for _, f := range []struct {
				name string
				of   func() []*float64
			}{{"Membrane_N1", func() []*float64 { return mr.N1 }}, {"Membrane_N2", func() []*float64 { return mr.N2 }},
				{"Membrane_State", func() []*float64 { return mr.State }}} {
				val := 0.0
				if mr != nil && f.of()[k] != nil {
					val = *f.of()[k]
				}
				for range 3 {
					v.push(v.onVertex, f.name, s, val)
				}
			}
		}
	}
}
