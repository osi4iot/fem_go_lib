package hydro

import (
	"context"
	"fmt"
	"io"
	"math"
	"runtime"
	"sync"
	"time"
)

// Result is what a simulation gives. The values of the cells are float32, row by row from the south; NaN: no value
// (outside, or the water never arrived).
type Result struct {
	// the seconds of the states kept, and the depth (m), the speed and the velocity towards the east and the north
	// (m/s) of each
	Times     []float64   `json:"times"`
	Depth     [][]float32 `json:"-"`
	Speed     [][]float32 `json:"-"`
	VelocityU [][]float32 `json:"-"`
	VelocityV [][]float32 `json:"-"`
	// the greatest depth and speed, and the second the water arrived (ArrivalDepth)
	MaxDepth []float32 `json:"-"`
	MaxSpeed []float32 `json:"-"`
	Arrival  []float32 `json:"-"`
	Balance  Balance   `json:"balance"`
	Steps    int       `json:"steps"`
	// the shortest and the longest time step (s)
	MinStep  float64  `json:"minStep"`
	MaxStep  float64  `json:"maxStep"`
	Warnings []string `json:"warnings,omitempty"`
}

// Balance is the volumes (m³) of the simulation: what entered (inflows, rain, and through the level boundaries), what
// left, what there was at the start and at the end, and the error (what is not accounted for, relative to what moved)
type Balance struct {
	Initial  float64 `json:"initial"`
	Inflow   float64 `json:"inflow"`
	Rain     float64 `json:"rain"`
	Entered  float64 `json:"entered"`
	Left     float64 `json:"left"`
	Final    float64 `json:"final"`
	Error    float64 `json:"error"`
	Relative float64 `json:"relative"`
}

// Options of a simulation
type Options struct {
	// the progress, a line now and then
	Log io.Writer
	// goroutines (0: the CPUs)
	Threads int
}

// state of a simulation
type sim struct {
	m           *Model
	nx, ny      int
	dx          float64
	z, n2       []float64 // elevation (NaN: outside), Manning²
	h           []float64
	qx, qy      []float64 // faces: qx (nx+1)*ny, east positive; qy nx*(ny+1), north positive
	nqx, nqy    []float64
	threads     int
	cells       int // those with elevation
	maxDepth    []float32
	maxSpeed    []float32
	arrival     []float32
	boundaryIn  float64
	boundaryOut float64
	// the deepest water after the last step, and that of each band of rows
	hmax  float64
	bands []float64
}

// Run simulates a model
func Run(ctx context.Context, m *Model, opt Options) (*Result, error) {
	if err := m.Check(); err != nil {
		return nil, err
	}
	s := newSim(m, opt)
	r := &Result{MinStep: math.Inf(1)}
	r.Balance.Initial = s.volume()
	t, next := 0.0, 0.0
	logEvery, lastLog := m.Duration/20, 0.0
	begin := time.Now()
	for {
		if t >= next-1e-9 {
			s.keep(r, t)
			next += m.OutputEvery
			if next > m.Duration+1e-9 && t < m.Duration-1e-9 {
				next = m.Duration
			}
		}
		if t >= m.Duration-1e-9 {
			break
		}
		if r.Steps%64 == 0 && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		dt := s.step(t, math.Min(next-t, m.Duration-t), r)
		t += dt
		if opt.Log != nil && t-lastLog >= logEvery {
			lastLog = t
			fmt.Fprintf(opt.Log, "hydro: %.0f of %.0f s simulated (%.0f%%), step %.3g s, %s\n", t, m.Duration, 100*t/m.Duration, dt, time.Since(begin).Round(time.Second))
		}
	}
	r.MaxDepth, r.MaxSpeed, r.Arrival = s.maxDepth, s.maxSpeed, s.arrival
	b := &r.Balance
	b.Final = s.volume()
	b.Entered += s.boundaryIn
	b.Left = s.boundaryOut
	b.Error = b.Final - (b.Initial + b.Inflow + b.Rain + b.Entered - b.Left)
	moved := math.Max(b.Initial+b.Inflow+b.Rain+b.Entered, 1e-12)
	b.Relative = b.Error / moved
	if math.Abs(b.Relative) > 1e-3 {
		r.Warnings = append(r.Warnings, fmt.Sprintf("the volume is not balanced: %.3g m³ (%.2g%% of what entered)", b.Error, 100*b.Relative))
	}
	if r.MinStep == math.Inf(1) {
		r.MinStep = 0
	}
	return r, nil
}

