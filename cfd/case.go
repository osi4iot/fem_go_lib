package cfd

import (
	"bufio"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
)

// domain is the box of a case and its mesh: the background cells (h0, levels of refinement down to the cells of the
// buildings), the box refined around the buildings and the layer refined over the grid where the wind is sampled
type domain struct {
	min, max vec
	n        [3]int  // background cells
	h0       float64 // their size
	levels   int     // h0 / 2^levels is the size on the buildings
	near     [2]vec  // the box around the buildings, refined to levels-1
	layer    [2]vec  // over the grid, up to above the highest height, refined to the level of 2 × cellSize
	layerLvl int
	inside   vec // a point of the air (locationInMesh)
	// over a terrain: the ground of the case, and the layer as the distance from the ground over the grid
	ground    *ground
	layerDist float64
}

// the box of the grid in a frame: its cells' corners turned
func gridBox(g Grid, f frame) (lo, hi [2]float64) {
	lo, hi = [2]float64{math.Inf(1), math.Inf(1)}, [2]float64{math.Inf(-1), math.Inf(-1)}
	half := g.Dx / 2
	for _, c := range [][2]float64{{g.X0 - half, g.Y0 - half}, {g.X0 + float64(g.Nx)*g.Dx - half, g.Y0 - half},
		{g.X0 - half, g.Y0 + float64(g.Ny)*g.Dx - half}, {g.X0 + float64(g.Nx)*g.Dx - half, g.Y0 + float64(g.Ny)*g.Dx - half}} {
		x, y := f.to(c[0], c[1])
		lo = [2]float64{math.Min(lo[0], x), math.Min(lo[1], y)}
		hi = [2]float64{math.Max(hi[0], x), math.Max(hi[1], y)}
	}
	return lo, hi
}

// newDomain sizes a case: the buildings with 5 H in front and at the sides, 15 H behind and 6 H high (Franke et al.,
// COST 732), and the grid inside; the background cells as large as needed for the most cells. Over a terrain, the
// domain leaves room for the ground to go down to the datum gently (a band of 6 times the relief at least, and a flat
// strip at the edges), and starts a background cell under the lowest ground.
func newDomain(c *Cases, f frame, s *solid) domain {
	H := math.Max(s.max[2], 1)
	if c.Terrain != nil {
		H = math.Max(s.tall, 1)
	}
	glo, ghi := gridBox(c.Grid, f)
	d := domain{
		min: vec{math.Min(s.min[0]-5*H, glo[0]), math.Min(s.min[1]-5*H, glo[1]), 0},
		max: vec{math.Max(s.max[0]+15*H, ghi[0]), math.Max(s.max[1]+5*H, ghi[1]), 0},
	}
	zlo, zhi := 0.0, 0.0
	if c.Terrain != nil {
		g := &ground{t: c.Terrain, f: f, datum: c.datum()}
		for k := range 2 {
			g.core[0][k] = math.Min(glo[k], s.min[k]-H)
			g.core[1][k] = math.Max(ghi[k], s.max[k]+H)
		}
		// the relief over the core, from the datum
		relief := 0.0
		const steps = 100
		for j := range steps + 1 {
			for i := range steps + 1 {
				x := g.core[0][0] + float64(i)/steps*(g.core[1][0]-g.core[0][0])
				y := g.core[0][1] + float64(j)/steps*(g.core[1][1]-g.core[0][1])
				ex, ey := f.from(x, y)
				relief = math.Max(relief, math.Abs(g.t.at(ex, ey)-g.datum))
			}
		}
		band, strip := math.Max(2*H, 6*relief), 2*H
		for k := range 2 {
			d.min[k] = math.Min(d.min[k], g.core[0][k]-band-strip)
			d.max[k] = math.Max(d.max[k], g.core[1][k]+band+strip)
			g.min[k], g.max[k] = d.min[k]+strip, d.max[k]-strip
		}
		zlo, zhi = g.span([2]float64{d.min[0], d.min[1]}, [2]float64{d.max[0], d.max[1]})
		d.ground = g
	}
	d.min[2] = zlo
	d.max[2] = math.Max(math.Max(s.max[2]+5*H, zhi+6*H), zhi+2*c.Heights[len(c.Heights)-1]+20)
	// the background: a quarter of the cells of an ordinary case, the rest for the refinements. Not of a higher limit: it
	// would only make the air far away finer
	volume := (d.max[0] - d.min[0]) * (d.max[1] - d.min[1]) * (d.max[2] - d.min[2])
	h0 := math.Cbrt(volume / (0.25 * float64(min(c.MaxCells, backgroundCells))))
	d.levels = 0
	for c.CellSize*math.Pow(2, float64(d.levels)) < h0 && d.levels < 7 {
		d.levels++
	}
	d.h0 = c.CellSize * math.Pow(2, float64(d.levels))
	if d.ground != nil {
		d.min[2] = zlo - d.h0
	}
	for k := range 3 {
		d.n[k] = max(1, int(math.Ceil((d.max[k]-d.min[k])/d.h0)))
		d.max[k] = d.min[k] + float64(d.n[k])*d.h0
	}
	d.near = [2]vec{{s.min[0] - H, s.min[1] - H, d.min[2]}, {s.max[0] + 3*H, s.max[1] + H, s.max[2] + 0.5*H}}
	// the layer of the heights: cells of 2 × cellSize at most, or a fifth of the lowest height
	want := math.Min(2*c.CellSize, math.Max(c.Heights[0]/2, c.CellSize))
	d.layerLvl = 0
	for d.h0/math.Pow(2, float64(d.layerLvl)) > want && d.layerLvl < d.levels {
		d.layerLvl++
	}
	d.layer = [2]vec{{glo[0], glo[1], 0}, {ghi[0], ghi[1], c.Heights[0] + 2*want}}
	d.layerDist = c.Heights[0] + 2*want
	if c.les() {
		lesDomain(c, &d, s)
	}
	d.inside = vec{d.min[0] + 0.37*d.h0, d.min[1] + 0.41*d.h0, d.max[2] - 0.43*d.h0}
	return d
}

