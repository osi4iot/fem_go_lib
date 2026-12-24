package cfd

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// The pressures on the walls and roofs of some buildings (Cases.Pressures; docs/cfd_viento.md §13): each wall (a side
// of the footprint) and each roof is covered by points about Spacing apart, each with the area it stands for and the
// outward normal. OpenFOAM samples the pressure a little outside each point (0.75 of a cell on the buildings), and at a
// point far upstream at 10 m, the reference: the case keeps Cp = (p − p_ref) / (½ U10²), with U10 = 1 m/s, of each
// point (NaN where there was none). A case file keeps the points too (as float32 from the grid's corner), so that
// a reader of the cache (ReadPressureSet) needs nothing else.

// PressurePoint is a point of a wall or a roof: on its surface, in the metres of the buildings; the outward normal, the
// area it stands for, the building (its index in the names) and the facet (the side k of the footprint, from its point
// k, or the roof: the number of sides)
type PressurePoint struct {
	X, Y, Z  float64
	Normal   [3]float64
	Area     float64
	Building int
	Facet    int
}

// pressureHead is what a case file says of its pressures
type pressureHead struct {
	Points     int      `json:"points"`
	Buildings  []string `json:"buildings"`
	CRS        string   `json:"crs,omitempty"`
	X0         float64  `json:"x0"`
	Y0         float64  `json:"y0"`
	Spacing    float64  `json:"spacing"`
	Directions int      `json:"directions"`
	Missing    int      `json:"missing"`
}

// the floats of a point in a case file: x, y, z from the grid's corner, the normal, the area, the building and the facet
const pointFloats = 9

// pressureSpacing is the distance between the points of the pressures
func pressureSpacing(c *Cases, buildings []Building) float64 {
	s := c.Pressures.Spacing
	if s == 0 {
		s = 2 * c.CellSize
	}
	area := 0.0
	for _, b := range buildings {
		p := footprint(b.Footprint)
		for k := range p {
			q := p[(k+1)%len(p)]
			area += math.Hypot(q[0]-p[k][0], q[1]-p[k][1]) * b.Height
		}
		area += polygonArea(p)
	}
	return math.Max(s, math.Sqrt(area/MaxPressurePoints))
}

// pressureBuildings is the buildings of the pressures, in the order of their names
func pressureBuildings(c *Cases) []Building {
	var out []Building
	for _, name := range c.Pressures.Buildings {
		for _, b := range c.Buildings {
			if b.Name == name {
				out = append(out, b)
				break
			}
		}
	}
	return out
}

func insidePolygon(p [][2]float64, x, y float64) bool {
	in := false
	for i, j := 0, len(p)-1; i < len(p); j, i = i, i+1 {
		if (p[i][1] > y) != (p[j][1] > y) && x < (p[j][0]-p[i][0])*(y-p[i][1])/(p[j][1]-p[i][1])+p[i][0] {
			in = !in
		}
	}
	return in
}

// pressurePoints is the points of the walls and roofs of the buildings of the pressures, and their spacing
func pressurePoints(c *Cases) ([]PressurePoint, float64) {
	if c.Pressures == nil {
		return nil, 0
	}
	buildings := pressureBuildings(c)
	s := pressureSpacing(c, buildings)
	var out []PressurePoint
	for bk, b := range buildings {
		p := footprint(b.Footprint)
		// the walls: counter-clockwise, the outside on the right
		for k := range p {
			q := p[(k+1)%len(p)]
			dx, dy := q[0]-p[k][0], q[1]-p[k][1]
			length := math.Hypot(dx, dy)
			if length < 1e-6 {
				continue
			}
			nu, nv := max(1, int(math.Round(length/s))), max(1, int(math.Round(b.Height/s)))
			area := length * b.Height / float64(nu*nv)
			for i := range nu {
				t := (float64(i) + 0.5) / float64(nu)
				for j := range nv {
					out = append(out, PressurePoint{X: p[k][0] + t*dx, Y: p[k][1] + t*dy, Z: (float64(j) + 0.5) / float64(nv) * b.Height,
						Normal: [3]float64{dy / length, -dx / length, 0}, Area: area, Building: bk, Facet: k})
				}
			}
		}
		// the roof: a grid inside the footprint, its areas scaled to that of the roof
		lo, hi := [2]float64{math.Inf(1), math.Inf(1)}, [2]float64{math.Inf(-1), math.Inf(-1)}
		for _, x := range p {
			lo = [2]float64{math.Min(lo[0], x[0]), math.Min(lo[1], x[1])}
			hi = [2]float64{math.Max(hi[0], x[0]), math.Max(hi[1], x[1])}
		}
		first := len(out)
		for x := lo[0] + s/2; x < hi[0]; x += s {
			for y := lo[1] + s/2; y < hi[1]; y += s {
				if insidePolygon(p, x, y) {
					out = append(out, PressurePoint{X: x, Y: y, Z: b.Height, Normal: [3]float64{0, 0, 1}, Building: bk, Facet: len(p)})
				}
			}
		}
		if len(out) == first {
			cx, cy := 0.0, 0.0
			for _, x := range p {
				cx, cy = cx+x[0]/float64(len(p)), cy+x[1]/float64(len(p))
			}
			out = append(out, PressurePoint{X: cx, Y: cy, Z: b.Height, Normal: [3]float64{0, 0, 1}, Building: bk, Facet: len(p)})
		}
		roof := polygonArea(p) / float64(len(out)-first)
		for k := first; k < len(out); k++ {
			out[k].Area = roof
		}
	}
	return out, s
}

