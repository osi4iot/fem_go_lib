package fem

import (
	"context"
	"errors"
	"fmt"
	"math"
	"runtime"
	"runtime/debug"
	"sync"
	"time"

	"gonum.org/v1/gonum/mat"

	"github.com/osi4iot/fem_go_lib/fem/amg"
)

// The iterative solver (analysis.solver "iterative"): the conjugate gradient preconditioned by the multigrid of AMGCL
// (package amg, with -tags amgcl), for the static analyses of 3D solids, linear and by Newton. Its memory grows with
// the mesh, where the factors of a direct solver fill in. "Factorising" a matrix prepares its multigrid, and each
// solution iterates. Where it does not converge, or the matrix is not positive definite (a tangent past a limit load),
// a direct solver takes the matrix if it fits in the memory limit of the call.

const (
	iterativeTol = 1e-6 // the residual of a solution, relative to the right-hand side
	iterativeMax = 1000 // iterations
	// iterativeBytes is what the multigrid and its preparation take at most for each entry kept of the matrix (its upper
	// triangle), measured on TETRA10 and HEXA8
	iterativeBytes = 65
	// returnEntries: from these entries of the matrix (some 8 MB) its garbage is worth a collection
	returnEntries = 1e6
	// freeEnergy is the energy of a rigid motion, relative to that of its nodes moving one by one, under which nothing
	// holds it
	freeEnergy = 1e-11
)

// iterativeRun is what the matrices of an analysis by the iterative solver share.
type iterativeRun struct {
	place    []int32   // of each equation, three for each node with any
	xyz      []float64 // of those nodes, centred
	checked  bool      // the supports hold the structure
	solved   int       // solutions
	longest  int       // iterations of the longest
	auto     bool      // chosen by "auto", not asked by the model
	most     int       // iterations of a solution, before a direct solver goes on
	stable   bool      // the matrices are positive definite: without large displacements
	direct   string    // why a direct solver goes on alone, once it has not converged
	by       string    // which one
	switched int       // matrices that a direct solver took because they were not positive definite
}

// iterFactor is the multigrid of a matrix, or the factors of the direct solver that took its place.
type iterFactor struct {
	run    *iterativeRun
	ctx    context.Context
	sys    *amg.System
	free   func()
	direct *skyline[float64]
}

// iterativeOf is the run of an analysis that asks for the iterative solver.
func iterativeOf(ctx context.Context) *iterativeRun {
	c, _ := ctx.Value(solverKey{}).(chosen)
	return c.iterative
}

// iterativeFor gives the reason why a model cannot go to the iterative solver, "" when it can.
func (m *Model) iterativeFor() string {
	switch {
	case m.coupled || m.Problem != "structural" || m.Analysis != "static":
		return "takes static structural analyses only"
	case len(m.contacts) > 0:
		return "does not take contact"
	case m.uni != nil:
		return "does not take one-way supports, springs or bars"
	case len(m.follows) > 0:
		return "does not take loads that follow the structure, whose tangent is not symmetric"
	case len(m.axes) > 0:
		return "does not take supports in local axes"
	case m.geo.on && m.geo.arc && !m.plasticRun() || m.geo.push != nil || m.geo.collapse:
		return "does not follow a path past its limit load (arc length, pushover, collapse)"
	case m.geo.branch || len(m.geo.imperfect) > 0:
		return "does not take the shapes of buckling (branch, imperfection)"
	}
	for _, el := range m.elems {
		if el.typ.kind != kindSolid || el.typ.dim != 3 {
			return "takes 3D solids only (TETRA4, TETRA10, HEXA8)"
		}
	}
	return ""
}

// settleIterative refuses a model that the iterative solver does not take.
func (m *Model) settleIterative(e *errorList) {
	if m.solver != solverIterative {
		return
	}
	if why := m.iterativeFor(); why != "" {
		e.add("analysis.solver", "the iterative solver %s: use \"auto\"", why)
	}
}

// number takes note of where each equation of the system is.
func (it *iterativeRun) number(s *system) {
	it.place, it.xyz = make([]int32, len(s.dofOf)), nil
	lo, hi := s.m.bounds()
	last, block := -1, int32(-1)
	for e, d := range s.dofOf { // ascending by nodes
		if node := d / s.per; node != last {
			last = node
			block++
			for c, x := range s.m.Nodes[node] {
				it.xyz = append(it.xyz, x-(lo[c]+hi[c])/2)
			}
		}
		it.place[e] = 3*block + int32(d%s.per)
	}
}

