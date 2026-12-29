//go:build mumps

package fem

import (
	"bufio"
	"context"
	"fmt"
	"math"
	"os"
	"runtime"
	"slices"
	"sync"
	"weak"
)

// The matrices of MumpsMinWork or more are factorised by MUMPS: symmetric, also indefinite (L·D·Lᵀ with pivoting,
// sym 2), real (dmumps), which counts the negative pivots as the skyline does, or complex symmetric (zmumps: the
// harmonic analysis). The skyline keeps the matrix in v, and its
// directState the factors that MUMPS holds in memory of C, which the collector of Go does not see:
//   - a matrix factorised again (Newton) keeps the analysis while its entries not zero are among those that it
//     analysed, which are the union of all it had (an entry may be exactly zero in one iteration and not in the
//     next);
//   - the factors are freed when the matrix is factorised by the skyline, when it is collected, and, the oldest first,
//     when all of them would take more than mumpsBudgetMB; a matrix whose factors were freed, or a copy of a
//     factorised one, is factorised again when it solves;
//   - MUMPS is called by one goroutine at a time (mumpsMu).

var (
	mumpsMu      sync.Mutex
	mumpsFactors []*mumpsFactor                // those alive, the most recently used last
	mumpsBudget  = sync.OnceValue(func() int { // half of the memory of the machine, in MB
		if f, err := os.Open("/proc/meminfo"); err == nil {
			defer f.Close()
			sc := bufio.NewScanner(f)
			for sc.Scan() {
				var kb int
				if _, err := fmt.Sscanf(sc.Text(), "MemTotal: %d kB", &kb); err == nil && kb > 0 {
					return kb / 2048
				}
			}
		}
		return 8192
	})
	// mumpsDiagnoseWork: a matrix with a null pivot (a mechanism) up to this size is factorised by the skyline too,
	// which finds the first equation of the mechanism in the order of the model's numbering: the one that the
	// messages describe (a line hinge, the released end of a bar...). MUMPS finds another, after its pivoting.
	mumpsDiagnoseWork = 1e10
	// the analyses and factorisations made (for the tests)
	mumpsAnalyses, mumpsFactorisations int
	// mumpsBudgetMB, when not 0, replaces that half (for the tests).
	mumpsBudgetMB = 0
)

const mumpsLinked = true

type directState struct {
	f *mumpsFactor // nil when freed or in a copy: factorised again by solve
}

type mumpsFactor struct {
	m  *mumpsMatrix
	mb int // the memory that MUMPS took
	// alive tells whether the matrix of the factors is still reachable; detach takes them from it
	alive  func() bool
	detach func()
}

// DirectSolvers names the direct solvers of linear systems that the library was built with.
func DirectSolvers() string {
	return fmt.Sprintf("skyline, MUMPS %s (without MPI, %s ordering) from %.0e operations", mumpsVersion(),
		map[int]string{0: "AMD", 2: "AMF", 3: "SCOTCH", 4: "PORD", 5: "METIS", 6: "QAMD", 7: "automatic"}[mumpsOrdering],
		MumpsMinWork)
}

func (d *directState) cloned() *directState {
	if d == nil {
		return nil
	}
	return &directState{}
}

// factoriseDirect factorises s with MUMPS if it is large enough (done); otherwise it frees the factors that s had.
func factoriseDirect[T scalar](s *skyline[T], ctx context.Context) (negative int, done bool, err error) {
	big := s.n > 0 && directFor(solverOf(ctx), s.first)
	if !big && s.direct == nil {
		return 0, false, nil
	}
	mumpsMu.Lock()
	defer mumpsMu.Unlock()
	if !big {
		if s.direct.f != nil {
			s.direct.f.release()
		}
		s.direct = nil
		return 0, false, nil
	}
	if err := ctx.Err(); err != nil {
		return 0, true, err
	}
	negative, err = factoriseMumps(ctx, s)
	if _, ok := err.(*pivotError); ok && work(s.first) <= mumpsDiagnoseWork {
		return 0, false, nil // the skyline names the equation of a mechanism as it always did
	}
	if err == nil {
		err = ctx.Err()
	}
	return negative, true, err
}