// pressureOffset is how far outside the surface the pressure of a point is sampled
func pressureOffset(c *Cases) float64 { return 0.75 * c.CellSize }

// facetSamplePoints is where OpenFOAM samples the pressures in a case: outside each point, and the reference last
func facetSamplePoints(c *Cases, f frame, d domain, points []PressurePoint) []vec {
	off := pressureOffset(c)
	// over a terrain the points are from the bases of their buildings
	var bases []float64
	if c.Terrain != nil {
		datum := c.datum()
		for _, b := range pressureBuildings(c) {
			bases = append(bases, b.Base-datum)
		}
	}
	out := make([]vec, 0, len(points)+1)
	for _, p := range points {
		x, y := f.to(p.X+off*p.Normal[0], p.Y+off*p.Normal[1])
		z := p.Z + off*p.Normal[2]
		if bases != nil {
			z += bases[p.Building]
		}
		out = append(out, vec{x, y, z})
	}
	// far upstream, in the middle, at 10 m
	return append(out, vec{d.min[0] + 2*d.h0, (d.min[1] + d.max[1]) / 2, RefHeight})
}

// readPressures reads the pressures sampled in a case (postProcessing/facetSample: facets_p.xy, x y z p) as Cp; NaN
// where there was none
func readPressures(dir string, want []vec) ([]float32, int, error) {
	base := filepath.Join(dir, "postProcessing", "facetSample")
	entries, err := os.ReadDir(base)
	if err != nil {
		return nil, 0, errors.New("simpleFoam wrote no pressures")
	}
	var times []float64
	for _, e := range entries {
		if t, err := strconv.ParseFloat(e.Name(), 64); err == nil {
			times = append(times, t)
		}
	}
	if len(times) == 0 {
		return nil, 0, errors.New("simpleFoam wrote no pressures")
	}
	sort.Float64s(times)
	file, err := os.Open(filepath.Join(base, strconv.FormatFloat(times[len(times)-1], 'f', -1, 64), "facets_p.xy"))
	if err != nil {
		return nil, 0, errors.New("simpleFoam wrote no samples of p")
	}
	defer file.Close()
	type sample struct {
		at vec
		p  float64
	}
	var found []sample
	s := bufio.NewScanner(file)
	s.Buffer(make([]byte, 1<<16), 1<<20)
	for s.Scan() {
		fields := strings.Fields(s.Text())
		if len(fields) < 4 || strings.HasPrefix(fields[0], "#") {
			continue
		}
		var x [4]float64
		ok := true
		for j := range 4 {
			if x[j], err = strconv.ParseFloat(fields[j], 64); err != nil {
				ok = false
				break
			}
		}
		if ok {
			found = append(found, sample{vec{x[0], x[1], x[2]}, x[3]})
		}
	}
	if err := s.Err(); err != nil {
		return nil, 0, err
	}
	same := func(a, b vec) bool {
		for k := range 3 {
			if math.Abs(a[k]-b[k]) > 0.01+1e-5*math.Abs(a[k]) {
				return false
			}
		}
		return true
	}
	p := make([]float64, len(want))
	next, missing := 0, 0
	for k, w := range want {
		if next < len(found) && same(w, found[next].at) {
			p[k] = found[next].p
			next++
			continue
		}
		p[k] = math.NaN()
	}
	if next < len(found) {
		return nil, 0, fmt.Errorf("%d samples of p are not points of the walls", len(found)-next)
	}
	ref := p[len(p)-1]
	if math.IsNaN(ref) {
		return nil, 0, errors.New("the reference of the pressures, upstream, was not sampled")
	}
	cp := make([]float32, len(want)-1)
	for k := range cp {
		cp[k] = float32(2 * (p[k] - ref))
		if math.IsNaN(p[k]) {
			missing++
		}
	}
	return cp, missing, nil
}