// factoriseIterative prepares the multigrid of s if its analysis asks for it (done).
func factoriseIterative[T scalar](s *skyline[T], ctx context.Context) (done bool, err error) {
	if s.iter != nil {
		s.iter.release()
		s.iter = nil
	}
	a, real := any(s).(*skyline[float64])
	it := iterativeOf(ctx)
	if !real || it == nil || it.direct != "" || a.rows == nil || a.n == 0 || len(it.place) != a.n {
		return false, nil
	}
	if err := ctx.Err(); err != nil {
		return true, err
	}
	for j := range a.n { // as the skyline, whose pivot they would make so
		if d := a.diag(j); !(d > 0) || math.IsInf(d, 0) {
			if math.IsNaN(d) || math.IsInf(d, 0) || d == 0 {
				return true, &pivotError{j}
			}
			it.switched++
			return false, nil // not positive definite
		}
	}
	if !it.checked {
		if eq := it.freeMotion(a); eq >= 0 {
			return true, &pivotError{eq}
		}
		it.checked = true
	}
	begin := time.Now()
	if len(a.v) > returnEntries {
		// what numbering and assembling left behind goes back to the system: the multigrid, in memory of C, takes the most
		// while it is prepared
		debug.FreeOSMemory()
	}
	sys, err := amg.New(a.start, a.rows, a.v, it.place, it.xyz)
	if err != nil {
		it.giveUp(ctx, err, a)
		return false, nil
	}
	f := &iterFactor{run: it, ctx: ctx, sys: sys}
	f.free = sync.OnceFunc(sys.Free)
	runtime.AddCleanup(a, func(free func()) { free() }, f.free)
	a.iter = f
	if it.solved == 0 {
		progressOf(ctx).logf("multigrid ready in %s: it takes %s", Seconds(time.Since(begin).Seconds()), Megabytes(sys.MB()))
	}
	return true, nil
}

func (f *iterFactor) release() {
	f.free()
	f.direct = nil
}

// giveUp leaves the rest of the analysis to a direct solver, that of the matrix s.
func (it *iterativeRun) giveUp(ctx context.Context, why error, s *skyline[float64]) {
	it.direct, it.by = why.Error(), solverName(directFor(solverAuto, s.first))
	progressOf(ctx).logf("solver: %s (direct) goes on, the iterative one gives up: %s", it.by, it.direct)
}

// solve overwrites b with the solution. When nothing can give it, the analysis is ended (memoryLimit.refused, or ctx)
// and b is zero.
func (f *iterFactor) solve(s *skyline[float64], b []float64) {
	if f.direct != nil {
		f.direct.solve(b)
		return
	}
	begin := time.Now()
	it, pr := f.run, progressOf(f.ctx)
	its, res, err := f.sys.Solve(f.ctx, b, iterativeTol, it.most)
	runtime.KeepAlive(s)
	if err == nil {
		tell := pr.stepf
		if it.solved == 0 {
			tell = pr.logf
		}
		it.solved, it.longest = it.solved+1, max(it.longest, its)
		tell("iterative solver: %d iterations in %s, residual %.1e", its, Seconds(time.Since(begin).Seconds()), res)
		return
	}
	if f.ctx.Err() == nil {
		if errors.Is(err, amg.ErrIndefinite) && it.stable {
			// the matrix is, and not its multigrid, which is in single precision
			err = errors.New("the equations are too ill-conditioned for its multigrid, as those of slender or thin pieces")
		}
		if errors.Is(err, amg.ErrSlow) && it.most < iterativeMax {
			// the choice of "auto": the iterations go on if a direct solver does not fit
			if f.direct = it.tryDirect(f.ctx, s); f.direct != nil {
				it.giveUp(f.ctx, fmt.Errorf("%w (%d iterations, residual %.1e)", err, its, res), s)
				f.free()
				f.direct.solve(b)
				return
			}
			if f.ctx.Err() == nil {
				it.most = iterativeMax
				f.solve(s, b)
				return
			}
			clear(b)
			return
		}
		if errors.Is(err, amg.ErrIndefinite) {
			it.switched++
			pr.stepf("solver: %s (direct) takes this matrix, which is not positive definite", solverName(directFor(solverAuto, s.first)))
		} else {
			it.giveUp(f.ctx, fmt.Errorf("%w (%d iterations, residual %.1e)", err, its, res), s)
		}
		if f.direct, err = it.factoriseDirect(f.ctx, s, err); err == nil {
			f.free()
			f.direct.solve(b)
			return
		}
	}
	clear(b)
}

