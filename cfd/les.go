package cfd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// MethodLES is a transient case (pimpleFoam, WALE) whose wind is averaged in time, instead of the steady RANS one: about an
// hour of 8 cores for each direction of nine buildings. In the AIJ case C at 0° its mean wind has a hit rate of 0.70 to
// 0.78 (the steady one 0.26 to 0.39), but the mean of |u|, which is what the tunnel says it measured, is 21 to 33 % too
// high: not validated (docs/cfd_viento.md §14 of OSI4IOT)
const MethodLES = "les"

// the turbulence of the inlet, by u*: that of a neutral boundary layer (the tunnel of the AIJ case C has 2.7 to 3 u*
// along the wind, and only that was measured: the lateral and vertical ones, and the lengths, are assumed)
const (
	lesSigmaU, lesSigmaV, lesSigmaW = 2.5, 1.9, 1.4
	// its times, in the time that the wind at 10 m takes along the domain (the start, thrown away) and along the
	// tallest building (the average)
	lesStart, lesAverage = 1.5, 120.0
	// the size of the eddies of the inlet, by the height of the buildings (smaller ones die on the way), and what the scale
	// of their strength is by the root of their size (m)
	lesEddy, lesEddyScale = 2.5, 0.72
	// the step, in the time that the wind at the top of the buildings takes along a cell
	lesStep = 0.4
	// that step is tried on a few steps, and changed so that the largest Courant number is about 1: in 8 cases of the AIJ
	// that of the steps 20 to 60 was within 25 % of the mean of the whole calculation
	lesTrial, lesTrialFrom = 60, 20
	// the steps of the start, and their length by the first one
	lesFirst, lesFirstStep    = 10, 0.25
	lesLeastStep, lesMostStep = 0.4, 1.25 // of the first one
	// the pressures are sampled every so many steps, or more so as not to pass so many samples or values
	lesSampleSteps, lesMostSamples, lesMostValues = 5, 2000, 20_000_000
)

func (c *Cases) les() bool { return c.Method == MethodLES }

// checkMethod checks how the cases are calculated
func (c *Cases) checkMethod() error {
	switch {
	case c.Method == "" && len(c.InletTurbulence) > 0:
		return fmt.Errorf("the turbulence of the inlet (inletTurbulence) is of the transient cases (method %q)", MethodLES)
	case c.Method == "":
		return nil
	case c.Method != MethodLES:
		return fmt.Errorf("the method is none (steady) or %q (transient), not %q", MethodLES, c.Method)
	case len(c.InletTurbulence) != 0 && len(c.InletTurbulence) != 3:
		return errors.New("the turbulence of the inlet is three numbers: the rms along the wind, across it and vertical, by the speed at 10 m")
	}
	for _, x := range c.InletTurbulence {
		if !(x > 0 && x <= 1) {
			return fmt.Errorf("the turbulence of the inlet is over 0 and up to 1, by the speed at 10 m, not %g", x)
		}
	}
	return nil
}

// lesTurbulence is the rms of the wind of the inlet along it, across and vertical, and its shear stress −u'w', with 1 m/s
// at 10 m
func lesTurbulence(c *Cases) (su, sv, sw, shear float64) {
	ustar := 0.41 / math.Log((RefHeight+c.Roughness)/c.Roughness)
	su, sv, sw = lesSigmaU*ustar, lesSigmaV*ustar, lesSigmaW*ustar
	if t := c.InletTurbulence; len(t) == 3 {
		su, sv, sw = t[0], t[1], t[2]
	}
	// a little turbulence over a rough ground: the stress may not pass what the rms allow
	return su, sv, sw, math.Min(ustar*ustar, 0.7*su*sw)
}

// lesPlan is the times of a transient case, s with 1 m/s at 10 m
type lesPlan struct {
	dt         float64
	start, end int // the first step of the average, and the last one
}

// scaled is the same times with another step
func (p lesPlan) scaled(factor float64) lesPlan {
	steps := func(n int) int { return int(math.Ceil(float64(n)/factor - 1e-9)) }
	start := steps(p.start)
	return lesPlan{dt: p.dt * factor, start: start, end: start + steps(p.end-p.start)}
}