// factoriseMumps factorises s, keeping its analysis when its entries not zero are where they were. Called with mumpsMu.
func factoriseMumps[T scalar](ctx context.Context, s *skyline[T]) (int, error) {
	rows, cols, values := mumpsEntries(s)
	for k, x := range values {
		if m := modulus(x); math.IsNaN(m) || math.IsInf(m, 0) { // as the skyline, whose pivot it would make NaN (MUMPS would fail)
			if s.direct != nil && s.direct.f != nil {
				s.direct.f.release()
			}
			s.direct = nil
			return 0, &pivotError{int(cols[k]) - 1}
		}
	}
	var f *mumpsFactor
	if s.direct != nil && s.direct.f != nil {
		old := s.direct.f.m
		key := symmetricKey(s.n)
		if r, c := old.pattern(); old.n == s.n && within(rows, cols, values, r, c, mumpsValues[T](old)) {
			f = s.direct.f
		} else {
			if old.n == s.n { // an entry not zero now that was before: keep the others where they were
				rows, cols, values = union(rows, cols, values, r, c, key)
			}
			s.direct.f.release()
		}
	}
	s.direct = &directState{}
	if f == nil {
		for i := range rows {
			rows[i]--
			cols[i]--
		}
		m := newMumpsOf(s.n, rows, cols, values, 2)
		owner := weak.Make(s)
		f = &mumpsFactor{m: m, alive: func() bool { return owner.Value() != nil }}
		f.detach = func() {
			if s := owner.Value(); s != nil && s.direct != nil && s.direct.f == f {
				s.direct.f = nil
			}
		}
		if mumpsOrdering == 4 && len(values) == s.n*(s.n+1)/2 {
			m.icntl(7, 0) // PORD ends the program on a matrix without zeros; AMD
		}
		m.icntl(14, 30)     // room for the delayed pivots, in % of what the analysis estimates
		m.icntl(24, 1)      // null pivots are found (a mechanism), not taken as an error of MUMPS
		m.cntl(3, pivotTol) // a null pivot: below this, relative to the scaled matrix (as the skyline's)
		mumpsAnalyses++
		if err := m.analyseWithin(ctx); err != nil {
			m.free()
			return 0, err
		}
		mumpsFactors = append(mumpsFactors, f)
		runtime.AddCleanup(s, func(f *mumpsFactor) {
			mumpsMu.Lock()
			defer mumpsMu.Unlock()
			f.release()
		}, f)
	}
	f.used()
	if err := f.factoriseRetrying(); err != nil {
		f.release()
		s.direct = nil
		return 0, err
	}
	if f.m.infog(28) > 0 {
		eq := f.m.pivnul(0) - 1
		f.release()
		s.direct = nil
		return 0, &pivotError{eq}
	}
	f.mb, _ = f.m.memoryMB()
	s.direct.f = f
	f.evict()
	if f.m.z != 0 {
		return 0, nil // (the skyline counts the real pivots only)
	}
	return f.m.negative(), nil
}

// directSolveAll solves for all of bs at once with the factors of MUMPS, factorising s again when they were freed.
func directSolveAll[T scalar](s *skyline[T], bs [][]T) {
	mumpsMu.Lock()
	defer mumpsMu.Unlock()
	d := s.direct
	if d.f == nil {
		if _, err := factoriseMumps(context.Background(), s); err != nil { // it was factorised before: it cannot fail but by memory
			panic(fmt.Sprintf("fem: MUMPS failed to factorise again a matrix it had factorised: %v", err))
		}
		d = s.direct
	}
	d.f.used()
	if err := mumpsSolveAll(d.f.m, bs); err != nil {
		panic(fmt.Sprintf("fem: MUMPS failed to solve: %v", err))
	}
}

// entries are those of the upper triangle that are not zero, and all of the diagonal, numbered from 1.
func mumpsEntries[T scalar](s *skyline[T]) (rows, cols []int32, values []T) {
	nnz := 0
	for _, x := range s.v {
		if x != 0 {
			nnz++
		}
	}
	nnz += s.n
	rows, cols, values = make([]int32, 0, nnz), make([]int32, 0, nnz), make([]T, 0, nnz)
	for j := range s.n {
		col := s.column(j)
		for k, x := range col {
			if x != 0 || k == len(col)-1 {
				rows, cols, values = append(rows, int32(s.row(j, k)+1)), append(cols, int32(j+1)), append(values, x)
			}
		}
	}
	return rows, cols, values
}

// symmetricKey orders the entries of a triangle by column, then row.
func symmetricKey(n int) func(r, c int32) int64 {
	return func(r, c int32) int64 { return int64(c)*int64(n+1) + int64(r) }
}

// within puts the entries (rows, cols, values) in the places of a pattern (r, c) where they all are, zero where
// they are not, and tells whether they were. Both are in the same order (that of their key).
func within[T scalar](rows, cols []int32, values []T, r, c []int32, to []T) bool {
	k := 0
	for i := range r {
		if k < len(rows) && rows[k] == r[i] && cols[k] == c[i] {
			to[i] = values[k]
			k++
		} else {
			to[i] = 0
		}
	}
	return k == len(rows)
}

