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

// The real matrices of MumpsMinWork or more are factorised by MUMPS: symmetric, also indefinite (L·D·Lᵀ with
// pivoting, sym 2), which counts the negative pivots as the skyline does. The skyline keeps the matrix in v, and its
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
	m     *mumpsMatrix
	mb    int // the memory that MUMPS took
	owner weak.Pointer[skyline[float64]]
}

// DirectSolvers names the solvers of linear systems that the library was built with.
func DirectSolvers() string {
	return fmt.Sprintf("skyline, MUMPS %s (sequential, %s ordering) from %.0e operations", mumpsVersion(),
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
func factoriseDirect(s *skyline[float64], ctx context.Context) (negative int, done bool, err error) {
	big := s.n > 0 && work(s.first) >= MumpsMinWork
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
	negative, err = factoriseMumps(s)
	if _, ok := err.(*pivotError); ok && work(s.first) <= mumpsDiagnoseWork {
		return 0, false, nil // the skyline names the equation of a mechanism as it always did
	}
	if err == nil {
		err = ctx.Err()
	}
	return negative, true, err
}

// factoriseMumps factorises s, keeping its analysis when its entries not zero are where they were. Called with mumpsMu.
func factoriseMumps(s *skyline[float64]) (int, error) {
	rows, cols, values := mumpsEntries(s)
	for k, x := range values {
		if math.IsNaN(x) || math.IsInf(x, 0) { // as the skyline, whose pivot it would make NaN (MUMPS would fail)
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
		if r, c := old.pattern(); old.n == s.n && within(rows, cols, values, r, c, old.values()) {
			f = s.direct.f
		} else {
			if old.n == s.n { // an entry not zero now that was before: keep the others where they were
				rows, cols, values = union(rows, cols, values, r, c)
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
		m := newMumps(s.n, rows, cols, values, 2)
		f = &mumpsFactor{m: m, owner: weak.Make(s)}
		if mumpsOrdering == 4 && len(values) == s.n*(s.n+1)/2 {
			m.icntl(7, 0) // PORD ends the program on a matrix without zeros; AMD
		}
		m.icntl(14, 30)     // room for the delayed pivots, in % of what the analysis estimates
		m.icntl(24, 1)      // null pivots are found (a mechanism), not taken as an error of MUMPS
		m.cntl(3, pivotTol) // a null pivot: below this, relative to the scaled matrix (as the skyline's)
		mumpsAnalyses++
		if err := m.analyse(); err != nil {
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
	for try := 0; ; try++ {
		mumpsFactorisations++
		err := f.m.factorise()
		// -9: the room for the delayed pivots was short; -8: the same, in the integer array
		if e := f.m.infog(1); err != nil && (e == -9 || e == -8) && try < 4 {
			f.m.icntl(14, 2*f.m.icntlOf(14)+20)
			continue
		} else if err != nil {
			f.release()
			s.direct = nil
			return 0, err
		}
		break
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
	return f.m.negative(), nil
}

// solve with the factors of MUMPS, factorising s again when they were freed.
func (d *directState) solve(s *skyline[float64], b []float64) { d.solveAll(s, [][]float64{b}) }

// solveAll solves for all of bs at once.
func (d *directState) solveAll(s *skyline[float64], bs [][]float64) {
	mumpsMu.Lock()
	defer mumpsMu.Unlock()
	if d.f == nil || s.direct != d {
		if _, err := factoriseMumps(s); err != nil { // it was factorised before: it cannot fail but by memory
			panic(fmt.Sprintf("fem: MUMPS failed to factorise again a matrix it had factorised: %v", err))
		}
		d = s.direct
	}
	d.f.used()
	if err := d.f.m.solveAll(bs); err != nil {
		panic(fmt.Sprintf("fem: MUMPS failed to solve: %v", err))
	}
}

// entries are those of the upper triangle that are not zero, and all of the diagonal, numbered from 1.
func mumpsEntries(s *skyline[float64]) (rows, cols []int32, values []float64) {
	nnz := 0
	for _, x := range s.v {
		if x != 0 {
			nnz++
		}
	}
	nnz += s.n
	rows, cols, values = make([]int32, 0, nnz), make([]int32, 0, nnz), make([]float64, 0, nnz)
	for j := range s.n {
		col, f := s.column(j), s.first[j]
		for k, x := range col {
			if x != 0 || k == len(col)-1 {
				rows, cols, values = append(rows, int32(f+k+1)), append(cols, int32(j+1)), append(values, x)
			}
		}
	}
	return rows, cols, values
}

// within puts the entries (rows, cols, values) in the places of a pattern (r, c) where they all are, zero where
// they are not, and tells whether they were. All of them are sorted by column, then row.
func within(rows, cols []int32, values []float64, r, c []int32, to []float64) bool {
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
func union(rows, cols []int32, values []float64, r, c []int32) (ur, uc []int32, uv []float64) {
	less := func(i, j int) bool { return cols[i] < c[j] || (cols[i] == c[j] && rows[i] < r[j]) }
	ur, uc, uv = make([]int32, 0, len(rows)+len(r)/8), make([]int32, 0, len(rows)+len(r)/8), make([]float64, 0, len(rows)+len(r)/8)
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
	if s := f.owner.Value(); s != nil && s.direct != nil && s.direct.f == f {
		s.direct.f = nil
	}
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
		if f.owner.Value() == nil {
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
