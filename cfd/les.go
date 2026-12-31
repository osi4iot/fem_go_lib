package cfd

import (
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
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
	// the step, in the time that the wind at the top of the buildings takes along a cell
	lesStep = 0.4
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
	case c.Terrain != nil:
		return errors.New("the transient cases (les) are on a flat ground, without a terrain")
	case c.Pressures != nil:
		return errors.New("the transient cases (les) do not give the pressures yet: they are not checked")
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

func newLESPlan(c *Cases, d domain, s *solid) lesPlan {
	top := math.Max(s.max[2], RefHeight)
	dt := lesStep * c.CellSize / math.Max(1, logWind(c.Roughness, top))
	start := int(math.Ceil(lesStart * (d.max[0] - d.min[0]) / dt))
	n := int(math.Ceil(lesAverage * s.max[2] / dt))
	return lesPlan{dt: dt, start: start, end: start + n}
}

// logWind is the speed of the neutral profile at a height, with 1 m/s at 10 m
func logWind(z0, z float64) float64 {
	return math.Log((math.Max(z, 0)+z0)/z0) / math.Log((RefHeight+z0)/z0)
}

// lesDomain refines what the steady case leaves coarse: the way of the eddies from the inlet to the buildings, and the
// air between the buildings up to a little over them
func lesDomain(d *domain, s *solid) {
	d.near[0][0] = d.min[0] - 1
	d.layer[1][2] = math.Max(d.layer[1][2], 1.15*s.max[2])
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
	H, plan := s.max[2], newLESPlan(c, d, s)
	mapped := func(name, field string) string {
		return fmt.Sprintf("%s { type mappedFile; mapMethod planar; fieldTable %s; }", name, field)
	}
	// the synthetic turbulence (a digital filter, forward in time) on a grid of its own over the inlet. Its lengths, of u,
	// v and w along the wind, across and in height, by the height of the buildings: 1.5 H along it for u
	inlet := fmt.Sprintf("type turbulentDigitalFilterInlet; n (%d %d); L (%g %g %g %g %g %g %g %g %g); %s %s Ubulk 1; fsm true; kernelType Gaussian; variant digitalFilter; value uniform (1 0 0);",
		max(2, d.n[1]), max(2, 2*d.n[2]), 1.5*H, 0.75*H, 0.45*H, 0.5*H, 0.5*H, 0.3*H, 0.5*H, 0.3*H, 0.3*H, mapped("mean", "U"), mapped("R", "R"))
	files := []struct{ name, class, body string }{
		{"0/U", "volVectorField", fmt.Sprintf(`dimensions [0 1 -1 0 0 0 0]; internalField uniform (1 0 0);
boundaryField { inlet { %s } outlet { type inletOutlet; inletValue uniform (0 0 0); value uniform (1 0 0); } ground { type noSlip; } buildings { type noSlip; } top { type slip; } sides { type slip; } }
`, inlet)},
		{"0/nut", "volScalarField", fmt.Sprintf(`dimensions [0 2 -1 0 0 0 0]; internalField uniform 0;
boundaryField { ground { type atmNutUWallFunction; z0 uniform %g; value uniform 0; } buildings { type nutUSpaldingWallFunction; value uniform 0; } "(inlet|outlet|top|sides)" { type calculated; value uniform 0; } }
`, z0)},
		{"constant/turbulenceProperties", "dictionary", "simulationType LES; LES { LESModel WALE; turbulence on; printCoeffs off; delta cubeRootVol; cubeRootVolCoeffs { deltaCoeff 1; } }\n"},
		{"system/fvSchemes", "dictionary", lesSchemes},
		{"system/fvSolution", "dictionary", lesSolution},
		// WALE divides by zero in a uniform wind: the initial one is the profile
		{"system/setExprFieldsDict", "dictionary", fmt.Sprintf("expressions ( U { field U; dimensions [0 1 -1 0 0 0 0]; expression #{ vector(%.6g*log((pos().z()+%g)/%g), 0, 0) #}; } );\n",
			1/math.Log((RefHeight+c.Roughness)/c.Roughness), c.Roughness, c.Roughness)},
		{"system/controlDict", "dictionary", fmt.Sprintf(lesControl, float64(plan.end)*plan.dt, plan.dt, plan.end, (float64(plan.start)-0.5)*plan.dt)},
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
