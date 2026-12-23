package cfd

import (
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"runtime"
	"sync"

	"github.com/osi4iot/fem_go_lib/geoset"
)

// The comfort of the pedestrians (docs/cfd_viento.md, M7b): the cases of the directions, with the wind climate of the
// site (the hours of each direction and speed at 10 m over some years, from a reanalysis such as ERA5), give how often
// the wind at each cell passes a speed, and from it the classes of a criterion:
//
//   - lawson (the LDDC criteria of Lawson): the speed passed 5% of the time, the greater of the mean and the gust
//     equivalent mean GEM = (U + 3σ)/1.85, with σ = √(2k/3) from the k of the case; sitting ≤ 4 m/s, standing ≤ 6,
//     strolling ≤ 8, walking ≤ 10, uncomfortable above. Safety: 15 m/s passed more than 0.025% of the time is
//     unsafe for the frail and the cyclists, 20 m/s for everybody.
//   - nen8100 (NEN 8100): the share of the time the mean wind passes 5 m/s; A < 2.5%, B < 5%, C < 10%, D < 20%, E.
//     Danger: 15 m/s passed 0.05% of the time is a limited risk, 0.3% dangerous.
//
// The winds of the climate are over a ground of roughness z0c (open land, 0.03 m, by default): they are taken to that
// of the cases through the logarithmic profile and a blending height of 60 m, where the wind does not feel the ground.

// Comfort is the wind climate of the site, which makes a job of comfort instead of the winds of a forecast
type Comfort struct {
	// lawson (none) or nen8100
	Criteria string `json:"criteria,omitempty"`
	// the roughness length of the ground of the climate's winds, m (0: 0.03)
	Roughness float64 `json:"roughness,omitempty"`
	// the width of the classes of speed, m/s
	Bin float64 `json:"bin"`
	// Hours[sector][class]: the hours (or the share of the time) the wind at 10 m came from the sector (from the north
	// every 360/len degrees, centred on them) with a speed in [class·bin, (class+1)·bin)
	Hours [][]float64 `json:"hours"`
	// where the climate comes from, for the attribution
	Source string `json:"source,omitempty"`
}

const (
	CriteriaLawson  = "lawson"
	CriteriaNen8100 = "nen8100"
	MaxSectors      = 72
	MaxSpeedClasses = 200
	blendingHeight  = 60.0
	// the classes of a criterion and the steps of safety
	ComfortClasses = 5
	SafetyClasses  = 3
)

// Defaults gives the values not set
func (c *Comfort) Defaults() {
	if c.Criteria == "" {
		c.Criteria = CriteriaLawson
	}
	if c.Roughness == 0 {
		c.Roughness = 0.03
	}
}

// Check checks the climate (after Defaults)
func (c *Comfort) Check() error {
	if c.Criteria != CriteriaLawson && c.Criteria != CriteriaNen8100 {
		return fmt.Errorf("the criteria of comfort are %s or %s", CriteriaLawson, CriteriaNen8100)
	}
	if !(c.Roughness > 0 && c.Roughness <= 5) {
		return errors.New("the roughness length of the climate is from 0 to 5 m")
	}
	if !(c.Bin > 0 && c.Bin <= 10) {
		return errors.New("the classes of speed of the climate are from 0 to 10 m/s wide")
	}
	if len(c.Hours) < 1 || len(c.Hours) > MaxSectors {
		return fmt.Errorf("the climate has from 1 to %d sectors", MaxSectors)
	}
	total := 0.0
	for _, row := range c.Hours {
		if len(row) < 1 || len(row) > MaxSpeedClasses || len(row) != len(c.Hours[0]) {
			return fmt.Errorf("each sector of the climate has the same classes of speed, from 1 to %d", MaxSpeedClasses)
		}
		for _, h := range row {
			if !finite(h) || h < 0 {
				return errors.New("the hours of the climate are numbers, 0 or more")
			}
			total += h
		}
	}
	if !(total > 0) {
		return errors.New("the climate has no hours")
	}
	return nil
}

// Factor is the wind at 10 m over the ground of the cases (z0) for 1 m/s at 10 m over that of the climate (z0c)
func Factor(z0c, z0 float64) float64 {
	return math.Log(blendingHeight/z0c) / math.Log(RefHeight/z0c) * math.Log(RefHeight/z0) / math.Log(blendingHeight/z0)
}

// ComfortResult is the comfort at each height: Class (1 to 5), Safety (0 to 2), Speed5 (the speed passed 5% of the
// time, m/s) and Over5 (the % of the time above 5 m/s), [height][cell], NaN inside the buildings
type ComfortResult struct {
	Criteria string    `json:"criteria"`
	Factor   float64   `json:"factor"`
	Gusts    bool      `json:"gusts"`
	Heights  []float64 `json:"heights"`
	// the share of the cells with a value in each class [height][class-1], and in each step of safety
	Areas       [][]float64    `json:"areas"`
	SafetyAreas [][]float64    `json:"safetyAreas"`
	Probes      []ComfortProbe `json:"probes"`
	Source      string         `json:"source,omitempty"`
	Class       [][]float32    `json:"-"`
	Safety      [][]float32    `json:"-"`
	Speed5      [][]float32    `json:"-"`
	Over5       [][]float32    `json:"-"`
}

