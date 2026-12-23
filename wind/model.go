// Package wind adjusts a wind to the terrain with a mass-consistent model (Sherman 1978, as WindNinja): the wind of a
// forecast or of some anemometers, spread over the site with a logarithmic profile, is corrected as little as possible
// to conserve the mass over the relief. The correction is the gradient of a Lagrange multiplier λ, solution of
//
//	∇·(A ∇λ) = −∇·u₀,  A = diag(1, 1, 1/w²)
//
// with λ = 0 on the sides and the top (the air comes in and goes out) and no flow through the ground. It is solved by
// finite elements (trilinear hexahedra) on a mesh that follows the terrain: the columns are the cells of the terrain's
// grid, the layers grow with the height. The weight w makes the vertical correction dearer than the horizontal one
// (w > 1: a stable atmosphere, where the air goes round the hills more than over them).
//
// It sees the acceleration over the crests and the channelling in the valleys; it does not see wakes nor
// recirculation (it has no equation of momentum): for buildings, a CFD.
package wind

import (
	"errors"
	"fmt"
	"math"

	"github.com/osi4iot/fem_go_lib/hydro"
)

// Model is a wind over a terrain. The terrain is Nx × Ny cells of Dx metres, row by row from the south, as the geo
// sets of OSI4IOT; x grows towards the east and y towards the north (the grid is taken as aligned with the north).
type Model struct {
	Nx        int         `json:"nx"`
	Ny        int         `json:"ny"`
	Dx        float64     `json:"dx"`
	Elevation hydro.Cells `json:"elevation"`
	// the roughness length z0 of the terrain (m): 0.0002 water, 0.03 open land, 0.1 crops, 0.5 town, 1 forest
	Roughness float64 `json:"roughness"`
	// the layers of the mesh, the height of the first one (m) and that of the top above the highest point (m)
	Layers     int     `json:"layers,omitempty"`
	FirstLayer float64 `json:"firstLayer,omitempty"`
	Top        float64 `json:"top,omitempty"`
	// the wind the same at every height, without the logarithmic profile of the roughness (over the sea, a test)
	Uniform bool `json:"uniform,omitempty"`
	// the weight of the vertical correction (1: neutral)
	VerticalWeight float64 `json:"verticalWeight,omitempty"`
	// the heights above the ground of the results (m)
	Heights []float64 `json:"heights,omitempty"`
	// the winds to adjust, one a time
	Times []Time `json:"times"`
	// points whose wind is told at each time
	Probes []Probe `json:"probes,omitempty"`
	// the relative residual of the solution (0: 1e-6)
	Tolerance float64 `json:"tolerance,omitempty"`
}

// Time is the wind of a moment: that of one station or more, spread by the inverse of the square of the distance
type Time struct {
	T        float64   `json:"t"`
	Stations []Station `json:"stations"`
}

// Station is a wind measured or forecast at a point: X and Y in metres from the centre of the cell (0, 0), its height
// above the ground (m; 0: 10 m), its speed (m/s) and the direction it comes from (degrees from the north, clockwise)
type Station struct {
	X         float64 `json:"x"`
	Y         float64 `json:"y"`
	Height    float64 `json:"height,omitempty"`
	Speed     float64 `json:"speed"`
	Direction float64 `json:"direction"`
}

// Probe is a point whose wind the result tells: X and Y as those of a station
type Probe struct {
	Name string  `json:"name"`
	X    float64 `json:"x"`
	Y    float64 `json:"y"`
}

const (
	// at most
	MaxCells   = 1_000_000
	MaxNodes   = 3_000_000
	MaxTimes   = 500
	MaxHeights = 8
	MaxLayers  = 60
	// the logarithmic profile reaches this height above the ground; over it, the wind stays
	profileTop = 300.0
)

