package cfd

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
)

// The evolution of the pressures of a transient case as loads of a FEM model: those of the faces at some instants of a
// wind, one after another. The time goes as the size over the speed: a case is calculated with 1 m/s at 10 m, and with a
// wind U it all happens U times faster. By default the instants are around the one with the greatest force on the
// model, among all those that the case keeps.
//
// A direction between two calculated has its mean from both, as PressureLoads, and its swings from the nearest: those of
// two calculations do not happen at once, and their mean would swing less than either.

// Evolution is the instants of the loads: how many seconds of the wind (0: 10), up to how many instants (0: 60), and the
// first of them, in seconds from the start of what the case keeps (nil: around the greatest force)
type Evolution struct {
	Seconds float64  `json:"seconds,omitempty"`
	Frames  int      `json:"frames,omitempty"`
	From    *float64 `json:"from,omitempty"`
}

const (
	evolutionSeconds, evolutionFrames = 10.0, 60
	// MostEvolutionFrames is the most instants of an evolution
	MostEvolutionFrames = 300
)

// Instant is the loads at an instant: its time from the first one, s
type Instant struct {
	Time float64
	*LoadResult
}

// EvolutionResult is the loads at the instants of an evolution, and what it is: when it starts, how long the case keeps
// with this wind, s, the instant of the greatest force on the model among them all (in seconds from the first one of
// the case) and the direction calculated whose swings they are
type EvolutionResult struct {
	Instants  []Instant
	From      float64
	Of        float64
	Peak      float64
	Direction float64
	Warnings  []string
}

// pressureSeries is the evolution of a direction as its case file keeps it: the Cp of all the points at each time
type pressureSeries struct {
	data   []byte
	frames int
	time   float64
}

func (s pressureSeries) at(frame, points, k int) float64 {
	return float64(math.Float32frombits(binary.LittleEndian.Uint32(s.data[4*(frame*points+k):])))
}

// PressureEvolution gives the loads of a wind on a FEM model at the instants of an evolution, as PressureLoads gives
// those of its mean. The wind has no gust factor (its speed is the mean, and the pressures have the gusts) nor a peak
func PressureEvolution(model any, s *PressureSet, w Wind, place Placement, elements any, e Evolution) (*EvolutionResult, error) {
	if err := w.check(s, place); err != nil {
		return nil, err
	}
	switch {
	case w.Speed <= 0:
		return nil, errors.New("the evolution of the pressures needs a wind: its speed is over 0")
	case w.Peak != "":
		return nil, errors.New("the evolution of the pressures has the peaks: without peak")
	case w.Gust != 0 && w.Gust != 1:
		return nil, errors.New("the evolution of the pressures has the gusts already: without a gust factor (1)")
	case !finite(e.Seconds) || e.Seconds < 0 || e.Frames < 0 || e.Frames == 1 || e.Frames > MostEvolutionFrames || e.From != nil && (!finite(*e.From) || *e.From < 0):
		return nil, fmt.Errorf("the evolution of the pressures is of some seconds, from 0 on, with 2 to %d instants", MostEvolutionFrames)
	}
	if e.Seconds == 0 {
		e.Seconds = evolutionSeconds
	}
	if e.Frames == 0 {
		e.Frames = evolutionFrames
	}
	a, b, t, err := mixOf(s.Directions, s.Of, w.Direction)
	if err != nil {
		return nil, err
	}
	near := a
	if t > 0.5 {
		near = b
	}
	if near >= len(s.series) || s.series[near].frames < 2 || !(s.series[near].time > 0) {
		if s.Method == MethodLES {
			return nil, errors.New("the cases were calculated before the evolution of the pressures was kept: calculate them again")
		}
		return nil, errors.New("only the transient cases (les) have the evolution of the pressures: these are steady")
	}
	series, points := s.series[near], len(s.Points)
	mean, err := s.At(w.Direction)
	if err != nil {
		return nil, err
	}
	// the mean of this wind and the swings of the direction calculated
	shift := make([]float64, points)
	for k := range shift {
		shift[k] = mean[k] - float64(s.Cp[near][k])
	}
	l, err := newLoader(model, s, place, elements, mean)
	if err != nil {
		return nil, err
	}
	cp := make([]float64, points)
	at := func(frame int) (*LoadResult, error) {
		for k := range cp {
			cp[k] = series.at(frame, points, k) + shift[k]
		}
		return l.loads(w, cp, cp)
	}
	step := series.time / w.Speed
	out := &EvolutionResult{Of: float64(series.frames-1) * step, Direction: s.Directions[near]}
	peak, most := 0, -1.0
	for f := range series.frames {
		r, err := at(f)
		if err != nil {
			return nil, err
		}
		if x := math.Sqrt(sq(r.Force[0]) + sq(r.Force[1]) + sq(r.Force[2])); x > most {
			peak, most = f, x
		}
	}
	out.Peak = float64(peak) * step
	// the frames: some apart, so that they are not too many, and the peak one of them
	wide := min(series.frames-1, max(1, int(math.Round(e.Seconds/step))))
	every := max(1, int(math.Ceil(float64(wide)/float64(e.Frames-1))))
	first := 0
	if e.From != nil {
		first = int(math.Round(*e.From / step))
		if first >= series.frames-1 {
			return nil, fmt.Errorf("the case keeps %.3g s of this wind: the evolution cannot start at %g s", out.Of, *e.From)
		}
	} else {
		first = max(peak%every, peak-(wide/2)/every*every)
		if over := first + wide/every*every - (series.frames - 1); over > 0 {
			first = max(peak%every, first-(over+every-1)/every*every)
		}
	}
	for f := first; f < series.frames && f <= first+wide; f += every {
		r, err := at(f)
		if err != nil {
			return nil, err
		}
		out.Instants = append(out.Instants, Instant{math.Round(1000*float64(f-first)*step) / 1000, r})
	}
	out.From = float64(first) * step
	out.Warnings = append([]string{}, out.Instants[0].Warnings...)
	if e.Seconds > 1.01*out.Of {
		out.Warnings = append(out.Warnings, fmt.Sprintf("the case keeps %.3g s of this wind, not the %g s asked", out.Of, e.Seconds))
	}
	if t > 0 {
		out.Warnings = append(out.Warnings, fmt.Sprintf("the wind is between two directions calculated: the swings of the pressures are those of %g°", out.Direction))
	}
	return out, nil
}
