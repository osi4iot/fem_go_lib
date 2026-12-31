// Package cfd calculates the wind around buildings with OpenFOAM (docs/cfd_viento.md of OSI4IOT): a steady RANS case
// (simpleFoam, k-ω SST, a neutral atmospheric boundary layer at the inlet) for each direction of the wind, with the
// buildings meshed by snappyHexMesh on a flat ground or a terrain (terrain.go), and the wind sampled at some heights over a grid. The cases are
// calculated with 1 m/s at 10 m: as RANS scales with the speed, the wind of each time of a forecast is the mix of the
// two directions next to its own, times its speed, without calculating again.
//
// OpenFOAM runs as separate processes (it is GPL: not linked), through its wrapper `openfoam <tool>` (Options).
package cfd

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
)

// Building is a building as its footprint (a polygon in metres, without holes) and its height above its base: the
// ground (0) on a flat ground, its elevation (that of the terrain under it, the lowest) over a terrain
type Building struct {
	Name      string       `json:"name,omitempty"`
	Footprint [][2]float64 `json:"footprint"`
	Height    float64      `json:"height"`
	Base      float64      `json:"base,omitempty"`
	// the roof (none: flat at Height); its height is part of Height (roof.go)
	Roof *Roof `json:"roof,omitempty"`
}

// Surface is a closed surface of triangles in metres, z up from the ground (an object of a 3D scene); over a terrain,
// z is an elevation, as that of the terrain
type Surface struct {
	Name      string       `json:"name,omitempty"`
	Points    [][3]float64 `json:"points"`
	Triangles [][3]int     `json:"triangles"`
}

// Grid is where the wind is sampled: nx × ny square cells of dx metres, row by row from the south, (X0, Y0) the
// centre of the south-west one, in the metres of the buildings (a UTM zone)
type Grid struct {
	X0 float64 `json:"x0"`
	Y0 float64 `json:"y0"`
	Dx float64 `json:"dx"`
	Nx int     `json:"nx"`
	Ny int     `json:"ny"`
}

// Cases is all that determines the cases of the directions: its hash is the key of the cases already calculated
type Cases struct {
	Buildings []Building `json:"buildings,omitempty"`
	Surfaces  []Surface  `json:"surfaces,omitempty"`
	// the elevation of the ground (none: flat)
	Terrain *Terrain `json:"terrain,omitempty"`
	Grid    Grid     `json:"grid"`
	// how many directions, from the north every 360/n degrees (0: 12)
	Directions int `json:"directions,omitempty"`
	// the roughness length of the ground around, m (0: 0.3, a suburb)
	Roughness float64 `json:"roughness,omitempty"`
	// the roughness length of the ground of the site, between the buildings drawn, m (0: that of the ground around).
	// The buildings drawn are the roughness there: the ground between them is smoother, as the floor of a wind tunnel
	// around its model (the AIJ benchmarks)
	GroundRoughness float64 `json:"groundRoughness,omitempty"`
	// the heights above the ground where the wind is sampled, m (none: 1.75 and 10)
	Heights []float64 `json:"heights,omitempty"`
	// the size of the cells on the buildings, m (0: 1), and the most cells of a case (0: 10 M): only a limit, which
	// does not choose the mesh (a small one, under 3 M, also makes the cells far away larger)
	CellSize float64 `json:"cellSize,omitempty"`
	MaxCells int     `json:"maxCells,omitempty"`
	// the most iterations of simpleFoam (0: 1500)
	Iterations int `json:"iterations,omitempty"`
	// how they are calculated: steady (none), or transient and averaged in time (MethodLES), which also gives how much the
	// pressures swing and their peaks
	Method string `json:"method,omitempty"`
	// the turbulence that reaches the buildings in a transient case: the rms of the wind along, across and vertical, by its
	// mean speed at 10 m, the same at every height (none: that of a neutral boundary layer over the roughness)
	InletTurbulence []float64 `json:"inletTurbulence,omitempty"`
	// the buildings whose walls and roofs are sampled for their pressures (pressure.go)
	Pressures *Pressures `json:"pressures,omitempty"`
}

// Pressures asks for the pressures on the walls and roofs of some buildings, as loads of a FEM model (loads.go)
type Pressures struct {
	// the names of the buildings (of Buildings)
	Buildings []string `json:"buildings"`
	// between the points on the walls and roofs, m (0: 2 × CellSize, more if they would pass MaxPressurePoints)
	Spacing float64 `json:"spacing,omitempty"`
	// the reference system of the metres (EPSG:…), for who reads the cases
	CRS string `json:"crs,omitempty"`
}

