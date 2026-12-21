package fem

import (
	"context"
	"errors"
)

// Estimate is the size of the linear system of a model before it is solved: what decides whether it can be solved
// within a memory limit, and about how long its factorisations take.
type Estimate struct {
	Equations int `json:"equations"`
	// Profile is the number of values of the matrix kept in skyline form, after the nodes are numbered again
	Profile int `json:"profile"`
	// Entries is the number of values kept of each matrix: the profile, or fewer when it is kept sparse for MUMPS
	Entries int `json:"entries"`
	// Solver is the one that factorises it: skyline or MUMPS (with -tags mumps)
	Solver string `json:"solver"`
	// MemoryMB is the memory of the matrices kept at once (and of the modes of a dynamic analysis), with the pieces of
	// the elements beside them
	MemoryMB float64 `json:"memoryMB"`
	// MatricesMB is the part of MemoryMB that is certain before factorising: all of it, but by MUMPS, whose factors are
	// only guessed until it has ordered the matrix (in a shell they take far less)
	MatricesMB float64 `json:"matricesMB"`
	// ElementsMB is the part of MemoryMB of the pieces of the elements: the stiffness, loads and degrees of freedom of
	// each one, which the results read after the solution
	ElementsMB float64 `json:"elementsMB"`
	// LimitMB is the limit it is compared with (Options.MaxMemoryMB, 512 by default)
	LimitMB int `json:"limitMB"`
	// Operations is the number of multiplications of one factorisation by the skyline (MUMPS makes far fewer): a
	// nonlinear analysis makes one in each iteration, a modal one several
	Operations float64 `json:"operations"`
}

// Fits tells whether the model is begun with its memory limit. By MUMPS only the matrices count: whether the factors fit
// is known when it has ordered the matrix, and Solve refuses the model then.
func (e *Estimate) Fits() bool { return e.MatricesMB <= float64(e.LimitMB) }

var errEstimated = errors.New("estimated")

// EstimateModel numbers the equations of a validated model, as Solve does, and returns the size of its linear system
// without assembling or factorising it. The membrane analysis, which solves its own system, has no estimate.
func EstimateModel(m *Model, opt Options) (_ *Estimate, err error) {
	defer caught(&err, nil)
	if m.mem != nil {
		return nil, &SolveError{"the membrane analysis has no estimate of its size"}
	}
	e := &Estimate{}
	opt.estimate = e
	if err := newSystem(m).number(withSolver(context.Background(), m), opt); !errors.Is(err, errEstimated) {
		if err == nil {
			err = errors.New("the system was not numbered")
		}
		return nil, err
	}
	return e, nil
}
