package cfd

import (
	"errors"
	"fmt"
	"math"
)

// Terrain is the elevation of the ground (docs/cfd_viento.md §15): nx × ny square cells of dx metres, row by row from
// the south, (X0, Y0) the centre of the south-west one, in the metres of the buildings; z in metres over a datum (the
// sea), the same as that of the bases of the buildings and the z of the surfaces. Outside its cells the ground keeps
// the elevation of the nearest edge.
//
// In a case the ground is a surface that snappyHexMesh cuts the background mesh with (the patch terrain). Towards the
// edges of the domain it goes smoothly to the datum of the case, the mean elevation of the edge of the grid, so that
// the inlet, the sides and the outlet are flat and the profile of the atmospheric boundary layer holds there. The wind
// is sampled at its heights above the ground of each cell of the grid.
type Terrain struct {
	X0 float64   `json:"x0"`
	Y0 float64   `json:"y0"`
	Dx float64   `json:"dx"`
	Nx int       `json:"nx"`
	Ny int       `json:"ny"`
	Z  []float64 `json:"z"`
}

// MaxTerrainCells is the most cells of a terrain
const MaxTerrainCells = 4_000_000

func (t *Terrain) check() error {
	if !finite(t.X0, t.Y0, t.Dx) || !(t.Dx > 0) || t.Nx < 2 || t.Ny < 2 || t.Nx*t.Ny > MaxTerrainCells {
		return fmt.Errorf("the terrain has from 2 × 2 to %d cells of a positive size", MaxTerrainCells)
	}
	if len(t.Z) != t.Nx*t.Ny {
		return fmt.Errorf("the terrain has %d elevations for %d cells", len(t.Z), t.Nx*t.Ny)
	}
	for _, z := range t.Z {
		if !finite(z) || math.Abs(z) > 10_000 {
			return errors.New("the elevations of the terrain are numbers from −10 000 to 10 000 m")
		}
	}
	return nil
}

// at is the elevation at a point of the buildings' metres: bilinear between the centres of the cells, that of the
// nearest edge outside
func (t *Terrain) at(x, y float64) float64 {
	fi := math.Min(math.Max((x-t.X0)/t.Dx, 0), float64(t.Nx-1))
	fj := math.Min(math.Max((y-t.Y0)/t.Dx, 0), float64(t.Ny-1))
	i0, j0 := min(int(fi), t.Nx-2), min(int(fj), t.Ny-2)
	ti, tj := fi-float64(i0), fj-float64(j0)
	z := func(i, j int) float64 { return t.Z[j*t.Nx+i] }
	return (1-tj)*((1-ti)*z(i0, j0)+ti*z(i0+1, j0)) + tj*((1-ti)*z(i0, j0+1)+ti*z(i0+1, j0+1))
}

// datum is the elevation of the flat edges of the cases: the mean of the terrain along the edge of the grid (the same
// for every direction, so that the buildings keep their heights in all of them)
func (c *Cases) datum() float64 {
	if c.Terrain == nil {
		return 0
	}
	g := c.Grid
	half := g.Dx / 2
	w, s := g.X0-half, g.Y0-half
	e, n := w+float64(g.Nx)*g.Dx, s+float64(g.Ny)*g.Dx
	sum, count := 0.0, 0
	const steps = 64
	for k := range steps {
		t := (float64(k) + 0.5) / steps
		for _, p := range [][2]float64{{w + t*(e-w), s}, {w + t*(e-w), n}, {w, s + t*(n-s)}, {e, s + t*(n-s)}} {
			sum += c.Terrain.at(p[0], p[1])
			count++
		}
	}
	return sum / float64(count)
}

// ground is the ground of a case in its frame, z from the datum: the terrain inside the core (the grid and the
// buildings), going smoothly to 0 across the band between the core and a strip at the edges of the domain
type ground struct {
	t        *Terrain
	f        frame
	datum    float64
	core     [2][2]float64 // lo, hi
	min, max [2]float64    // where the band ends: inside the domain by the flat strip
}

// to the buildings' metres from a point of the frame
func (f frame) from(x, y float64) (float64, float64) {
	return f.dx*x - f.dy*y + f.cx, f.dy*x + f.dx*y + f.cy
}

func smoothstep(t float64) float64 {
	t = math.Min(math.Max(t, 0), 1)
	return t * t * (3 - 2*t)
}

// weight is how much of the terrain stands at a point of the frame: 1 in the core, 0 in the flat strip
func (g *ground) weight(x, y float64) float64 {
	w := 1.0
	for k, v := range [2]float64{x, y} {
		switch {
		case v < g.core[0][k] && g.core[0][k] > g.min[k]:
			w = math.Min(w, smoothstep((v-g.min[k])/(g.core[0][k]-g.min[k])))
		case v < g.core[0][k]:
			w = 0
		case v > g.core[1][k] && g.core[1][k] < g.max[k]:
			w = math.Min(w, smoothstep((g.max[k]-v)/(g.max[k]-g.core[1][k])))
		case v > g.core[1][k]:
			w = 0
		}
	}
	return w
}

// at is the height of the ground at a point of the frame, from the datum
func (g *ground) at(x, y float64) float64 {
	if g == nil {
		return 0
	}
	w := g.weight(x, y)
	if w == 0 {
		return 0
	}
	ex, ey := g.f.from(x, y)
	return w * (g.t.at(ex, ey) - g.datum)
}

// surface is the ground as triangles over a box of the frame, cells about h apart
func (g *ground) surface(lo, hi [2]float64, h float64) *solid {
	s := &solid{min: vec{math.Inf(1), math.Inf(1), math.Inf(1)}, max: vec{math.Inf(-1), math.Inf(-1), math.Inf(-1)}}
	nx, ny := max(1, int(math.Ceil((hi[0]-lo[0])/h))), max(1, int(math.Ceil((hi[1]-lo[1])/h)))
	hx, hy := (hi[0]-lo[0])/float64(nx), (hi[1]-lo[1])/float64(ny)
	z := make([]float64, (nx+1)*(ny+1))
	for j := range ny + 1 {
		for i := range nx + 1 {
			z[j*(nx+1)+i] = g.at(lo[0]+float64(i)*hx, lo[1]+float64(j)*hy)
		}
	}
	p := func(i, j int) vec { return vec{lo[0] + float64(i)*hx, lo[1] + float64(j)*hy, z[j*(nx+1)+i]} }
	for j := range ny {
		for i := range nx {
			// counter-clockwise seen from above: the normal up, towards the air
			s.add(p(i, j), p(i+1, j), p(i+1, j+1))
			s.add(p(i, j), p(i+1, j+1), p(i, j+1))
		}
	}
	return s
}

// span is the lowest and the highest ground over a box of the frame
func (g *ground) span(lo, hi [2]float64) (float64, float64) {
	zlo, zhi := 0.0, 0.0
	const steps = 200
	for j := range steps + 1 {
		for i := range steps + 1 {
			z := g.at(lo[0]+float64(i)/steps*(hi[0]-lo[0]), lo[1]+float64(j)/steps*(hi[1]-lo[1]))
			zlo, zhi = math.Min(zlo, z), math.Max(zhi, z)
		}
	}
	return zlo, zhi
}