// Time is a time of the forecast: seconds from the start, the speed at 10 m (m/s) and where it comes from (degrees
// from the north)
type Time struct {
	T         float64 `json:"t"`
	Speed     float64 `json:"speed"`
	Direction float64 `json:"direction"`
}

// Probe is a point whose wind the result tells
type Probe struct {
	Name string  `json:"name"`
	X    float64 `json:"x"`
	Y    float64 `json:"y"`
}

// Model is the wind to calculate: the cases and the times of the forecast, or the climate of a job of comfort
type Model struct {
	Cases   Cases    `json:"cases"`
	Times   []Time   `json:"times"`
	Probes  []Probe  `json:"probes,omitempty"`
	Comfort *Comfort `json:"comfort,omitempty"`
	// only these directions of the cases, degrees (none: all of them). They are not part of the cases: the others may be
	// calculated later. The winds of the times must blow from them, or between two of them that are next to each other.
	Only []float64 `json:"only,omitempty"`
	// only the mesh of a direction, without calculating (MakeMesh)
	Mesh *MeshRequest `json:"mesh,omitempty"`
}

// the limits
const (
	MaxDirections = 36
	MaxHeights    = 8
	MaxTimes      = 500
	MaxCases      = 10_000_000 // cells of a case
	MaxBuildings  = 2000
	MaxTriangles  = 1_000_000
	MaxProbes     = 100
	MaxGridCells  = 1_000_000
	// the points of the pressures on the walls and roofs
	MaxPressurePoints = 50_000
	// the reference height of the speeds
	RefHeight = 10.0
)

// Defaults gives the values not set
func (c *Cases) Defaults() {
	if c.Directions == 0 {
		c.Directions = 12
	}
	if c.Roughness == 0 {
		c.Roughness = 0.3
	}
	if len(c.Heights) == 0 {
		c.Heights = []float64{1.75, 10}
	}
	if c.CellSize == 0 {
		c.CellSize = 1
	}
	if c.MaxCells == 0 {
		c.MaxCells = MaxCases
	}
	if c.Iterations == 0 {
		c.Iterations = 1500
	}
}

func finite(xs ...float64) bool {
	for _, x := range xs {
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return false
		}
	}
	return true
}

