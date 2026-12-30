package cfd

// The benchmarks of the Architectural Institute of Japan (testdata/aij, CC BY 4.0): the wind tunnel models at 1:100,
// one case of OpenFOAM each, and the speeds (and k) at the points measured, both normalised by the speed of the
// approaching flow at the height of the buildings. They take minutes to an hour each:
//
//	CFD_DOCKER=1 CFD_AIJ=H go test ./cfd -run AIJ -timeout 6h -v
//
// CFD_AIJ: H (the 1:1:2 building), C (the 3 × 3 blocks; CFD_AIJ_C limits them: "1D:0,2D:45"), or H,C. CFD_AIJ_CELLS
// the most cells of a case (1.5 million; about 2 kB each), CFD_MEMORY that of the container.

import (
	"context"
	"encoding/csv"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const aijScale = 100

// aijMetrics compares predictions with observations: the hit rate of VDI 3783-9 (|P − O| ≤ 0.25 |O| or ≤ d), the
// share within a factor of two and the correlation
type aijMetrics struct {
	N            int
	Hit, Fac2, R float64
	MeanP, MeanO float64
}

func aijCompare(p, o []float64, d float64) aijMetrics {
	m := aijMetrics{N: len(p)}
	if m.N == 0 {
		return m
	}
	var sp, so, spp, soo, spo float64
	for k := range p {
		if e := math.Abs(p[k] - o[k]); e <= 0.25*math.Abs(o[k]) || e <= d {
			m.Hit++
		}
		if r := p[k] / o[k]; r >= 0.5 && r <= 2 {
			m.Fac2++
		}
		sp, so = sp+p[k], so+o[k]
		spp, soo, spo = spp+p[k]*p[k], soo+o[k]*o[k], spo+p[k]*o[k]
	}
	n := float64(m.N)
	m.Hit, m.Fac2, m.MeanP, m.MeanO = m.Hit/n, m.Fac2/n, sp/n, so/n
	m.R = (spo/n - m.MeanP*m.MeanO) / math.Sqrt((spp/n-m.MeanP*m.MeanP)*(soo/n-m.MeanO*m.MeanO))
	return m
}

func (m aijMetrics) String() string {
	return fmt.Sprintf("%3d points: hit rate %.2f, FAC2 %.2f, r %.2f, mean %.2f (measured %.2f)", m.N, m.Hit, m.Fac2, m.R, m.MeanP, m.MeanO)
}

func aijCSV(t *testing.T, name string) []map[string]string {
	t.Helper()
	f, err := os.Open(filepath.Join("testdata", "aij", name))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	rows, err := csv.NewReader(f).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	var out []map[string]string
	for _, r := range rows[1:] {
		m := map[string]string{}
		for k, h := range rows[0] {
			// "x (m)" is x, "\ufeffNo." is No.
			key, _, _ := strings.Cut(strings.TrimPrefix(strings.TrimSpace(h), "\ufeff"), " ")
			m[key] = strings.TrimSpace(r[k])
		}
		out = append(out, m)
	}
	return out
}

func aijNumber(t *testing.T, s string) float64 {
	t.Helper()
	x, err := strconv.ParseFloat(s, 64)
	if err != nil {
		t.Fatal(err)
	}
	return x
}

// aijRun calculates one direction of the cases
func aijRun(t *testing.T, name string, c *Cases, direction float64) *caseData {
	t.Helper()
	docker := dockerFoam(t)
	c.Defaults()
	if err := (&Model{Cases: *c}).Check(); err != nil {
		t.Fatal(err)
	}
	work := os.Getenv("CFD_WORK")
	if work == "" {
		work = t.TempDir()
	}
	cd, err := runCase(context.Background(), filepath.Join(work, name), c, direction, Options{Command: docker, Threads: aijProcesses()},
		&logf{w: testLog{t}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%s: %d cells, %d iterations, converged %v, residual %.1e, %.0f s, %d samples missing", name, cd.Info.Cells,
		cd.Info.Iterations, cd.Info.Converged, cd.Info.Residual, cd.Info.Seconds, cd.Info.Missing)
	return cd
}

// aijAt interpolates a field of a case at a point of a height: bilinear between the cells around it that have values
func aijAt(c *Cases, field [][]float32, h int, x, y float64) float64 {
	g := c.Grid
	fx, fy := (x-g.X0)/g.Dx, (y-g.Y0)/g.Dx
	i0, j0 := int(math.Floor(fx)), int(math.Floor(fy))
	sum, weight := 0.0, 0.0
	for _, d := range [][2]int{{0, 0}, {1, 0}, {0, 1}, {1, 1}} {
		i, j := i0+d[0], j0+d[1]
		if i < 0 || j < 0 || i >= g.Nx || j >= g.Ny {
			continue
		}
		v := float64(field[h][j*g.Nx+i])
		if math.IsNaN(v) {
			continue
		}
		w := (1 - math.Abs(fx-float64(i))) * (1 - math.Abs(fy-float64(j)))
		sum, weight = sum+w*v, weight+w
	}
	if weight < 0.25 {
		return math.NaN()
	}
	return sum / weight
}

// inletSpeed is the speed of the inlet of the cases at a height, for 1 m/s at RefHeight
func inletSpeed(c *Cases, z float64) float64 {
	return math.Log((z+c.Roughness)/c.Roughness) / math.Log((RefHeight+c.Roughness)/c.Roughness)
}

func aijWants(name string) bool {
	return slices.Contains(strings.Split(os.Getenv("CFD_AIJ"), ","), name)
}

// aijGround is the roughness of the floor of the tunnel around the models (CFD_AIJ_Z0, m at 1:100; 0.01: smooth,
// the turntable), smoother than that of the approaching flow, which comes over blocks
func aijGround() float64 {
	if z, err := strconv.ParseFloat(os.Getenv("CFD_AIJ_Z0"), 64); err == nil && z > 0 {
		return z
	}
	return 0.01
}

// aijCellSize is the cells on the buildings: CFD_AIJ_CELL, or that of the case
func aijCellSize(def float64) float64 {
	if c, err := strconv.ParseFloat(os.Getenv("CFD_AIJ_CELL"), 64); err == nil && c > 0 {
		return c
	}
	return def
}

// aijIterations is the iterations of a case: CFD_AIJ_ITERATIONS, or 2000 (10: only its mesh, to try other settings of
// the solver on it)
func aijIterations() int {
	if n, err := strconv.Atoi(os.Getenv("CFD_AIJ_ITERATIONS")); err == nil && n > 0 {
		return n
	}
	return 2000
}

// CFD_CPUS: the processes of a transient case (CFD_AIJ_METHOD=les)
func aijProcesses() int {
	if n, err := strconv.Atoi(os.Getenv("CFD_CPUS")); err == nil && n > 0 {
		return n
	}
	return 1
}

func aijCells() int {
	if n, err := strconv.Atoi(os.Getenv("CFD_AIJ_CELLS")); err == nil && n > 0 {
		return n
	}
	return 1_500_000
}

// Case H: a building of 10 × 10 × 20 m (0.1 × 0.1 × 0.2 m in the tunnel), the wind along +x; the speeds and k at
// z/H = 1/16, 1/4 and 1/2 by U_H, and the roughness of the log law fitted to the approaching flow (z0 = 1.07 m)
func TestAIJCaseH(t *testing.T) {
	if !aijWants("H") {
		t.Skip("CFD_AIJ=H")
	}
	const H, UH = 20.0, 3.23
	c := &Cases{
		Buildings: []Building{{Name: "112", Footprint: [][2]float64{{-10, -5}, {0, -5}, {0, 5}, {-10, 5}}, Height: H}},
		Grid:      Grid{X0: -25, Y0: -22.5, Dx: 1.25, Nx: 57, Ny: 37},
		Heights:   []float64{1.25, 5, 10}, Roughness: 1.07, GroundRoughness: aijGround(), CellSize: aijCellSize(0.5), MaxCells: aijCells(),
		Iterations: aijIterations(), Method: os.Getenv("CFD_AIJ_METHOD"),
	}
	uh := inletSpeed(c, H)
	if c.Method == MethodLES {
		// that of the tunnel from z/H = 0.4 to 1.5 (AF_caseH.csv): less than a neutral boundary layer over that roughness has
		c.InletTurbulence = []float64{0.214 * uh, 0.153 * uh, 0.126 * uh}
	}
	cd := aijRun(t, "aij_H", c, 270)
	type pair struct{ p, o []float64 }
	speed, k := make([]pair, 3), make([]pair, 3)
	for _, r := range aijCSV(t, "RS_caseH.csv") {
		z := aijNumber(t, r["z"]) * aijScale
		h := slices.Index(c.Heights, z)
		u, v := aijNumber(t, r["U"]), aijNumber(t, r["V"])
		if h < 0 || u < -999 || v < -999 {
			continue
		}
		x, y := aijNumber(t, r["x"])*aijScale, aijNumber(t, r["y"])*aijScale
		pu, pv := aijAt(c, cd.u, h, x, y), aijAt(c, cd.v, h, x, y)
		if math.IsNaN(pu) || math.IsNaN(pv) {
			continue
		}
		speed[h].p = append(speed[h].p, math.Hypot(pu, pv)/uh)
		speed[h].o = append(speed[h].o, math.Hypot(u, v)/UH)
		if kk := aijNumber(t, r["k"]); kk > -999 {
			if pk := aijAt(c, cd.k, h, x, y); !math.IsNaN(pk) {
				k[h].p = append(k[h].p, pk/(uh*uh))
				k[h].o = append(k[h].o, kk/(UH*UH))
			}
		}
	}
	var all pair
	for h, z := range c.Heights {
		t.Logf("z/H %.4g, speed / U_H: %v", z/H, aijCompare(speed[h].p, speed[h].o, 0.05))
		t.Logf("z/H %.4g, k / U_H²:    %v", z/H, aijCompare(k[h].p, k[h].o, 0.005))
		all.p, all.o = append(all.p, speed[h].p...), append(all.o, speed[h].o...)
	}
	m := aijCompare(all.p, all.o, 0.05)
	t.Logf("all the heights, speed / U_H: %v", m)
	if m.N < 300 || m.Fac2 < 0.8 || m.Hit < 0.6 {
		t.Errorf("case H: %v", m)
	}
}

// Case C: 3 × 3 cubes of 20 m, 20 m apart, the centre one 0, 1 or 2 D high, the wind from 0°, 22.5° and 45° (along
// +x, turning towards -y, so from the north-west: checked against the measurements); the scalar speed at z = 2 m (0.1 D) by the approaching flow at D (z0 = 0.08 m)
func TestAIJCaseC(t *testing.T) {
	if !aijWants("C") {
		t.Skip("CFD_AIJ=C")
	}
	const D, UD = 20.0, 3.654
	rows := aijCSV(t, "RS_caseC.csv")
	only := os.Getenv("CFD_AIJ_C")
	var all struct{ p, o []float64 }
	for _, cb := range []string{"0D", "1D", "2D"} {
		for _, wd := range []string{"0", "22.5", "45"} {
			if only != "" && !slices.Contains(strings.Split(only, ","), cb+":"+wd) {
				continue
			}
			var buildings []Building
			for _, i := range []float64{-1, 0, 1} {
				for _, j := range []float64{-1, 0, 1} {
					height := D
					if i == 0 && j == 0 {
						height = D * float64(cb[0]-'0')
					}
					if height == 0 {
						continue
					}
					x, y := 2*D*i, 2*D*j
					buildings = append(buildings, Building{Name: fmt.Sprintf("b%g_%g", i, j), Height: height,
						Footprint: [][2]float64{{x - D/2, y - D/2}, {x + D/2, y - D/2}, {x + D/2, y + D/2}, {x - D/2, y + D/2}}})
				}
			}
			c := &Cases{Buildings: buildings, Grid: Grid{X0: -32.5, Y0: -32.5, Dx: 1.25, Nx: 53, Ny: 53},
				Heights: []float64{2}, Roughness: 0.08, GroundRoughness: aijGround(), CellSize: aijCellSize(1), MaxCells: aijCells(), Iterations: aijIterations(), Method: os.Getenv("CFD_AIJ_METHOD")}
			name := "aij_C_" + cb + "_" + wd
			cd := aijRun(t, name, c, 270+aijNumber(t, wd))
			ud := inletSpeed(c, D)
			var p, o []float64
			for _, r := range rows {
				if r["WD"] != wd || r["CB"] != cb {
					continue
				}
				x, y := aijNumber(t, r["x"])*aijScale, aijNumber(t, r["y"])*aijScale
				pu, pv := aijAt(c, cd.u, 0, x, y), aijAt(c, cd.v, 0, x, y)
				if math.IsNaN(pu) || math.IsNaN(pv) {
					continue
				}
				p = append(p, math.Hypot(pu, pv)/ud)
				o = append(o, aijNumber(t, r["Vs"])/UD)
			}
			m := aijCompare(p, o, 0.05)
			t.Logf("%s, speed / U_D: %v", name, m)
			all.p, all.o = append(all.p, p...), append(all.o, o...)
		}
	}
	m := aijCompare(all.p, all.o, 0.05)
	t.Logf("case C, all: %v", m)
	// the threshold of case C (docs/cfd_viento.md §14 in osi4iot), a check that a change does not make it worse, not a
	// validation (VDI 3783-9 asks a hit rate of 0.66, which case C does not reach): the nine cases with cells of 1 m give hit 0.31 and
	// FAC2 0.72; the cases at 0° (the streets along the wind) are the hard ones, and cells of 0.5 m only help that
	// of 2 D (hit 0.28 → 0.44) at six times the time
	if m.Fac2 < 0.7 || m.Hit < 0.3 {
		t.Errorf("case C: %v", m)
	}
}
