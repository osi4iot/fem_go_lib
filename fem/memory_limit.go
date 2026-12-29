package fem

import (
	"context"
	"fmt"
)

// The memory of the factors of MUMPS is known only when it has ordered the matrix: the estimate made when the equations
// are numbered (0.6 of the profile) leaves out its fronts and its stack in a solid, and is several times too large in a shell, so it
// refuses nothing. After the analysis of MUMPS, and before the
// factors are made, what it asks for is compared with the limit of the call.

type memoryKey struct{}

// memoryLimit is the limit of a call of run, and what its matrices take.
type memoryLimit struct {
	limitMB int
	keptMB  float64 // the matrices kept beside the factors (system.number)
	needMB  int     // the most the factors have needed, already told in the progress
	askedMB int     // what the last factors asked for
	refused error
	// cancel ends the analysis: an iteration would take the refusal for a matrix that cannot be factorised, and go on
	cancel context.CancelFunc
}

func withMemoryLimit(ctx context.Context, limitMB int) (context.Context, *memoryLimit) {
	if limitMB <= 0 {
		limitMB = defaultMemoryMB
	}
	ctx, cancel := context.WithCancel(ctx)
	l := &memoryLimit{limitMB: limitMB, cancel: cancel}
	return context.WithValue(ctx, memoryKey{}, l), l
}

func memoryLimitOf(ctx context.Context) *memoryLimit {
	l, _ := ctx.Value(memoryKey{}).(*memoryLimit)
	return l
}

// keep takes note of the matrices of the system, in MB.
func (l *memoryLimit) keep(mb float64) {
	if l != nil {
		l.keptMB = mb
	}
}

// factors checks the MB that the factors of a matrix of n equations need, and tells them.
func (l *memoryLimit) factors(ctx context.Context, n, mb int, threads string) error {
	if l == nil {
		return nil
	}
	l.askedMB = mb
	total := l.keptMB + float64(mb)
	if total > float64(l.limitMB) {
		l.refused = &SolveError{fmt.Sprintf("the model needs about %.0f MB (%d equations, %d MB for the factors of MUMPS%s%d MB", total, n, mb, tooLargeText, l.limitMB)}
		l.cancel()
		return l.refused
	}
	if mb > l.needMB {
		l.needMB = mb
		progressOf(ctx).logf("MUMPS needs about %d MB for the factors: %.0f MB with the matrices; %s", mb, total, threads)
	}
	return nil
}