// Check checks a model (after Defaults)
func (m *Model) Check() error {
	c := &m.Cases
	if c.Directions < 1 || c.Directions > MaxDirections {
		return fmt.Errorf("from 1 to %d directions", MaxDirections)
	}
	if c.GroundRoughness != 0 && !(c.GroundRoughness > 0 && c.GroundRoughness <= 5) {
		return errors.New("the roughness length of the ground of the site is from 0 to 5 m")
	}
	if !(c.Roughness > 0 && c.Roughness <= 5) {
		return errors.New("the roughness length is from 0 to 5 m")
	}
	if len(c.Heights) > MaxHeights {
		return fmt.Errorf("at most %d heights", MaxHeights)
	}
	for k, h := range c.Heights {
		if !(h > 0 && h <= 500) || (k > 0 && h <= c.Heights[k-1]) {
			return errors.New("the heights grow, from 0 to 500 m")
		}
	}
	if !(c.CellSize >= 0.1 && c.CellSize <= 50) {
		return errors.New("the cells on the buildings are from 0.1 to 50 m")
	}
	if c.MaxCells < 10_000 || c.MaxCells > MaxCases {
		return fmt.Errorf("a case has from 10 000 to %d cells", MaxCases)
	}
	if c.Iterations < 10 || c.Iterations > 20_000 {
		return errors.New("from 10 to 20 000 iterations")
	}
	if err := c.checkMethod(); err != nil {
		return err
	}
	g := c.Grid
	if !finite(g.X0, g.Y0, g.Dx) || !(g.Dx > 0) || g.Nx < 1 || g.Ny < 1 || g.Nx*g.Ny > MaxGridCells {
		return fmt.Errorf("the grid has from 1 to %d cells of a positive size", MaxGridCells)
	}
	if c.Terrain != nil {
		if err := c.Terrain.check(); err != nil {
			return err
		}
	}
	if len(c.Buildings)+len(c.Surfaces) == 0 {
		return errors.New("there are no buildings")
	}
	if len(c.Buildings) > MaxBuildings {
		return fmt.Errorf("at most %d buildings", MaxBuildings)
	}
	for k, b := range c.Buildings {
		if len(b.Footprint) < 3 || len(b.Footprint) > 1000 || !(b.Height > 0 && b.Height <= 1000) || !finite(b.Height) {
			return fmt.Errorf("the building %d needs a footprint of 3 to 1000 points and a height from 0 to 1000 m", k+1)
		}
		for _, p := range b.Footprint {
			if !finite(p[0], p[1]) {
				return fmt.Errorf("the building %d has a point that is not a number", k+1)
			}
		}
		if b.Base != 0 && (c.Terrain == nil || !finite(b.Base) || math.Abs(b.Base) > 10_000) {
			return fmt.Errorf("the building %d has a base: an elevation from −10 000 to 10 000 m, over a terrain", k+1)
		}
		if b.Roof != nil {
			if err := b.Roof.check(b.Height); err != nil {
				return fmt.Errorf("the building %d: %w", k+1, err)
			}
		}
		if math.Abs(polygonArea(b.Footprint)) < 1e-6 {
			return fmt.Errorf("the footprint of the building %d has no area", k+1)
		}
	}
	triangles := 0
	for k, s := range c.Surfaces {
		triangles += len(s.Triangles)
		if len(s.Triangles) == 0 {
			return fmt.Errorf("the surface %d has no triangles", k+1)
		}
		for _, p := range s.Points {
			if !finite(p[0], p[1], p[2]) {
				return fmt.Errorf("the surface %d has a point that is not a number", k+1)
			}
		}
		for _, t := range s.Triangles {
			for _, i := range t {
				if i < 0 || i >= len(s.Points) {
					return fmt.Errorf("a triangle of the surface %d has a point that is not one of it", k+1)
				}
			}
		}
	}
	if triangles > MaxTriangles {
		return fmt.Errorf("at most %d triangles", MaxTriangles)
	}
	if p := c.Pressures; p != nil {
		if len(p.Buildings) == 0 || len(p.Buildings) > 100 {
			return errors.New("the pressures are on 1 to 100 buildings")
		}
		for _, name := range p.Buildings {
			found := false
			for _, b := range c.Buildings {
				found = found || b.Name == name
			}
			for _, s := range c.Surfaces {
				found = found || (name != "" && s.Name == name)
			}
			if !found {
				return fmt.Errorf("the pressures are asked on %q, which is not one of the buildings nor of the surfaces", name)
			}
		}
		if p.Spacing != 0 && !(p.Spacing >= 0.1 && p.Spacing <= 50) {
			return errors.New("the points of the pressures are from 0.1 to 50 m apart")
		}
	}
	if len(m.Times) > MaxTimes {
		return fmt.Errorf("at most %d times", MaxTimes)
	}
	for k, t := range m.Times {
		if !finite(t.T, t.Speed, t.Direction) || t.Speed < 0 || t.Speed > 100 || (k > 0 && t.T <= m.Times[k-1].T) {
			return errors.New("the times go forward, with speeds from 0 to 100 m/s")
		}
	}
	if err := m.checkOnly(); err != nil {
		return err
	}
	if len(m.Probes) > MaxProbes {
		return fmt.Errorf("at most %d probes", MaxProbes)
	}
	if m.Mesh != nil && (!finite(m.Mesh.Direction) || math.Abs(m.Mesh.Direction) > 360 || m.Comfort != nil) {
		return errors.New("the mesh is that of a direction, in degrees from the north, and calculates nothing else")
	}
	if m.Comfort != nil {
		if len(m.Times) > 0 {
			return errors.New("a job of comfort has the climate of the site, not the times of a forecast")
		}
		m.Comfort.Defaults()
		if err := m.Comfort.Check(); err != nil {
			return err
		}
	}
	return nil
}

// Hash is the key of the cases: 16 hexadecimal characters of the SHA-256 of their JSON
func (c *Cases) Hash() string {
	data, _ := json.Marshal(c)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:8])
}

// DirectionsList is the directions of the cases, in degrees from the north
func (c *Cases) DirectionsList() []float64 {
	out := make([]float64, c.Directions)
	for k := range out {
		out[k] = float64(k) * 360 / float64(c.Directions)
	}
	return out
}