// the cells of the case that sizes the background
const backgroundCells = 3_000_000

func (d domain) cells() int { return d.n[0] * d.n[1] * d.n[2] }

const header = `FoamFile { version 2.0; format ascii; class %s; object %s; }
`

func writeFile(dir, name, class, body string) error {
	if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, name), []byte(fmt.Sprintf(header, class, filepath.Base(name))+body), 0o644)
}

func v3(p vec) string { return fmt.Sprintf("(%.4f %.4f %.4f)", p[0], p[1], p[2]) }

// samplePoints is the centres of the grid's cells at each height above the ground in the case, in the order of the
// samples
func samplePoints(c *Cases, f frame, gr *ground) []vec {
	g := c.Grid
	pts := make([]vec, 0, len(c.Heights)*g.Nx*g.Ny)
	for _, h := range c.Heights {
		for j := range g.Ny {
			for i := range g.Nx {
				x, y := f.to(g.X0+float64(i)*g.Dx, g.Y0+float64(j)*g.Dx)
				pts = append(pts, vec{x, y, gr.at(x, y) + h})
			}
		}
	}
	return pts
}

// writeSurface writes triangles as constant/triSurface/<name>.stl
func writeSurface(dir, name string, s *solid) error {
	stl, err := os.Create(filepath.Join(dir, "constant", "triSurface", name+".stl"))
	if err != nil {
		return err
	}
	if err := s.writeSTL(stl, name); err != nil {
		stl.Close()
		return err
	}
	return stl.Close()
}

// MaxTerrainTriangles is the most triangles of the ground of a case
const MaxTerrainTriangles = 500_000

// writeGround writes the ground of a case: terrain.stl over the domain and a little more (the patch terrain), and
// gridGround.stl over the grid (only to refine the cells up to the layer of the heights)
func writeGround(dir string, c *Cases, d domain) error {
	lo, hi := [2]float64{d.min[0] - d.h0, d.min[1] - d.h0}, [2]float64{d.max[0] + d.h0, d.max[1] + d.h0}
	area := (hi[0] - lo[0]) * (hi[1] - lo[1])
	h := math.Max(math.Min(c.Terrain.Dx, d.h0/2), math.Sqrt(2*area/MaxTerrainTriangles))
	if err := writeSurface(dir, "terrain", d.ground.surface(lo, hi, h)); err != nil {
		return err
	}
	glo, ghi := [2]float64{d.layer[0][0], d.layer[0][1]}, [2]float64{d.layer[1][0], d.layer[1][1]}
	area = (ghi[0] - glo[0]) * (ghi[1] - glo[1])
	h = math.Max(math.Min(c.Terrain.Dx, c.CellSize), math.Sqrt(2*area/MaxTerrainTriangles))
	return writeSurface(dir, "gridGround", d.ground.surface(glo, ghi, h))
}

