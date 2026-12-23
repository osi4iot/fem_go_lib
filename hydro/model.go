// Package hydro simulates floods in two dimensions on the grid of a model of the terrain, with the local inertial
// formulation of the shallow water equations (Bates, Horritt and Fewtrell 2010, "A simple inertial formulation of the
// shallow water equations for efficient two-dimensional flood inundation modelling", J. Hydrology 387; with the
// weighting θ of de Almeida, Bates, Freer and Souvignet 2012, Water Resources Research 48), the one of LISFLOOD-FP:
// explicit, robust when cells wet and dry, and fast. The water is in the cells (its depth), the flows per metre of
// width on their faces; the friction is Manning's, the time step that of Courant.
//
// What goes in: the elevation of the cells (NaN: no water there, a wall), the roughness, the rain over the cells, the
// hydrographs of the inflows at some cells and the conditions of the edges (closed, a free outflow, or a water level
// in time). What comes out: the depth and the speed at the times asked, the greatest depth and speed, the time the
// water arrived at each cell, and the balance of the volumes.
package hydro

import (
	"errors"
	"fmt"
	"math"
	"slices"
)

// Model is a flood to simulate. The cells are Nx × Ny squares of Dx metres, row by row from the south (the cell
// (i, j) is i columns to the east of the west edge and j rows to the north of the south edge), as the geo sets of
// OSI4IOT.
type Model struct {
	Nx int     `json:"nx"`
	Ny int     `json:"ny"`
	Dx float64 `json:"dx"`
	// the elevation of each cell (m); NaN or null: outside (no water enters)
	Elevation Cells `json:"elevation"`
	// Manning's n (s/m^(1/3)) of all the cells, or of each one
	Manning      float64 `json:"manning"`
	ManningCells Cells   `json:"manningCells,omitempty"`
	// the water at the start: a depth in each cell, or a level (the cells below it under water)
	InitialDepth Cells    `json:"initialDepth,omitempty"`
	InitialLevel *float64 `json:"initialLevel,omitempty"`
	// the rain over all the cells (mm/h, a series in time)
	Rain []Point `json:"rain,omitempty"`
	// discharges that enter at cells (m³/s, a series in time)
	Inflows []Inflow `json:"inflows,omitempty"`
	// the edges that are not closed
	Boundaries []Boundary `json:"boundaries,omitempty"`
	// seconds to simulate, and every how many a state is kept
	Duration    float64 `json:"duration"`
	OutputEvery float64 `json:"outputEvery"`
	// the depth (m) at which the water has arrived at a cell (0: 0.05 m)
	ArrivalDepth float64 `json:"arrivalDepth,omitempty"`
	// the numerical parameters (0: the defaults): the fraction of the time step of Courant (0.6), the weight θ of the
	// flow of the face against those of its neighbours (0.8; 1: Bates 2010) and the depth below which a cell is dry
	// (0.001 m). In two dimensions the scheme is stable up to alpha 0.7 with theta 0.8 to 1; alpha 0.7 with theta 0.7
	// is not (a lake at rest over a rough bottom starts to move).
	Alpha    float64 `json:"alpha,omitempty"`
	Theta    float64 `json:"theta,omitempty"`
	MinDepth float64 `json:"minDepth,omitempty"`
	// the longest time step (s; 0: 10 s)
	MaxStep float64 `json:"maxStep,omitempty"`
	// cells whose water the result tells (ProbeResults): an asset, a door, a road
	Probes []Probe `json:"probes,omitempty"`
}

// Probe is a cell whose water is told: its name, and i, j as those of an inflow
type Probe struct {
	Name string `json:"name"`
	I    int    `json:"i"`
	J    int    `json:"j"`
}

// MaxProbes is the most probes of a model
const MaxProbes = 100

// Point is a value in time: seconds from the start, and the value (between two points it changes linearly; before the
// first and after the last, theirs)
type Point struct {
	T float64 `json:"t"`
	V float64 `json:"v"`
}

// Inflow is a discharge that enters at a cell
type Inflow struct {
	I          int     `json:"i"`
	J          int     `json:"j"`
	Name       string  `json:"name,omitempty"`
	Hydrograph []Point `json:"hydrograph"`
}

// Boundary is an edge (or a part of it) that is not closed. Free: the water leaves as down a slope (that of the terrain
// towards the edge, or Slope); level: the water outside is at the level of a series (a river, the sea), and it leaves
// or enters.
type Boundary struct {
	// west, east, south, north
	Side string `json:"side"`
	// the cells of the edge, from and to (both included; both 0: the whole edge), counted from the south or the west
	From int `json:"from,omitempty"`
	To   int `json:"to,omitempty"`
	// free or level
	Kind  string  `json:"kind"`
	Slope float64 `json:"slope,omitempty"`
	Level []Point `json:"level,omitempty"`
}

const (
	g = 9.81
	// cells at most
	MaxCells = 16_000_000
	// the times kept at most
	MaxOutputs = 2000
)

var sides = []string{"west", "east", "south", "north"}

// at is the value of a series at a time
func at(series []Point, t float64) float64 {
	if len(series) == 0 {
		return 0
	}
	if t <= series[0].T {
		return series[0].V
	}
	for k := 1; k < len(series); k++ {
		if t <= series[k].T {
			a, b := series[k-1], series[k]
			if b.T == a.T {
				return b.V
			}
			return a.V + (b.V-a.V)*(t-a.T)/(b.T-a.T)
		}
	}
	return series[len(series)-1].V
}