// pointBlock is the points of the pressures as a case file keeps them
func pointBlock(points []PressurePoint, x0, y0 float64) []float32 {
	out := make([]float32, 0, pointFloats*len(points))
	for _, p := range points {
		out = append(out, float32(p.X-x0), float32(p.Y-y0), float32(p.Z), float32(p.Normal[0]), float32(p.Normal[1]),
			float32(p.Normal[2]), float32(p.Area), float32(p.Building), float32(p.Facet))
	}
	return out
}

// PressureSet is the pressures of the cases of a key, read from their files: the points (in the metres of CRS) and the
// Cp of each direction at them (NaN where there is none)
type PressureSet struct {
	Hash       string
	CRS        string
	Buildings  []string
	Spacing    float64
	Points     []PressurePoint
	Directions []float64
	Cp         [][]float32
}

// ReadPressureSet reads the case files of a key (case_*.bin): all its directions must be there, with their pressures
func ReadPressureSet(files [][]byte) (*PressureSet, error) {
	type one struct {
		head caseData
		cp   []float32
	}
	var cases []one
	var ps *pressureHead
	var block []float32
	for _, data := range files {
		if len(data) < 12 || !bytes.Equal(data[:8], caseMagic) {
			return nil, errors.New("a case was calculated before the pressures were kept: calculate the cases again")
		}
		n := int(binary.LittleEndian.Uint32(data[8:12]))
		if 12+n > len(data) {
			return nil, errors.New("a case file is cut short")
		}
		var c caseData
		if err := json.Unmarshal(data[12:12+n], &c); err != nil {
			return nil, err
		}
		if c.Pressure == nil {
			return nil, errors.New("the cases have no pressures: name the buildings whose pressures you want")
		}
		rest := bytes.NewReader(data[12+n:])
		// past u, v and k of each height
		if _, err := rest.Seek(int64(12*c.H*c.Nx*c.Ny), 1); err != nil {
			return nil, err
		}
		cp := make([]float32, c.Pressure.Points)
		if err := binary.Read(rest, binary.LittleEndian, cp); err != nil {
			return nil, errors.New("a case file is cut short")
		}
		if ps == nil {
			ps = c.Pressure
			block = make([]float32, pointFloats*ps.Points)
			if err := binary.Read(rest, binary.LittleEndian, block); err != nil {
				return nil, errors.New("a case file is cut short")
			}
		} else if c.Hash != cases[0].head.Hash || c.Pressure.Points != ps.Points {
			return nil, errors.New("the case files are of different cases")
		}
		cases = append(cases, one{c, cp})
	}
	if ps == nil {
		return nil, errors.New("there are no cases")
	}
	if len(cases) != ps.Directions {
		return nil, fmt.Errorf("%d of the %d directions are calculated", len(cases), ps.Directions)
	}
	sort.Slice(cases, func(a, b int) bool { return cases[a].head.Info.Direction < cases[b].head.Info.Direction })
	s := &PressureSet{Hash: cases[0].head.Hash, CRS: ps.CRS, Buildings: ps.Buildings, Spacing: ps.Spacing}
	for k, c := range cases {
		if math.Abs(c.head.Info.Direction-float64(k)*360/float64(ps.Directions)) > 1e-6 {
			return nil, fmt.Errorf("the direction %g° is missing", float64(k)*360/float64(ps.Directions))
		}
		s.Directions = append(s.Directions, c.head.Info.Direction)
		s.Cp = append(s.Cp, c.cp)
	}
	for k := range ps.Points {
		b := block[pointFloats*k:]
		s.Points = append(s.Points, PressurePoint{X: float64(b[0]) + ps.X0, Y: float64(b[1]) + ps.Y0, Z: float64(b[2]),
			Normal: [3]float64{float64(b[3]), float64(b[4]), float64(b[5])}, Area: float64(b[6]), Building: int(b[7]), Facet: int(b[8])})
	}
	return s, nil
}

// At is the Cp of a wind from a direction at each point: the mix of the two directions next to it (NaN where either
// has none)
func (s *PressureSet) At(direction float64) []float64 {
	a, b, w := neighbours(s.Directions, direction)
	out := make([]float64, len(s.Points))
	for k := range out {
		out[k] = (1-w)*float64(s.Cp[a][k]) + w*float64(s.Cp[b][k])
	}
	return out
}
