// Package amg solves the large symmetric systems of equations of meshes of solids by iterations: the conjugate gradient
// preconditioned by an algebraic multigrid (AMGCL, https://github.com/ddemidov/amgcl, MIT licence). It takes memory in
// proportion to the mesh, not to the factors of the matrix.
//
// It is built with -tags amgcl, which needs CGO, a compiler of C++17 and OpenMP. The headers of AMGCL are in
// include/amgcl, only those used, as they are in its release.
package amg

import "errors"

var (
	// ErrSlow: the iterations did not reach the residual asked.
	ErrSlow = errors.New("the iterations do not converge")
	// ErrIndefinite: the matrix is not positive definite.
	ErrIndefinite = errors.New("the matrix is not positive definite")
	// ErrBroken: there are numbers that are not finite.
	ErrBroken = errors.New("the iterations overflow")
)
