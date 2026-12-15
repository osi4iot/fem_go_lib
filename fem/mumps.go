//go:build mumps

package fem

// A first binding of MUMPS (sequential, real double precision), for the test that compares it with the skyline
// (mumps_bench_test.go). Built only with -tags mumps; it needs the library of MUMPS without MPI (on Debian and
// Ubuntu, libmumps-seq-dev).

/*
#cgo CFLAGS: -I/usr/include/mumps_seq
#cgo LDFLAGS: -ldmumps_seq -lmumps_common_seq -lmpiseq_seq -lpord_seq
#include <stdlib.h>
#include <dmumps_c.h>

static DMUMPS_STRUC_C *mumps_new(int sym) {
	DMUMPS_STRUC_C *id = calloc(1, sizeof(DMUMPS_STRUC_C));
	id->comm_fortran = -987654; // USE_COMM_WORLD of the sequential library
	id->par = 1;
	id->sym = sym;
	id->job = -1;
	dmumps_c(id);
	return id;
}

static void mumps_matrix(DMUMPS_STRUC_C *id, int n, long long nnz) {
	id->n = n;
	id->nnz = nnz;
	id->irn = malloc(nnz * sizeof(MUMPS_INT));
	id->jcn = malloc(nnz * sizeof(MUMPS_INT));
	id->a = malloc(nnz * sizeof(double));
	id->rhs = malloc(n * sizeof(double));
	id->nrhs = 1;
	id->lrhs = n;
}

static void mumps_job(DMUMPS_STRUC_C *id, int job) { id->job = job; dmumps_c(id); }
static void mumps_icntl(DMUMPS_STRUC_C *id, int i, int v) { id->icntl[i - 1] = v; }
static int mumps_infog(DMUMPS_STRUC_C *id, int i) { return id->infog[i - 1]; }
static double mumps_rinfog(DMUMPS_STRUC_C *id, int i) { return id->rinfog[i - 1]; }

static void mumps_free(DMUMPS_STRUC_C *id) {
	id->job = -2;
	dmumps_c(id);
	free(id->irn);
	free(id->jcn);
	free(id->a);
	free(id->rhs);
	free(id);
}
*/
import "C"

import (
	"fmt"
	"unsafe"
)

// mumpsOrdering is ICNTL(7): 0 AMD, 2 AMF, 3 SCOTCH, 4 PORD, 5 METIS, 6 QAMD, 7 chosen by MUMPS.
var mumpsOrdering = 7

// mumpsMatrix is a symmetric matrix given to MUMPS by the entries of one of its triangles (from 0), its factors and
// what MUMPS tells of them.
type mumpsMatrix struct {
	id *C.DMUMPS_STRUC_C
	n  int
}

// newMumps gives MUMPS a matrix: sym 1 positive definite, 2 symmetric (also indefinite). The entries are copied.
func newMumps(n int, rows, cols []int32, values []float64, sym int) *mumpsMatrix {
	id := C.mumps_new(C.int(sym))
	C.mumps_matrix(id, C.int(n), C.longlong(len(values)))
	copy(unsafe.Slice((*int32)(unsafe.Pointer(id.irn)), len(rows)), rows)
	copy(unsafe.Slice((*int32)(unsafe.Pointer(id.jcn)), len(cols)), cols)
	copy(unsafe.Slice((*float64)(unsafe.Pointer(id.a)), len(values)), values)
	m := &mumpsMatrix{id: id, n: n}
	// silent; the ordering MUMPS chooses (SCOTCH, PORD or METIS, those that it was built with)
	for i, v := range map[int]int{1: -1, 2: -1, 3: -1, 4: 0, 7: mumpsOrdering} {
		C.mumps_icntl(id, C.int(i), C.int(v))
	}
	// MUMPS numbers from 1
	r := unsafe.Slice((*int32)(unsafe.Pointer(id.irn)), len(rows))
	c := unsafe.Slice((*int32)(unsafe.Pointer(id.jcn)), len(cols))
	for k := range r {
		r[k]++
		c[k]++
	}
	return m
}

func (m *mumpsMatrix) job(job int) error {
	C.mumps_job(m.id, C.int(job))
	if e := C.mumps_infog(m.id, 1); e < 0 {
		return fmt.Errorf("MUMPS job %d: INFOG(1) = %d, INFOG(2) = %d", job, int(e), int(C.mumps_infog(m.id, 2)))
	}
	return nil
}

// analyse orders the matrix and plans its factors: done once for a pattern of entries.
func (m *mumpsMatrix) analyse() error { return m.job(1) }

// factorise makes the factors.
func (m *mumpsMatrix) factorise() error { return m.job(2) }

// solve solves with the factors, in place.
func (m *mumpsMatrix) solve(b []float64) error {
	rhs := unsafe.Slice((*float64)(unsafe.Pointer(m.id.rhs)), m.n)
	copy(rhs, b)
	if err := m.job(3); err != nil {
		return err
	}
	copy(b, rhs)
	return nil
}

// values are the entries that MUMPS keeps: changed in place, the next factorisation takes them (same pattern, same
// analysis).
func (m *mumpsMatrix) values() []float64 {
	return unsafe.Slice((*float64)(unsafe.Pointer(m.id.a)), int(m.id.nnz))
}

func (m *mumpsMatrix) infog(i int) int      { return int(C.mumps_infog(m.id, C.int(i))) }
func (m *mumpsMatrix) rinfog(i int) float64 { return float64(C.mumps_rinfog(m.id, C.int(i))) }

// negative is the number of negative pivots of the factors (sym 2): the eigenvalues below 0, as the skyline counts.
func (m *mumpsMatrix) negative() int { return m.infog(12) }

// memoryMB is the memory that the factorisation took, all of it (INFOG(19)), and what the analysis estimated (17).
func (m *mumpsMatrix) memoryMB() (used, estimated int) { return m.infog(19), m.infog(17) }

func (m *mumpsMatrix) free() { C.mumps_free(m.id) }
