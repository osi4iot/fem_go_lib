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

// The pressures on the walls and roofs of some buildings (Cases.Pressures; docs/cfd_viento.md §13), flat or not
// (roof.go), or on the surfaces of the scenes with their names (§16): each wall (a side of the footprint), each roof
// and each triangle of a surface is covered by points about Spacing apart, each with the area it stands for and the
// outward normal. OpenFOAM samples the pressure a little outside each point (0.75 of a cell on the buildings), and at a
// point far upstream at 10 m, the reference: the case keeps Cp = (p − p_ref) / (½ U10²), with U10 = 1 m/s, of each
// point (NaN where there was none). A case file keeps the points too (as float32 from the grid's corner), so that
// a reader of the cache (ReadPressureSet) needs nothing else.

// PressurePoint is a point of a wall or a roof: on its surface, in the metres of the buildings; the outward normal, the
// area it stands for, the building (its index in the names) and the facet (the side k of the footprint, from its point
// k, or the roof: the number of sides; the triangle of a surface). Z is from the base of the building or surface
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
	// the method of the case, whether it keeps the rms and the peaks, and the time of its average with 1 m/s at 10 m, s
	Method      string  `json:"method,omitempty"`
	Peaks       bool    `json:"peaks,omitempty"`
	AverageTime float64 `json:"averageTime,omitempty"`
	// the times of the evolution that it keeps, and how far apart with 1 m/s at 10 m, s
	Frames    int     `json:"frames,omitempty"`
	FrameTime float64 `json:"frameTime,omitempty"`
}

// the floats of a point in a case file: x, y, z from the grid's corner, the normal, the area, the building and the facet
const pointFloats = 9

// pressureTarget is a building of the pressures, or the surfaces of the scenes with that name, and the elevation of
// its base (that of the building; the lowest point of the surfaces), from which its points are
type pressureTarget struct {
	name     string
	b        *Building
	surfaces []Surface
	base     float64
}

// pressureTargets is the buildings and surfaces of the pressures, in the order of their names
func pressureTargets(c *Cases) []pressureTarget {
	var out []pressureTarget
	for _, name := range c.Pressures.Buildings {
		t := pressureTarget{name: name}
		for k := range c.Buildings {
			if c.Buildings[k].Name == name {
				t.b, t.base = &c.Buildings[k], c.Buildings[k].Base
				break
			}
		}
		if t.b == nil {
			t.base = math.Inf(1)
			for _, m := range c.Surfaces {
				if m.Name == name {
					t.surfaces = append(t.surfaces, m)
					for _, q := range m.Points {
						t.base = math.Min(t.base, q[2])
					}
				}
			}
			if len(t.surfaces) == 0 {
				continue
			}
		}
		out = append(out, t)
	}
	return out
}

func triangleArea(a, b, c [3]float64) float64 {
	n := vec(b).sub(vec(a)).cross(vec(c).sub(vec(a)))
	return math.Sqrt(n[0]*n[0]+n[1]*n[1]+n[2]*n[2]) / 2
}

