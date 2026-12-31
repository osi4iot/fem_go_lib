package cfd

import (
	"errors"
	"fmt"
	"math"

	"github.com/osi4iot/fem_go_lib/fem"
)

// The pressures of a wind as loads of a FEM model (docs/cfd_viento.md §13): the model, in its own metres with z up, is
// placed among the buildings (its origin and where its y axis looks); each shell, membrane and free face of the 3D
// continuum takes the Cp of the points of the walls and roofs near it, facing as it does, and the pressure
// q · (Cp − Cpi), q = ½ ρ (G · U10)². A shell takes it along its normal, inwards of the building; one with points on
// both sides (a canopy, a thin wall of a scene open to the air on both faces) takes q · (Cp of its back − Cp of its
// front), Cpi standing for a side without points; the 3D continuum against its faces, without Cpi (its inside is not
// air).
//
// A transient case also has the peaks of each point: Wind.Peak loads the largest pressure towards the inside of each
// face, or the largest suction, which do not happen at once in all of them: for the skin and its fixings, not for the
// whole structure.

// Wind is the wind of the loads: its speed at 10 m (m/s), where it comes from (degrees from the north), the gust
// factor over the speed (0: 1), the Cp of the inside of the building (shells only) and the density of the air (0: 1.25)
type Wind struct {
	Speed     float64 `json:"speed"`
	Direction float64 `json:"direction"`
	Gust      float64 `json:"gust,omitempty"`
	Internal  float64 `json:"internal,omitempty"`
	Rho       float64 `json:"rho,omitempty"`
	// of a transient case: PeakPressure or PeakSuction of each face instead of the mean, without the gust factor, which
	// they have already
	Peak string `json:"peak,omitempty"`
}

const (
	PeakPressure = "pressure"
	PeakSuction  = "suction"
)

// Placement puts a model among the buildings: where its origin is, in the metres of the buildings, and where its y
// axis looks (degrees from the north, clockwise)
type Placement struct {
	X       float64 `json:"x"`
	Y       float64 `json:"y"`
	Z       float64 `json:"z,omitempty"`
	Bearing float64 `json:"bearing,omitempty"`
}

// LoadResult is the loads for the model (entries of its loads) and what they are: the faces that may take a pressure,
// those that took one, q, the largest pressure towards the inside and the largest suction (Pa; a suction is
// negative), the resultant in the axes of the model (N), the pressure of each face (NaN: none) and the faces
type LoadResult struct {
	Loads       []map[string]any   `json:"loads"`
	Faces       int                `json:"faces"`
	Loaded      int                `json:"loaded"`
	Q           float64            `json:"q"`
	MaxPressure float64            `json:"maxPressure"`
	MinPressure float64            `json:"minPressure"`
	Force       [3]float64         `json:"force"`
	Pressures   []float64          `json:"-"`
	Of          []fem.PressureFace `json:"-"`
	Warnings    []string           `json:"warnings"`
}

// the least cosine between the normal of a face and those of the points it takes
const loadAlign = 0.7

// PressureLoads gives the loads of a wind on a FEM model (as fem.Parse takes it) placed among the buildings of the
// pressures; elements selects the elements loaded (nil: all)
func PressureLoads(model any, s *PressureSet, w Wind, place Placement, elements any) (*LoadResult, error) {
	if err := w.check(s, place); err != nil {
		return nil, err
	}
	high := s.High // the Cp that push a face the most towards the inside, and those behind it that push it the least
	low := s.Low
	switch w.Peak {
	case "":
		high, low = s.Cp, s.Cp
	case PeakPressure:
	case PeakSuction:
		high, low = low, high
	default:
		return nil, fmt.Errorf("the peak of the wind of the loads is %q or %q (none: the mean)", PeakPressure, PeakSuction)
	}
	if len(high) == 0 {
		return nil, errors.New("only the transient cases (les) have the peaks of the pressures: these are steady")
	}
	if w.Peak != "" && w.Gust != 0 && w.Gust != 1 {
		return nil, errors.New("the peaks of the pressures have the gusts already: without a gust factor (1)")
	}
	cp, err := s.mix(high, w.Direction)
	if err != nil {
		return nil, err
	}
	behind, err := s.mix(low, w.Direction)
	if err != nil {
		return nil, err
	}
	l, err := newLoader(model, s, place, elements, cp)
	if err != nil {
		return nil, err
	}
	return l.loads(w, cp, behind)
}

