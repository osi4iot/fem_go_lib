//go:build !mumps

package fem

import "context"

// Without -tags mumps every matrix is factorised by the skyline.

const mumpsLinked = false

type directState struct{}

func factoriseDirect[T scalar](*skyline[T], context.Context) (int, bool, error) { return 0, false, nil }

func directSolveAll[T scalar](*skyline[T], [][]T) {}

func factoriseLUDirect(*luSkyline, context.Context) (bool, error) { return false, nil }

func luDirectSolve(*luSkyline, []float64) {}

func (*directState) cloned() *directState { return nil }

// DirectSolvers names the direct solvers of linear systems that the library was built with.
func DirectSolvers() string { return "skyline" }