func checkSeries(name string, series []Point, nonNegative bool) error {
	for k, p := range series {
		if math.IsNaN(p.T) || math.IsInf(p.T, 0) || math.IsNaN(p.V) || math.IsInf(p.V, 0) {
			return fmt.Errorf("%s: the point %d is not a number", name, k)
		}
		if k > 0 && p.T < series[k-1].T {
			return fmt.Errorf("%s: the times go forward", name)
		}
		if nonNegative && p.V < 0 {
			return fmt.Errorf("%s: the values are not negative", name)
		}
	}
	return nil
}

// Check checks the model and fills its defaults
func (m *Model) Check() error {
	if m.Nx < 1 || m.Ny < 1 || m.Nx*m.Ny > MaxCells {
		return fmt.Errorf("the grid has from 1 to %d cells", MaxCells)
	}
	if len(m.Probes) > MaxProbes {
		return fmt.Errorf("at most %d probes", MaxProbes)
	}
	for k, p := range m.Probes {
		if p.I < 0 || p.J < 0 || p.I >= m.Nx || p.J >= m.Ny || len(p.Name) > 100 {
			return fmt.Errorf("the probe %d is outside the grid, or its name is longer than 100", k+1)
		}
	}
	if !(m.Dx > 0) || math.IsInf(m.Dx, 0) {
		return errors.New("the size of the cells (dx) is positive")
	}
	n := m.Nx * m.Ny
	if len(m.Elevation) != n {
		return fmt.Errorf("the elevation has %d values for %d cells", len(m.Elevation), n)
	}
	wet := 0
	for _, z := range m.Elevation {
		if !math.IsNaN(z) {
			if math.IsInf(z, 0) || math.Abs(z) > 20000 {
				return errors.New("an elevation is not a height of the Earth")
			}
			wet++
		}
	}
	if wet == 0 {
		return errors.New("no cell has an elevation")
	}
	if m.ManningCells != nil {
		if len(m.ManningCells) != n {
			return fmt.Errorf("the roughness has %d values for %d cells", len(m.ManningCells), n)
		}
		for _, v := range m.ManningCells {
			if !(v >= 0 && v < 1) {
				return errors.New("Manning's n of a cell is from 0 to 1")
			}
		}
	} else if !(m.Manning >= 0 && m.Manning < 1) {
		return errors.New("Manning's n is from 0 to 1 (0.03 a field, 0.05 a wood, 0.015 a street)")
	}
	if m.InitialDepth != nil {
		if len(m.InitialDepth) != n {
			return fmt.Errorf("the initial depth has %d values for %d cells", len(m.InitialDepth), n)
		}
		for _, v := range m.InitialDepth {
			if !(v >= 0) && !math.IsNaN(v) {
				return errors.New("the initial depths are not negative")
			}
		}
	}
	if err := checkSeries("the rain", m.Rain, true); err != nil {
		return err
	}
	for k, in := range m.Inflows {
		if in.I < 0 || in.I >= m.Nx || in.J < 0 || in.J >= m.Ny {
			return fmt.Errorf("the inflow %d is outside the grid", k+1)
		}
		if math.IsNaN(m.Elevation[in.J*m.Nx+in.I]) {
			return fmt.Errorf("the inflow %d is at a cell without elevation", k+1)
		}
		if len(in.Hydrograph) == 0 {
			return fmt.Errorf("the inflow %d has no hydrograph", k+1)
		}
		if err := checkSeries(fmt.Sprintf("the hydrograph %d", k+1), in.Hydrograph, true); err != nil {
			return err
		}
	}
	for k := range m.Boundaries {
		b := &m.Boundaries[k]
		if !slices.Contains(sides, b.Side) {
			return fmt.Errorf("the boundary %d: the side is west, east, south or north", k+1)
		}
		length := m.Ny
		if b.Side == "south" || b.Side == "north" {
			length = m.Nx
		}
		if b.From == 0 && b.To == 0 {
			b.To = length - 1
		}
		if b.From < 0 || b.To >= length || b.From > b.To {
			return fmt.Errorf("the boundary %d: its cells are from 0 to %d", k+1, length-1)
		}
		switch b.Kind {
		case "free":
			if b.Slope < 0 || b.Slope > 1 {
				return fmt.Errorf("the boundary %d: the slope is from 0 to 1", k+1)
			}
		case "level":
			if len(b.Level) == 0 {
				return fmt.Errorf("the boundary %d: a level boundary needs its level", k+1)
			}
			if err := checkSeries(fmt.Sprintf("the level of the boundary %d", k+1), b.Level, false); err != nil {
				return err
			}
		default:
			return fmt.Errorf("the boundary %d: the kind is free or level", k+1)
		}
	}
	if !(m.Duration > 0) || m.Duration > 365*86400 {
		return errors.New("the duration is from a second to a year")
	}
	if m.OutputEvery <= 0 {
		m.OutputEvery = m.Duration
	}
	if m.Duration/m.OutputEvery > MaxOutputs {
		return fmt.Errorf("at most %d states kept: a longer outputEvery", MaxOutputs)
	}
	if m.ArrivalDepth <= 0 {
		m.ArrivalDepth = 0.05
	}
	if m.Alpha <= 0 {
		m.Alpha = 0.6
	}
	if m.Theta <= 0 {
		m.Theta = 0.8
	}
	if m.MinDepth <= 0 {
		m.MinDepth = 0.001
	}
	if m.MaxStep <= 0 {
		m.MaxStep = 10
	}
	if m.Alpha > 0.7 || m.Theta > 1 || m.Theta < 0.5 {
		return errors.New("alpha is at most 0.7, and theta from 0.5 to 1")
	}
	return nil
}