// union are the entries and the places of a pattern (r, c) not among them, with zeros.
func union[T scalar](rows, cols []int32, values []T, r, c []int32, key func(r, c int32) int64) (ur, uc []int32, uv []T) {
	less := func(i, j int) bool { return key(rows[i], cols[i]) < key(r[j], c[j]) }
	ur, uc, uv = make([]int32, 0, len(rows)+len(r)/8), make([]int32, 0, len(rows)+len(r)/8), make([]T, 0, len(rows)+len(r)/8)
	i, j := 0, 0
	for i < len(rows) || j < len(r) {
		switch {
		case j == len(r) || (i < len(rows) && less(i, j)):
			ur, uc, uv = append(ur, rows[i]), append(uc, cols[i]), append(uv, values[i])
			i++
		case i < len(rows) && rows[i] == r[j] && cols[i] == c[j]:
			ur, uc, uv = append(ur, rows[i]), append(uc, cols[i]), append(uv, values[i])
			i, j = i+1, j+1
		default:
			ur, uc, uv = append(ur, r[j]), append(uc, c[j]), append(uv, 0)
			j++
		}
	}
	return ur, uc, uv
}

// analyseWithin analyses the matrix and refuses it when its factors do not fit in the memory of the call.
func (m *mumpsMatrix) analyseWithin(ctx context.Context) error {
	if err := m.analyse(); err != nil {
		return err
	}
	_, mb := m.memoryMB()
	return memoryLimitOf(ctx).factors(ctx, m.n, mb, m.threadsText())
}

// factoriseRetrying factorises, with more room for the delayed pivots while they need it.
func (f *mumpsFactor) factoriseRetrying() error {
	for try := 0; ; try++ {
		mumpsFactorisations++
		err := f.m.factorise()
		// -9: the room for the delayed pivots was short; -8: the same, in the integer array
		if e := f.m.infog(1); err != nil && (e == -9 || e == -8) && try < 4 {
			f.m.icntl(14, 2*f.m.icntlOf(14)+20)
			continue
		}
		return err
	}
}

// used makes f the most recently used.
func (f *mumpsFactor) used() {
	if i := slices.Index(mumpsFactors, f); i >= 0 {
		mumpsFactors = append(slices.Delete(mumpsFactors, i, i+1), f)
	}
}

// release frees the factors (once).
func (f *mumpsFactor) release() {
	if f.m == nil {
		return
	}
	f.m.free()
	f.m = nil
	if i := slices.Index(mumpsFactors, f); i >= 0 {
		mumpsFactors = slices.Delete(mumpsFactors, i, i+1)
	}
	f.detach()
}

// evict frees the factors of the matrices collected, and the oldest others while all of them take more than the
// budget; never those of keep.
func (keep *mumpsFactor) evict() {
	budget := mumpsBudgetMB
	if budget == 0 {
		budget = mumpsBudget()
	}
	total := 0
	for _, f := range slices.Clone(mumpsFactors) {
		if !f.alive() {
			f.release()
		} else {
			total += f.mb
		}
	}
	for _, f := range slices.Clone(mumpsFactors) {
		if total <= budget {
			break
		}
		if f != keep {
			total -= f.mb
			f.release()
		}
	}
}

// The L·U of a matrix that is not symmetric (luSkyline): by MUMPS (sym 0, with pivoting) as the symmetric ones, unless
// its pivots must count the eigenvalues below zero (exact), which those of MUMPS do not.

// factoriseLUDirect factorises a with MUMPS if it is large enough (done); otherwise it frees the factors that a had.
func factoriseLUDirect(a *luSkyline, ctx context.Context) (done bool, err error) {
	big := a.n > 0 && !a.exact && directFor(solverOf(ctx), a.first)
	if !big && a.direct == nil {
		return false, nil
	}
	mumpsMu.Lock()
	defer mumpsMu.Unlock()
	if !big {
		if a.direct.f != nil {
			a.direct.f.release()
		}
		a.direct = nil
		return false, nil
	}
	if err := ctx.Err(); err != nil {
		return true, err
	}
	err = factoriseLUMumps(ctx, a)
	if _, ok := err.(*pivotError); ok && work(a.first) <= mumpsDiagnoseWork {
		return false, nil // the skyline names the equation, as it always did
	}
	if err == nil {
		err = ctx.Err()
	}
	return true, err
}

