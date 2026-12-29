//go:build mumps

package fem

// A binding of MUMPS (sequential; real and complex double precision, dmumps and zmumps): the factorisations of
// mumps_direct.go and the test that compares it with the skyline (mumps_bench_test.go). Built only with -tags mumps;
// it needs the library of MUMPS without MPI (on Debian and Ubuntu, libmumps-seq-dev).

/*
#cgo CFLAGS: -I/usr/include/mumps_seq
#cgo LDFLAGS: -ldmumps_seq -lzmumps_seq -lmumps_common_seq -lmpiseq_seq -lpord_seq
#cgo !windows LDFLAGS: -ldl
#define _GNU_SOURCE
#ifndef _WIN32
#include <dlfcn.h>
#endif
#include <stdio.h>
#include <stdlib.h>
#ifdef __GLIBC__
#include <malloc.h>
#endif
#include <dmumps_c.h>
#include <zmumps_c.h>

// The structures of dmumps and zmumps have the same fields; z chooses which one id is.
#define D(id) ((DMUMPS_STRUC_C *)(id))
#define Z(id) ((ZMUMPS_STRUC_C *)(id))
#define GET(z, id, f) ((z) ? Z(id)->f : D(id)->f)
#define SET(z, id, f, v) do { if (z) Z(id)->f = (v); else D(id)->f = (v); } while (0)

static void mumps_call(int z, void *id) {
	if (z)
		zmumps_c(Z(id));
	else
		dmumps_c(D(id));
}

static void *mumps_new(int z, int sym) {
	void *id = z ? calloc(1, sizeof(ZMUMPS_STRUC_C)) : calloc(1, sizeof(DMUMPS_STRUC_C));
	SET(z, id, comm_fortran, -987654); // USE_COMM_WORLD of the sequential library
	SET(z, id, par, 1);
	SET(z, id, sym, sym);
	SET(z, id, job, -1);
	mumps_call(z, id);
	return id;
}

static size_t mumps_size(int z) { return z ? sizeof(mumps_double_complex) : sizeof(double); }

static void mumps_matrix(int z, void *id, int n, long long nnz) {
	SET(z, id, n, n);
	SET(z, id, nnz, nnz);
	SET(z, id, irn, malloc(nnz * sizeof(MUMPS_INT)));
	SET(z, id, jcn, malloc(nnz * sizeof(MUMPS_INT)));
	if (z) {
		Z(id)->a = malloc(nnz * sizeof(mumps_double_complex));
		Z(id)->rhs = malloc(n * sizeof(mumps_double_complex));
	} else {
		D(id)->a = malloc(nnz * sizeof(double));
		D(id)->rhs = malloc(n * sizeof(double));
	}
	SET(z, id, nrhs, 1);
	SET(z, id, lrhs, n);
}

static int *mumps_irn(int z, void *id) { return GET(z, id, irn); }
static int *mumps_jcn(int z, void *id) { return GET(z, id, jcn); }
static void *mumps_a(int z, void *id) { return z ? (void *)Z(id)->a : (void *)D(id)->a; }
static void *mumps_rhsp(int z, void *id) { return z ? (void *)Z(id)->rhs : (void *)D(id)->rhs; }

// mumps_rhs makes room for nrhs right-hand sides (grow: more than before).
static void mumps_rhs(int z, void *id, int nrhs, int grow) {
	int n = GET(z, id, n);
	if (grow) {
		void *p = malloc((size_t)n * nrhs * mumps_size(z));
		if (z) {
			free(Z(id)->rhs);
			Z(id)->rhs = p;
		} else {
			free(D(id)->rhs);
			D(id)->rhs = p;
		}
	}
	SET(z, id, nrhs, nrhs);
	SET(z, id, lrhs, n);
}

static void mumps_job(int z, void *id, int job) { SET(z, id, job, job); mumps_call(z, id); }
static void mumps_icntl(int z, void *id, int i, int v) { SET(z, id, icntl[i - 1], v); }
static int mumps_icntl_of(int z, void *id, int i) { return GET(z, id, icntl[i - 1]); }
static void mumps_cntl(int z, void *id, int i, double v) { SET(z, id, cntl[i - 1], v); }
static int mumps_pivnul(int z, void *id, int k) { return GET(z, id, pivnul_list[k]); }
static int mumps_infog(int z, void *id, int i) { return GET(z, id, infog[i - 1]); }
static int mumps_info(int z, void *id, int i) { return GET(z, id, info[i - 1]); }
static double mumps_rinfog(int z, void *id, int i) { return GET(z, id, rinfog[i - 1]); }

// The threads of OpenBLAS, if that is the BLAS linked: weak when it is inside the program, else looked for among its
// libraries. On Windows it is always inside (gid/solvers/Dockerfile.windows).
#ifdef _WIN32
extern void openblas_set_num_threads(int);
static void blas_threads(int n) { openblas_set_num_threads(n); }
#else
extern void openblas_set_num_threads(int) __attribute__((weak));
static void blas_threads(int n) {
	void (*set)(int) = openblas_set_num_threads;
	if (!set)
		set = (void (*)(int))dlsym(RTLD_DEFAULT, "openblas_set_num_threads");
	if (set)
		set(n);
}
#endif

static const char *mumps_version(void) { return MUMPS_VERSION; }

// The branches of the tree of the elimination at a time, one for each thread, where MUMPS has OpenMP. In the versions 5.5
// and 5.6, those tried, it is a control that its guide does not tell, KEEP(401): another version is left as it comes.
static void mumps_tree(int z, void *id, int on) {
	int major = 0, minor = 0;
	if (sscanf(MUMPS_VERSION, "%d.%d", &major, &minor) == 2 && major == 5 && (minor == 5 || minor == 6))
		SET(z, id, keep[400], on);
}

// The C library of GNU gives each thread a heap of its own and keeps there what is freed: with factors made again and
// again by eight threads a shell of 119 000 equations took 6 GB instead of 2. So the large blocks are of the system, and
// go back to it.
static void mumps_heap(void) {
#ifdef __GLIBC__
	mallopt(M_MMAP_THRESHOLD, 1 << 20);
	mallopt(M_TRIM_THRESHOLD, 1 << 20);
#endif
}

static void mumps_free(int z, void *id) {
	SET(z, id, job, -2);
	mumps_call(z, id);
	free(GET(z, id, irn));
	free(GET(z, id, jcn));
	free(mumps_a(z, id));
	free(mumps_rhsp(z, id));
	free(id);
}
*/
import "C"