func newSim(m *Model, opt Options) *sim {
	n := m.Nx * m.Ny
	s := &sim{m: m, nx: m.Nx, ny: m.Ny, dx: m.Dx, z: m.Elevation, h: make([]float64, n), n2: make([]float64, n),
		qx: make([]float64, (m.Nx+1)*m.Ny), qy: make([]float64, m.Nx*(m.Ny+1)),
		nqx: make([]float64, (m.Nx+1)*m.Ny), nqy: make([]float64, m.Nx*(m.Ny+1)),
		maxDepth: make([]float32, n), maxSpeed: make([]float32, n), arrival: make([]float32, n)}
	s.threads = opt.Threads
	if s.threads <= 0 {
		s.threads = runtime.GOMAXPROCS(0)
	}
	s.threads = max(1, min(s.threads, m.Ny))
	s.bands = make([]float64, m.Ny+1)
	for k := range n {
		manning := m.Manning
		if m.ManningCells != nil {
			manning = m.ManningCells[k]
		}
		s.n2[k] = manning * manning
		s.arrival[k] = float32(math.NaN())
		if math.IsNaN(s.z[k]) {
			s.maxDepth[k], s.maxSpeed[k] = float32(math.NaN()), float32(math.NaN())
			continue
		}
		switch {
		case m.InitialDepth != nil && !math.IsNaN(m.InitialDepth[k]):
			s.h[k] = m.InitialDepth[k]
		case m.InitialLevel != nil:
			s.h[k] = math.Max(0, *m.InitialLevel-s.z[k])
		}
		s.cells++
		s.hmax = math.Max(s.hmax, s.h[k])
	}
	return s
}

func (s *sim) volume() float64 {
	v := 0.0
	for _, h := range s.h {
		v += h
	}
	return v * s.dx * s.dx
}

// parallel runs f over the rows [from, to) split among the goroutines
func (s *sim) parallel(rows int, f func(from, to int)) {
	if s.threads == 1 || rows < 64 {
		f(0, rows)
		return
	}
	var wg sync.WaitGroup
	chunk := (rows + s.threads - 1) / s.threads
	for from := 0; from < rows; from += chunk {
		to := min(rows, from+chunk)
		wg.Go(func() { f(from, to) })
	}
	wg.Wait()
}

// flux is the new flow of a face between two cells (a: west or south, b: east or north) of the formulation of de
// Almeida et al. 2012: q the flow of the face, qa and qb those of the faces beyond each cell in the same direction
func (s *sim) flux(q, qa, qb, za, zb, ha, hb, n2, dt, dist float64) float64 {
	ea, eb := za+ha, zb+hb
	hf := math.Max(ea, eb) - math.Max(za, zb)
	if hf <= s.m.MinDepth {
		return 0
	}
	theta := s.m.Theta
	num := theta*q + (1-theta)/2*(qa+qb) - g*hf*dt*(eb-ea)/dist
	// hf^(7/3) = hf² ∛hf
	return num / (1 + g*dt*n2*math.Abs(q)/(hf*hf*math.Cbrt(hf)))
}

// ghost is the water and terrain outside an edge cell, and how far from the cell's centre: closed (ok false), free
// (down its slope, a cell away) or at a level (at the edge, half a cell away)
func (s *sim) ghost(side string, along int, z, h, zIn, t float64) (gz, gh, dist float64, ok bool) {
	for _, b := range s.m.Boundaries {
		if b.Side != side || along < b.From || along > b.To {
			continue
		}
		if b.Kind == "level" {
			level := at(b.Level, t)
			return z, math.Max(0, level-z), s.dx / 2, true
		}
		slope := b.Slope
		if slope == 0 {
			// the terrain towards the edge (from the cell inside), at least a little
			slope = 1e-3
			if !math.IsNaN(zIn) && zIn > z {
				slope = math.Max(slope, (zIn-z)/s.dx)
			}
		}
		drop := slope * s.dx
		return z - drop, h, s.dx, true
	}
	return 0, 0, 0, false
}