// ComfortProbe is the comfort at a probe, at each height; null inside a building or outside the grid
type ComfortProbe struct {
	Name   string     `json:"name"`
	Class  []*float64 `json:"class"`
	Safety []*float64 `json:"safety"`
	Speed5 []*float64 `json:"speed5"`
	Over5  []*float64 `json:"over5"`
}

// sectorClimate is a sector of the climate: its direction, the hours of each class of speed and the hours above each
// class (tail[b] = the hours of the classes b and up)
type sectorClimate struct {
	direction float64
	hours     []float64
	tail      []float64
}

// above is the hours of the sector with a speed above x (uniform within each class)
func (s *sectorClimate) above(x, bin float64) float64 {
	if x <= 0 {
		return s.tail[0]
	}
	f := x / bin
	b := int(f)
	if b >= len(s.hours) {
		return 0
	}
	return s.tail[b+1] + (1-(f-float64(b)))*s.hours[b]
}

func climateSectors(c *Comfort) ([]sectorClimate, float64) {
	out := make([]sectorClimate, len(c.Hours))
	total := 0.0
	for s, row := range c.Hours {
		tail := make([]float64, len(row)+1)
		for b := len(row) - 1; b >= 0; b-- {
			tail[b] = tail[b+1] + row[b]
		}
		out[s] = sectorClimate{direction: float64(s) * 360 / float64(len(c.Hours)), hours: row, tail: tail}
		total += tail[0]
	}
	return out, total
}

// the thresholds of the criteria
const (
	comfortProbability = 0.05
	lawsonSafety       = 0.00025
	nenLimitedRisk     = 0.0005
	nenDangerous       = 0.003
)

var lawsonSpeeds = []float64{4, 6, 8, 10}
var nenShares = []float64{0.025, 0.05, 0.10, 0.20}

