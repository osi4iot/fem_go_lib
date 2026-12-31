package cfd

import (
	"fmt"
	"math"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/osi4iot/fem_go_lib/geoset"
)

// Result is the wind of the times: U and V [time][height][cell] towards the east and the north, how each case went,
// the greatest speed at each height and the wind at the probes
type Result struct {
	Times    []float64
	Heights  []float64
	U, V     [][][]float32
	Cases    []CaseInfo
	MaxSpeed []float64
	Probes   []ProbeResult
	Warnings []string
	// a job of comfort
	Comfort *ComfortResult
}

// ProbeResult is the wind at a probe: Speed[time][height] and where it comes from, Direction[time][height]; nil (null
// in JSON) where there is none: inside a building, or outside the grid
type ProbeResult struct {
	Name      string       `json:"name"`
	Speed     [][]*float64 `json:"speed"`
	Direction [][]*float64 `json:"direction"`
}

// value is a number of a probe, nil if it is not one
func value(x float64) *float64 {
	if math.IsNaN(x) || math.IsInf(x, 0) {
		return nil
	}
	return &x
}

// neighbours is the two cases next to a direction (where the wind comes from), and the weight of the second
func neighbours(directions []float64, d float64) (a, b int, w float64) {
	n := len(directions)
	if n == 1 {
		return 0, 0, 0
	}
	step := 360 / float64(n)
	d = math.Mod(math.Mod(d, 360)+360, 360)
	a = int(math.Floor(d/step)) % n
	b = (a + 1) % n
	w = (d - directions[a]) / step
	return a, b, w
}

// mixOf is the two cases next to a direction and the weight of the second (neighbours), as their places among the
// directions calculated, in order, of n of them; an error when they are not there
func mixOf(calculated []float64, n int, d float64) (a, b int, w float64, err error) {
	all := (&Cases{Directions: n}).DirectionsList()
	a, b, w = neighbours(all, d)
	switch { // a wind from a direction of the cases only needs that one
	case w < 1e-6:
		b, w = a, 0
	case w > 1-1e-6:
		a, w = b, 0
	}
	place := func(k int) int {
		for i, x := range calculated {
			if math.Abs(x-all[k]) < 1e-6 {
				return i
			}
		}
		return -1
	}
	i, j := place(a), place(b)
	if i >= 0 && j >= 0 {
		return i, j, w, nil
	}
	need := []float64{all[a]}
	if a != b {
		need = append(need, all[b])
	}
	return 0, 0, 0, fmt.Errorf("a wind from %g° needs the cases of %s, and those of %s are calculated", d, degrees(need), degrees(calculated))
}

// asked is the places of the directions of the model that are calculated: those of Only, or all
func (m *Model) asked() []int {
	var out []int
	for k, d := range m.Cases.DirectionsList() {
		found := len(m.Only) == 0
		for _, x := range m.Only {
			found = found || math.Abs(x-d) < 1e-6
		}
		if found {
			out = append(out, k)
		}
	}
	return out
}

// checkOnly checks the directions of Only: some of those of the cases, and those of the winds of the times
func (m *Model) checkOnly() error {
	if len(m.Only) > 0 && m.Comfort != nil {
		return fmt.Errorf("the comfort needs all the directions, not only %s", degrees(m.Only))
	}
	winds := make([]float64, len(m.Times))
	for k, t := range m.Times {
		winds[k] = t.Direction
	}
	return CheckOnly(m.Cases.Directions, m.Only, winds)
}

// CheckOnly checks some directions to calculate (none: all) of the n of the cases: each is one of them, and the winds
// blow from them or between two that are next to each other
func CheckOnly(n int, only, winds []float64) error {
	if len(only) == 0 {
		return nil
	}
	m := &Model{Cases: Cases{Directions: n}, Only: only}
	all := m.Cases.DirectionsList()
	var calculated []float64
	for _, k := range m.asked() {
		calculated = append(calculated, all[k])
	}
	if len(calculated) != len(only) {
		return fmt.Errorf("the directions to calculate (only) are some of the %d of the cases, each once: %s", n, degrees(all))
	}
	for _, d := range winds {
		if _, _, _, err := mixOf(calculated, n, d); err != nil {
			return fmt.Errorf("%w: ask for them too (only)", err)
		}
	}
	return nil
}

// fullText is the warning of the directions whose mesh stopped at the most cells
func fullText(directions []float64, c *Cases) string {
	return fmt.Sprintf("the mesh reached the most cells of a case (%d) before it was as fine as asked for (%g m on the buildings), from %s: its wind and its pressures are less precise; raise maxCells, or cellSize",
		c.MaxCells, c.CellSize, degrees(directions))
}