// check checks the wind of the loads and the place of the model
func (w Wind) check(s *PressureSet, place Placement) error {
	if s == nil || len(s.Points) == 0 {
		return errors.New("there are no pressures")
	}
	if !finite(w.Speed, w.Direction, w.Gust, w.Internal, w.Rho) || w.Speed < 0 || w.Speed > 100 || w.Gust < 0 || w.Gust > 5 ||
		math.Abs(w.Internal) > 2 || w.Rho < 0 || w.Rho > 2 {
		return errors.New("the wind of the loads has a speed from 0 to 100 m/s, a gust factor up to 5, an inside Cp from -2 to 2 and an air density up to 2 kg/m³")
	}
	if !finite(place.X, place.Y, place.Z, place.Bearing) {
		return errors.New("the placement of the model is in numbers")
	}
	return nil
}

// loader is a model placed among the points of some pressures: what each of its faces takes from them
type loader struct {
	faces     []fem.PressureFace
	of        [][]facePoint // of each face
	facing    []float64     // more than 0: the normal of the face looks as those of its points
	buildings []string
}

// facePoint is a point near a face, its weight in it, and its side: 0, that the normal of the face looks to, or 1
type facePoint struct {
	k      int32
	side   int8
	weight float64
}

// newLoader finds the points of each face, among those with a Cp
func newLoader(model any, s *PressureSet, place Placement, elements any, cp []float64) (*loader, error) {
	faces, err := fem.PressureFaces(model, elements)
	if err != nil {
		return nil, err
	}
	// the points in a grid of cells of the spacing
	cell := s.Spacing
	key := func(x, y, z float64) [3]int {
		return [3]int{int(math.Floor(x / cell)), int(math.Floor(y / cell)), int(math.Floor(z / cell))}
	}
	grid := map[[3]int][]int{}
	for k, p := range s.Points {
		if !math.IsNaN(cp[k]) {
			c := key(p.X, p.Y, p.Z)
			grid[c] = append(grid[c], k)
		}
	}
	t := place.Bearing * math.Pi / 180
	cos, sin := math.Cos(t), math.Sin(t)
	// the model's axes among the buildings
	toSite := func(v [3]float64) [3]float64 { return [3]float64{v[0]*cos + v[1]*sin, -v[0]*sin + v[1]*cos, v[2]} }
	l := &loader{faces: faces, of: make([][]facePoint, len(faces)), facing: make([]float64, len(faces)), buildings: s.Buildings}
	for fk, f := range faces {
		c := toSite(f.Centroid)
		c = [3]float64{c[0] + place.X, c[1] + place.Y, c[2] + place.Z}
		n := toSite(f.Normal)
		reach := math.Max(1.5*s.Spacing, 0.6*math.Sqrt(f.Area))
		steps := int(math.Ceil(reach / cell))
		base := key(c[0], c[1], c[2])
		for i := -steps; i <= steps; i++ {
			for j := -steps; j <= steps; j++ {
				for m := -steps; m <= steps; m++ {
					for _, k := range grid[[3]int{base[0] + i, base[1] + j, base[2] + m}] {
						p := s.Points[k]
						d := math.Sqrt(sq(p.X-c[0]) + sq(p.Y-c[1]) + sq(p.Z-c[2]))
						dot := n[0]*p.Normal[0] + n[1]*p.Normal[1] + n[2]*p.Normal[2]
						if d > reach || math.Abs(dot) < loadAlign {
							continue
						}
						at := facePoint{int32(k), 0, p.Area / (d + 0.1*s.Spacing)}
						if dot < 0 {
							at.side = 1
						}
						l.of[fk] = append(l.of[fk], at)
						l.facing[fk] += at.weight * dot
					}
				}
			}
		}
	}
	return l, nil
}