// comfort calculates the comfort of the cells from the cases of the directions
func comfort(m *Model, directions []float64, cases []*caseData) (*ComfortResult, []string) {
	c := &m.Cases
	cl := m.Comfort
	sectors, total := climateSectors(cl)
	factor := Factor(cl.Roughness, c.Roughness)
	gusts := cl.Criteria == CriteriaLawson
	var warnings []string
	if gusts {
		for _, cd := range cases {
			if cd.k == nil {
				gusts = false
			}
		}
		if !gusts {
			warnings = append(warnings, "some cases were calculated before the turbulence was kept: the comfort uses the mean wind, without the gusts (calculate the cases again for them)")
		}
	}
	cells := c.Grid.Nx * c.Grid.Ny
	r := &ComfortResult{Criteria: cl.Criteria, Factor: math.Round(factor*1000) / 1000, Gusts: gusts, Heights: c.Heights, Source: cl.Source}
	type mix struct {
		a, b int
		w    float64
	}
	mixes := make([]mix, len(sectors))
	for s := range sectors {
		a, b, w := neighbours(directions, sectors[s].direction)
		mixes[s] = mix{a, b, w}
	}
	// P(x): the share of the time the wind at a cell passes x, given its effective speed for 1 m/s of the climate in each
	// sector
	share := func(e []float64, x float64) float64 {
		h := 0.0
		for s := range sectors {
			if e[s] > 0 {
				h += sectors[s].above(x/e[s], cl.Bin)
			}
		}
		return h / total
	}
	top := float64(len(cl.Hours[0])) * cl.Bin
	for range c.Heights {
		r.Class = append(r.Class, make([]float32, cells))
		r.Safety = append(r.Safety, make([]float32, cells))
		r.Speed5 = append(r.Speed5, make([]float32, cells))
		r.Over5 = append(r.Over5, make([]float32, cells))
	}
	nan := float32(math.NaN())
	var wg sync.WaitGroup
	rows := make(chan int)
	for range runtime.GOMAXPROCS(0) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			e := make([]float64, len(sectors))
			for row := range rows {
				h, from := row/c.Grid.Ny, (row%c.Grid.Ny)*c.Grid.Nx
				for k := from; k < from+c.Grid.Nx; k++ {
					ok, most := true, 0.0
					for s, mx := range mixes {
						ca, cb := cases[mx.a], cases[mx.b]
						u := (1-mx.w)*float64(ca.u[h][k]) + mx.w*float64(cb.u[h][k])
						v := (1-mx.w)*float64(ca.v[h][k]) + mx.w*float64(cb.v[h][k])
						speed := math.Hypot(u, v)
						if !finite(speed) {
							ok = false
							break
						}
						if gusts {
							tke := max(0, (1-mx.w)*float64(ca.k[h][k])+mx.w*float64(cb.k[h][k]))
							if finite(tke) {
								speed = max(speed, (speed+3*math.Sqrt(2*tke/3))/1.85)
							}
						}
						e[s] = speed * factor
						most = max(most, e[s])
					}
					if !ok {
						r.Class[h][k], r.Safety[h][k], r.Speed5[h][k], r.Over5[h][k] = nan, nan, nan, nan
						continue
					}
					// the speed passed 5% of the time: P falls with the speed
					lo, hi := 0.0, most*top
					for range 50 {
						mid := (lo + hi) / 2
						if share(e, mid) > comfortProbability {
							lo = mid
						} else {
							hi = mid
						}
					}
					speed5, over5 := (lo+hi)/2, share(e, 5)
					class, safety := ComfortClasses, 0
					if cl.Criteria == CriteriaLawson {
						for j, limit := range lawsonSpeeds {
							if speed5 <= limit {
								class = j + 1
								break
							}
						}
						if share(e, 20) > lawsonSafety {
							safety = 2
						} else if share(e, 15) > lawsonSafety {
							safety = 1
						}
					} else {
						for j, limit := range nenShares {
							if over5 < limit {
								class = j + 1
								break
							}
						}
						if p := share(e, 15); p >= nenDangerous {
							safety = 2
						} else if p >= nenLimitedRisk {
							safety = 1
						}
					}
					r.Class[h][k], r.Safety[h][k] = float32(class), float32(safety)
					r.Speed5[h][k], r.Over5[h][k] = float32(math.Round(speed5*100)/100), float32(math.Round(over5*10000)/100)
				}
			}
		}()
	}
	for row := range len(c.Heights) * c.Grid.Ny {
		rows <- row
	}
	close(rows)
	wg.Wait()
	for h := range c.Heights {
		areas, safe := make([]float64, ComfortClasses), make([]float64, SafetyClasses)
		n := 0
		for k := range cells {
			if math.IsNaN(float64(r.Class[h][k])) {
				continue
			}
			n++
			areas[int(r.Class[h][k])-1]++
			safe[int(r.Safety[h][k])]++
		}
		for j := range areas {
			if n > 0 {
				areas[j] = math.Round(areas[j]/float64(n)*1000) / 1000
			}
		}
		for j := range safe {
			if n > 0 {
				safe[j] = math.Round(safe[j]/float64(n)*1000) / 1000
			}
		}
		r.Areas, r.SafetyAreas = append(r.Areas, areas), append(r.SafetyAreas, safe)
	}
	g := c.Grid
	r.Probes = []ComfortProbe{}
	for _, p := range m.Probes {
		i := int(math.Round((p.X - g.X0) / g.Dx))
		j := int(math.Round((p.Y - g.Y0) / g.Dx))
		inside := i >= 0 && j >= 0 && i < g.Nx && j < g.Ny
		cp := ComfortProbe{Name: p.Name}
		for h := range c.Heights {
			var class, safety, speed5, over5 *float64
			if inside {
				k := j*g.Nx + i
				class, safety = value(float64(r.Class[h][k])), value(float64(r.Safety[h][k]))
				speed5, over5 = value(float64(r.Speed5[h][k])), value(float64(r.Over5[h][k]))
			}
			cp.Class, cp.Safety = append(cp.Class, class), append(cp.Safety, safety)
			cp.Speed5, cp.Over5 = append(cp.Speed5, speed5), append(cp.Over5, over5)
		}
		r.Probes = append(r.Probes, cp)
	}
	return r, warnings
}

// WriteComfortSet writes the comfort as a geo set in dir/<name>/, of one time (the start of g): comfort_<h>m (the
// class), safety_<h>m, speed5_<h>m and over5_<h>m for each height
func WriteComfortSet(dir string, g *geoset.Geo, r *ComfortResult) (*geoset.Manifest, error) {
	text, err := g.TimeText(0)
	if err != nil {
		return nil, err
	}
	set := &geoset.Set{Name: g.Name, Times: []string{text}}
	for hk, h := range r.Heights {
		for _, v := range []struct {
			prefix, units string
			values        [][]float32
		}{{"comfort", "", r.Class}, {"safety", "", r.Safety}, {"speed5", "m/s", r.Speed5}, {"over5", "%", r.Over5}} {
			name := heightName(v.prefix, h)
			set.Variables = append(set.Variables, geoset.Variable{Name: name, Units: v.units, Kind: "scalar"})
			set.Columns = append(set.Columns, name)
			set.Values = append(set.Values, [][]float32{v.values[hk]})
		}
	}
	return set.Write(filepath.Join(dir, g.Name), g)
}
