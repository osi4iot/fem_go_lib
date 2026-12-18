//go:build !amgcl

package amg

import (
	"context"
	"errors"
)

// Linked tells that the library was built with AMGCL.
const Linked = false

// Version of AMGCL.
const Version = ""

// System is a matrix and its multigrid.
type System struct{}

// New fails: the library was built without -tags amgcl.
func New([]int, []int32, []float64, []int32, []float64) (*System, error) {
	return nil, errors.New("AMGCL is not in this build")
}

// Solve is never called.
func (*System) Solve(context.Context, []float64, float64, int) (int, float64, error) {
	return 0, 0, errors.New("AMGCL is not in this build")
}

// Free does nothing.
func (*System) Free() {}