// sampleEvery is how many steps apart the pressures of some points are sampled
func (p lesPlan) sampleEvery(points int) int {
	most := max(200, min(lesMostSamples, lesMostValues/max(1, points)))
	return max(lesSampleSteps, (p.end-p.start+most-1)/most)
}

// control is the controlDict of the case, which samples the pressures of some points
func (p lesPlan) control(points int) string {
	pressures := ""
	if points > 0 {
		pressures = fmt.Sprintf(lesPressures, (float64(p.start)+0.5)*p.dt, p.sampleEvery(points))
	}
	return fmt.Sprintf(lesControl, float64(p.end)*p.dt, p.dt, p.end, (float64(p.start)-0.5)*p.dt, pressures)
}

// trial is the controlDict of the few steps that try the time step: they write nothing
func (p lesPlan) trial() string {
	return fmt.Sprintf(`application pimpleFoam; startFrom startTime; startTime 0; stopAt endTime; endTime %.10g; deltaT %.10g;
writeControl timeStep; writeInterval %d; writeFormat binary; writePrecision 8; timeFormat general;
runTimeModifiable false; libs (atmosphericModels);
`, lesTrial*p.dt, p.dt, 1000*lesTrial)
}

// first is the controlDict of the steps of the start (startLES)
func (p lesPlan) first() string {
	dt := lesFirstStep * p.dt
	return fmt.Sprintf(`application pimpleFoam; startFrom startTime; startTime 0; stopAt endTime; endTime %.10g; deltaT %.10g;
writeControl timeStep; writeInterval %d; writeFormat binary; writePrecision 16; timeFormat general;
runTimeModifiable false; libs (atmosphericModels);
`, lesFirst*dt, dt, lesFirst)
}

// lesFirstSchemes are those of the start: of the first order, whose matrix has a positive diagonal whatever the flow is
var lesFirstSchemes = strings.NewReplacer("default backward;", "default Euler;", "Gauss LUST grad(U)", "Gauss upwind").Replace(lesSchemes)

// startLES takes a few short steps of the first order and leaves the wind that they give as the initial one. The profile
// of setExprFields blows through the buildings: the air that enters a cell beside a wall has no way out, and with LUST the
// diagonal of the matrix of U may then be zero or negative (pimpleFoam stopped in its first step, by a division by zero).
// The flux of the steps taken is conserved.
func startLES(ctx context.Context, dir string, command func(context.Context, string, io.Writer, string, ...string) error, step []string,
	plan lesPlan, direction float64, opt Options) error {
	for name, body := range map[string]string{"system/controlDict": plan.first(), "system/fvSchemes": lesFirstSchemes} {
		if err := writeFile(dir, name, "dictionary", body); err != nil {
			return err
		}
	}
	name := filepath.Join(dir, "log.start")
	f, err := os.Create(name)
	if err != nil {
		return err
	}
	err = command(ctx, dir, f, step[0], step[1:]...)
	f.Close()
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return toolError(direction, step[0], name, err, opt.MemoryMB)
	}
	if err := asInitial(dir); err != nil {
		return fmt.Errorf("direction %g°: the start of the transient case: %w", direction, err)
	}
	for name, body := range map[string]string{"system/controlDict": plan.trial(), "system/fvSchemes": lesSchemes} {
		if err := writeFile(dir, name, "dictionary", body); err != nil {
			return err
		}
	}
	return nil
}

// asInitial moves the fields of the last time written to the time 0, in the folder of each process, or in that of the case
// when there is only one
func asInitial(dir string) error {
	parts, _ := filepath.Glob(filepath.Join(dir, "processor*"))
	if len(parts) == 0 {
		parts = []string{dir}
	}
	for _, part := range parts {
		entries, err := os.ReadDir(part)
		if err != nil {
			return err
		}
		last, at := "", 0.0
		for _, e := range entries {
			if t, err := strconv.ParseFloat(e.Name(), 64); err == nil && e.IsDir() && t > at {
				last, at = e.Name(), t
			}
		}
		if last == "" {
			return fmt.Errorf("%s has no fields", filepath.Base(part))
		}
		for _, field := range []string{"U", "p", "phi", "nut"} {
			if err := os.Rename(filepath.Join(part, last, field), filepath.Join(part, "0", field)); err != nil {
				return err
			}
		}
		if err := os.RemoveAll(filepath.Join(part, last)); err != nil {
			return err
		}
	}
	return nil
}

