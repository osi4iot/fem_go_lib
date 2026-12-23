package wind

import (
	"context"

	"fmt"
	"io"
	"math"
	"runtime"
	"sync"
	"time"
)

// Result is the wind adjusted at each time: at each height asked, its components towards the east (U) and the north
// (V), in m/s, a value a cell row by row from the south.
type Result struct {
	Times   []float64     `json:"times"`
	Heights []float64     `json:"heights"`
	U       [][][]float32 `json:"-"` // [time][height][cell]
	V       [][][]float32 `json:"-"`
	// the wind of each probe at each time and height: speed (m/s) and direction it comes from (degrees)
	Probes []ProbeResult `json:"probes,omitempty"`
	// the greatest speed at each height over all the times, and the greatest speed-up (speed over that of the wind
	// before the adjustment, at the same cell and height)
	MaxSpeed   []float64 `json:"maxSpeed"`
	MaxSpeedup []float64 `json:"maxSpeedup"`
	// the mesh and the iterations of each time
	Nodes      int      `json:"nodes"`
	Iterations []int    `json:"iterations"`
	Warnings   []string `json:"warnings,omitempty"`
}

// ProbeResult is the wind at a probe: Speed[time][height] and Direction[time][height]
type ProbeResult struct {
	Name      string      `json:"name"`
	Speed     [][]float64 `json:"speed"`
	Direction [][]float64 `json:"direction"`
}

// Options of a calculation
type Options struct {
	Log     io.Writer
	Threads int
}

// mesh is the mesh that follows the terrain: node n = (j*nx + i)*(nz+1) + k, a column after another
type mesh struct {
	nx, ny, nz int
	dx         float64
	ground     []float64 // the elevation of each column (no NaN)
	z          []float64 // the height of each node
	a          [3]float64
	threads    int
}

func (s *mesh) node(i, j, k int) int { return (j*s.nx+i)*(s.nz+1) + k }
func (s *mesh) nodes() int           { return s.nx * s.ny * (s.nz + 1) }

// fractions of the depth of each layer's top, growing geometrically from the first one
func layerFractions(layers int, first, depth float64) []float64 {
	d := first / depth
	r := 1.0
	if d*float64(layers) < 1 {
		lo, hi := 1.0, 10.0
		for range 200 {
			mid := (lo + hi) / 2
			if d*(math.Pow(mid, float64(layers))-1)/(mid-1) > 1 {
				hi = mid
			} else {
				lo = mid
			}
		}
		r = (lo + hi) / 2
	}
	s := make([]float64, layers+1)
	t := d
	for k := 1; k <= layers; k++ {
		s[k] = s[k-1] + t
		t *= r
	}
	for k := range s {
		s[k] /= s[layers]
	}
	return s
}

func newMesh(m *Model, threads int) *mesh {
	lo, hi := m.relief()
	ground := make([]float64, m.Nx*m.Ny)
	mean := 0.0
	for c, z := range m.Elevation {
		if math.IsNaN(z) {
			z = lo
		}
		ground[c] = z
		mean += z
	}
	mean /= float64(len(ground))
	top := hi + m.Top
	frac := layerFractions(m.Layers, m.FirstLayer, top-mean)
	s := &mesh{nx: m.Nx, ny: m.Ny, nz: m.Layers, dx: m.Dx, ground: ground, threads: threads}
	s.z = make([]float64, s.nodes())
	for c, zs := range ground {
		for k := 0; k <= s.nz; k++ {
			s.z[c*(s.nz+1)+k] = zs + frac[k]*(top-zs)
		}
	}
	w := m.VerticalWeight
	s.a = [3]float64{1, 1, 1 / (w * w)}
	return s
}

// the corners of an element in the order of the bits (di, dj, dk)
var corners = [8][3]int{{0, 0, 0}, {1, 0, 0}, {0, 1, 0}, {1, 1, 0}, {0, 0, 1}, {1, 0, 1}, {0, 1, 1}, {1, 1, 1}}

var gauss = [2]float64{-1 / math.Sqrt(3), 1 / math.Sqrt(3)}