// step advances the simulation by a time step (at most limit), and returns it
func (s *sim) step(t, limit float64, r *Result) float64 {
	m := s.m
	nx, ny := s.nx, s.ny
	// the time step of Courant, with the deepest water
	hmax := s.hmax
	dt := m.MaxStep
	if hmax > m.MinDepth {
		dt = math.Min(dt, m.Alpha*s.dx/math.Sqrt(g*hmax))
	}
	// the water that comes from a level boundary also sets the step
	for _, b := range m.Boundaries {
		if b.Kind == "level" {
			if d := at(b.Level, t) - s.lowestEdge(b); d > m.MinDepth {
				dt = math.Min(dt, m.Alpha*s.dx/math.Sqrt(g*d))
			}
		}
	}
	dt = math.Min(dt, limit)
	if dt <= 0 {
		dt = limit
	}
	r.Steps++
	r.MinStep, r.MaxStep = math.Min(r.MinStep, dt), math.Max(r.MaxStep, dt)
	z, h := s.z, s.h
	// the faces towards the east
	s.parallel(ny, func(from, to int) {
		for j := from; j < to; j++ {
			row := j * (nx + 1)
			for i := 0; i <= nx; i++ {
				f := row + i
				q := s.qx[f]
				qa, qb := q, q
				if i > 0 {
					qa = s.qx[f-1]
				}
				if i < nx {
					qb = s.qx[f+1]
				}
				switch {
				case i == 0 || i == nx:
					// an edge
					c := j*nx + i
					if i == nx {
						c--
					}
					if math.IsNaN(z[c]) {
						s.nqx[f] = 0
						continue
					}
					in := math.NaN()
					if i == 0 && nx > 1 {
						in = z[c+1]
					} else if i == nx && nx > 1 {
						in = z[c-1]
					}
					side := "west"
					if i == nx {
						side = "east"
					}
					gz, gh, dist, ok := s.ghost(side, j, z[c], h[c], in, t)
					if !ok {
						s.nqx[f] = 0
						continue
					}
					if i == 0 {
						s.nqx[f] = s.flux(q, q, qb, gz, z[c], gh, h[c], s.n2[c], dt, dist)
					} else {
						s.nqx[f] = s.flux(q, qa, q, z[c], gz, h[c], gh, s.n2[c], dt, dist)
					}
				default:
					a, b := j*nx+i-1, j*nx+i
					if math.IsNaN(z[a]) || math.IsNaN(z[b]) {
						s.nqx[f] = 0
						continue
					}
					s.nqx[f] = s.flux(q, qa, qb, z[a], z[b], h[a], h[b], 0.5*(s.n2[a]+s.n2[b]), dt, s.dx)
				}
			}
		}
	})
	// the faces towards the north
	s.parallel(ny+1, func(from, to int) {
		for j := from; j < to; j++ {
			for i := range nx {
				f := j*nx + i
				q := s.qy[f]
				qa, qb := q, q
				if j > 0 {
					qa = s.qy[f-nx]
				}
				if j < ny {
					qb = s.qy[f+nx]
				}
				switch {
				case j == 0 || j == ny:
					c := j*nx + i
					if j == ny {
						c -= nx
					}
					if math.IsNaN(z[c]) {
						s.nqy[f] = 0
						continue
					}
					in := math.NaN()
					if j == 0 && ny > 1 {
						in = z[c+nx]
					} else if j == ny && ny > 1 {
						in = z[c-nx]
					}
					side := "south"
					if j == ny {
						side = "north"
					}
					gz, gh, dist, ok := s.ghost(side, i, z[c], h[c], in, t)
					if !ok {
						s.nqy[f] = 0
						continue
					}
					if j == 0 {
						s.nqy[f] = s.flux(q, q, qb, gz, z[c], gh, h[c], s.n2[c], dt, dist)
					} else {
						s.nqy[f] = s.flux(q, qa, q, z[c], gz, h[c], gh, s.n2[c], dt, dist)
					}
				default:
					a, b := f-nx, f
					if math.IsNaN(z[a]) || math.IsNaN(z[b]) {
						s.nqy[f] = 0
						continue
					}
					s.nqy[f] = s.flux(q, qa, qb, z[a], z[b], h[a], h[b], 0.5*(s.n2[a]+s.n2[b]), dt, s.dx)
				}
			}
		}
	})
	// no cell gives more water than it has: its outflows are scaled down
	s.limit(dt)
	s.qx, s.nqx = s.nqx, s.qx
	s.qy, s.nqy = s.nqy, s.qy
	// what enters and leaves through the edges
	for j := range ny {
		in := s.qx[j*(nx+1)]
		out := s.qx[j*(nx+1)+nx]
		s.account(in*dt*s.dx, out*dt*s.dx)
	}
	for i := range nx {
		in := s.qy[i]
		out := s.qy[ny*nx+i]
		s.account(in*dt*s.dx, out*dt*s.dx)
	}
	// the rain (in the continuity, over the cells with elevation) and the inflows
	rain := at(m.Rain, t+dt/2) / 1000 / 3600 * dt
	r.Balance.Rain += rain * float64(s.cells) * s.dx * s.dx
	for _, in := range m.Inflows {
		q := at(in.Hydrograph, t+dt/2)
		h[in.J*nx+in.I] += q * dt / (s.dx * s.dx)
		r.Balance.Inflow += q * dt
	}
	// the continuity
	tEnd := float32(t + dt)
	s.parallel(ny, func(from, to int) {
		deepest := 0.0
		for j := from; j < to; j++ {
			for i := range nx {
				k := j*nx + i
				if math.IsNaN(z[k]) {
					continue
				}
				west, east := s.qx[j*(nx+1)+i], s.qx[j*(nx+1)+i+1]
				south, north := s.qy[j*nx+i], s.qy[(j+1)*nx+i]
				h[k] += rain + dt/s.dx*(west-east+south-north)
				if h[k] < 0 {
					h[k] = 0
				}
				deepest = math.Max(deepest, h[k])
				if float32(h[k]) > s.maxDepth[k] {
					s.maxDepth[k] = float32(h[k])
				}
				if h[k] > s.m.MinDepth*10 {
					u := 0.5 * (west + east) / h[k]
					v := 0.5 * (south + north) / h[k]
					if sp := float32(math.Hypot(u, v)); sp > s.maxSpeed[k] {
						s.maxSpeed[k] = sp
					}
				}
				if h[k] >= s.m.ArrivalDepth && math.IsNaN(float64(s.arrival[k])) {
					s.arrival[k] = tEnd
				}
			}
		}
		s.bands[from] = deepest
	})
	s.hmax = 0
	for _, b := range s.bands {
		s.hmax = math.Max(s.hmax, b)
	}
	return dt
}