var courantLine = regexp.MustCompile(`(?m)^Courant Number mean: \S+ max: (\S+)`)

// courant is the largest Courant number of the steps of a log after some of them: its mean and its peak (0: not told)
func courant(path string, from int) (mean, peak float64) {
	data, _ := os.ReadFile(path)
	n := 0
	for k, m := range courantLine.FindAllSubmatch(data, -1) {
		x, err := strconv.ParseFloat(string(m[1]), 64)
		if k <= from || err != nil || !finite(x) { // the first one is told before the steps
			continue
		}
		n, mean, peak = n+1, mean+x, math.Max(peak, x)
	}
	if n > 0 {
		mean /= float64(n)
	}
	return mean, peak
}

// stepFactor is what the first time step is multiplied by, for the Courant number of its trial
func stepFactor(co float64) float64 {
	if !(co > 0) {
		return 1
	}
	return math.Min(lesMostStep, math.Max(lesLeastStep, 1/co))
}

// lesHeight is the height of the tallest building: over its base on a terrain
func lesHeight(c *Cases, s *solid) float64 {
	if c.Terrain != nil {
		return math.Max(s.tall, 1)
	}
	return s.max[2]
}

func newLESPlan(c *Cases, d domain, s *solid) lesPlan {
	top := math.Max(s.max[2], RefHeight)
	dt := lesStep * c.CellSize / math.Max(1, logWind(c.Roughness, top))
	start := int(math.Ceil(lesStart * (d.max[0] - d.min[0]) / dt))
	n := int(math.Ceil(lesAverage * lesHeight(c, s) / dt))
	return lesPlan{dt: dt, start: start, end: start + n}
}

// logWind is the speed of the neutral profile at a height, with 1 m/s at 10 m
func logWind(z0, z float64) float64 {
	return math.Log((math.Max(z, 0)+z0)/z0) / math.Log((RefHeight+z0)/z0)
}

// lesDomain refines what the steady case leaves coarse: the way of the eddies from the inlet to the buildings, and the
// air between the buildings up to a little over them
func lesDomain(c *Cases, d *domain, s *solid) {
	d.near[0][0] = d.min[0] - 1
	d.layer[1][2] = math.Max(d.layer[1][2], 1.15*s.max[2])
	d.layerDist = math.Max(d.layerDist, 1.15*lesHeight(c, s))
}

// lesInlet is the mean wind and the Reynolds stresses at the inlet, a column of points at four places across
func lesInlet(c *Cases, d domain) map[string]string {
	su, sv, sw, shear := lesTurbulence(c)
	var heights []float64
	for z := d.min[2] - d.h0; z < d.max[2]+2*d.h0; {
		heights = append(heights, z)
		if z < 0 {
			z = 0
		} else {
			z = math.Max(1.25*z, z+0.5)
		}
	}
	stress := fmt.Sprintf("(%.6g 0 %.6g %.6g 0 %.6g)", sq(su), -shear, sq(sv), sq(sw))
	var points, wind, stresses []string
	across := d.max[1] - d.min[1]
	for _, y := range []float64{d.min[1] - 1, d.min[1] + across/3, d.min[1] + 2*across/3, d.max[1] + 1} {
		for _, z := range heights {
			points = append(points, v3(vec{d.min[0], y, z}))
			wind = append(wind, fmt.Sprintf("(%.5f 0 0)", logWind(c.Roughness, z)))
			stresses = append(stresses, stress)
		}
	}
	list := func(v []string) string { return fmt.Sprintf("%d\n(\n%s\n)\n", len(v), strings.Join(v, "\n")) }
	return map[string]string{"points": list(points), "0/U": list(wind), "0/R": list(stresses)}
}

