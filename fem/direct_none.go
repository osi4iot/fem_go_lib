//go:build !mumps

package fem

import "context"

// Without -tags mumps every matrix is factorised by the skyline.

const mumpsLinked = false

type directState struct{}

func factoriseDirect(*skyline[float64], context.Context) (int, bool, error) { return 0, false, nil }

func (*directState) solve(*skyline[float64], []float64) {}

func (*directState) solveAll(*skyline[float64], [][]float64) {}

func (*directState) cloned() *directState { return nil }

// DirectSolvers names the solvers of linear systems that the library was built with.
func DirectSolvers() string { return "skyline" }