// account adds the volume through an edge: in (positive: it entered) and out (positive: it left)
func (s *sim) account(in, out float64) {
	if in > 0 {
		s.boundaryIn += in
	} else {
		s.boundaryOut -= in
	}
	if out > 0 {
		s.boundaryOut += out
	} else {
		s.boundaryIn -= out
	}
}

// lowestEdge is the lowest terrain of the cells of a boundary
func (s *sim) lowestEdge(b Boundary) float64 {
	low := math.Inf(1)
	for k := b.From; k <= b.To; k++ {
		var c int
		switch b.Side {
		case "west":
			c = k * s.nx
		case "east":
			c = k*s.nx + s.nx - 1
		case "south":
			c = k
		default:
			c = (s.ny-1)*s.nx + k
		}
		if !math.IsNaN(s.z[c]) {
			low = math.Min(low, s.z[c])
		}
	}
	return low
}

// limit scales the outflows of each cell so that it does not give more water than it has
func (s *sim) limit(dt float64) {
	nx, ny := s.nx, s.ny
	area := s.dx * s.dx
	s.parallel(ny, func(from, to int) {
		for j := from; j < to; j++ {
			for i := range nx {
				k := j*nx + i
				if math.IsNaN(s.z[k]) {
					continue
				}
				w, e := j*(nx+1)+i, j*(nx+1)+i+1
				sf, nf := j*nx+i, (j+1)*nx+i
				out := math.Max(0, -s.nqx[w]) + math.Max(0, s.nqx[e]) + math.Max(0, -s.nqy[sf]) + math.Max(0, s.nqy[nf])
				volume := out * dt * s.dx
				if volume <= s.h[k]*area || volume == 0 {
					continue
				}
				f := s.h[k] * area / volume
				// each face is an outflow of one cell only: scaling it here does not touch the others' outflows
				if s.nqx[w] < 0 {
					s.nqx[w] *= f
				}
				if s.nqx[e] > 0 {
					s.nqx[e] *= f
				}
				if s.nqy[sf] < 0 {
					s.nqy[sf] *= f
				}
				if s.nqy[nf] > 0 {
					s.nqy[nf] *= f
				}
			}
		}
	})
}

// keep keeps the state at a time
func (s *sim) keep(r *Result, t float64) {
	n := s.nx * s.ny
	depth, speed, us, vs := make([]float32, n), make([]float32, n), make([]float32, n), make([]float32, n)
	nan := float32(math.NaN())
	for j := range s.ny {
		for i := range s.nx {
			k := j*s.nx + i
			if math.IsNaN(s.z[k]) {
				depth[k], speed[k], us[k], vs[k] = nan, nan, nan, nan
				continue
			}
			depth[k] = float32(s.h[k])
			if s.h[k] > s.m.MinDepth*10 {
				u := 0.5 * (s.qx[j*(s.nx+1)+i] + s.qx[j*(s.nx+1)+i+1]) / s.h[k]
				v := 0.5 * (s.qy[j*s.nx+i] + s.qy[(j+1)*s.nx+i]) / s.h[k]
				speed[k], us[k], vs[k] = float32(math.Hypot(u, v)), float32(u), float32(v)
			}
		}
	}
	r.Times = append(r.Times, t)
	r.Depth = append(r.Depth, depth)
	r.Speed = append(r.Speed, speed)
	r.VelocityU = append(r.VelocityU, us)
	r.VelocityV = append(r.VelocityV, vs)
}
