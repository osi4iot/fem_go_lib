package fem

import (
	"context"
	"fmt"
	"math"
	"math/cmplx"
	"slices"
)

type scalar interface{ float64 | complex128 }

func modulus[T scalar](x T) float64 {
	switch v := any(x).(type) {
	case float64:
		return math.Abs(v)
	case complex128:
		return cmplx.Abs(v)
	}
	return 0
}

// skyline is a symmetric matrix (not Hermitian when complex) stored by columns,
// each from its first non-zero row down to the diagonal; or, sparse, by the
// entries of each column that may not be zero (rows), when a direct solver
// factorises it (mumps_direct.go): the profile of a mesh of solids is mostly
// zeros. Sparse, first is still the profile (for the estimates and for the code
// that needs it, which turns the matrix into a profile: toProfile).
type skyline[T scalar] struct {
	n     int
	first []int // first stored row of each column
	start []int // position in v of the first stored row
	v     []T
	// rows, in a sparse matrix: those of column j are rows[start[j]:start[j+1]],
	// ascending, the last j. nil in a profile.
	rows []int32
	// direct: factorised by a sparse direct solver (mumps.go, with -tags mumps), which keeps the factors; v is still
	// the matrix then.
	direct *directState
	// iter: prepared for the iterative solver (iterative.go); v is still the matrix then.
	iter *iterFactor
}

// MumpsMinWork is the size, in operations of the factorisation by the skyline, from which a real matrix is factorised
// by MUMPS when the library is built with -tags mumps: 0 for all of them, +Inf for none. Without the tag it does
// nothing.
var MumpsMinWork = 1e8

func newSkyline[T scalar](first []int) *skyline[T] {
	s := &skyline[T]{n: len(first), first: first, start: make([]int, len(first)+1)}
	for j, f := range first {
		s.start[j+1] = s.start[j] + j - f + 1
	}
	s.v = make([]T, s.start[s.n])
	return s
}

// newSparse is a sparse matrix of zeros: rows of the columns from start, profile first.
func newSparse[T scalar](first, start []int, rows []int32) *skyline[T] {
	return &skyline[T]{n: len(first), first: first, start: start, rows: rows, v: make([]T, len(rows))}
}

// likeOf is a matrix of zeros stored as s is.
func likeOf[T, U scalar](s *skyline[U]) *skyline[T] {
	return &skyline[T]{n: s.n, first: s.first, start: s.start, rows: s.rows, v: make([]T, len(s.v))}
}

// sameLayout tells whether a and b store their entries at the same places.
func sameLayout[T, U scalar](a *skyline[T], b *skyline[U]) bool {
	return a.n == b.n && len(a.v) == len(b.v) && (a.rows == nil) == (b.rows == nil) &&
		(a.rows == nil || slices.Equal(a.rows, b.rows))
}

// copyFrom puts the values of from in s, which has its rows and columns. A sparse s keeps the room it has for other
// entries (reserve); one that has none for some of from's, or became a profile, is stored as from is.
func (s *skyline[T]) copyFrom(from *skyline[T]) {
	switch {
	case sameLayout(s, from):
		copy(s.v, from.v)
	case from.rows == nil:
		s.toProfile()
		copy(s.v, from.v)
	case !s.placed(from):
		s.first, s.start, s.rows, s.v = from.first, from.start, from.rows, append([]T(nil), from.v...)
	}
}

// placed puts the values of from in s, both sparse, zero where from has none, and tells whether s has room for all.
func (s *skyline[T]) placed(from *skyline[T]) bool {
	if s.rows == nil || s.n != from.n {
		return false
	}
	clear(s.v)
	for j := range s.n {
		k, end := s.start[j], s.start[j+1]
		for q := from.start[j]; q < from.start[j+1]; q++ {
			for k < end && s.rows[k] < from.rows[q] {
				k++
			}
			if k == end || s.rows[k] != from.rows[q] {
				return false
			}
			s.v[k] = from.v[q]
		}
	}
	return true
}