// pressureSpacing is the distance between the points of the pressures
func pressureSpacing(c *Cases, targets []pressureTarget) float64 {
	s := c.Pressures.Spacing
	if s == 0 {
		s = 2 * c.CellSize
	}
	area := 0.0
	for _, t := range targets {
		if t.b != nil {
			p := footprint(t.b.Footprint)
			for k := range p {
				q := p[(k+1)%len(p)]
				area += math.Hypot(q[0]-p[k][0], q[1]-p[k][1]) * t.b.Height
			}
			roof := 1.0
			if t.b.sloped() {
				roof = 1.5
			}
			area += roof * polygonArea(p)
		}
		for _, m := range t.surfaces {
			for _, tr := range m.Triangles {
				area += triangleArea(m.Points[tr[0]], m.Points[tr[1]], m.Points[tr[2]])
			}
		}
	}
	return math.Max(s, math.Sqrt(area/MaxPressurePoints))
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

// pressurePoints is the points of the walls and roofs of the buildings of the pressures, and of the triangles of their
// surfaces, and their spacing
func pressurePoints(c *Cases) ([]PressurePoint, float64) {
	if c.Pressures == nil {
		return nil, 0
	}
	targets := pressureTargets(c)
	s := pressureSpacing(c, targets)
	var out []PressurePoint
	for bk, t := range targets {
		if t.b != nil {
			out = buildingPoints(out, t.b, bk, s)
		} else {
			out = surfacePoints(out, t, bk, s)
		}
	}
	return out, s
}

// buildingPoints adds the points of the walls and the roof of a building
func buildingPoints(out []PressurePoint, b *Building, bk int, s float64) []PressurePoint {
	p := footprint(b.Footprint)
	eaves := b.eaves()
	var rs *roofShape
	if b.sloped() {
		rs = newRoofShape(b.Roof, p)
	}
	roofAt := func(x, y float64) float64 {
		if rs == nil {
			return 0
		}
		return rs.at(x, y)
	}
	// the walls: counter-clockwise, the outside on the right; each column up to the roof over it
	for k := range p {
		q := p[(k+1)%len(p)]
		dx, dy := q[0]-p[k][0], q[1]-p[k][1]
		length := math.Hypot(dx, dy)
		if length < 1e-6 {
			continue
		}
		nu := max(1, int(math.Round(length/s)))
		for i := range nu {
			t := (float64(i) + 0.5) / float64(nu)
			x, y := p[k][0]+t*dx, p[k][1]+t*dy
			top := eaves + roofAt(x, y)
			nv := max(1, int(math.Round(top/s)))
			area := length / float64(nu) * top / float64(nv)
			for j := range nv {
				out = append(out, PressurePoint{X: x, Y: y, Z: (float64(j) + 0.5) / float64(nv) * top,
					Normal: [3]float64{dy / length, -dx / length, 0}, Area: area, Building: bk, Facet: k})
			}
		}
	}
	// the roof: a grid inside the footprint, its areas scaled to that of the roof (over its slope)
	lo, hi := [2]float64{math.Inf(1), math.Inf(1)}, [2]float64{math.Inf(-1), math.Inf(-1)}
	for _, x := range p {
		lo = [2]float64{math.Min(lo[0], x[0]), math.Min(lo[1], x[1])}
		hi = [2]float64{math.Max(hi[0], x[0]), math.Max(hi[1], x[1])}
	}
	first := len(out)
	up := [3]float64{0, 0, 1}
	point := func(x, y float64) PressurePoint {
		n := up
		if rs != nil {
			n = rs.normal(x, y, s/4)
		}
		return PressurePoint{X: x, Y: y, Z: eaves + roofAt(x, y), Normal: n, Building: bk, Facet: len(p)}
	}
	for x := lo[0] + s/2; x < hi[0]; x += s {
		for y := lo[1] + s/2; y < hi[1]; y += s {
			if insidePolygon(p, x, y) {
				out = append(out, point(x, y))
			}
		}
	}
	if len(out) == first {
		cx, cy := 0.0, 0.0
		for _, x := range p {
			cx, cy = cx+x[0]/float64(len(p)), cy+x[1]/float64(len(p))
		}
		out = append(out, point(cx, cy))
	}
	plan := polygonArea(p) / float64(len(out)-first)
	for k := first; k < len(out); k++ {
		out[k].Area = plan / out[k].Normal[2]
	}
	return out
}

// surfacePoints adds the points of the surfaces of a name: each triangle cut in pieces about s long, a point at the
// centre of each with the normal of the triangle, outwards (the surfaces are turned if they enclose a negative volume)
func surfacePoints(out []PressurePoint, t pressureTarget, bk int, s float64) []PressurePoint {
	volume := 0.0
	for _, m := range t.surfaces {
		for _, tr := range m.Triangles {
			a, b, c := m.Points[tr[0]], m.Points[tr[1]], m.Points[tr[2]]
			volume += a[0]*(b[1]*c[2]-b[2]*c[1]) - a[1]*(b[0]*c[2]-b[2]*c[0]) + a[2]*(b[0]*c[1]-b[1]*c[0])
		}
	}
	sign := 1.0
	if volume < 0 {
		sign = -1
	}
	facet := 0
	for _, m := range t.surfaces {
		for _, tr := range m.Triangles {
			a, b, c := vec(m.Points[tr[0]]), vec(m.Points[tr[1]]), vec(m.Points[tr[2]])
			nrm := b.sub(a).cross(c.sub(a))
			l := math.Sqrt(nrm[0]*nrm[0] + nrm[1]*nrm[1] + nrm[2]*nrm[2])
			if l < 1e-12 {
				facet++
				continue
			}
			normal := [3]float64{sign * nrm[0] / l, sign * nrm[1] / l, sign * nrm[2] / l}
			longest := math.Max(math.Sqrt(sqv(b.sub(a))), math.Max(math.Sqrt(sqv(c.sub(b))), math.Sqrt(sqv(a.sub(c)))))
			n := min(64, max(1, int(math.Ceil(longest/s))))
			area := l / 2 / float64(n*n)
			// the centres of the n² pieces: up and down triangles of the subdivision
			for i := range n {
				for j := 0; i+j < n; j++ {
					for _, up := range []bool{true, false} {
						var fi, fj float64
						if up {
							fi, fj = (float64(i)+1.0/3)/float64(n), (float64(j)+1.0/3)/float64(n)
						} else if i+j < n-1 {
							fi, fj = (float64(i)+2.0/3)/float64(n), (float64(j)+2.0/3)/float64(n)
						} else {
							continue
						}
						x := vec{a[0] + fi*(b[0]-a[0]) + fj*(c[0]-a[0]), a[1] + fi*(b[1]-a[1]) + fj*(c[1]-a[1]), a[2] + fi*(b[2]-a[2]) + fj*(c[2]-a[2])}
						out = append(out, PressurePoint{X: x[0], Y: x[1], Z: x[2] - t.base, Normal: normal, Area: area, Building: bk, Facet: facet})
					}
				}
			}
			facet++
		}
	}
	return out
}

func sqv(a vec) float64 { return a[0]*a[0] + a[1]*a[1] + a[2]*a[2] }

// pressureOffset is how far outside the surface the pressure of a point is sampled
func pressureOffset(c *Cases) float64 { return 0.75 * c.CellSize }

// facetSamplePoints is where OpenFOAM samples the pressures in a case: outside each point, and the reference last
func facetSamplePoints(c *Cases, f frame, d domain, points []PressurePoint) []vec {
	off := pressureOffset(c)
	// the points are from the bases of their buildings or surfaces (0 for a building on a flat ground)
	var bases []float64
	datum := c.datum()
	for _, t := range pressureTargets(c) {
		bases = append(bases, t.base-datum)
	}
	out := make([]vec, 0, len(points)+1)
	for _, p := range points {
		x, y := f.to(p.X+off*p.Normal[0], p.Y+off*p.Normal[1])
		z := p.Z + off*p.Normal[2] + bases[p.Building]
		out = append(out, vec{x, y, z})
	}
	if c.les() {
		return append(out, lesReference(d, buildingsIn(c, f))...)
	}
	// far upstream, in the middle, at 10 m
	return append(out, vec{d.min[0] + 2*d.h0, (d.min[1] + d.max[1]) / 2, RefHeight})
}

// readPressures reads the pressures of the last iteration sampled in a case, as Cp; NaN where there was none
func readPressures(dir string, want []vec) ([]float32, int, error) {
	times, err := sampleTimes(filepath.Join(dir, "postProcessing", "facetSample"))
	if err != nil {
		return nil, 0, errors.New("simpleFoam wrote no pressures")
	}
	return readPressuresAt(dir, "facetSample", times[len(times)-1], want)
}

// sampleTimes is the times (iterations) at which a function of a case sampled, in order: one at least
func sampleTimes(base string) ([]float64, error) {
	entries, err := os.ReadDir(base)
	if err != nil {
		return nil, err
	}
	var times []float64
	for _, e := range entries {
		if t, err := strconv.ParseFloat(e.Name(), 64); err == nil {
			times = append(times, t)
		}
	}
	if len(times) == 0 {
		return nil, errors.New("no samples")
	}
	sort.Float64s(times)
	return times, nil
}

// readPressuresAt reads the pressures a function of a case sampled at a time (postProcessing/<function>/<time>:
// facets_p.xy, or facets_pMean.xy of facetMean: x y z p) as Cp; NaN where there was none
func readPressuresAt(dir, function string, time float64, want []vec) ([]float32, int, error) {
	name := "facets_p.xy"
	if function == "facetMean" {
		name = "facets_pMean.xy"
	}
	file, err := os.Open(filepath.Join(dir, "postProcessing", function, strconv.FormatFloat(time, 'f', -1, 64), name))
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
	Directions []float64 // those calculated, of the Of of the cases
	Of         int
	Cp         [][]float32
	// of the transient cases (Method): the rms of the Cp, its largest and its least (nil in the steady ones), and the time
	// of their average with 1 m/s at 10 m, s
	Method         string
	Rms, High, Low [][]float32
	AverageTime    float64
	// the evolution of each direction (evolution.go)
	series []pressureSeries
}

// ReadPressureSet reads the case files of a key (case_*.bin), those of its directions that are calculated
func ReadPressureSet(files [][]byte) (*PressureSet, error) {
	type one struct {
		head caseData
		cp   []float32
		// rms, largest and least
		peaks  [3][]float32
		series pressureSeries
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
		o := one{head: c, cp: cp}
		if c.Pressure.Peaks {
			// past the points
			rest.Reset(data[12+n+12*c.H*c.Nx*c.Ny+4*len(cp)*(1+pointFloats):])
			for k := range o.peaks {
				o.peaks[k] = make([]float32, len(cp))
				if err := binary.Read(rest, binary.LittleEndian, o.peaks[k]); err != nil {
					return nil, errors.New("a case file is cut short")
				}
			}
			if n := c.Pressure.Frames; n > 0 {
				if rest.Len() < 4*n*len(cp) {
					return nil, errors.New("a case file is cut short")
				}
				o.series = pressureSeries{data[len(data)-rest.Len():][:4*n*len(cp)], n, c.Pressure.FrameTime}
			}
		}
		cases = append(cases, o)
	}
	if ps == nil {
		return nil, errors.New("there are no cases")
	}
	sort.Slice(cases, func(a, b int) bool { return cases[a].head.Info.Direction < cases[b].head.Info.Direction })
	s := &PressureSet{Hash: cases[0].head.Hash, CRS: ps.CRS, Buildings: ps.Buildings, Spacing: ps.Spacing, Of: ps.Directions, Method: ps.Method, AverageTime: ps.AverageTime}
	for _, c := range cases {
		s.Directions = append(s.Directions, c.head.Info.Direction)
		s.Cp = append(s.Cp, c.cp)
		s.series = append(s.series, c.series)
		if ps.Peaks {
			s.Rms, s.High, s.Low = append(s.Rms, c.peaks[0]), append(s.High, c.peaks[1]), append(s.Low, c.peaks[2])
		}
	}
	for k := range ps.Points {
		b := block[pointFloats*k:]
		s.Points = append(s.Points, PressurePoint{X: float64(b[0]) + ps.X0, Y: float64(b[1]) + ps.Y0, Z: float64(b[2]),
			Normal: [3]float64{float64(b[3]), float64(b[4]), float64(b[5])}, Area: float64(b[6]), Building: int(b[7]), Facet: int(b[8])})
	}
	return s, nil
}

// Has says whether the directions of a wind from a direction are calculated
func (s *PressureSet) Has(direction float64) error {
	_, _, _, err := mixOf(s.Directions, s.Of, direction)
	return err
}

// At is the mean Cp of a wind from a direction at each point: the mix of the two directions next to it (NaN where
// either has none)
func (s *PressureSet) At(direction float64) ([]float64, error) { return s.mix(s.Cp, direction) }

// mix is that of one of the values of the points: Cp, Rms, High or Low
func (s *PressureSet) mix(of [][]float32, direction float64) ([]float64, error) {
	a, b, w, err := mixOf(s.Directions, s.Of, direction)
	if err != nil {
		return nil, err
	}
	out := make([]float64, len(s.Points))
	for k := range out {
		if out[k] = float64(of[a][k]); w > 0 {
			out[k] = (1-w)*out[k] + w*float64(of[b][k])
		}
	}
	return out, nil
}
