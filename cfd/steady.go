package cfd

import (
	"fmt"
	"math"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// The mean of the iterations of a steady case. The residuals of the wind around buildings often stop going down far above
// the threshold of simpleFoam: the wakes never stay still, and the solution goes round its mean without an end, so any
// single iteration is one of many. A case that does not converge gives the mean of the second half of its iterations, and
// what tells whether they were enough is how much that mean still moves.

// SteadyCp is the change of the mean Cp under which the pressures are taken as steady
const SteadyCp = 0.05

// averaging is the iterations of the mean: after start, sampled every so many (halfway and at the end)
type averaging struct{ start, every int }

func newAveraging(iterations int) averaging {
	every := max(1, iterations/4)
	return averaging{start: 2 * every, every: every}
}

func (a averaging) half() int { return a.start + a.every }
func (a averaging) end() int  { return a.start + 2*a.every }

// functions is the mean of the fields, and that of the wind and k at the points of the grid
func (a averaging) functions() string {
	return fmt.Sprintf(`    average
    {
        type fieldAverage; libs (fieldFunctionObjects); timeStart %.1f; writeControl writeTime;
        fields ( U { mean on; prime2Mean off; base time; } k { mean on; prime2Mean off; base time; } p { mean on; prime2Mean off; base time; } );
    }
    gridMean
    {
        type sets; libs (sampling); timeStart %d; writeControl timeStep; writeInterval %d; interpolationScheme cellPoint; setFormat raw; fields (UMean kMean);
        sets { grid { type cloud; axis xyz; points #include "points"; } }
    }
`, float64(a.start)+0.5, a.end(), a.end())
}

// historyEvery is how many iterations apart the pressures are sampled, of a case of at most so many
func historyEvery(iterations int) int { return max(1, iterations/20) }

// percentile95 is the value that 95 % of the points do not pass (a few on edges and corners always move more)
func percentile95(x []float64) *float64 {
	if len(x) == 0 {
		return nil
	}
	sort.Float64s(x)
	v := math.Round(1e4*x[(len(x)-1)*95/100]) / 1e4
	return &v
}

// meanPressures is the mean Cp of a case that did not converge, how many points have none, and how much it still moves:
// the difference between the means of the two halves of the average, at 95 % of the points
func meanPressures(dir string, want []vec, a averaging) (cp []float32, missing int, change *float64, err error) {
	first, _, err := readPressuresAt(dir, "facetMean", float64(a.half()), want)
	if err != nil {
		return nil, 0, nil, err
	}
	cp, missing, err = readPressuresAt(dir, "facetMean", float64(a.end()), want)
	if err != nil {
		return nil, 0, nil, err
	}
	var moves []float64
	for k := range cp {
		// the mean of all is that of the two halves: the second one is 2·mean − first
		if d := 2 * math.Abs(float64(cp[k])-float64(first[k])); !math.IsNaN(d) {
			moves = append(moves, d)
		}
	}
	return cp, missing, percentile95(moves), nil
}

// cpSwing is how much the Cp of the single iterations swings in the average: from the least to the most of each point, at
// 95 % of them. nil when it is not known.
func cpSwing(dir string, want []vec, a averaging) *float64 {
	times, err := sampleTimes(filepath.Join(dir, "postProcessing", "facetHistory"))
	if err != nil {
		return nil
	}
	low, high := make([]float64, len(want)-1), make([]float64, len(want)-1)
	for k := range low {
		low[k], high[k] = math.Inf(1), math.Inf(-1)
	}
	n := 0
	for _, t := range times {
		if t <= float64(a.start) || t > float64(a.end()) {
			continue
		}
		cp, _, err := readPressuresAt(dir, "facetHistory", t, want)
		if err != nil {
			return nil
		}
		n++
		for k, x := range cp {
			if v := float64(x); !math.IsNaN(v) {
				low[k], high[k] = min(low[k], v), max(high[k], v)
			}
		}
	}
	if n < 3 {
		return nil
	}
	var ranges []float64
	for k := range low {
		if high[k] >= low[k] {
			ranges = append(ranges, high[k]-low[k])
		}
	}
	return percentile95(ranges)
}

func degrees(directions []float64) string {
	names := make([]string, len(directions))
	for k, d := range directions {
		names[k] = strconv.FormatFloat(d, 'f', -1, 64) + "°"
	}
	return strings.Join(names, ", ")
}

// convergenceTexts is the warnings of the directions that did not converge, calculated now or before: those whose mean
// pressures still move, those whose mean is steady, those without pressures and those of before, of a single iteration
func convergenceTexts(cases []CaseInfo) []string {
	type group struct {
		directions           []float64
		iterations, averaged int
		change, swing        float64
	}
	var moving, steady, unknown, single, short group
	for _, i := range cases {
		if i.Step > 0 && i.CpChange != nil && *i.CpChange > 2*SteadyCp { // the mean of both halves is off by about half of it
			short.directions, short.change = append(short.directions, i.Direction), max(short.change, *i.CpChange)
		}
		if i.Converged {
			continue
		}
		g := &single
		switch {
		case i.Averaged > 0 && i.CpChange == nil:
			g = &unknown
		case i.Averaged > 0 && *i.CpChange <= SteadyCp:
			g = &steady
		case i.Averaged > 0:
			g = &moving
		}
		if i.CpChange != nil {
			g.change = max(g.change, *i.CpChange)
		}
		if i.CpSwing != nil {
			g.swing = max(g.swing, *i.CpSwing)
		}
		g.directions = append(g.directions, i.Direction)
		g.iterations, g.averaged = max(g.iterations, i.Iterations), max(g.averaged, i.Averaged)
	}
	var out []string
	if len(short.directions) > 0 {
		out = append(out, fmt.Sprintf("the mean pressures of the transient directions %s still move up to %.2f of Cp between the two halves of their average: they are known to about half of that", degrees(short.directions), short.change))
	}
	add := func(g group, end string) {
		if len(g.directions) > 0 {
			out = append(out, fmt.Sprintf("%d of %d directions did not converge in %d iterations (%s)%s",
				len(g.directions), len(cases), g.iterations, degrees(g.directions), end))
		}
	}
	mean := func(g group) string { return fmt.Sprintf(": they give the mean of the last %d", g.averaged) }
	add(moving, mean(moving)+fmt.Sprintf(", and that of the pressures still moves up to %.2f of Cp; raise iterations", moving.change))
	add(steady, mean(steady)+fmt.Sprintf(", as is usual between buildings, and that of the pressures is steady: it moves up to %.3f of Cp (a single iteration swings up to %.2f)", steady.change, steady.swing))
	add(unknown, mean(unknown))
	add(single, ": they were calculated before the mean of the iterations was taken, and give the last one, which may be far from it; change iterations to calculate them again")
	return out
}