// gradients of the shape functions at a point (ξ, η, ζ) of the element (i, j, k), in x, y, z, and the determinant
func (s *mesh) gradients(i, j, k int, xi, eta, zeta float64, out *[8][3]float64) float64 {
	var dn [8][3]float64
	var jac [3][3]float64
	for a, c := range corners {
		sx, sy, sz := float64(2*c[0]-1), float64(2*c[1]-1), float64(2*c[2]-1)
		dn[a] = [3]float64{sx * (1 + sy*eta) * (1 + sz*zeta) / 8, sy * (1 + sx*xi) * (1 + sz*zeta) / 8, sz * (1 + sx*xi) * (1 + sy*eta) / 8}
		x := [3]float64{float64(i+c[0]) * s.dx, float64(j+c[1]) * s.dx, s.z[s.node(i+c[0], j+c[1], k+c[2])]}
		for p := range 3 {
			for q := range 3 {
				jac[p][q] += x[p] * dn[a][q]
			}
		}
	}
	det := jac[0][0]*(jac[1][1]*jac[2][2]-jac[1][2]*jac[2][1]) - jac[0][1]*(jac[1][0]*jac[2][2]-jac[1][2]*jac[2][0]) + jac[0][2]*(jac[1][0]*jac[2][1]-jac[1][1]*jac[2][0])
	var inv [3][3]float64
	inv[0][0] = (jac[1][1]*jac[2][2] - jac[1][2]*jac[2][1]) / det
	inv[0][1] = (jac[0][2]*jac[2][1] - jac[0][1]*jac[2][2]) / det
	inv[0][2] = (jac[0][1]*jac[1][2] - jac[0][2]*jac[1][1]) / det
	inv[1][0] = (jac[1][2]*jac[2][0] - jac[1][0]*jac[2][2]) / det
	inv[1][1] = (jac[0][0]*jac[2][2] - jac[0][2]*jac[2][0]) / det
	inv[1][2] = (jac[0][2]*jac[1][0] - jac[0][0]*jac[1][2]) / det
	inv[2][0] = (jac[1][0]*jac[2][1] - jac[1][1]*jac[2][0]) / det
	inv[2][1] = (jac[0][1]*jac[2][0] - jac[0][0]*jac[2][1]) / det
	inv[2][2] = (jac[0][0]*jac[1][1] - jac[0][1]*jac[1][0]) / det
	// x = Σ x_a N_a: ∂N/∂x = ∂N/∂ξ · ∂ξ/∂x, with J[p][q] = ∂x_p/∂ξ_q
	for a := range 8 {
		for p := range 3 {
			out[a][p] = dn[a][0]*inv[0][p] + dn[a][1]*inv[1][p] + dn[a][2]*inv[2][p]
		}
	}
	return det
}

// eachElement runs f over the elements, in parallel by colours (the elements of a colour share no nodes)
func (s *mesh) eachElement(f func(i, j, k int)) {
	for colour := range 8 {
		ci, cj, ck := colour&1, colour>>1&1, colour>>2&1
		var wg sync.WaitGroup
		rows := (s.ny - 1 - cj + 1) / 2
		chunk := max(1, (rows+s.threads-1)/s.threads)
		for first := 0; first < rows; first += chunk {
			last := min(rows, first+chunk)
			wg.Go(func() {
				for r := first; r < last; r++ {
					j := cj + 2*r
					for i := ci; i < s.nx-1; i += 2 {
						for k := ck; k < s.nz; k += 2 {
							f(i, j, k)
						}
					}
				}
			})
		}
		wg.Wait()
	}
}

// system is the matrix of λ, 27 entries a row (the neighbours (di, dj, dk), slot (di+1)*9 + (dj+1)*3 + dk+1), with
// the rows of λ = 0 (the sides and the top) as the identity
type system struct {
	s      *mesh
	values []float64
	fixed  []bool
	offset [27]int
	// the tridiagonal block of each column, factored (Thomas): the modified upper diagonal and the pivots
	upper, pivot []float64
}

