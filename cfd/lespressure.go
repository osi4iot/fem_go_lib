package cfd

import (
	"bufio"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// The pressures of a transient case (les.go): OpenFOAM writes those of all the points every few steps of the average, and
// the case keeps of each its mean, its rms around it, and the largest and the least. They are Cp from the mean of the
// reference in the time: its own swings, which are of the turbulence made at the inlet, are not taken off. That
// turbulence moves the pressure near the inlet much more than the wind does, so that a single point would need hours:
// the reference is the mean of some points across the domain, halfway to the buildings.

const lesReferenceAcross, lesReferenceUp = 6, 4

// the most values of the evolution of the pressures that a case keeps (4 bytes each): with more, one sample of every few
const lesKeptValues = 4_000_000

// lesReference is the points of the reference of the pressures
func lesReference(d domain, s *solid) []vec {
	var out []vec
	x := (d.min[0] + s.min[0]) / 2
	for j := range lesReferenceAcross {
		y := d.min[1] + (float64(j)+0.5)/lesReferenceAcross*(d.max[1]-d.min[1])
		z := d.ground.at(x, y) + RefHeight // over the ground
		for k := range lesReferenceUp {
			out = append(out, vec{x, y, z + float64(k)/lesReferenceUp*(d.max[2]-z)})
		}
	}
	return out
}

// cpSeries is what is kept of the Cp of the points along the time, each NaN where there was none
type cpSeries struct {
	mean, rms, high, low []float32
	missing, samples     int
	// how much the mean still moves, between the two halves, and the rms of the reference as Cp
	change       *float64
	referenceRms float64
	// the evolution: the Cp of all the points at each time kept, one after another, and the time between them, s
	frames    []float32
	frameTime float64
}

// readCpSeries reads the samples of a case (postProcessing/facetSeries/<start>/p: a line for each time, with the value of
// each point and then those of the reference)
func readCpSeries(dir string, points int) (*cpSeries, error) {
	files, _ := filepath.Glob(filepath.Join(dir, "postProcessing", "facetSeries", "*", "p"))
	if len(files) != 1 {
		return nil, errors.New("pimpleFoam wrote no pressures")
	}
	rows, err := countRows(files[0])
	if err != nil {
		return nil, err
	}
	if rows < 2 {
		return nil, errors.New("pimpleFoam wrote too few pressures")
	}
	const of = lesReferenceAcross * lesReferenceUp
	n := points + 1 // the reference last
	first, all, squares := make([]float64, n), make([]float64, n), make([]float64, n)
	high, low := make([]float64, n), make([]float64, n)
	for k := range n {
		high[k], low[k] = math.Inf(-1), math.Inf(1)
	}
	row := 0
	// the evolution, from the same reference: its mean
	every := max(1, (rows*points+lesKeptValues-1)/lesKeptValues)
	var frames []float64
	var begin, end float64
	add := func(k int, x float64) {
		if row < rows/2 {
			first[k] += x
		}
		// the mean and the sum of the squares around it (Welford)
		d := x - all[k]
		all[k] += d / float64(row+1)
		squares[k] += d * (x - all[k])
		high[k], low[k] = math.Max(high[k], x), math.Min(low[k], x)
	}
	err = eachRow(files[0], func(line string) error {
		k, reference := -1, 0.0 // the time
		for field := range strings.FieldsSeq(line) {
			if k >= 0 {
				x, err := strconv.ParseFloat(field, 64)
				if err != nil {
					return err
				}
				if math.Abs(x) > 1e29 { // outside the mesh
					x = math.NaN()
				}
				if k < points {
					add(k, x)
					if row%every == 0 {
						frames = append(frames, x)
					}
				} else {
					reference += x / of
				}
			} else if t, err := strconv.ParseFloat(field, 64); err != nil {
				return err
			} else if end = t; row == 0 {
				begin = t
			}
			k++
		}
		if k != points+of {
			return fmt.Errorf("%d pressures at a time, not %d", k, points+of)
		}
		add(points, reference)
		row++
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("the pressures of pimpleFoam: %w", err)
	}
	ref := all[points]
	if math.IsNaN(ref) {
		return nil, errors.New("the reference of the pressures, upstream, was not sampled")
	}
	s := &cpSeries{samples: rows, referenceRms: 2 * math.Sqrt(squares[points]/float64(rows))}
	s.frameTime = float64(every) * (end - begin) / float64(rows-1)
	s.frames = make([]float32, len(frames))
	for k, x := range frames {
		s.frames[k] = float32(2 * (x - ref))
	}
	half := rows / 2
	refFirst := first[points] / float64(half)
	refSecond := (ref*float64(rows) - first[points]) / float64(rows-half)
	var moves []float64
	for k := range points {
		s.mean = append(s.mean, float32(2*(all[k]-ref)))
		s.rms = append(s.rms, float32(2*math.Sqrt(squares[k]/float64(rows))))
		s.high, s.low = append(s.high, float32(2*(high[k]-ref))), append(s.low, float32(2*(low[k]-ref)))
		if math.IsNaN(all[k]) {
			s.missing++
			continue
		}
		second := (all[k]*float64(rows) - first[k]) / float64(rows-half)
		moves = append(moves, 2*math.Abs((second-refSecond)-(first[k]/float64(half)-refFirst)))
	}
	s.change = percentile95(moves)
	return s, nil
}

// swing is how much the Cp of the points swings, from the least to the most, at 95 % of them
func (s *cpSeries) swing() *float64 {
	var ranges []float64
	for k := range s.high {
		if d := float64(s.high[k] - s.low[k]); !math.IsNaN(d) {
			ranges = append(ranges, d)
		}
	}
	return percentile95(ranges)
}

func countRows(path string) (int, error) {
	n := 0
	err := eachRow(path, func(string) error { n++; return nil })
	return n, err
}

// eachRow gives the lines of a file that are not comments
func eachRow(path string, do func(line string) error) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	s := bufio.NewScanner(f)
	s.Buffer(make([]byte, 1<<16), 64*(MaxPressurePoints+100))
	for s.Scan() {
		line := strings.TrimSpace(s.Text())
		if line == "" || line[0] == '#' {
			continue
		}
		if err := do(line); err != nil {
			return err
		}
	}
	return s.Err()
}