// tryDirect factorises s by a direct solver, if it fits in the memory limit, without ending the analysis when it does not.
func (it *iterativeRun) tryDirect(ctx context.Context, s *skyline[float64]) *skyline[float64] {
	limit := memoryLimitOf(ctx)
	if limit == nil {
		a, _ := it.factoriseDirect(ctx, s, amg.ErrSlow)
		return a
	}
	own, trial := withMemoryLimit(ctx, limit.limitMB)
	defer trial.cancel()
	trial.keptMB = limit.keptMB
	a, err := it.factoriseDirect(own, s, amg.ErrSlow)
	if err != nil {
		progressOf(ctx).logf("iterative solver: not solved in %d iterations, but a direct one cannot take it (%v): the iterations go on", it.most, err)
		return nil
	}
	return a
}

// factoriseDirect factorises s by a direct solver, if it fits: s stays as it is.
func (it *iterativeRun) factoriseDirect(ctx context.Context, s *skyline[float64], why error) (*skyline[float64], error) {
	limit := memoryLimitOf(ctx)
	refuse := func(mb float64) error {
		err := &SolveError{fmt.Sprintf("the iterative solver failed (%v), and a direct one needs about %.0f MB, with a limit of %d MB: "+
			"use a coarser mesh, elements less flat, or more memory", why, mb, limit.limitMB)}
		limit.refused = err
		limit.cancel()
		return err
	}
	a := *s
	a.iter, a.direct = nil, nil
	if !directFor(solverAuto, s.first) {
		mb := float64(profile(s.first)) * 8 / (1 << 20)
		if limit != nil {
			mb += limit.keptMB
		}
		if limit != nil && mb > float64(limit.limitMB) {
			return nil, refuse(mb)
		}
		a.v = append([]float64(nil), s.v...) // the skyline factorises in place
	}
	// without the iterative solver, which would take it again
	_, err := a.factorise(context.WithValue(ctx, solverKey{}, chosen{}))
	if limit != nil && limit.refused != nil {
		return nil, refuse(limit.keptMB + float64(limit.askedMB))
	}
	if err != nil {
		if limit != nil && ctx.Err() == nil {
			limit.refused = &SolveError{fmt.Sprintf("the iterative solver failed (%v), and a direct one too: %v", why, err)}
			limit.cancel()
		}
		return nil, err
	}
	return &a, nil
}

// name is that of the solver in the results.
func (it *iterativeRun) name() string {
	if it.direct != "" {
		return "iterative, then direct"
	}
	return "iterative"
}

// warnings tells in the results what the iterative solver could not do.
func (it *iterativeRun) warnings() (w []string) {
	if it.direct != "" && !it.auto {
		w = append(w, fmt.Sprintf("the iterative solver did not solve the equations (%s): a direct solver did. For this model "+
			`analysis.solver "auto" is faster`, it.direct))
	}
	if it.switched > 0 {
		w = append(w, fmt.Sprintf("%d tangents were not positive definite: the structure may have gone past a limit load or a "+
			`bifurcation, which only the direct solvers follow (analysis.solver "auto")`, it.switched))
	}
	return w
}