func (s *mesh) system() *system {
	n := s.nodes()
	sys := &system{s: s, values: make([]float64, 27*n), fixed: make([]bool, n)}
	for di := -1; di <= 1; di++ {
		for dj := -1; dj <= 1; dj++ {
			for dk := -1; dk <= 1; dk++ {
				sys.offset[(di+1)*9+(dj+1)*3+dk+1] = (dj*s.nx+di)*(s.nz+1) + dk
			}
		}
	}
	for j := range s.ny {
		for i := range s.nx {
			side := i == 0 || j == 0 || i == s.nx-1 || j == s.ny-1
			for k := 0; k <= s.nz; k++ {
				sys.fixed[s.node(i, j, k)] = side || k == s.nz
			}
		}
	}
	s.eachElement(func(i, j, k int) {
		var g [8][3]float64
		var ids [8]int
		for a, c := range corners {
			ids[a] = s.node(i+c[0], j+c[1], k+c[2])
		}
		for _, xi := range gauss {
			for _, eta := range gauss {
				for _, zeta := range gauss {
					det := s.gradients(i, j, k, xi, eta, zeta, &g)
					for a := range 8 {
						if sys.fixed[ids[a]] {
							continue
						}
						for b := range 8 {
							if sys.fixed[ids[b]] {
								continue
							}
							ca, cb := corners[a], corners[b]
							slot := (cb[0]-ca[0]+1)*9 + (cb[1]-ca[1]+1)*3 + cb[2] - ca[2] + 1
							sys.values[27*ids[a]+slot] += det * (s.a[0]*g[a][0]*g[b][0] + s.a[1]*g[a][1]*g[b][1] + s.a[2]*g[a][2]*g[b][2])
						}
					}
				}
			}
		}
	})
	for r, fixed := range sys.fixed {
		if fixed {
			sys.values[27*r+13] = 1
		}
	}
	// the columns' blocks
	sys.upper, sys.pivot = make([]float64, n), make([]float64, n)
	for c := range s.nx * s.ny {
		base := c * (s.nz + 1)
		for k := 0; k <= s.nz; k++ {
			r := base + k
			diag := sys.values[27*r+13]
			if k > 0 {
				diag -= sys.values[27*r+12] * sys.upper[r-1]
			}
			sys.pivot[r] = diag
			if k < s.nz {
				sys.upper[r] = sys.values[27*r+14] / diag
			}
		}
	}
	return sys
}

func (sys *system) parallel(n int, f func(from, to int)) {
	threads := sys.s.threads
	chunk := (n + threads - 1) / threads
	var wg sync.WaitGroup
	for from := 0; from < n; from += chunk {
		to := min(n, from+chunk)
		wg.Go(func() { f(from, to) })
	}
	wg.Wait()
}

// multiply: y = K x
func (sys *system) multiply(x, y []float64) {
	sys.parallel(len(x), func(from, to int) {
		for r := from; r < to; r++ {
			if sys.fixed[r] {
				y[r] = x[r]
				continue
			}
			v := sys.values[27*r : 27*r+27]
			sum := 0.0
			for slot, o := range sys.offset {
				if v[slot] != 0 {
					sum += v[slot] * x[r+o]
				}
			}
			y[r] = sum
		}
	})
}

// precondition: z = M⁻¹ r, a tridiagonal solution in each column
func (sys *system) precondition(r, z []float64) {
	nz := sys.s.nz
	columns := sys.s.nx * sys.s.ny
	sys.parallel(columns, func(from, to int) {
		for c := from; c < to; c++ {
			base := c * (nz + 1)
			// forward
			for k := 0; k <= nz; k++ {
				i := base + k
				v := r[i]
				if k > 0 {
					v -= sys.values[27*i+12] * z[i-1]
				}
				z[i] = v / sys.pivot[i]
			}
			for k := nz - 1; k >= 0; k-- {
				i := base + k
				z[i] -= sys.upper[i] * z[i+1]
			}
		}
	})
}

