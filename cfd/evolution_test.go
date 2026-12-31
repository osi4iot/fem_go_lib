package cfd

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The evolution of the pressures: the instants around the greatest force, those of a direction between two, and the time
// of the wind asked
func TestPressureEvolution(t *testing.T) {
	c := &Cases{Buildings: []Building{{Name: "Nave", Footprint: [][2]float64{{0, 0}, {20, 0}, {20, 10}, {0, 10}}, Height: 8}},
		Directions: 4, CellSize: 1, Method: MethodLES, Pressures: &Pressures{Buildings: []string{"Nave"}}}
	points, spacing := pressurePoints(c)
	const frames = 400
	fill := func(x float32) []float32 {
		v := make([]float32, len(points))
		for k := range v {
			v[k] = x
		}
		return v
	}
	// a suction of the roof (the walls balance) of 0.5 + 0.1 sin, and −2 (at 90°) or −3 (at 180°) at one instant
	value := func(d, f int) float32 {
		if f == 300 {
			return float32(-2 - d)
		}
		return -0.5 - float32(d) + 0.1*float32(math.Sin(float64(f)))
	}
	set := func(keep bool) *PressureSet {
		var files [][]byte
		for d, direction := range []float64{90, 180} {
			cd := &caseData{Info: CaseInfo{Direction: direction}, Hash: "h", Nx: 2, Ny: 1, H: 1, u: [][]float32{{1, 1}}, v: [][]float32{{1, 1}}, k: [][]float32{{1, 1}},
				cp: fill(-0.5 - float32(d)), points: pointBlock(points, 0, 0), rms: fill(0.1), high: fill(0), low: fill(-3),
				Pressure: &pressureHead{Points: len(points), Buildings: []string{"Nave"}, Spacing: spacing, Directions: 4, Method: MethodLES, Peaks: true, AverageTime: 800}}
			if keep {
				for f := range frames {
					cd.frames = append(cd.frames, fill(value(d, f))...)
				}
				cd.Pressure.Frames, cd.Pressure.FrameTime = frames, 2
			}
			path := filepath.Join(t.TempDir(), "case")
			if err := cd.write(path); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if keep {
				if _, err := ReadPressureSet([][]byte{data[:len(data)-4]}); err == nil {
					t.Fatal("a file cut short")
				}
			}
			files = append(files, data)
		}
		s, err := ReadPressureSet(files)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := set(true)
	box := boxModel(20, 10)
	// at 20 m/s an instant every 0.1 s: 40 s; the peak at 30 s
	r, err := PressureEvolution(box, s, Wind{Speed: 20, Direction: 90}, Placement{}, nil, Evolution{})
	if err != nil {
		t.Fatal(err)
	}
	if n := len(r.Instants); n != 51 || r.Instants[0].Time != 0 || !near(r.Instants[n-1].Time, 10, 1e-6) || !near(r.From, 25, 0.21) || !near(r.Peak, 30, 1e-6) || !near(r.Of, 39.9, 1e-6) || r.Direction != 90 {
		t.Fatalf("%d instants from %g to %g, peak %g, of %g", n, r.From, r.Instants[n-1].Time, r.Peak, r.Of)
	}
	q := 250.0
	peaks := 0
	for _, i := range r.Instants {
		f := int(math.Round((r.From + i.Time) / 0.1))
		if !near(i.MaxPressure, q*float64(value(0, f)), 0.01) || len(i.Loads) != len(r.Instants[0].Loads) {
			t.Fatalf("at %g s: %g, not %g", i.Time, i.MaxPressure, q*float64(value(0, f)))
		}
		if f == 300 {
			peaks++
		}
	}
	if peaks != 1 {
		t.Fatal("the peak is not one of the instants")
	}
	// from an instant; more seconds than there are
	from := 5.0
	r, err = PressureEvolution(box, s, Wind{Speed: 20, Direction: 90}, Placement{}, nil, Evolution{Seconds: 100, Frames: 10, From: &from})
	if err != nil || r.From != 5 || len(r.Instants) > 10 || len(r.Instants) < 5 || !strings.Contains(strings.Join(r.Warnings, " "), "keeps 39.9 s") {
		t.Fatalf("%v %+v", err, r)
	}
	// between two directions: the mean of both and the swings of the nearest
	r, err = PressureEvolution(box, s, Wind{Speed: 20, Direction: 150}, Placement{}, nil, Evolution{Frames: 300})
	if err != nil {
		t.Fatal(err)
	}
	mean := -0.5 - 2.0/3
	f := int(math.Round(r.From / 0.1))
	if want := q * (mean + float64(value(1, f)) + 1.5); r.Direction != 180 || !near(r.Instants[0].MaxPressure, want, 0.02) || !strings.Contains(strings.Join(r.Warnings, " "), "those of 180°") {
		t.Fatalf("%g, not %g; %+v", r.Instants[0].MaxPressure, want, r.Warnings)
	}
	late := 60.0
	for _, x := range []struct {
		w    Wind
		e    Evolution
		want string
	}{{Wind{Speed: 20, Direction: 90, Gust: 1.5}, Evolution{}, "gust factor"}, {Wind{Direction: 90}, Evolution{}, "speed"},
		{Wind{Speed: 20, Direction: 90, Peak: PeakSuction}, Evolution{}, "without peak"}, {Wind{Speed: 20, Direction: 90}, Evolution{Frames: 301}, "2 to 300"},
		{Wind{Speed: 20, Direction: 90}, Evolution{From: &late}, "cannot start"}} {
		if _, err := PressureEvolution(box, s, x.w, Placement{}, nil, x.e); err == nil || !strings.Contains(err.Error(), x.want) {
			t.Errorf("%+v %+v: %v", x.w, x.e, err)
		}
	}
	if _, err := PressureEvolution(box, set(false), Wind{Speed: 20, Direction: 90}, Placement{}, nil, Evolution{}); err == nil || !strings.Contains(err.Error(), "calculate them again") {
		t.Error(err)
	}
}