// freeMotion looks for a rigid motion that nothing holds, of the whole structure or of a part of it apart from the
// rest: the conjugate gradient would give one of the many solutions and say nothing. It gives the equation that moves
// the most, −1 if there is none. (Solids have no other mechanisms than these.)
func (it *iterativeRun) freeMotion(a *skyline[float64]) int {
	nodes := len(it.xyz) / 3
	part := make([]int, nodes)
	for i := range part {
		part[i] = i
	}
	root := func(i int) int {
		for part[i] != i {
			part[i] = part[part[i]]
			i = part[i]
		}
		return i
	}
	for j := range a.n {
		for k := a.start[j]; k < a.start[j+1]; k++ {
			if p, q := root(int(it.place[a.rows[k]]/3)), root(int(it.place[j]/3)); p != q && a.v[k] != 0 {
				part[max(p, q)] = min(p, q)
			}
		}
	}
	type body struct {
		n    float64
		c    vec3
		size float64
		g, d *mat.SymDense // the energy of the six motions, and that of the nodes one by one
	}
	bodies := map[int]*body{}
	of := make([]*body, nodes)
	for i := range nodes {
		r := root(i)
		b := bodies[r]
		if b == nil {
			b = &body{g: mat.NewSymDense(6, nil), d: mat.NewSymDense(6, nil)}
			bodies[r] = b
		}
		of[i] = b
		b.n++
		for c := range 3 {
			b.c[c] += it.xyz[3*i+c]
		}
	}
	for _, b := range bodies {
		for c := range 3 {
			b.c[c] /= b.n
		}
	}
	for i, b := range of {
		for c := range 3 {
			b.size = math.Max(b.size, math.Abs(it.xyz[3*i+c]-b.c[c]))
		}
	}
	// the six motions on an equation: three translations and three turns about the centre of its body
	modes := make([][6]float64, a.n)
	for e, p := range it.place {
		i, c := int(p/3), int(p%3)
		b := of[i]
		var x vec3
		for k := range 3 {
			x[k] = (it.xyz[3*i+k] - b.c[k]) / math.Max(b.size, math.SmallestNonzeroFloat32)
		}
		modes[e][c] = 1
		u, v := (c+1)%3, (c+2)%3
		modes[e][3+u], modes[e][3+v] = x[v], -x[u]
	}
	add := func(m *mat.SymDense, p, q *[6]float64, k float64) {
		for r := range 6 {
			for s := r; s < 6; s++ {
				m.SetSym(r, s, m.At(r, s)+k*p[r]*q[s])
			}
		}
	}
	// K·R by the differences of the motion between nodes is not at hand: the products, whose rounding stays well under
	// what a single support gives
	kr := make([][6]float64, a.n)
	for j := range a.n {
		for k := a.start[j]; k < a.start[j+1]; k++ {
			i, x := int(a.rows[k]), a.v[k]
			for r := range 6 {
				kr[j][r] += x * modes[i][r]
				if i != j {
					kr[i][r] += x * modes[j][r]
				}
			}
		}
	}
	for e := range a.n {
		b := of[it.place[e]/3]
		add(b.g, &modes[e], &kr[e], 1)
		add(b.d, &modes[e], &modes[e], a.diag(e))
	}
	for _, b := range bodies {
		// the least energy of a motion: the smallest eigenvalue of g relative to d
		for r := range 6 { // a body so small or thin that a turn moves nothing
			b.d.SetSym(r, r, b.d.At(r, r)*(1+1e-9)+math.SmallestNonzeroFloat32)
		}
		var chol mat.Cholesky
		if !chol.Factorize(b.d) {
			continue
		}
		var l mat.TriDense
		chol.LTo(&l)
		var half, scaled mat.Dense
		if half.Solve(&l, b.g) != nil || scaled.Solve(&l, half.T()) != nil {
			continue
		}
		sym := mat.NewSymDense(6, nil)
		for r := range 6 {
			for s := r; s < 6; s++ {
				sym.SetSym(r, s, (scaled.At(r, s)+scaled.At(s, r))/2)
			}
		}
		var eig mat.EigenSym
		if !eig.Factorize(sym, true) || eig.Values(nil)[0] > freeEnergy {
			continue
		}
		var vecs mat.Dense
		eig.VectorsTo(&vecs)
		var q mat.VecDense
		if q.SolveVec(l.T(), vecs.ColView(0)) != nil {
			continue
		}
		most, eq := -1.0, 0
		for e := range a.n {
			if of[it.place[e]/3] != b {
				continue
			}
			u := 0.0
			for r := range 6 {
				u += q.AtVec(r) * modes[e][r]
			}
			if math.Abs(u) > most*(1+1e-9) {
				most, eq = math.Abs(u), e
			}
		}
		return eq
	}
	return -1
}

// Solvers names the solvers of linear systems that the library was built with.
func Solvers() string {
	if amg.Linked {
		return DirectSolvers() + ", iterative (AMGCL " + amg.Version + ")"
	}
	return DirectSolvers()
}