// loads gives the loads with some Cp of the points; behind, those of the points behind a shell when the ones in front
// have cp (the same but in the peaks)
func (l *loader) loads(w Wind, cp, behind []float64) (*LoadResult, error) {
	gust, rho := w.Gust, w.Rho
	if gust == 0 {
		gust = 1
	}
	if rho == 0 {
		rho = 1.25
	}
	q := 0.5 * rho * math.Pow(gust*w.Speed, 2)
	r := &LoadResult{Faces: len(l.faces), Q: math.Round(q*100) / 100, Pressures: make([]float64, len(l.faces)), Of: l.faces,
		Loads: []map[string]any{}, Warnings: []string{}}
	inward := 0
	for fk, f := range l.faces {
		r.Pressures[fk] = math.NaN()
		// the points on the side the normal of the face looks to, and on the other
		sum, weight, facing := 0.0, 0.0, l.facing[fk]
		var side [2][3]float64 // [+, −] × [Σ w·Cp, Σ w, Σ w·Cp of behind]
		for _, p := range l.of[fk] {
			sum, weight = sum+p.weight*cp[p.k], weight+p.weight
			at := &side[p.side]
			at[0], at[1], at[2] = at[0]+p.weight*cp[p.k], at[1]+p.weight, at[2]+p.weight*behind[p.k]
		}
		if weight == 0 {
			continue
		}
		mean := sum / weight
		var pIn, value float64 // towards the inside of the building; the load of the model
		if f.Shell {
			// the net pressure along the normal: that on its back side less that on its front; a side without points
			// is inside the building (Cpi). With one side only, pIn is the pressure from it.
			cpOf := func(k int) float64 {
				if side[k][1] == 0 {
					return w.Internal
				}
				return side[k][0] / side[k][1]
			}
			value = q * (cpOf(1) - cpOf(0))
			if w.Peak != "" && side[0][1] > 0 && side[1][1] > 0 {
				// the net peak along the normal: the most on the back with the least on the front, or the other way
				value = q * (side[1][0]/side[1][1] - side[0][2]/side[0][1])
			}
			pIn = value
			if facing > 0 {
				pIn = -value
			}
		} else {
			if facing < 0 {
				inward++
				continue
			}
			pIn = q * mean
			value = pIn
		}
		value = math.Round(value*100) / 100
		r.Pressures[fk], r.Loaded = pIn, r.Loaded+1
		if r.Loaded == 1 || pIn > r.MaxPressure {
			r.MaxPressure = pIn
		}
		if r.Loaded == 1 || pIn < r.MinPressure {
			r.MinPressure = pIn
		}
		// the force on the structure: inwards, against the outward normal; on a shell, its load along its normal
		for d := range 3 {
			if f.Shell {
				r.Force[d] += value * f.Area * f.Normal[d]
			} else {
				r.Force[d] -= pIn * f.Area * f.Normal[d]
			}
		}
		if f.Shell {
			r.Loads = append(r.Loads, map[string]any{"elements": []int{f.Element}, "p": value})
		} else {
			r.Loads = append(r.Loads, map[string]any{"boundary": f.Nodes, "p": value})
		}
	}
	r.MaxPressure, r.MinPressure = math.Round(r.MaxPressure*100)/100, math.Round(r.MinPressure*100)/100
	for d := range 3 {
		r.Force[d] = math.Round(r.Force[d])
	}
	if r.Loaded == 0 {
		return nil, fmt.Errorf("none of the %d faces of the model is near a wall or a roof of %v: place the model on the building", len(l.faces), l.buildings)
	}
	if left := len(l.faces) - r.Loaded - inward; left > 0 {
		r.Warnings = append(r.Warnings, fmt.Sprintf("%d of the %d faces are not near a wall or a roof with pressures (the ground, the inside, or the model is not on the building)", left, len(l.faces)))
	}
	if inward > 0 {
		r.Warnings = append(r.Warnings, fmt.Sprintf("%d free faces of the 3D continuum look into the building: they take no pressure", inward))
	}
	return r, nil
}

func sq(x float64) float64 { return x * x }
