# fem_go_lib

A finite element library in Go: bars, trusses, frames, shells, membranes and cables, 2D, axisymmetric and 3D continuum,
mixed in one model; linear and nonlinear static analyses (corotational, plasticity, large strains, arc length,
buckling and imperfections), modal, harmonic, transient (implicit and explicit), response spectrum, thermal and
thermomechanical analyses, and contact (penalty and dual mortar, with friction and wear).

It is the solver of the [OSI4IOT](https://github.com/osi4iot/osi4iot) platform, where the Function nodes use it as
`go.fem` and the AI agents through `fem_solver`.

## Packages

| Package | What it has |
|---|---|
| [`fem`](fem) | the model (JSON), its validation, the elements, materials and analyses, the results, the structure of a 3D scene (`FromScene`), and the files of the postprocess of GiD (`WriteGiD`) |
| [`femmodel`](femmodel) | a model read from its file (JSON or GiD) or meshed from a geometry (a scene, or a CAD file with [Gmsh](https://gmsh.info), run as a program of its own), parted into its mesh and its data, with its drawing, its summary and its problems, without calculating it |
| [`gidmodel`](gidmodel) | the model of `fem` from the mesh, the groups and the data tree that the problemtype of GiD writes |
| [`results`](results) | sets of FEM results as Parquet files with a `manifest.json` (format 3): written from the results of `fem` (`ToViewer`), from the files of GiD (`.post.msh` and `.post.res`, also several meshes of bars, shells and solids in one model, with a `<project>.states.json` that says the variables of each analysis or step and the names of the load states) or checked when another program wrote them; their content (load cases, modes, histories, sequences, spectra, combinations) and the variables of the states computed together, with the values between them interpolated |
| [`hydro`](hydro) | floods in two dimensions on the grid of a terrain: the local inertial formulation of the shallow water equations (Bates, Horritt and Fewtrell 2010, with the weighting θ of de Almeida et al. 2012, as LISFLOOD-FP), explicit and robust when cells wet and dry; Manning's friction by cell, rain over the cells, hydrographs of inflows at cells, closed, free and water level edges; the depth and velocity at the times asked, the greatest depth and speed, the arrival of the water and the balance of the volumes; and the results as the geo sets of OSI4IOT (`WriteGeoSets`) |
| [`wind`](wind) | the wind over a terrain by a mass-consistent model (Sherman 1978, as WindNinja): the wind of some stations spread with the logarithmic profile of the roughness, then corrected as little as possible to conserve the mass over the relief (a Poisson equation of a Lagrange multiplier with a vertical weight, by trilinear hexahedra on a mesh that follows the terrain, solved by conjugate gradients preconditioned by columns); the speed-up over the crests and the channelling in the valleys, not the wakes; the wind at the heights asked, at each time, and as a geo set of OSI4IOT (`WriteGeoSet`) |
| [`cfd`](cfd) | the wind around buildings with OpenFOAM, run as separate processes (`openfoam <tool>`, not linked): for each direction a steady RANS case (simpleFoam, k-ω SST, a neutral atmospheric boundary layer at the inlet, rough ground and walls with wall functions; the ground between the buildings drawn may be smoother than that around, `groundRoughness`); flat or sloped and curved roofs (`roof`: the shapes of OpenStreetMap), whose slopes keep their own pressures, as the surfaces of the scenes named in `pressures` (shells with air on both sides take the difference of their two sides); a flat ground or a terrain (`terrain`, a grid of elevations: the buildings stand on it, and it goes smoothly to a flat plain towards the edges of the domain) meshed by snappyHexMesh around the buildings (footprints extruded to their heights, or closed surfaces such as those of a scene glb: `fem.ReadSceneMeshes`), with 1 m/s at 10 m; the wind of each time is the mix of the two directions next to its own, times its speed. The cases are kept by the hash of what determines them, so a new forecast only mixes them; `MakeMesh` gives the mesh of a direction as OpenFOAM calculates it, to draw it, without calculating; the wind at the heights asked over a grid, as a geo set of OSI4IOT (`WriteGeoSet`); `method: "les"` calculates each direction as a transient case averaged in time (pimpleFoam, WALE, synthetic turbulence at the inlet; hours of several cores, one direction at a time, flat ground, no pressures; `inletTurbulence` gives the measured turbulence of the wind that arrives, otherwise that of a neutral boundary layer over the roughness); checked against wind tunnel tests of the AIJ (cases H and C, `cfd/aij_test.go`, `CFD_AIJ=H,C`). |
| [`geoset`](geoset) | the geo sets of OSI4IOT ("osi4iot-geo" 1): a manifest and the Parquet files of the times of a grid, which `hydro`, `wind` and `cfd` write |

The format of the sets is described in Spanish in
[`docs/formato_resultados_fem.md`](https://github.com/osi4iot/osi4iot/blob/master/docs/formato_resultados_fem.md) of OSI4IOT.

## GiD

`fem.WriteGiD(model, result, msh, res)` writes the mesh and the results of an analysis as the text files of the
postprocess of [GiD](https://www.gidsimulation.com), `<project>.post.msh` and `<project>.post.res`, which GiD opens with
Files ▸ Open in its postprocess (and `results.ProcessGiDFiles` reads back):

- the mesh: one mesh of each type of element, named as it (`FRAME3D`, `SHELL3D`, `HEXA8`…), with the nodes and the
  elements numbered from 1 in the order of the model (`fem.WriteGiDNumbered` takes the numbers of a mesh of GiD, which
  `femgo gid` keeps), and the number of the material of each element (the materials in the order of their names); the rigid links are left out, and 2D models are in the plane z = 0;
- the steps: a static analysis is the step 1 of `Static` (or of the name of its combination); the snapshots of a
  transient analysis, a step at each of their times; each mode an analysis `Mode_1`, `Mode_2`… whose step is its
  frequency (Hz), and each buckling shape `Buckling_1`… whose step is its factor;
- on the nodes: `Displacements`, `Rotations`, `Reactions` and `M_Reactions` (at the nodes that have them), `Temperature`
  or `Potential`, the stresses and strains of the continuum averaged at the nodes (`Solids//Stresses` and
  `Solids//Strains` in 3D, `Stresses` and `Strains` as plane deformation matrices in 2D) and the other values of the
  nodes by their names (`Plastic_Strain`…); of the modes, `Mode` and `Mode_Rotations`;
- on the bars, the forces along them at `Stations` + 1 points equally spaced, ends included (`Beams//Axial_Force`,
  `Beams//Y'_Shear`, `Beams//Z'_Shear`, `Beams//Torsion`, `Beams//Y'_Moments`, `Beams//Z'_Moments`); at the jump of a
  point load, the side of the nearer end;
- on the shells, at their corners and in the local axes of each element: `Shells//Axial_Force` and `Shells//Moments` (per
  unit length), `Shells//Shear`, and the stresses of their faces, `Shells//Stresses_Top` and `Shells//Stresses_Bottom`.

`femgo run -gid` writes them beside the other results.

The problemtype [`gid/femgo.gid`](gid) prepares the models in GiD and calculates them with `femgo gid` (Windows,
Linux and macOS): see [gid/README.md](gid/README.md). Each release has a zip of it for each system (Windows x64,
Linux x64 and arm64, macOS) with `femgo` inside, for those who do not have Go. [`gidmodel`](gidmodel) makes the model from what it writes.

## Command line: `femgo`

```
go install github.com/osi4iot/fem_go_lib/cmd/femgo@latest

femgo check model.json          # validate the model and estimate its size, without solving it (-json for programs)
femgo run model.json            # solve it and write its results in model_results/
femgo run -o out -force -timeout 30m -max-memory 8192 -viewer options.json model.json
femgo run -gid model.json       # also model.post.msh and model.post.res, for the postprocess of GiD
femgo gid folder/project        # what the problemtype of GiD wrote: the model, solved, back to GiD
femgo job folder                # a job of fem_runner (OSI4IOT): folder/input.json(.zst) -> folder/out/
```

While it calculates, `run` and `gid` write how it goes: the equations and the solver, each load step of a nonlinear
analysis (its load factor, the iterations of Newton, the residual, the displacement it follows), the steps cut where
Newton does not converge, the time steps of a transient (one line a second at most, and the last one). At the end, a
summary: the convergence, the path, the loads and the reactions, the equilibrium error, the largest values, the modes
or the buckling factors, the peaks of a transient and the warnings. `-quiet` leaves them out.

`run` writes, in the folder of the results:

| File | What it is |
|---|---|
| `manifest.json` and `set_<id>/*.parquet` | the set of results (format 3) |
| `model.glb` | the mesh the results are drawn on |
| `results.zip` | the three together: the 3D Model panel of OSI4IOT loads it as it is |
| `result.json` | the whole result of the analysis: summary, reactions, modes, extremes, warnings |
| `<model>.post.msh`, `<model>.post.res` | with `-gid`: the mesh and the results for the postprocess of GiD (see GiD above) |

`-viewer` takes the options of the export to the viewer (`fem/FORMAT.md` §11: the force diagrams, the animation…).
A folder that is not empty is replaced only with `-force`, and only when `femgo` wrote it. The exit status is 0 when
it went well, 1 when the model is wrong or could not be solved, and 2 for a wrong command. It builds without CGO for
Linux, Windows and macOS (`GOOS=windows go build ./cmd/femgo`).

`job` calculates a job of the service `fem_runner` of OSI4IOT, which starts it as a process of its own. The folder has
`input.json` or `input.json.zst`, `{"kind": "viewer" | "solve", "model": {…}, "viewer": {…}, "maxMemoryMB": …}`;
`viewer` writes in `out/` what `run` writes (without the files of GiD), `solve` only `result.json`; both, and a parametric
study, also write `report.json`, the greatest values in the model and in each of its groups (`fem/FORMAT.md` §7.9). A model kept in two files
of the folder, as package `femmodel` parts it, is `"modelFiles": {"mesh": "mesh.json.gz", "data": "data.json.gz"}`
instead of `model`. `"parameters": {"wind_speed": 30}` gives values to the parameters of the model (`fem/FORMAT.md` §3.2), and with
`"kind": "parametric"`, a `study` of them and no `points`, the points are made from the model. A study is
`{"kind": "parametric", "study": {…}, "points": […], "viewer": {…}, "partials": true}` (`fem.ParametricModel`; also
`points.json` in `out/`) or `{"kind": "reduced", "cases": […]}` (`fem.ReducedModel`; also `rom.json`): its models are
solved one by one, and each leaves a checkpoint in `points/` (`000017.ckpt`), so that `job` started again in the same
folder solves only those that have none. With `partials`, the points done so far are also written as a whole set in
`partial/<points>/` each time they double (`-partial-every`, a minute by default, apart at least). `{"kind": "prepare", "prepare": {"source": "plate.step",
"meshing": {"cad": {"size": 0.02}}}}` calculates nothing: it makes the model of a file of the folder (package `femmodel`), with the
data of the one in `modelFiles` if there is any, and leaves in `out/` its mesh, its data and its drawing; a CAD file needs the
program `gmsh`, or that of `FEMGO_GMSH`, and with `"geometry": true` it is only drawn, to give it its data before it is
meshed (`geometry.unmeshed` in the model, which is not calculated). It tells what
happens on its standard output, one JSON object a line: `{"event": "log", "text": …}` for each line of the progress,
`{"event": "point", "index": …, "file": …, "done": …, "total": …}` for each model of a study, `restored` and `partial`,
then `{"event": "done", "files": […], "set": …, "warnings": […]}` or `{"event": "failed", "error": …, "model": true}`
(`model`: the model is wrong or has no solution; its exit status is then 1). A flood is
`{"kind": "flood", "flood": {…hydro.Model…}, "geo": {"name", "grid", "bounds", "corners", "start"}}`: it writes
`result.json` (the times, the balance of the volumes, the greatest depth and speed, the area reached, the first
arrival and the water at the `probes` of the model) and the geo sets `geo/<name>/` (depth and velocity) and `geo/<name>_max/` (`max_depth`, `max_speed`, and
`arrival` in hours). A wind is `{"kind": "wind", "wind": {…wind.Model…}, "geo": {…}}`: it writes `result.json` (the
wind of the probes at each time and height, the greatest speed and speed-up) and the geo set `geo/<name>/`, a vector
`wind_<h>m` for each height above the ground. The wind around buildings is
`{"kind": "cfd_wind", "cfd": {…cfd.Model…}, "geo": {…}}`: OpenFOAM (its tool `openfoam`, as in the images of OpenCFD)
calculates the cases of the directions that are not in the folder `cache/` of the job, each new one written there
and told by `{"event": "case", "file": "cache/case_090.0.bin", "done": …, "total": …}`; it writes `result.json` (the
cases, the wind of the probes, the greatest speed) and the geo set `geo/<name>/` as a wind. `maxCells` (10 M) is only a
limit: the mesh is that of `cellSize`, and its first direction tells how many fit at a time in `-max-memory`. When a mesh
reaches the limit, or the memory allows fewer than the CPUs, `{"event": "warning", "text": …}` tells it at once, and the
result at the end; a direction that does not fit in the memory stops the job before it is calculated. With
`cfd.mesh = {"direction": 270}` it only makes the mesh of that direction, the same as that of its calculation, and
writes `mesh.bin` (its faces on each building, the ground and the box, and those of a section: `cfd.ReadMesh`) and
`result.json` (its cells and measures); of `geo` only the name is needed. SIGTERM stops it. In Go the same is
`fem.NewParametricRun` / `fem.NewReducedRun`: `Solve` gives the checkpoint of a model, `Restore` puts it back without
solving it, and `Parametric` exports the points done so far (`ExportParametric` and `ExportReduced` are built on it).

## MUMPS (optional)

By default the equations are solved by a skyline (L·D·Lᵀ in the profile, pure Go). Built with `-tags mumps`, the large
ones are factorised by [MUMPS](https://mumps-solver.org) (without MPI, with CGO), much faster on meshes of solids, and
their matrices are kept sparse, without the zeros of the profile:

| Model | Equations | Skyline | MUMPS |
|---|---|---|---|
| HEXA8 30×30×30, factorisation | 86 490 | 209 s, 1.9 GB | 5 s, 1.1 GB |
| TETRA10 15×15×15, factorisation | 86 490 | 121 s, 1.4 GB | 3.8 s, 1.1 GB |
| HEXA8 40×40×40, factorisation | 201 720 | (some 3·10¹² operations) | 16 s, 3.4 GB |
| HEXA8 26×26×26, static (`femgo run`) | 59 049 | 76 s | 6.5 s |
| HEXA8 20×20×20, 10 modes (`femgo run`) | 26 460 | 50 s | 9.7 s |
| HEXA8 40×40×40, static (`femgo run`) | 201 720 | (7.8 GB of profile) | 25 s, 4.8 GB |
| HEXA8 50×50×50, static (`femgo run`) | 390 150 | (23 GB of profile) | 70 s, 11.5 GB |

```
sudo apt install libmumps-seq-dev libopenblas-dev      # Debian, Ubuntu
go build -tags mumps ./cmd/femgo
femgo version                                          # solvers: skyline, MUMPS 5.4.1 (without MPI, PORD ordering) …
```

- A matrix is factorised by MUMPS when the skyline would take `fem.MumpsMinWork` operations or more (10⁸ by default:
  some tenths of a second); the small ones stay in the skyline, whose cost is negligible.
- The symmetric matrices go by the indefinite factorisation (L·D·Lᵀ with pivoting): it counts the negative pivots as the
  skyline does, so the check of the modes (Sturm) and the stability of Newton are the same. Newton keeps the analysis
  (the ordering) from one iteration to the next, the harmonic analysis from one frequency to the next.
- The complex ones (the direct harmonic analysis) by zmumps, complex symmetric.
- The unsymmetric ones (the nonlinear conduction, the energy-conserving dynamics, the contact with friction, the
  followers) by the unsymmetric L·U, except where Newton follows the stability of the path, which counts the negative
  pivots of the tangent: only the L·U of the skyline, without pivoting, gives them. That is the static analysis with
  geometry nonlinear and follower loads, without plasticity or contact: its tangent stays in the profile, with U and L
  beside it, and `femgo check` counts them so. (The external moments in 3D do not make it so: their part that is not
  symmetric enters by Woodbury's formula, with the factors of the symmetric part.)
- Kept sparse, each matrix holds the entries of the nodes coupled (some 40 a row in a mesh of hexahedra, against
  thousands in the profile). With contact, in the static analysis: Newton makes room for the nodes that meet as it finds
  them, also in the tangent that is not symmetric (friction); the dynamics with contact keeps the profile. What needs the profile (a
  mechanism diagnosed by the skyline, an entry outside those) turns the matrix into one, as it was before.
- `femgo check` estimates the memory with the sparse matrices and the factors (some 0.6 of the profile, less in a thin
  mesh), and the pieces of the elements (the stiffness of each one, 30×30 values in a TETRA10, which the reactions and
  the results read after the solution); the operations it gives are those of the skyline.
- That memory of the factors is a guess: it leaves out the fronts and the stack of MUMPS, some 30-70 % more in a mesh of
  solids, and in a shell it is several times too large. So it refuses nothing: at first only the matrices and the elements are
  compared with the limit (`-max-memory`), and when MUMPS has ordered the matrix, before the factors are made, what it
  asks for and the rest. A model that does not fit is refused then, with that figure. The log tells it.
- The factors live in memory of C that the collector of Go does not see: they are freed when the matrix is factorised
  again or collected, and the oldest when all of them would take more than half the memory of the machine.
- MUMPS is called by one goroutine at a time.
- A model with a mechanism is reported as before (the same equation and message) when it is not too large; above that,
  MUMPS names one of the degrees of freedom of the mechanism.
- A large mesh gives a large result: `femgo run -max-values` (50 million numbers by default; `fem.Options.MaxValues`,
  5 million by default in the library).
- The MUMPS of Debian has no OpenMP: only OpenBLAS works with several threads, in the products of large blocks, and in a shell
  more than half of the factorisation is not that. `gid/solvers/mumps.sh` builds one with OpenMP, whose threads take also
  branches of the elimination tree, for the programs of the zips of GiD and the image `fem_runner` of OSI4IOT; it needs an
  OpenBLAS built with `USE_OPENMP=1`. The library finds which one it has. The factorisation of a roof of `SHELL3D` with 963 000
  equations, on a processor of 8 fast and 4 slow cores:

  | Threads | MUMPS of Debian | MUMPS with OpenMP |
  |---|---|---|
  | 1 | 10.5 s | 10.4 s |
  | 4 | 6.9 s | 3.6 s |
  | 8 | 6.6 s | 2.2 s |
  | 12 | 7.3 s | 2.6 s |

  It takes the processors there are, up to 8; `OMP_NUM_THREADS` sets another number. With several threads the sums are not always
  made in the same order, and the last digits of a result may change from one calculation to the next. For compact 3D solids the iterative
  solver (below) is still ahead: 3.7 s against 5.9 in a column of 180 000 equations, the whole calculation.
- PORD orders the matrix. METIS makes smaller factors (a sixth less operations in that roof) but took 3 s more to order it.

## Iterative solver (optional)

The factors of a direct solver fill in, the more the larger a solid is. With `-tags amgcl` the library has also the
conjugate gradient preconditioned by the multigrid of [AMGCL](https://github.com/ddemidov/amgcl) (MIT licence; the
headers it uses are in `fem/amg/include`), that a model asks for with `"analysis": {"solver": "iterative"}` and `auto` takes by itself
for large compact solids. It needs CGO
and a compiler of C++17 with OpenMP (`libgomp1` where it runs), and goes with `-tags "mumps amgcl"` too.

`femgo run`, a column of 1×1×4 under a load at its top, static, 4 threads (the time of the analysis; the memory is the
peak of the whole process, the model and the results too):

| Model | Equations | MUMPS | Iterative |
|---|---|---|---|
| TETRA10 16×16×64 | 418 176 | 33 s, 9.3 GB | 8 s, 2.6 GB |
| TETRA10 19×19×76 | 693 576 | | 13 s, 4.4 GB |
| TETRA10 24×24×96 | 1 382 976 | | 27 s, 8.9 GB |

- The static analysis of 3D solids only, linear or by Newton (`fem/FORMAT.md` §8 has what it takes and what it does not).
- Against MUMPS (4 threads): 1.5 times faster with some 24 000 equations, 2.5 to 3.4 with 180 000 to 280 000, with half to
  a third of the memory; 1.2 to 2.2 in pieces of other shapes (a thick cylinder, an L, holes, irregular meshes, 27 000 to
  90 000 equations). It is behind, or does not converge, with ν from 0.499, moduli 100 to 1 or more, elements 10 times
  longer than wide, bars longer than some 30 times their side. The rule of `auto` (`fem/iterative_auto.go`, `fem/FORMAT.md`
  §8) leaves those to a direct solver, and the progress says who solves and why.
- Its multigrid is in single precision: slender and thin pieces can be too ill-conditioned for it, and it says so.
- Thin plates of flat solids, slender pieces and nearly incompressible materials need many iterations: a direct solver
  is better, and takes the matrix when the iterations do not converge, if it fits in the limit of memory.
- The estimate counts some 65 bytes for each entry kept of the matrix, for the multigrid and its preparation. The log tells
  what the multigrid keeps, some 35 (1.1 GB with 807 k equations): the rest of the process is the model, its matrices and
  its results.
- In a linear static analysis of a large mesh (from 128 MB of stiffness of its solid elements) the stiffness of each
  element is set aside once it is in the matrix, and made again when the multigrid has been given back: they do not take
  memory at the same time. With 900 k equations of TETRA10 the peak goes from 6.0 to 4.9 GB, and while it iterates from
  4.8 to 3.2 GB; making them again takes about a second. The combinations, the contact and the nonlinear analyses keep
  them.
- `femgo` ends telling the most memory that the process took (`Solved in 19 s, with at most 4883 MB of memory`), the
  model and the results too, and the collector of Go has the limit of `-max-memory` as its soft limit.
- `femgo` collects the garbage of Go when the heap grows by a half (`GOGC=50`, unless the variable is set): the peaks are
  lower in the same time.
- It uses `GOMAXPROCS` threads.
- Its threads (OpenMP) sleep as soon as a loop ends (`OMP_WAIT_POLICY=PASSIVE`, unless `OMP_WAIT_POLICY` or
  `GOMP_SPINCOUNT` is set): libgomp up to GCC 13 makes them spin some 3 ms first, and on a processor with hyper-threading
  and cores of two kinds (Intel since the 12th generation) the iterations took three times longer (8 to 10 s against 2.8
  for 900 k equations). The library sets it before libgomp starts where libgomp is linked in the program (the femgo of
  the zips, Linux and Windows); a libgomp shared starts before, and then it has to be set in the environment, as the
  image of fem_runner does.

## Use

```go
import "github.com/osi4iot/fem_go_lib/fem"

model, err := fem.ParseJSON(data)
if err != nil {
	return err
}
estimate, err := fem.EstimateModel(model, fem.Options{}) // its equations and memory, without solving it
result, err := fem.Solve(ctx, model, fem.Options{})
// with its progress, a line at a time, as femgo writes it
result, err = fem.Solve(ctx, model, fem.Options{Log: os.Stdout})
```

The format of the models and of the results is described in [`fem/FORMAT.md`](fem/FORMAT.md).

## Development

```
go test ./...
go test -tags mumps ./...                         # with MUMPS for the large matrices
MUMPS_MIN_WORK=0 go test -tags mumps ./fem        # with MUMPS for all of them: the same results as the skyline
go test -tags "mumps amgcl" ./fem                   # with the iterative solver too
MUMPS_COMPARE=1 go test -tags mumps -run TestMumpsCompare -v -timeout 2h ./fem   # the two solvers on refined meshes
```

The tests of `results` read the Parquet files they write with DuckDB (`github.com/duckdb/duckdb-go`, only in the tests),
which needs CGO.

The scenes used by the tests are in `fem/testdata`. The table of materials (`fem/materials.csv`) is also the source of
the built-in skill `materials` of OSI4IOT, written from it by a test of that repository.

To work on the library and OSI4IOT together, `images/pipelines/go.mod` of OSI4IOT can point to a local copy with a
`replace` directive (or a `go.work` that uses both).