// writeLES writes what a transient case has instead of the steady one (after writeCase), for some processes
func writeLES(dir string, c *Cases, d domain, s *solid, processes int) error {
	for _, name := range []string{"k", "omega", "include"} {
		if err := os.Remove(filepath.Join(dir, "0", name)); err != nil {
			return err
		}
	}
	for name, body := range lesInlet(c, d) {
		// the lists of the inlet have no header
		path := filepath.Join(dir, "constant", "boundaryData", "inlet", name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			return err
		}
	}
	z0 := c.Roughness
	if c.GroundRoughness > 0 {
		z0 = c.GroundRoughness
	}
	H, plan := lesHeight(c, s), newLESPlan(c, d, s)
	mapped := func(name, field string) string {
		return fmt.Sprintf("%s { type mappedFile; mapMethod planar; fieldTable %s; }", name, field)
	}
	// the synthetic turbulence: eddies without divergence, and with a constant flux (DFSEM). Those of a digital filter
	// (turbulentDigitalFilterInlet) give as good a wind, but its flux changes at each step and pushes all the air at once:
	// the pressures swung 20 times too much. The scale is that with which the variance at the inlet is that of R,
	// measured with eddies of 24 to 80 m (10 to 20 % below it)
	eddy := lesEddy * H
	inlet := fmt.Sprintf("type turbulentDFSEMInlet; delta %g; nCellPerEddy 1; d 1; scale %.6g; L uniform %g; %s %s value uniform (1 0 0);",
		3*eddy, lesEddyScale/math.Sqrt(eddy), eddy, mapped("U", "U"), mapped("R", "R"))
	lowest := 0.0
	if d.ground != nil {
		lowest = d.min[2] + d.h0
	}
	files := []struct{ name, class, body string }{
		{"0/U", "volVectorField", fmt.Sprintf(`dimensions [0 1 -1 0 0 0 0]; internalField uniform (1 0 0);
boundaryField { inlet { %s } outlet { type inletOutlet; inletValue uniform (0 0 0); value uniform (1 0 0); } "(ground|terrain)" { type noSlip; } buildings { type noSlip; } top { type slip; } sides { type slip; } }
`, inlet)},
		{"0/nut", "volScalarField", fmt.Sprintf(`dimensions [0 2 -1 0 0 0 0]; internalField uniform 0;
boundaryField { "(ground|terrain)" { type atmNutUWallFunction; z0 uniform %g; value uniform 0; } buildings { type nutUSpaldingWallFunction; value uniform 0; } "(inlet|outlet|top|sides)" { type calculated; value uniform 0; } }
`, z0)},
		{"constant/turbulenceProperties", "dictionary", "simulationType LES; LES { LESModel WALE; turbulence on; printCoeffs off; delta cubeRootVol; cubeRootVolCoeffs { deltaCoeff 1; } }\n"},
		{"system/fvSchemes", "dictionary", lesSchemes},
		{"system/fvSolution", "dictionary", lesSolution},
		// WALE divides by zero in a uniform wind: the initial one is the profile, from the lowest ground
		{"system/setExprFieldsDict", "dictionary", fmt.Sprintf("expressions ( U { field U; dimensions [0 1 -1 0 0 0 0]; expression #{ vector(%.6g*log((mag(pos().z()-(%g))+%g)/%g), 0, 0) #}; } );\n",
			1/math.Log((RefHeight+c.Roughness)/c.Roughness), lowest, c.Roughness, c.Roughness)},
		{"system/controlDict", "dictionary", plan.trial()},
		{"system/decomposeParDict", "dictionary", fmt.Sprintf("numberOfSubdomains %d; method scotch;\n", processes)},
	}
	for _, x := range files {
		if err := writeFile(dir, x.name, x.class, x.body); err != nil {
			return err
		}
	}
	return nil
}