import (
	"fmt"
	"os"
	"runtime"
	"strconv"
	"sync"
	"unsafe"
)

// mumpsOrdering is ICNTL(7): 0 AMD, 2 AMF, 3 SCOTCH, 4 PORD, 5 METIS, 6 QAMD, 7 chosen by MUMPS. PORD: the MUMPS of
// Debian has no METIS, and its SCOTCH takes some 25 times longer to order than PORD for factors of the same size.
var mumpsOrdering = 4

// mumpsMatrix is a matrix given to MUMPS by its entries (of one of its triangles when symmetric), real or complex,
// its factors and what MUMPS tells of them.
type mumpsMatrix struct {
	id     unsafe.Pointer
	z      C.int // complex (zmumps)
	n, nnz int
	rhsCap int // the right-hand sides that rhs has room for
}

// newMumps gives MUMPS a real matrix: sym 0 unsymmetric, 1 positive definite, 2 symmetric (also indefinite). The
// entries, numbered from 0, are copied.
func newMumps(n int, rows, cols []int32, values []float64, sym int) *mumpsMatrix {
	return newMumpsOf(n, rows, cols, values, sym)
}

// newMumpsOf gives MUMPS a real or complex matrix (complex symmetric, not Hermitian, with sym 2).
func newMumpsOf[T scalar](n int, rows, cols []int32, values []T, sym int) *mumpsMatrix {
	var z C.int
	if _, ok := any(values).([]complex128); ok {
		z = 1
	}
	m := &mumpsMatrix{z: z, n: n, nnz: len(values), rhsCap: 1}
	mumpsDo(func() { m.id = C.mumps_new(z, C.int(sym)) })
	C.mumps_matrix(z, m.id, C.int(n), C.longlong(len(values)))
	r, c := m.pattern()
	for k := range rows { // MUMPS numbers from 1
		r[k], c[k] = rows[k]+1, cols[k]+1
	}
	copy(mumpsValues[T](m), values)
	// silent
	for i, v := range map[int]int{1: -1, 2: -1, 3: -1, 4: 0, 7: mumpsOrdering} {
		m.icntl(i, v)
	}
	return m
}