// luKey orders the entries of an L·U skyline as it stores them: by column j of U, then row i, the entry (i, j) of
// U before the (j, i) of L.
func luKey(n int) func(r, c int32) int64 {
	return func(r, c int32) int64 {
		if r <= c {
			return int64(c)*int64(2*n+2) + 2*int64(r)
		}
		return int64(r)*int64(2*n+2) + 2*int64(c) + 1
	}
}

// luEntries are those of an L·U skyline that are not zero, and all of the diagonal, numbered from 1, in the order
// of luKey.
func luEntries(a *luSkyline) (rows, cols []int32, values []float64) {
	for j := range a.n {
		for k := a.start[j]; k < a.start[j+1]; k++ {
			i := a.row(j, k-a.start[j])
			if u := a.u[k]; u != 0 || i == j {
				rows, cols, values = append(rows, int32(i+1)), append(cols, int32(j+1)), append(values, u)
			}
			if l := a.l[k]; l != 0 && i < j {
				rows, cols, values = append(rows, int32(j+1)), append(cols, int32(i+1)), append(values, l)
			}
		}
	}
	return rows, cols, values
}

// factoriseLUMumps is factoriseMumps for an L·U skyline. Called with mumpsMu.
func factoriseLUMumps(ctx context.Context, a *luSkyline) error {
	rows, cols, values := luEntries(a)
	drop := func() {
		if a.direct != nil && a.direct.f != nil {
			a.direct.f.release()
		}
		a.direct = nil
	}
	for k, x := range values {
		if math.IsNaN(x) || math.IsInf(x, 0) {
			drop()
			return &pivotError{int(max(rows[k], cols[k])) - 1}
		}
	}
	key := luKey(a.n)
	var f *mumpsFactor
	if a.direct != nil && a.direct.f != nil {
		old := a.direct.f.m
		if r, c := old.pattern(); old.n == a.n && within(rows, cols, values, r, c, old.values()) {
			f = a.direct.f
		} else {
			if old.n == a.n {
				rows, cols, values = union(rows, cols, values, r, c, key)
			}
			a.direct.f.release()
		}
	}
	a.direct = &directState{}
	if f == nil {
		for i := range rows {
			rows[i]--
			cols[i]--
		}
		m := newMumps(a.n, rows, cols, values, 0)
		owner := weak.Make(a)
		f = &mumpsFactor{m: m, alive: func() bool { return owner.Value() != nil }}
		f.detach = func() {
			if a := owner.Value(); a != nil && a.direct != nil && a.direct.f == f {
				a.direct.f = nil
			}
		}
		dense := false // A + Aᵀ, which MUMPS orders, without zeros
		if full := a.n * (a.n + 1) / 2; len(values) >= full {
			places := map[[2]int32]bool{}
			for k := range rows {
				places[[2]int32{min(rows[k], cols[k]), max(rows[k], cols[k])}] = true
			}
			dense = len(places) == full
		}
		if mumpsOrdering == 4 && dense {
			m.icntl(7, 0) // PORD ends the program on a matrix without zeros; AMD
		}
		m.icntl(14, 30)
		m.icntl(24, 1)
		m.cntl(3, pivotTol)
		mumpsAnalyses++
		if err := m.analyseWithin(ctx); err != nil {
			m.free()
			a.direct = nil
			return err
		}
		mumpsFactors = append(mumpsFactors, f)
		runtime.AddCleanup(a, func(f *mumpsFactor) {
			mumpsMu.Lock()
			defer mumpsMu.Unlock()
			f.release()
		}, f)
	}
	f.used()
	if err := f.factoriseRetrying(); err != nil {
		f.release()
		a.direct = nil
		return err
	}
	if f.m.infog(28) > 0 {
		eq := f.m.pivnul(0) - 1
		f.release()
		a.direct = nil
		return &pivotError{eq}
	}
	f.mb, _ = f.m.memoryMB()
	a.direct.f = f
	f.evict()
	return nil
}

// luDirectSolve solves with the factors of MUMPS, factorising a again when they were freed.
func luDirectSolve(a *luSkyline, b []float64) {
	mumpsMu.Lock()
	defer mumpsMu.Unlock()
	if a.direct.f == nil {
		if err := factoriseLUMumps(context.Background(), a); err != nil {
			panic(fmt.Sprintf("fem: MUMPS failed to factorise again a matrix it had factorised: %v", err))
		}
	}
	a.direct.f.used()
	if err := a.direct.f.m.solve(b); err != nil {
		panic(fmt.Sprintf("fem: MUMPS failed to solve: %v", err))
	}
}