// reserve makes room in a sparse matrix for the entries between the equations of each group (those below zero, held, are
// left out), keeping its values: the contact couples nodes that the mesh does not, others as they slide. Nothing in a profile.
func (s *skyline[T]) reserve(groups [][]int) {
	if s.rows == nil {
		return
	}
	in := map[int][]int{} // the groups of each equation, of those without room
	for g, eqs := range groups {
		if s.holds(eqs) {
			continue
		}
		for _, e := range eqs {
			if e >= 0 {
				in[e] = append(in[e], g)
			}
		}
	}
	if len(in) == 0 {
		return
	}
	// new slices: the copies of the matrix share the old ones
	first, start := slices.Clone(s.first), make([]int, s.n+1)
	rows, v := make([]int32, 0, len(s.rows)+len(s.rows)/4), make([]T, 0, len(s.rows)+len(s.rows)/4)
	var more []int32
	for j := range s.n {
		old, values := s.colRows(j), s.column(j)
		if gs := in[j]; gs == nil {
			rows, v = append(rows, old...), append(v, values...)
		} else {
			more = append(more[:0], old...)
			for _, g := range gs {
				for _, e := range groups[g] {
					if e >= 0 && e < j {
						more = append(more, int32(e))
					}
				}
			}
			slices.Sort(more)
			more = slices.Compact(more)
			k := 0
			for _, i := range more {
				var x T
				if k < len(old) && old[k] == i {
					x = values[k]
					k++
				}
				rows, v = append(rows, i), append(v, x)
			}
			first[j] = min(first[j], int(more[0]))
		}
		start[j+1] = len(rows)
	}
	s.first, s.start, s.rows, s.v = first, start, rows, v
}

// holds tells whether a sparse matrix has room for the entries between the equations eqs.
func (s *skyline[T]) holds(eqs []int) bool {
	for a, i := range eqs {
		for _, j := range eqs[:a] {
			if i >= 0 && j >= 0 && s.ref(i, j) == nil {
				return false
			}
		}
	}
	return true
}

// extended is a matrix of zeros stored as a sparse s is, with more equations after its own, coupled yet with nothing;
// first is its profile.
func (s *skyline[T]) extended(first []int) *skyline[T] {
	start, rows := slices.Clone(s.start), slices.Clone(s.rows)
	for e := s.n; e < len(first); e++ {
		rows = append(rows, int32(e))
		start = append(start, len(rows))
	}
	return newSparse[T](first, start, rows)
}

// profiled counts the sparse matrices that became a profile (for the tests).
var profiled int

// toProfile stores a sparse matrix as a profile; nothing in a profile.
func (s *skyline[T]) toProfile() {
	if s.rows == nil {
		return
	}
	profiled++
	p := newSkyline[T](s.first)
	for j := range s.n {
		for k := s.start[j]; k < s.start[j+1]; k++ {
			p.v[p.start[j]+int(s.rows[k])-s.first[j]] = s.v[k]
		}
	}
	s.start, s.v, s.rows = p.start, p.v, nil
}

// column returns the stored part of column j: from row first[j] to the diagonal,
// or, sparse, the values of its rows (colRows).
func (s *skyline[T]) column(j int) []T { return s.v[s.start[j]:s.start[j+1]] }

// colRows are the rows of the stored part of column j: nil in a profile, where
// they are first[j], first[j]+1… j.
func (s *skyline[T]) colRows(j int) []int32 {
	if s.rows == nil {
		return nil
	}
	return s.rows[s.start[j]:s.start[j+1]]
}

// row is the row of the k-th value of column j.
func (s *skyline[T]) row(j, k int) int {
	if s.rows == nil {
		return s.first[j] + k
	}
	return int(s.rows[s.start[j]+k])
}

// ref is the place of the entry (i, j), nil when it is not stored (it is zero).
func (s *skyline[T]) ref(i, j int) *T {
	if i > j {
		i, j = j, i
	}
	if s.rows == nil {
		if i < s.first[j] {
			return nil
		}
		return &s.v[s.start[j]+i-s.first[j]]
	}
	rows := s.rows[s.start[j]:s.start[j+1]]
	if k, ok := slices.BinarySearch(rows, int32(i)); ok {
		return &s.v[s.start[j]+k]
	}
	return nil
}

// add accumulates on the entry (i, j), which must be inside the profile. A
// sparse matrix without it becomes a profile.
func (s *skyline[T]) add(i, j int, x T) {
	if i > j {
		i, j = j, i
	}
	if s.rows != nil {
		if p := s.ref(i, j); p != nil {
			*p += x
			return
		}
		s.toProfile()
	}
	s.v[s.start[j]+i-s.first[j]] += x
}

func (s *skyline[T]) diag(j int) T { return s.v[s.start[j+1]-1] }

func (s *skyline[T]) clone() *skyline[T] {
	c := *s
	c.v = append([]T(nil), s.v...)
	c.direct = s.direct.cloned()
	c.iter = nil
	return &c
}