func (m *mumpsMatrix) job(job int) error {
	if job == 1 {
		// the same threads for all the jobs of the matrix: MUMPS refuses to factorise with others than it was analysed with
		m.icntl(16, mumpsTreeThreads(processors()))
		m.tree(!mumpsSerial)
	}
	if n := mumpsThreads(m.rinfog(1), processors()); mumpsSerial && job > 1 && n > 0 {
		C.blas_threads(C.int(n))
	}
	mumpsDo(func() { C.mumps_job(m.z, m.id, C.int(job)) })
	if job == 1 && !mumpsSerial && m.infog(1) == mumpsNoOpenMP && C.mumps_info(m.z, m.id, 2) == 0 {
		mumpsSerial = true
		return m.job(job)
	}
	if e := m.infog(1); e < 0 {
		return fmt.Errorf("MUMPS job %d: INFOG(1) = %d, INFOG(2) = %d", job, e, m.infog(2))
	}
	return nil
}

// mumpsSerial tells that the MUMPS linked has no OpenMP (that of Debian): only OpenBLAS works with several threads, in
// the products of large blocks, and half or more of the factorisation of a shell is not that. With OpenMP (that of
// gid/solvers/mumps.sh) the threads take also branches of the tree: the factors of a shell of 963 000 equations take
// 10.4 s with one thread and 2.2 with 8, where the other goes from 10.5 to 6.6 with three times the processor time. The
// first matrix finds it.
var mumpsSerial bool

const mumpsNoOpenMP = -58 // INFOG(1) of an analysis with the branches asked for, INFO(2) = 0: it was compiled without

// mumpsTreeThreads are the threads of a MUMPS with OpenMP: those of the environment, or the processors up to 8 (with 12, 8 of
// them fast, it was slower).
func mumpsTreeThreads(cpus int) int {
	for _, name := range []string{"OMP_NUM_THREADS", "OPENBLAS_NUM_THREADS"} {
		if n, err := strconv.Atoi(os.Getenv(name)); err == nil && n > 0 {
			return n
		}
	}
	return min(cpus, 8)
}

// threadsText tells the threads of the factorisation, once analysed.
func (m *mumpsMatrix) threadsText() string {
	if !mumpsSerial {
		return fmt.Sprintf("%d threads", mumpsTreeThreads(processors()))
	}
	if n := mumpsThreads(m.rinfog(1), processors()); n > 0 {
		return fmt.Sprintf("%d threads, only in the BLAS", n)
	}
	return "the threads of the environment, only in the BLAS"
}

// processors are those that Go uses, which in a container with a limit of one are two: the second thread then only waits
// for the first (a shell of 963 000 equations, 38 s instead of 34).
func processors() int {
	n := runtime.GOMAXPROCS(0)
	if data, err := os.ReadFile("/sys/fs/cgroup/cpu.max"); err == nil { // Linux, cgroup v2
		n = min(n, quotaOf(string(data), n))
	}
	return n
}

// quotaOf reads the limit of a container, "<microseconds> <period>" or "max <period>": the processors, rounded up, or
// otherwise n.
func quotaOf(limit string, n int) int {
	var quota, period int
	if k, _ := fmt.Sscan(limit, &quota, &period); k == 2 && quota > 0 && period > 0 {
		return (quota + period - 1) / period
	}
	return n
}

// tree asks for the branches of the tree at a time.
func (m *mumpsMatrix) tree(on bool) {
	var v C.int
	if on {
		v = 1
	}
	C.mumps_tree(m.z, m.id, v)
}

// mumpsDo runs f in the only thread of the system that calls MUMPS: OpenMP keeps the threads that work for each one that
// calls it, and a goroutine goes from one to another.
func mumpsDo(f func()) {
	mumpsStart.Do(func() {
		C.mumps_heap()
		go func() {
			runtime.LockOSThread()
			for f := range mumpsCalls {
				f()
				mumpsDone <- struct{}{}
			}
		}()
	})
	mumpsCaller.Lock()
	defer mumpsCaller.Unlock()
	mumpsCalls <- f
	<-mumpsDone
}

var (
	mumpsStart  sync.Once
	mumpsCaller sync.Mutex
	mumpsCalls  = make(chan func())
	mumpsDone   = make(chan struct{})
)