// writeCase writes the case of a direction in dir (its own folder)
func writeCase(dir string, c *Cases, direction float64) (domain, error) {
	f := newFrame(c.Grid, direction)
	s := buildingsIn(c, f)
	d := newDomain(c, f, s)
	for _, sub := range []string{"constant/triSurface", "system", "0"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o755); err != nil {
			return d, err
		}
	}
	if err := writeSurface(dir, "buildings", s); err != nil {
		return d, err
	}
	if d.ground != nil {
		if err := writeGround(dir, c, d); err != nil {
			return d, err
		}
	}
	// the points where the wind is sampled
	pts, err := os.Create(filepath.Join(dir, "system", "points"))
	if err != nil {
		return d, err
	}
	b := bufio.NewWriter(pts)
	b.WriteString("(\n")
	for _, p := range samplePoints(c, f, d.ground) {
		b.WriteString(v3(p))
		b.WriteByte('\n')
	}
	b.WriteString(")\n")
	if err := b.Flush(); err != nil {
		pts.Close()
		return d, err
	}
	if err := pts.Close(); err != nil {
		return d, err
	}
	// the points of the pressures on the walls and roofs, and their function
	facets := ""
	if points, _ := pressurePoints(c); len(points) > 0 {
		var w strings.Builder
		w.WriteString("(\n")
		for _, p := range facetSamplePoints(c, f, d, points) {
			w.WriteString(v3(p))
			w.WriteByte('\n')
		}
		w.WriteString(")\n")
		if err := os.WriteFile(filepath.Join(dir, "system", "facetPoints"), []byte(w.String()), 0o644); err != nil {
			return d, err
		}
		a := newAveraging(c.Iterations)
		facets = facetSample + fmt.Sprintf(facetHistory, historyEvery(c.Iterations)) + fmt.Sprintf(facetMean, a.half(), a.every)
	}
	files := []struct{ name, class, body string }{
		{"system/controlDict", "dictionary", fmt.Sprintf(controlDict, c.Iterations, c.Iterations, newAveraging(c.Iterations).functions(), facets)},
		{"system/blockMeshDict", "dictionary", blockMesh(d)},
		{"system/surfaceFeatureExtractDict", "dictionary", "buildings.stl { extractionMethod extractFromSurface; includedAngle 150; writeObj no; }\n"},
		{"system/snappyHexMeshDict", "dictionary", snappy(c, d)},
		{"system/fvSchemes", "dictionary", fvSchemes},
		{"system/fvSolution", "dictionary", fvSolution},
		{"constant/transportProperties", "dictionary", "transportModel Newtonian; nu 1.5e-05;\n"},
		{"constant/turbulenceProperties", "dictionary", "simulationType RAS; RAS { RASModel kOmegaSST; turbulence on; printCoeffs off; }\n"},
		{"0/include", "dictionary", fmt.Sprintf("flowDir (1 0 0); zDir (0 0 1); Uref 1; Zref %g; z0 uniform %g; d uniform 0; kappa 0.41; Cmu 0.09;\n", RefHeight, c.Roughness)},
	}
	for name, body := range initial(c) {
		files = append(files, struct{ name, class, body string }{"0/" + name, fieldClass(name), body})
	}
	for _, x := range files {
		if err := writeFile(dir, x.name, x.class, x.body); err != nil {
			return d, err
		}
	}
	return d, nil
}

func fieldClass(name string) string {
	if name == "U" {
		return "volVectorField"
	}
	return "volScalarField"
}

func blockMesh(d domain) string {
	corners := []vec{
		{d.min[0], d.min[1], d.min[2]}, {d.max[0], d.min[1], d.min[2]}, {d.max[0], d.max[1], d.min[2]}, {d.min[0], d.max[1], d.min[2]},
		{d.min[0], d.min[1], d.max[2]}, {d.max[0], d.min[1], d.max[2]}, {d.max[0], d.max[1], d.max[2]}, {d.min[0], d.max[1], d.max[2]},
	}
	var v []string
	for _, c := range corners {
		v = append(v, v3(c))
	}
	return fmt.Sprintf(`scale 1;
vertices (%s);
blocks (hex (0 1 2 3 4 5 6 7) (%d %d %d) simpleGrading (1 1 1));
boundary
(
    inlet { type patch; faces ((0 4 7 3)); }
    outlet { type patch; faces ((1 2 6 5)); }
    ground { type wall; faces ((0 3 2 1)); }
    top { type patch; faces ((4 5 6 7)); }
    sides { type patch; faces ((0 1 5 4) (3 7 6 2)); }
);
`, strings.Join(v, " "), d.n[0], d.n[1], d.n[2])
}