// Check checks the model and fills its defaults
func (m *Model) Check() error {
	if m.Nx < 3 || m.Ny < 3 || m.Nx*m.Ny > MaxCells {
		return fmt.Errorf("the terrain has from 3 × 3 to %d cells", MaxCells)
	}
	if !(m.Dx > 0) || math.IsInf(m.Dx, 0) {
		return errors.New("the size of the cells (dx) is positive")
	}
	if len(m.Elevation) != m.Nx*m.Ny {
		return fmt.Errorf("the elevation has %d values for %d cells", len(m.Elevation), m.Nx*m.Ny)
	}
	some := false
	for _, z := range m.Elevation {
		if math.IsInf(z, 0) || math.Abs(z) > 10000 {
			return errors.New("an elevation is not a height of the Earth")
		}
		some = some || !math.IsNaN(z)
	}
	if !some {
		return errors.New("the terrain has no elevation")
	}
	if m.Roughness == 0 {
		m.Roughness = 0.1
	}
	if !(m.Roughness > 0 && m.Roughness <= 3) {
		return errors.New("the roughness length z0 is from 0 to 3 m (0.03 open land, 0.5 town, 1 forest)")
	}
	if m.Layers == 0 {
		m.Layers = 20
	}
	if m.Layers < 4 || m.Layers > MaxLayers {
		return fmt.Errorf("the mesh has from 4 to %d layers", MaxLayers)
	}
	if m.Nx*m.Ny*(m.Layers+1) > MaxNodes {
		return fmt.Errorf("the mesh would have %d nodes: at most %d (fewer cells or layers)", m.Nx*m.Ny*(m.Layers+1), MaxNodes)
	}
	if m.FirstLayer == 0 {
		m.FirstLayer = 2
	}
	if m.VerticalWeight == 0 {
		m.VerticalWeight = 1
	}
	if !(m.VerticalWeight >= 0.1 && m.VerticalWeight <= 10) {
		return errors.New("the vertical weight is from 0.1 to 10 (1: neutral)")
	}
	if len(m.Heights) == 0 {
		m.Heights = []float64{10}
	}
	if len(m.Heights) > MaxHeights {
		return fmt.Errorf("at most %d heights", MaxHeights)
	}
	for k, h := range m.Heights {
		if !(h >= 1 && h <= 1000) || (k > 0 && h <= m.Heights[k-1]) {
			return errors.New("the heights are from 1 to 1000 m above the ground, growing")
		}
	}
	lo, hi := m.relief()
	relief := hi - lo
	if m.Top == 0 {
		m.Top = math.Max(4*relief, 2*m.Heights[len(m.Heights)-1]+100)
		m.Top = math.Max(m.Top, 300)
	}
	if !(m.Top > m.Heights[len(m.Heights)-1]) || m.Top > 20000 {
		return errors.New("the top of the mesh is over the highest result, and at most 20 km")
	}
	if !(m.FirstLayer > 0 && m.FirstLayer*float64(m.Layers) < m.Top) {
		return errors.New("the first layer is thinner than the top divided by the layers")
	}
	if len(m.Times) == 0 || len(m.Times) > MaxTimes {
		return fmt.Errorf("from 1 to %d times", MaxTimes)
	}
	for k, t := range m.Times {
		if len(t.Stations) == 0 || len(t.Stations) > 1000 {
			return fmt.Errorf("the time %d has from 1 to 1000 stations", k+1)
		}
		if k > 0 && !(t.T > m.Times[k-1].T) {
			return errors.New("the times go forward")
		}
		for _, s := range t.Stations {
			if !finite(s.X, s.Y, s.Height, s.Speed, s.Direction, t.T) || s.Speed < 0 || s.Speed > 150 || s.Height < 0 || s.Height > 1000 {
				return fmt.Errorf("a station of the time %d: a speed from 0 to 150 m/s, a height from 0 to 1000 m", k+1)
			}
		}
	}
	for _, p := range m.Probes {
		if !finite(p.X, p.Y) || len(p.Name) > 100 {
			return errors.New("a probe has its x and y, and a name of at most 100 characters")
		}
	}
	if m.Tolerance == 0 {
		m.Tolerance = 1e-6
	}
	if !(m.Tolerance > 0 && m.Tolerance < 0.1) {
		return errors.New("the tolerance is from 0 to 0.1")
	}
	return nil
}

func finite(v ...float64) bool {
	for _, x := range v {
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return false
		}
	}
	return true
}

// relief is the lowest and the highest elevation
func (m *Model) relief() (lo, hi float64) {
	lo, hi = math.Inf(1), math.Inf(-1)
	for _, z := range m.Elevation {
		if !math.IsNaN(z) {
			lo, hi = math.Min(lo, z), math.Max(hi, z)
		}
	}
	return
}