// mumpsThreads are the threads of OpenBLAS under a MUMPS without OpenMP for factors of so many operations (RINFOG(1), of the analysis): with all
// those of the machine they wait for one another more than they work. In a processor of 8 fast and 4 slow cores, a shell
// of 30 000 equations took 19 s with 4 and 31 s with 20, and a solid of 148 000, 12.8 s with 4, 11.6 s with 8 and 13.3 s
// with 12. 0 leaves those of the environment (OPENBLAS_NUM_THREADS, OMP_NUM_THREADS).
func mumpsThreads(operations float64, cpus int) int {
	if os.Getenv("OPENBLAS_NUM_THREADS") != "" || os.Getenv("OMP_NUM_THREADS") != "" {
		return 0
	}
	if operations < 1e11 {
		return min(cpus, 4)
	}
	return min(cpus, 8)
}

// analyse orders the matrix and plans its factors: done once for a pattern of entries.
func (m *mumpsMatrix) analyse() error { return m.job(1) }

// factorise makes the factors.
func (m *mumpsMatrix) factorise() error { return m.job(2) }

// solve solves a real system with the factors, in place.
func (m *mumpsMatrix) solve(b []float64) error { return mumpsSolveAll(m, [][]float64{b}) }

// mumpsSolveAll solves for all of bs at once, in place.
func mumpsSolveAll[T scalar](m *mumpsMatrix, bs [][]T) error {
	grow := 0
	if len(bs) > m.rhsCap {
		grow, m.rhsCap = 1, len(bs)
	}
	C.mumps_rhs(m.z, m.id, C.int(len(bs)), C.int(grow))
	rhs := unsafe.Slice((*T)(C.mumps_rhsp(m.z, m.id)), m.n*len(bs))
	for i, b := range bs {
		copy(rhs[i*m.n:], b)
	}
	if err := m.job(3); err != nil {
		return err
	}
	for i, b := range bs {
		copy(b, rhs[i*m.n:(i+1)*m.n])
	}
	return nil
}

// mumpsValues are the entries that MUMPS keeps: changed in place, the next factorisation takes them (same pattern,
// same analysis). complex128 is laid out as MUMPS's complex (r, i).
func mumpsValues[T scalar](m *mumpsMatrix) []T {
	return unsafe.Slice((*T)(C.mumps_a(m.z, m.id)), m.nnz)
}

// values are those of a real matrix.
func (m *mumpsMatrix) values() []float64 { return mumpsValues[float64](m) }

// pattern is where the entries are, numbered from 1.
func (m *mumpsMatrix) pattern() (rows, cols []int32) {
	return unsafe.Slice((*int32)(unsafe.Pointer(C.mumps_irn(m.z, m.id))), m.nnz),
		unsafe.Slice((*int32)(unsafe.Pointer(C.mumps_jcn(m.z, m.id))), m.nnz)
}

func (m *mumpsMatrix) icntl(i, v int)        { C.mumps_icntl(m.z, m.id, C.int(i), C.int(v)) }
func (m *mumpsMatrix) icntlOf(i int) int     { return int(C.mumps_icntl_of(m.z, m.id, C.int(i))) }
func (m *mumpsMatrix) cntl(i int, v float64) { C.mumps_cntl(m.z, m.id, C.int(i), C.double(v)) }
func (m *mumpsMatrix) pivnul(k int) int      { return int(C.mumps_pivnul(m.z, m.id, C.int(k))) }
func (m *mumpsMatrix) infog(i int) int       { return int(C.mumps_infog(m.z, m.id, C.int(i))) }
func (m *mumpsMatrix) rinfog(i int) float64  { return float64(C.mumps_rinfog(m.z, m.id, C.int(i))) }
func mumpsVersion() string                   { return C.GoString(C.mumps_version()) }

// negative is the number of negative pivots of the factors (real, sym 2): the eigenvalues below 0, as the skyline
// counts.
func (m *mumpsMatrix) negative() int { return m.infog(12) }

// memoryMB is the memory that the factorisation took, all of it (INFOG(19)), and what the analysis estimated (17).
func (m *mumpsMatrix) memoryMB() (used, estimated int) { return m.infog(19), m.infog(17) }

func (m *mumpsMatrix) free() { mumpsDo(func() { C.mumps_free(m.z, m.id) }) }