func (sys *system) dot(a, b []float64) float64 {
	threads := sys.s.threads
	parts := make([]float64, threads)
	chunk := (len(a) + threads - 1) / threads
	var wg sync.WaitGroup
	for t := range threads {
		from, to := t*chunk, min(len(a), (t+1)*chunk)
		if from >= to {
			continue
		}
		wg.Go(func() {
			sum := 0.0
			for i := from; i < to; i++ {
				sum += a[i] * b[i]
			}
			parts[t] = sum
		})
	}
	wg.Wait()
	sum := 0.0
	for _, p := range parts {
		sum += p
	}
	return sum
}

// solve solves K λ = b by the preconditioned conjugate gradient, from λ (the solution of the time before)
func (sys *system) solve(ctx context.Context, b, x []float64, tol float64) (int, error) {
	n := len(b)
	r, z, p, q := make([]float64, n), make([]float64, n), make([]float64, n), make([]float64, n)
	sys.multiply(x, q)
	for i := range r {
		r[i] = b[i] - q[i]
	}
	norm := math.Sqrt(sys.dot(b, b))
	if norm == 0 {
		clear(x)
		return 0, nil
	}
	sys.precondition(r, z)
	copy(p, z)
	rz := sys.dot(r, z)
	limit := 20000
	for it := 1; it <= limit; it++ {
		if it%50 == 0 && ctx.Err() != nil {
			return it, ctx.Err()
		}
		sys.multiply(p, q)
		alpha := rz / sys.dot(p, q)
		sys.parallel(n, func(from, to int) {
			for i := from; i < to; i++ {
				x[i] += alpha * p[i]
				r[i] -= alpha * q[i]
			}
		})
		if math.Sqrt(sys.dot(r, r)) <= tol*norm {
			return it, nil
		}
		sys.precondition(r, z)
		next := sys.dot(r, z)
		beta := next / rz
		rz = next
		sys.parallel(n, func(from, to int) {
			for i := from; i < to; i++ {
				p[i] = z[i] + beta*p[i]
			}
		})
	}
	return limit, fmt.Errorf("the solution did not converge in %d iterations", limit)
}

// initial is the wind before the adjustment at the nodes: the stations spread by the inverse of the square of the
// distance at 10 m above the ground, and the logarithmic profile of the roughness up to profileTop
func (s *mesh) initial(m *Model, t Time) (u, v, u10s, v10s []float64) {
	n := s.nodes()
	u, v = make([]float64, n), make([]float64, n)
	u10s, v10s = make([]float64, s.nx*s.ny), make([]float64, s.nx*s.ny)
	z0 := m.Roughness
	ref := math.Log(10 / z0)
	type at10 struct{ x, y, u, v float64 }
	stations := make([]at10, len(t.Stations))
	for k, st := range t.Stations {
		h := st.Height
		if h == 0 {
			h = 10
		}
		speed := st.Speed
		if !m.Uniform {
			speed *= ref / math.Log(math.Min(math.Max(h, 2*z0), profileTop)/z0)
		}
		rad := st.Direction * math.Pi / 180
		stations[k] = at10{st.X, st.Y, -speed * math.Sin(rad), -speed * math.Cos(rad)}
	}
	for j := range s.ny {
		for i := range s.nx {
			x, y := float64(i)*s.dx, float64(j)*s.dx
			var su, sv, sw float64
			for _, st := range stations {
				d2 := (x-st.x)*(x-st.x) + (y-st.y)*(y-st.y)
				if d2 < 1e-6 {
					su, sv, sw = st.u, st.v, 1
					break
				}
				w := 1 / d2
				su, sv, sw = su+w*st.u, sv+w*st.v, sw+w
			}
			u10, v10 := su/sw, sv/sw
			u10s[j*s.nx+i], v10s[j*s.nx+i] = u10, v10
			base := (j*s.nx + i) * (s.nz + 1)
			zs := s.ground[j*s.nx+i]
			for k := 0; k <= s.nz; k++ {
				f := profile(m, s.z[base+k]-zs)
				u[base+k], v[base+k] = f*u10, f*v10
			}
		}
	}
	return u, v, u10s, v10s
}

// profile is the wind at a height above the ground relative to that at 10 m
func profile(m *Model, h float64) float64 {
	if m.Uniform {
		return 1
	}
	z0 := m.Roughness
	if h <= z0 {
		return 0
	}
	return math.Log(math.Min(h, profileTop)/z0) / math.Log(10/z0)
}