func snappy(c *Cases, d domain) string {
	near := d.levels - 1
	if near < 0 {
		near = 0
	}
	// the layer of the heights: a box over a flat ground, the cells near the ground of the grid over a terrain
	layerGeometry := fmt.Sprintf("layer { type searchableBox; min %s; max %s; }", v3(d.layer[0]), v3(d.layer[1]))
	layerRegion := fmt.Sprintf("layer { mode inside; levels ((1E15 %d)); }", d.layerLvl)
	terrain := ""
	if d.ground != nil {
		layerGeometry = "gridGround.stl { type triSurfaceMesh; name gridGround; }\n    terrain.stl { type triSurfaceMesh; name terrain; }"
		layerRegion = fmt.Sprintf("gridGround { mode distance; levels ((%g %d)); }", d.layerDist, d.layerLvl)
		level := min(1, d.levels)
		terrain = fmt.Sprintf(" terrain { level (%d %d); patchInfo { type wall; } }", level, level)
	}
	return fmt.Sprintf(`castellatedMesh true; snap true; addLayers false;
geometry
{
    buildings.stl { type triSurfaceMesh; name buildings; }
    near { type searchableBox; min %s; max %s; }
    %s
}
castellatedMeshControls
{
    maxLocalCells %d; maxGlobalCells %d; minRefinementCells 10; nCellsBetweenLevels 3; maxLoadUnbalance 0.1;
    features ( { file "buildings.eMesh"; level %d; } );
    refinementSurfaces { buildings { level (%d %d); patchInfo { type wall; } }%s }
    resolveFeatureAngle 30;
    refinementRegions { near { mode inside; levels ((1E15 %d)); } %s }
    locationInMesh %s;
    allowFreeStandingZoneFaces true;
}
snapControls { nSmoothPatch 3; tolerance 2.0; nSolveIter 50; nRelaxIter 5; nFeatureSnapIter 10; implicitFeatureSnap false; explicitFeatureSnap true; multiRegionFeatureSnap false; }
addLayersControls { relativeSizes true; layers {} expansionRatio 1.2; finalLayerThickness 0.3; minThickness 0.1; nGrow 0; featureAngle 60; nRelaxIter 3; nSmoothSurfaceNormals 1; nSmoothNormals 3; nSmoothThickness 10; maxFaceThicknessRatio 0.5; maxThicknessToMedialRatio 0.3; minMedialAxisAngle 90; nBufferCellsNoExtrude 0; nLayerIter 50; }
meshQualityControls
{
    maxNonOrtho 65; maxBoundarySkewness 20; maxInternalSkewness 4; maxConcave 80; minVol 1e-13; minTetQuality 1e-15;
    minArea -1; minTwist 0.02; minDeterminant 0.001; minFaceWeight 0.05; minVolRatio 0.01; minTriangleTwist -1;
    nSmoothScale 4; errorReduction 0.75; relaxed { maxNonOrtho 75; }
}
mergeTolerance 1e-6;
`, v3(d.near[0]), v3(d.near[1]), layerGeometry, c.MaxCells, c.MaxCells, d.levels, d.levels, d.levels, terrain,
		near, layerRegion, v3(d.inside))
}

const controlDict = `application simpleFoam; startFrom latestTime; startTime 0; stopAt endTime; endTime %d; deltaT 1;
writeControl timeStep; writeInterval %d; purgeWrite 1; writeFormat binary; writePrecision 8; timeFormat general;
runTimeModifiable false;
functions
{
%s    gridSample
    {
        type sets; libs (sampling); writeControl writeTime; interpolationScheme cellPoint; setFormat raw; fields (U k);
        sets { grid { type cloud; axis xyz; points #include "points"; } }
    }
%s}
`

// facetSample samples the pressure outside the walls and roofs (pressure.go)
const facetSample = `    facetSample
    {
        type sets; libs (sampling); writeControl writeTime; interpolationScheme cellPoint; setFormat raw; fields (p);
        sets { facets { type cloud; axis xyz; points #include "facetPoints"; } }
    }
`

// facetHistory samples the same pressures along the iterations: how much they swing around their mean (steady.go). It is another function because facetSample has to write at the last iteration, which is any
// one when the case converges
const facetHistory = `    facetHistory
    {
        type sets; libs (sampling); writeControl timeStep; writeInterval %d; interpolationScheme cellPoint; setFormat raw; fields (p);
        sets { facets { type cloud; axis xyz; points #include "facetPoints"; } }
    }
`