// mul returns A·x. It must not be called on a factorised matrix.
func (s *skyline[T]) mul(x []T) []T {
	y := make([]T, s.n)
	for j := 0; j < s.n; j++ {
		col := s.column(j)
		var sum T
		if rows := s.colRows(j); rows != nil {
			for k, a := range col[:len(col)-1] {
				i := rows[k]
				y[i] += a * x[j]
				sum += a * x[i]
			}
		} else {
			f := s.first[j]
			for k, a := range col[:len(col)-1] {
				y[f+k] += a * x[j]
				sum += a * x[f+k]
			}
		}
		y[j] += sum + col[len(col)-1]*x[j]
	}
	return y
}

// pivotError reports an equation whose pivot vanishes.
type pivotError struct{ eq int }

func (e *pivotError) Error() string { return fmt.Sprintf("zero pivot in equation %d", e.eq) }

// pivotTol is the smallest pivot accepted, relative to the diagonal before
// eliminating. The flexibility of a long chain of elements lowers its last
// pivots, so it cannot be much larger.
const pivotTol = 1e-12

// factorise replaces the matrix by its L·D·Lᵀ factors, without pivoting. It
// returns the number of negative pivots: the eigenvalues below zero of a real
// matrix (Sturm). A real matrix of MumpsMinWork or more is factorised by MUMPS
// instead, when the library has it: v keeps the matrix and MUMPS the factors,
// which solve uses all the same.
func (s *skyline[T]) factorise(ctx context.Context) (negative int, err error) {
	if done, err := factoriseIterative(s, ctx); done {
		return 0, err
	}
	if negative, done, err := factoriseDirect(s, ctx); done {
		return negative, err
	}
	s.toProfile()
	for j := 0; j < s.n; j++ {
		if j%64 == 0 && ctx.Err() != nil {
			return 0, ctx.Err()
		}
		cj, fj := s.column(j), s.first[j]
		h := j - fj
		scale := modulus(cj[h])
		for i := fj + 1; i < j; i++ {
			ci, fi := s.column(i), s.first[i]
			from := max(fi, fj)
			if from < i {
				a, b := ci[from-fi:i-fi], cj[from-fj:i-fj]
				var sum T
				for k, x := range a {
					sum += x * b[k]
				}
				cj[i-fj] -= sum
			}
		}
		d := cj[h]
		for k := range h {
			u := cj[k]
			l := u / s.diag(fj+k)
			d -= l * u
			cj[k] = l
		}
		cj[h] = d
		if m := modulus(d); !(m > pivotTol*scale) || math.IsInf(m, 0) {
			return negative, &pivotError{j}
		}
		if r, ok := any(d).(float64); ok && r < 0 {
			negative++
		}
	}
	return negative, nil
}

// solve overwrites b with the solution; the matrix must be factorised.
func (s *skyline[T]) solve(b []T) {
	if s.iter != nil {
		s.iter.solve(any(s).(*skyline[float64]), any(b).([]float64))
		return
	}
	if s.direct != nil {
		directSolveAll(s, [][]T{b})
		return
	}
	for j := 0; j < s.n; j++ {
		col, f := s.column(j), s.first[j]
		sum := b[j]
		for k, l := range col[:len(col)-1] {
			sum -= l * b[f+k]
		}
		b[j] = sum
	}
	for j := 0; j < s.n; j++ {
		b[j] /= s.diag(j)
	}
	for j := s.n - 1; j >= 0; j-- {
		col, f, x := s.column(j), s.first[j], b[j]
		for k, l := range col[:len(col)-1] {
			b[f+k] -= l * x
		}
	}
}

// solverChoice is the solver a model asks for (analysis.solver): the default chooses by the size of each matrix.
type solverChoice uint8

const (
	solverAuto solverChoice = iota
	solverSkyline
	solverMUMPS
	solverIterative
)

type solverKey struct{}

// chosen is the solver of an analysis, with what the iterative one keeps from one matrix to the next.
type chosen struct {
	solver    solverChoice
	iterative *iterativeRun
	direct    string // "auto": why not the iterative solver, when the model is one of 3D solids
	log       *solverLog
}

// solverLog is what the progress of an analysis has said of its solver.
type solverLog struct {
	told string // the line of the choice
	name string // who solves
}