// rhs is −∫ ∇φ · u₀ dV, zero at the rows of λ = 0
func (s *mesh) rhs(sys *system, u, v []float64) []float64 {
	b := make([]float64, s.nodes())
	s.eachElement(func(i, j, k int) {
		var g [8][3]float64
		var ids [8]int
		for a, c := range corners {
			ids[a] = s.node(i+c[0], j+c[1], k+c[2])
		}
		for _, xi := range gauss {
			for _, eta := range gauss {
				for _, zeta := range gauss {
					det := s.gradients(i, j, k, xi, eta, zeta, &g)
					// u₀ at the point (the trilinear shape functions)
					var ux, uy float64
					for a, c := range corners {
						na := (1 + float64(2*c[0]-1)*xi) * (1 + float64(2*c[1]-1)*eta) * (1 + float64(2*c[2]-1)*zeta) / 8
						ux += na * u[ids[a]]
						uy += na * v[ids[a]]
					}
					for a := range 8 {
						if !sys.fixed[ids[a]] {
							b[ids[a]] -= det * (g[a][0]*ux + g[a][1]*uy)
						}
					}
				}
			}
		}
	})
	return b
}

// correct gives the wind at the nodes: u₀ + A ∇λ, the gradient averaged over the elements around each node (weighted
// by their volume); w is not kept
func (s *mesh) correct(lambda, u0, v0 []float64) (u, v []float64) {
	n := s.nodes()
	gx, gy, wt := make([]float64, n), make([]float64, n), make([]float64, n)
	s.eachElement(func(i, j, k int) {
		var g [8][3]float64
		det := s.gradients(i, j, k, 0, 0, 0, &g)
		var dx, dy float64
		var ids [8]int
		for a, c := range corners {
			ids[a] = s.node(i+c[0], j+c[1], k+c[2])
			dx += g[a][0] * lambda[ids[a]]
			dy += g[a][1] * lambda[ids[a]]
		}
		vol := 8 * det
		for _, id := range ids {
			gx[id] += vol * dx
			gy[id] += vol * dy
			wt[id] += vol
		}
	})
	u, v = make([]float64, n), make([]float64, n)
	for id := range n {
		u[id], v[id] = u0[id], v0[id]
		if wt[id] > 0 {
			u[id] += s.a[0] * gx[id] / wt[id]
			v[id] += s.a[1] * gy[id] / wt[id]
		}
	}
	return u, v
}

// atHeight is the wind at a height above the ground of each column: the correction (field − before), linear between
// the layers, over the wind before at that height (at10 · profile), which is not linear in the height
func (s *mesh) atHeight(field, before, at10 []float64, h, prof float64) []float32 {
	out := s.interpolate(field, before, h)
	for c := range out {
		out[c] += float32(at10[c] * prof)
	}
	return out
}

// interpolate is the difference of two fields of the nodes (before: nil, zero) at a height above the ground of each
// column, linear between the layers
func (s *mesh) interpolate(field, before []float64, h float64) []float32 {
	out := make([]float32, s.nx*s.ny)
	for c := range out {
		base := c * (s.nz + 1)
		target := s.ground[c] + h
		k := 0
		for k < s.nz-1 && s.z[base+k+1] < target {
			k++
		}
		z0, z1 := s.z[base+k], s.z[base+k+1]
		f := math.Min(math.Max((target-z0)/(z1-z0), 0), 1)
		d0, d1 := field[base+k], field[base+k+1]
		if before != nil {
			d0, d1 = d0-before[base+k], d1-before[base+k+1]
		}
		out[c] = float32(d0*(1-f) + d1*f)
	}
	return out
}

