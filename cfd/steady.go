package cfd

import (
	"fmt"
	"math"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// Whether the iterations of a steady case were enough. The residuals of the wind around buildings often stop going down
// far above the threshold of simpleFoam, because the wakes never stay still, so a case that "did not converge" may be
// good or not: what tells it is how much the pressures on the walls and roofs still change in its last iterations.

// SteadyCp is the change of the Cp in the last iterations under which the pressures are taken as steady
const SteadyCp = 0.05

// historyEvery is how many iterations apart the pressures are sampled, of a case of at most so many
func historyEvery(iterations int) int { return max(1, iterations/20) }

// cpChange is how much the Cp of a case still changes: the range of each point in the last fifth of the most iterations,
// and of all the points the 95th percentile (a few on edges and corners always move). nil without samples of them, or
// when the case ended (converged) so soon that they would have the start.
func cpChange(dir string, want []vec, most, done int) (*float64, int) {
	over := most / 5
	if over < 1 || done < 2*over {
		return nil, 0
	}
	times, err := sampleTimes(filepath.Join(dir, "postProcessing", "facetHistory"))
	if err != nil {
		return nil, 0
	}
	low, high := make([]float64, len(want)-1), make([]float64, len(want)-1)
	for k := range low {
		low[k], high[k] = math.Inf(1), math.Inf(-1)
	}
	n := 0
	for _, t := range times {
		if t < float64(done-over) || t > float64(done) {
			continue
		}
		cp, _, err := readPressuresAt(dir, "facetHistory", t, want)
		if err != nil {
			return nil, 0
		}
		n++
		for k, x := range cp {
			if v := float64(x); !math.IsNaN(v) {
				low[k], high[k] = min(low[k], v), max(high[k], v)
			}
		}
	}
	var ranges []float64
	for k := range low {
		if high[k] >= low[k] {
			ranges = append(ranges, high[k]-low[k])
		}
	}
	if n < 3 || len(ranges) == 0 {
		return nil, 0
	}
	sort.Float64s(ranges)
	change := math.Round(1e4*ranges[(len(ranges)-1)*95/100]) / 1e4
	return &change, over
}

func degrees(directions []float64) string {
	names := make([]string, len(directions))
	for k, d := range directions {
		names[k] = strconv.FormatFloat(d, 'f', -1, 64) + "°"
	}
	return strings.Join(names, ", ")
}

// convergenceTexts is the warnings of the directions that did not converge, calculated now or before: those whose
// pressures still change, those whose pressures are steady all the same and those of which it is not known
func convergenceTexts(cases []CaseInfo, pressures bool) []string {
	type group struct {
		directions       []float64
		iterations, over int
		residual, change float64
	}
	var moving, steady, unknown group
	for _, i := range cases {
		if i.Converged {
			continue
		}
		g := &unknown
		if i.CpChange != nil {
			g = &moving
			if *i.CpChange <= SteadyCp {
				g = &steady
			}
			g.change, g.over = max(g.change, *i.CpChange), i.CpOver
		}
		g.directions = append(g.directions, i.Direction)
		g.iterations, g.residual = max(g.iterations, i.Iterations), max(g.residual, i.Residual)
	}
	var out []string
	add := func(g group, end string) {
		if len(g.directions) > 0 {
			out = append(out, fmt.Sprintf("%d of %d directions did not converge in %d iterations (%s; residual of p up to %.1e)%s",
				len(g.directions), len(cases), g.iterations, degrees(g.directions), g.residual, end))
		}
	}
	add(moving, fmt.Sprintf(", and their pressures still change: up to %.2f of Cp in the last %d iterations; raise iterations", moving.change, moving.over))
	add(steady, fmt.Sprintf(", but their pressures are steady: they change up to %.3f of Cp in the last %d iterations", steady.change, steady.over))
	end := ""
	if pressures {
		end = ": how much their pressures still changed at the end was not kept"
	}
	add(unknown, end)
	return out
}