// lesSteps is the tools that calculate a transient case once it is meshed
func lesSteps(processes int) [][]string {
	if processes < 2 {
		return [][]string{{"setExprFields"}, {"pimpleFoam"}}
	}
	// not bound to the cores: Open MPI starts at the first one of the machine in every container, and two of them on it
	// shared the same cores, at half the speed; and the CPUs of a container may be more than the cores (hyper-threading),
	// which it refuses otherwise
	return [][]string{{"setExprFields"}, {"decomposePar"},
		{"mpirun", "--bind-to", "none", "--oversubscribe", "-np", fmt.Sprint(processes), "pimpleFoam", "-parallel"}}
}

// solverProgress passes the output of simpleFoam or pimpleFoam on, and tells each iteration or step, and each tenth of them
// with the time left: a direction takes about an hour
type solverProgress struct {
	w     io.Writer
	tell  func(done int, left time.Duration)
	each  func(n int)
	steps int
	begin time.Time
	n     int
	line  []byte // the line not ended yet
}

func (p *solverProgress) Write(data []byte) (int, error) {
	for _, b := range data {
		if b != '\n' {
			if len(p.line) < 8 {
				p.line = append(p.line, b)
			}
			continue
		}
		if strings.HasPrefix(string(p.line), "Time = ") {
			p.n++
			if p.each != nil {
				p.each(p.n)
			}
			if tenth := p.n * 10 / p.steps; tenth > (p.n-1)*10/p.steps && tenth < 10 {
				p.tell(tenth*10, time.Duration(float64(time.Since(p.begin))*float64(p.steps-p.n)/float64(p.n)))
			}
		}
		p.line = p.line[:0]
	}
	return p.w.Write(data)
}

var lesTime = regexp.MustCompile(`(?m)^Time = `)

// lesRun is how many steps a transient case took, and whether it reached its end
func lesRun(path string, plan lesPlan) (steps int, done bool, residual float64) {
	_, _, residual = solverRun(path)
	data, _ := os.ReadFile(path)
	steps = len(lesTime.FindAllIndex(data, -1))
	return steps, steps >= plan.end, residual
}

const lesControl = `application pimpleFoam; startFrom latestTime; startTime 0; stopAt endTime; endTime %.10g; deltaT %.10g;
writeControl timeStep; writeInterval %d; purgeWrite 1; writeFormat binary; writePrecision 8; timeFormat general;
runTimeModifiable false; libs (atmosphericModels);
functions
{
    average
    {
        type fieldAverage; libs (fieldFunctionObjects); timeStart %.10g; writeControl writeTime;
        fields ( U { mean on; prime2Mean on; base time; } );
    }
    gridSample
    {
        type sets; libs (sampling); writeControl writeTime; interpolationScheme cellPoint; setFormat raw; fields (UMean UPrime2Mean);
        sets { grid { type cloud; axis xyz; points #include "points"; } }
    }
%s}
`

// lesPressures samples the pressure outside the walls and roofs along the average (lespressure.go), all in one file
const lesPressures = `    facetSeries
    {
        type probes; libs (sampling); timeStart %.10g; writeControl timeStep; writeInterval %d; interpolationScheme cellPoint; fixedLocations true;
        fields (p); probeLocations #include "facetPoints";
    }
`

const lesSchemes = `ddtSchemes { default backward; }
gradSchemes { default Gauss linear; }
divSchemes { default none; div(phi,U) Gauss LUST grad(U); div((nuEff*dev2(T(grad(U))))) Gauss linear; }
laplacianSchemes { default Gauss linear limited corrected 0.5; }
interpolationSchemes { default linear; }
snGradSchemes { default limited corrected 0.5; }
wallDist { method meshWave; }
`

const lesSolution = `solvers
{
    p { solver GAMG; smoother DICGaussSeidel; coarsestLevelCorr { solver PBiCGStab; preconditioner DIC; tolerance 1e-9; relTol 0.05; } tolerance 1e-6; relTol 0.05; }
    pFinal { $p; relTol 0.01; }
    "(U|UFinal)" { solver smoothSolver; smoother symGaussSeidel; tolerance 1e-7; relTol 0.01; }
}
PIMPLE { nOuterCorrectors 1; nCorrectors 2; nNonOrthogonalCorrectors 0; }
`
