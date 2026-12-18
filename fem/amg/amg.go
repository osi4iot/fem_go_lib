//go:build amgcl

package amg

/*
#cgo CXXFLAGS: -std=c++17 -O3 -fopenmp -I${SRCDIR}/include
#cgo LDFLAGS: -lgomp
#include <stdlib.h>
#include "amg.h"
*/
import "C"

import (
	"context"
	"fmt"
	"runtime"
	"sync/atomic"
	"unsafe"
)

// Linked tells that the library was built with AMGCL.
const Linked = true

// Version of AMGCL, whose headers are in include.
const Version = "1.5.1"

// System is a matrix and its multigrid, in memory of C: Free gives it back.
type System struct {
	handle unsafe.Pointer
	n      int
}

// New prepares the solution with a symmetric matrix of n equations, given by the entries of its upper triangle: those
// of column j are v[start[j]:start[j+1]], in the rows rows[…], ascending. Equation j is the displacement place[j]%3 of
// the node place[j]/3, place ascending; xyz has the coordinates of the nodes.
func New(start []int, rows []int32, v []float64, place []int32, xyz []float64) (*System, error) {
	n := len(place)
	if n == 0 || len(start) != n+1 || len(xyz)%3 != 0 {
		return nil, fmt.Errorf("a matrix of %d equations, %d columns", n, len(start)-1)
	}
	var msg [256]C.char
	h := C.amg_new(C.int64_t(n), (*C.int64_t)(unsafe.Pointer(&start[0])), (*C.int32_t)(unsafe.Pointer(&rows[0])),
		(*C.double)(unsafe.Pointer(&v[0])), (*C.int32_t)(unsafe.Pointer(&place[0])), C.int64_t(len(xyz)/3),
		(*C.double)(unsafe.Pointer(&xyz[0])), C.int(runtime.GOMAXPROCS(0)), &msg[0], C.int(len(msg)))
	if h == nil {
		return nil, fmt.Errorf("AMGCL: %s", C.GoString(&msg[0]))
	}
	return &System{h, n}, nil
}

// MB is the memory that the system keeps.
func (s *System) MB() float64 { return float64(C.amg_bytes(s.handle)) / (1 << 20) }

// Solve overwrites b with the solution, its residual tol times b or less, and tells the iterations and the residual.
// On error (ErrSlow, ErrIndefinite, ErrBroken, that of ctx…) b stays as it was.
func (s *System) Solve(ctx context.Context, b []float64, tol float64, maxIter int) (iterations int, residual float64, err error) {
	if len(b) != s.n {
		return 0, 0, fmt.Errorf("%d values for %d equations", len(b), s.n)
	}
	stop := (*int32)(C.calloc(1, 4))
	done := make(chan struct{})
	unhook := context.AfterFunc(ctx, func() { atomic.StoreInt32(stop, 1); close(done) })
	defer func() {
		if !unhook() { // it runs, or it ran
			<-done
		}
		C.free(unsafe.Pointer(stop))
	}()
	var its C.int
	var res C.double
	var msg [256]C.char
	state := C.amg_solve(s.handle, (*C.double)(unsafe.Pointer(&b[0])), C.double(tol), C.int(maxIter),
		(*C.int32_t)(unsafe.Pointer(stop)), &its, &res, &msg[0], C.int(len(msg)))
	switch state {
	case C.AMG_OK:
	case C.AMG_SLOW:
		err = ErrSlow
	case C.AMG_INDEFINITE:
		err = ErrIndefinite
	case C.AMG_BROKEN:
		err = ErrBroken
	case C.AMG_STOPPED:
		err = ctx.Err()
	default:
		err = fmt.Errorf("AMGCL: %s", C.GoString(&msg[0]))
	}
	return int(its), float64(res), err
}

// Free gives the memory back; the system cannot be used any more.
func (s *System) Free() {
	if s.handle != nil {
		C.amg_free(s.handle)
		s.handle = nil
	}
}