// facetMean samples the mean of the pressures (steady.go): halfway and at the end of the average, which tells how much it
// still moves
const facetMean = `    facetMean
    {
        type sets; libs (sampling); timeStart %d; writeControl timeStep; writeInterval %d; interpolationScheme cellPoint; setFormat raw; fields (pMean);
        sets { facets { type cloud; axis xyz; points #include "facetPoints"; } }
    }
`

const fvSchemes = `ddtSchemes { default steadyState; }
gradSchemes { default Gauss linear; grad(U) cellLimited Gauss linear 1; }
divSchemes { default none; div(phi,U) bounded Gauss linearUpwind grad(U); div(phi,k) bounded Gauss upwind; div(phi,omega) bounded Gauss upwind; div((nuEff*dev2(T(grad(U))))) Gauss linear; }
laplacianSchemes { default Gauss linear limited corrected 0.5; }
interpolationSchemes { default linear; }
snGradSchemes { default limited corrected 0.5; }
wallDist { method meshWave; }
`

const fvSolution = `solvers
{
    p { solver GAMG; smoother GaussSeidel; tolerance 1e-6; relTol 0.1; }
    "(U|k|omega)" { solver smoothSolver; smoother symGaussSeidel; tolerance 1e-6; relTol 0.1; }
}
SIMPLE { nNonOrthogonalCorrectors 0; consistent yes; residualControl { p 1e-4; U 1e-5; "(k|omega)" 1e-5; } }
relaxationFactors { equations { U 0.9; ".*" 0.9; } }
`

// initial is the fields at the start: the profile of the atmospheric boundary layer at the inlet, the walls rough
// on the ground (and the terrain) and smooth on the buildings
func initial(c *Cases) map[string]string {
	z0 := c.Roughness
	if c.GroundRoughness > 0 {
		z0 = c.GroundRoughness
	}
	fields := initialFields(z0)
	if c.Terrain != nil {
		for name, body := range fields {
			fields[name] = strings.ReplaceAll(body, " ground {", ` "(ground|terrain)" {`)
		}
	}
	return fields
}

func initialFields(z0 float64) map[string]string {
	return map[string]string{
		"U": `dimensions [0 1 -1 0 0 0 0]; internalField uniform (1 0 0);
boundaryField
{
    inlet { type atmBoundaryLayerInletVelocity; #include "include" value uniform (1 0 0); }
    outlet { type inletOutlet; inletValue uniform (0 0 0); value uniform (1 0 0); }
    ground { type noSlip; }
    buildings { type noSlip; }
    top { type slip; }
    sides { type slip; }
}
`,
		"p": `dimensions [0 2 -2 0 0 0 0]; internalField uniform 0;
boundaryField { inlet { type zeroGradient; } outlet { type fixedValue; value uniform 0; } ground { type zeroGradient; } buildings { type zeroGradient; } top { type slip; } sides { type slip; } }
`,
		"k": `dimensions [0 2 -2 0 0 0 0]; internalField uniform 0.01;
boundaryField { inlet { type atmBoundaryLayerInletK; #include "include" value uniform 0.01; } outlet { type inletOutlet; inletValue uniform 0.01; value uniform 0.01; } ground { type kqRWallFunction; value uniform 0.01; } buildings { type kqRWallFunction; value uniform 0.01; } top { type slip; } sides { type slip; } }
`,
		"omega": `dimensions [0 0 -1 0 0 0 0]; internalField uniform 0.1;
boundaryField { inlet { type atmBoundaryLayerInletOmega; #include "include" value uniform 0.1; } outlet { type inletOutlet; inletValue uniform 0.1; value uniform 0.1; } ground { type omegaWallFunction; value uniform 0.1; } buildings { type omegaWallFunction; value uniform 0.1; } top { type slip; } sides { type slip; } }
`,
		"nut": fmt.Sprintf(`dimensions [0 2 -1 0 0 0 0]; internalField uniform 0;
boundaryField { inlet { type calculated; value uniform 0; } outlet { type calculated; value uniform 0; } ground { type atmNutkWallFunction; z0 uniform %g; value uniform 0; } buildings { type nutkWallFunction; value uniform 0; } top { type calculated; value uniform 0; } sides { type calculated; value uniform 0; } }
`, z0),
	}
}
