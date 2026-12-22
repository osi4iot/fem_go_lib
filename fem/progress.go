package fem

import (
	"context"
	"fmt"
	"io"
	"math"
	"strconv"
	"sync"
	"time"
)

// The progress of a calculation, written as lines of text to Options.Log while it runs: the equations and the solver,
// the load steps of a nonlinear analysis with their iterations, the steps cut where Newton does not converge, the time
// steps of a transient, the substeps of the explicit method. The lines of the steps come at most every progressEvery,
// and the last one is always written; the others (the start of a stage, a step cut, an error) at once.

// progressEvery is the least time between two lines of the steps.
var progressEvery = time.Second

// progress writes the lines of one calculation. A nil one writes nothing.
type progress struct {
	mu      sync.Mutex
	w       io.Writer
	begin   time.Time
	last    time.Time
	pending string // the last line of a step not written yet
}

type progressKey struct{}

// withProgress gives the context that carries the progress written to w; nil: none.
func withProgress(ctx context.Context, w io.Writer) context.Context {
	if w == nil || progressOf(ctx) != nil {
		return ctx
	}
	return context.WithValue(ctx, progressKey{}, &progress{w: w, begin: time.Now()})
}

// progressOf is the progress of the context, or nil.
func progressOf(ctx context.Context) *progress {
	p, _ := ctx.Value(progressKey{}).(*progress)
	return p
}

func (p *progress) write(line string) {
	fmt.Fprintf(p.w, "%11s  %s\n", elapsed(time.Since(p.begin)), line)
	p.last = time.Now()
}

// logf writes a line at once, after the step that was waiting.
func (p *progress) logf(format string, args ...any) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.pending != "" {
		p.write(p.pending)
		p.pending = ""
	}
	p.write(fmt.Sprintf(format, args...))
}

// blank writes an empty line, which separates the load steps.
func (p *progress) blank() {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.pending != "" {
		p.write(p.pending)
		p.pending = ""
	}
	fmt.Fprintln(p.w)
}

// stepf writes the line of a step if the last line is older than progressEvery; else it keeps it, to be written before
// the next line or at the end (flush).
func (p *progress) stepf(format string, args ...any) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	line := fmt.Sprintf(format, args...)
	if time.Since(p.last) >= progressEvery {
		p.write(line)
		p.pending = ""
		return
	}
	p.pending = line
}

// flush writes the step that was waiting.
func (p *progress) flush() {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.pending != "" {
		p.write(p.pending)
		p.pending = ""
	}
}

// stepCount writes "i/n" of a loop over steps, throttled, and the last one always.
func (p *progress) stepCount(what string, i, n int, detail string) {
	if p == nil {
		return
	}
	if detail != "" {
		detail = ": " + detail
	}
	p.stepf("%s %d/%d%s", what, i, n, detail)
}

// describe is the first line of the progress of a model: what is analysed.
func (m *Model) describe() string {
	what := m.Problem
	if what == "" {
		what = "structural"
	}
	if m.geo.on {
		what += ", geometry nonlinear"
	}
	if m.plastic {
		what += ", plastic"
	}
	if len(m.contacts) > 0 {
		what += ", contact"
	}
	return fmt.Sprintf("%s analysis (%s), %dD: %d nodes, %d elements", m.Analysis, what, m.Dim, len(m.Nodes), len(m.elems))
}

// monitorName is what the path of a nonlinear static analysis follows: analysis.monitor, or the largest displacement.
func (m *Model) monitorName() string {
	if d := m.geo.monitor; d >= 0 {
		return fmt.Sprintf("%s of node %d", dofNames[d%6], d/6)
	}
	return "largest displacement"
}

// startProgress begins the progress of a call (Solve, ExportViewer) when Options.Log is given: the context that
// carries it, and done, which ends it with the error of the call. Nested calls write into the progress of the first.
func startProgress(ctx context.Context, m *Model, opt Options) (context.Context, func(error)) {
	if opt.Log == nil || progressOf(ctx) != nil {
		return ctx, func(error) {}
	}
	ctx = withProgress(ctx, opt.Log)
	pr := progressOf(ctx)
	pr.logf("%s", m.describe())
	return ctx, func(err error) {
		pr.flush()
		if err != nil {
			pr.logf("stopped: %v", err)
		}
	}
}

// elapsed is the time since the start of the calculation, for the first column of the lines.
func elapsed(d time.Duration) string {
	if d < time.Microsecond {
		return "1 µs" // never 0
	}
	return Seconds(d.Seconds())
}

// Megabytes writes an amount of memory given in MB in the unit that suits it.
func Megabytes(mb float64) string {
	switch b := mb * (1 << 20); {
	case b < 1<<10:
		return fmt.Sprintf("%.0f bytes", b)
	case mb < 1:
		return fmt.Sprintf("%.3g KB", b/(1<<10))
	case mb < 10:
		return fmt.Sprintf("%.2g MB", mb)
	}
	return fmt.Sprintf("%.0f MB", mb)
}

// Seconds writes a time in the unit that suits it: µs, ms, s, or minutes and seconds.
// The unit is chosen by the value as written, rounded: 59.97 s is "1 min 0 s", not "60 s", and 3 min 59.6 s is
// "4 min 0 s", not "3 min 60 s".
func Seconds(t float64) string {
	shown := func(x float64) float64 { // x as %.3g writes it
		v, _ := strconv.ParseFloat(fmt.Sprintf("%.3g", x), 64)
		return v
	}
	switch {
	case math.Round(t*1e6) < 1000:
		return fmt.Sprintf("%.0f µs", t*1e6)
	case shown(t*1e3) < 1000:
		return fmt.Sprintf("%.3g ms", t*1e3)
	case shown(t) < 60:
		return fmt.Sprintf("%.3g s", t)
	}
	s := math.Round(t)
	m := math.Floor(s / 60)
	return fmt.Sprintf("%.0f min %.0f s", m, s-60*m)
}