// tell writes in the progress who solves the equations and who chose it, when it changes: name is the solver of the
// matrices of these equations, and why a reason that does not come from the model.
func (c chosen) tell(ctx context.Context, name, why string) {
	if c.log == nil {
		return
	}
	c.log.name = name
	full := map[string]string{"MUMPS": "MUMPS (direct)", "skyline": "skyline (direct)", "iterative": "iterative (conjugate gradient, multigrid of AMGCL)"}[name]
	switch {
	case why != "":
	case c.solver != solverAuto:
		why = "asked by the model"
	case name == "iterative":
		why = "chosen by auto: a large compact solid"
	case name == "MUMPS":
		why = "chosen by auto: a large matrix"
	case c.direct == "" && !mumpsLinked:
		why = "chosen by auto: the only direct solver of this build"
	default:
		why = "chosen by auto: a small matrix"
	}
	if c.solver == solverAuto && name != "iterative" && c.direct != "" {
		why += "; not the iterative one: " + c.direct
	}
	if line := "solver: " + full + ", " + why; line != c.log.told {
		c.log.told = line
		progressOf(ctx).logf("%s", line)
	}
}

// withSolver carries the solver a model asks for to the factorisations of its analysis (run and solveMembrane put it).
// The choice of a matrix and of the result must be the same: a matrix kept for MUMPS is not copied before it is
// factorised, and the skyline factorises in place.
func withSolver(ctx context.Context, m *Model) context.Context {
	ch := chosen{solver: m.solver, log: &solverLog{}}
	switch m.solver {
	case solverIterative:
		ch.iterative = &iterativeRun{most: iterativeMax, stable: !m.geo.on}
	case solverAuto:
		var yes bool
		if yes, ch.direct = m.autoIterative(); yes { // if its equations are enough (system.number)
			ch.direct = fmt.Sprintf("fewer than %d equations", autoEquations)
			ch.iterative = &iterativeRun{auto: true, most: autoIterations, stable: true}
		}
	}
	return context.WithValue(ctx, solverKey{}, ch)
}

func solverOf(ctx context.Context) solverChoice {
	c, _ := ctx.Value(solverKey{}).(chosen)
	return c.solver
}

// directFor tells whether a real matrix of this profile is factorised by MUMPS: always or never when the model chooses,
// otherwise from MumpsMinWork (also what the iterative solver leaves to a direct one); never without -tags mumps (Validate refuses "mumps" then).
func directFor(c solverChoice, first []int) bool {
	if !mumpsLinked || len(first) == 0 {
		return false
	}
	switch c {
	case solverSkyline:
		return false
	case solverMUMPS:
		return true
	}
	return work(first) >= MumpsMinWork
}

// solverFor names the solver that factorises a real matrix of this profile in the analysis of ctx.
func solverFor(ctx context.Context, first []int) string {
	return solverName(directFor(solverOf(ctx), first))
}

func solverName(direct bool) string {
	if direct {
		return "MUMPS"
	}
	return "skyline"
}

// solveAll solves for each of bs, in place; the matrix must be factorised. A
// direct solver takes them together.
func (s *skyline[T]) solveAll(bs [][]T) {
	if s.direct != nil && len(bs) > 1 {
		directSolveAll(s, bs)
		return
	}
	for _, b := range bs {
		s.solve(b)
	}
}

// compressed is a symmetric matrix by the entries of its upper triangle that
// are not zero, column by column: a product with it costs what they are, and
// not the whole profile, mostly zeros in a mesh of solids.
type compressed struct {
	n     int
	start []int
	row   []int32
	v     []float64
}

func compress(s *skyline[float64]) *compressed {
	c := &compressed{n: s.n, start: make([]int, s.n+1)}
	for j := range s.n {
		for k, x := range s.column(j) {
			if x != 0 {
				c.row, c.v = append(c.row, int32(s.row(j, k))), append(c.v, x)
			}
		}
		c.start[j+1] = len(c.v)
	}
	return c
}

// mul returns A·x.
func (c *compressed) mul(x []float64) []float64 {
	y := make([]float64, c.n)
	for j := range c.n {
		var sum float64
		xj := x[j]
		for k := c.start[j]; k < c.start[j+1]; k++ {
			i, a := int(c.row[k]), c.v[k]
			if i == j {
				sum += a * xj
				continue
			}
			y[i] += a * xj
			sum += a * x[i]
		}
		y[j] += sum
	}
	return y
}

// work estimates the operations of the factorisation.
func work(first []int) float64 {
	w := 0.0
	for j, f := range first {
		w += 0.5 * sq(float64(j-f))
	}
	return w
}