func compose(m *Model, directions []float64, cases []*caseData) *Result {
	c := &m.Cases
	cells := c.Grid.Nx * c.Grid.Ny
	r := &Result{Heights: c.Heights, MaxSpeed: make([]float64, len(c.Heights))}
	for _, cd := range cases {
		if cd != nil { // not asked for
			r.Cases = append(r.Cases, cd.Info)
		}
	}
	r.Warnings = append(r.Warnings, convergenceTexts(r.Cases)...)
	var full []float64
	for _, i := range r.Cases {
		if i.Full || i.Cells > c.MaxCells*95/100 { // the cases of before did not say it
			full = append(full, i.Direction)
		}
	}
	if len(full) > 0 {
		r.Warnings = append(r.Warnings, fullText(full, c))
	}
	for _, t := range m.Times {
		a, b, w := neighbours(directions, t.Direction)
		if cases[a] == nil || cases[b] == nil { // on one of those asked for (checkOnly)
			if cases[a] == nil {
				a = b
			}
			b, w = a, 0
		}
		ca, cb := cases[a], cases[b]
		us, vs := make([][]float32, len(c.Heights)), make([][]float32, len(c.Heights))
		for h := range c.Heights {
			u, v := make([]float32, cells), make([]float32, cells)
			for k := range cells {
				x := t.Speed * ((1-w)*float64(ca.u[h][k]) + w*float64(cb.u[h][k]))
				y := t.Speed * ((1-w)*float64(ca.v[h][k]) + w*float64(cb.v[h][k]))
				u[k], v[k] = float32(x), float32(y)
				if s := math.Hypot(x, y); s > r.MaxSpeed[h] {
					r.MaxSpeed[h] = s
				}
			}
			us[h], vs[h] = u, v
		}
		r.Times = append(r.Times, t.T)
		r.U, r.V = append(r.U, us), append(r.V, vs)
	}
	for h := range r.MaxSpeed {
		r.MaxSpeed[h] = math.Round(r.MaxSpeed[h]*100) / 100
	}
	g := c.Grid
	for _, p := range m.Probes {
		i := int(math.Round((p.X - g.X0) / g.Dx))
		j := int(math.Round((p.Y - g.Y0) / g.Dx))
		pr := ProbeResult{Name: p.Name}
		inside := i >= 0 && j >= 0 && i < g.Nx && j < g.Ny
		for t := range r.Times {
			speed, from := make([]*float64, len(c.Heights)), make([]*float64, len(c.Heights))
			for h := range c.Heights {
				if !inside {
					continue
				}
				u, v := float64(r.U[t][h][j*g.Nx+i]), float64(r.V[t][h][j*g.Nx+i])
				speed[h] = value(math.Round(math.Hypot(u, v)*100) / 100)
				from[h] = value(math.Round(math.Mod(math.Atan2(-u, -v)*180/math.Pi+360, 360)))
			}
			pr.Speed, pr.Direction = append(pr.Speed, speed), append(pr.Direction, from)
		}
		if !inside {
			r.Warnings = append(r.Warnings, fmt.Sprintf("the probe %s is outside the grid", p.Name))
		}
		r.Probes = append(r.Probes, pr)
	}
	return r
}

// VariableName is the name of the wind at a height in the geo set: wind_10m, wind_1_75m
func VariableName(h float64) string { return heightName("wind", h) }

// heightName is the name of a variable at a height: comfort_1_75m
func heightName(prefix string, h float64) string {
	return prefix + "_" + strings.ReplaceAll(strconv.FormatFloat(h, 'f', -1, 64), ".", "_") + "m"
}

// CheckGeo checks the geo set of a model before it is calculated: it must be the grid of the model, within the
// limits of a set
func CheckGeo(g *geoset.Geo, m *Model) error {
	c := &m.Cases
	if err := g.Check(c.Grid.Nx, c.Grid.Ny, c.Grid.Dx); err != nil {
		return err
	}
	if g.Grid.CRS == "EPSG:4326" {
		return fmt.Errorf("the grid of the wind is in metres (a UTM zone)")
	}
	if math.Abs(g.Grid.Origin[0]-c.Grid.X0) > 1e-3 || math.Abs(g.Grid.Origin[1]-c.Grid.Y0) > 1e-3 {
		return fmt.Errorf("the grid of the geo set does not start where that of the cases")
	}
	if m.Comfort != nil {
		if values := 4 * len(c.Heights) * c.Grid.Nx * c.Grid.Ny; values > geoset.MaxValues {
			return fmt.Errorf("4 variables of comfort at %d heights on %d cells are %d values: a geo set has at most %d (fewer heights or cells)", len(c.Heights), c.Grid.Nx*c.Grid.Ny, values, geoset.MaxValues)
		}
		return nil
	}
	if len(m.Times) == 0 {
		return fmt.Errorf("there are no times of the wind")
	}
	if values := 2 * len(c.Heights) * len(m.Times) * c.Grid.Nx * c.Grid.Ny; values > geoset.MaxValues {
		return fmt.Errorf("%d times of %d heights on %d cells are %d values: a geo set has at most %d (fewer times, heights or cells)", len(m.Times), len(c.Heights), c.Grid.Nx*c.Grid.Ny, values, geoset.MaxValues)
	}
	for k := 1; k < len(m.Times); k++ {
		if math.Round(m.Times[k].T) <= math.Round(m.Times[k-1].T) {
			return fmt.Errorf("the times of a geo set are whole seconds apart at least")
		}
	}
	return nil
}

// WriteGeoSet writes the wind of a result as a geo set in dir/<name>/: a vector wind_<h>m for each height
func WriteGeoSet(dir string, g *geoset.Geo, r *Result) (*geoset.Manifest, error) {
	set := &geoset.Set{Name: g.Name}
	for _, t := range r.Times {
		text, err := g.TimeText(t)
		if err != nil {
			return nil, err
		}
		set.Times = append(set.Times, text)
	}
	for hk, h := range r.Heights {
		name := VariableName(h)
		set.Variables = append(set.Variables, geoset.Variable{Name: name, Units: "m/s", Kind: "vector", Components: []string{"u", "v"}})
		set.Columns = append(set.Columns, name+".u", name+".v")
		u, v := make([][]float32, len(r.Times)), make([][]float32, len(r.Times))
		for t := range r.Times {
			u[t], v[t] = r.U[t][hk], r.V[t][hk]
		}
		set.Values = append(set.Values, u, v)
	}
	return set.Write(filepath.Join(dir, g.Name), g)
}