// Run adjusts the wind of each time of the model to its terrain
func Run(ctx context.Context, m *Model, opt Options) (*Result, error) {
	if err := m.Check(); err != nil {
		return nil, err
	}
	threads := opt.Threads
	if threads <= 0 {
		threads = runtime.GOMAXPROCS(0)
	}
	begin := time.Now()
	s := newMesh(m, threads)
	sys := s.system()
	if opt.Log != nil {
		fmt.Fprintf(opt.Log, "wind: a mesh of %d × %d × %d elements, %d nodes, in %s\n", s.nx-1, s.ny-1, s.nz, s.nodes(), time.Since(begin).Round(time.Millisecond))
	}
	r := &Result{Heights: m.Heights, Nodes: s.nodes(), MaxSpeed: make([]float64, len(m.Heights)), MaxSpeedup: make([]float64, len(m.Heights))}
	for _, p := range m.Probes {
		r.Probes = append(r.Probes, ProbeResult{Name: p.Name})
	}
	width, height := float64(m.Nx-1)*m.Dx, float64(m.Ny-1)*m.Dx
	outside := 0
	for _, at := range m.Times {
		for _, st := range at.Stations {
			if st.X < -m.Dx || st.Y < -m.Dx || st.X > width+m.Dx || st.Y > height+m.Dx {
				outside++
			}
		}
	}
	if outside > 0 {
		r.Warnings = append(r.Warnings, fmt.Sprintf("%d winds of stations outside the terrain: they spread over it as if they were at its edge", outside))
	}
	lambda := make([]float64, s.nodes())
	for t, at := range m.Times {
		u0, v0, u10, v10 := s.initial(m, at)
		b := s.rhs(sys, u0, v0)
		its, err := sys.solve(ctx, b, lambda, m.Tolerance)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, fmt.Errorf("the time %d: %w", t+1, err)
		}
		r.Iterations = append(r.Iterations, its)
		u, v := s.correct(lambda, u0, v0)
		var us, vs [][]float32
		for hk, h := range m.Heights {
			prof := profile(m, h)
			uh, vh := s.atHeight(u, u0, u10, h, prof), s.atHeight(v, v0, v10, h, prof)
			for c := range uh {
				speed := math.Hypot(float64(uh[c]), float64(vh[c]))
				r.MaxSpeed[hk] = math.Max(r.MaxSpeed[hk], speed)
				if before := prof * math.Hypot(u10[c], v10[c]); before > 0.5 {
					r.MaxSpeedup[hk] = math.Max(r.MaxSpeedup[hk], speed/before)
				}
			}
			us, vs = append(us, uh), append(vs, vh)
		}
		r.Times = append(r.Times, at.T)
		r.U, r.V = append(r.U, us), append(r.V, vs)
		for k, p := range m.Probes {
			speeds, dirs := make([]float64, len(m.Heights)), make([]float64, len(m.Heights))
			for hk := range m.Heights {
				pu, pv := s.sample(us[hk], p.X, p.Y), s.sample(vs[hk], p.X, p.Y)
				speeds[hk] = math.Round(math.Hypot(pu, pv)*100) / 100
				dirs[hk] = math.Round(math.Mod(math.Atan2(-pu, -pv)*180/math.Pi+360, 360)*10) / 10
			}
			r.Probes[k].Speed = append(r.Probes[k].Speed, speeds)
			r.Probes[k].Direction = append(r.Probes[k].Direction, dirs)
		}
		if opt.Log != nil {
			fmt.Fprintf(opt.Log, "wind: time %d of %d, %d iterations, %s\n", t+1, len(m.Times), its, time.Since(begin).Round(time.Millisecond))
		}
	}
	return r, nil
}

// sample is a field of the cells at a point (bilinear between the centres; at the edges, that of the nearest)
func (s *mesh) sample(field []float32, x, y float64) float64 {
	fi := math.Min(math.Max(x/s.dx, 0), float64(s.nx-1))
	fj := math.Min(math.Max(y/s.dx, 0), float64(s.ny-1))
	i0, j0 := min(int(fi), s.nx-2), min(int(fj), s.ny-2)
	ti, tj := fi-float64(i0), fj-float64(j0)
	at := func(i, j int) float64 { return float64(field[j*s.nx+i]) }
	return (1-tj)*((1-ti)*at(i0, j0)+ti*at(i0+1, j0)) + tj*((1-ti)*at(i0, j0+1)+ti*at(i0+1, j0+1))
}
