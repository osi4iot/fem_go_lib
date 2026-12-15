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
| [`fem`](fem) | the model (JSON), its validation, the elements, materials and analyses, the results, and the structure of a 3D scene (`FromScene`) |
| [`results`](results) | sets of FEM results as Parquet files with a `manifest.json` (format 3): written from the results of `fem` (`ToViewer`), from the files of GiD (`.post.msh` and `.post.res`, also several meshes of bars, shells and solids in one model) or checked when another program wrote them; their content (load cases, modes, histories, sequences, spectra, combinations) and the variables of the states computed together, with the values between them interpolated |

The format of the sets is described in Spanish in
[`docs/formato_resultados_fem.md`](https://github.com/osi4iot/osi4iot/blob/master/docs/formato_resultados_fem.md) of OSI4IOT.

More will come: the writer of the files of GiD.

## Command line: `femgo`

```
go install github.com/osi4iot/fem_go_lib/cmd/femgo@latest

femgo check model.json          # validate the model and estimate its size, without solving it (-json for programs)
femgo run model.json            # solve it and write its results in model_results/
femgo run -o out -force -timeout 30m -max-memory 8192 -viewer options.json model.json
```

`run` writes, in the folder of the results:

| File | What it is |
|---|---|
| `manifest.json` and `set_<id>/*.parquet` | the set of results (format 3) |
| `model.glb` | the mesh the results are drawn on |
| `results.zip` | the three together: the 3D Model panel of OSI4IOT loads it as it is |
| `result.json` | the whole result of the analysis: summary, reactions, modes, extremes, warnings |

`-viewer` takes the options of the export to the viewer (`fem/FORMAT.md` §11: the force diagrams, the animation…).
A folder that is not empty is replaced only with `-force`, and only when `femgo` wrote it. The exit status is 0 when
it went well, 1 when the model is wrong or could not be solved, and 2 for a wrong command. It builds without CGO for
Linux, Windows and macOS (`GOOS=windows go build ./cmd/femgo`).

## MUMPS (optional)

By default the equations are solved by a skyline (L·D·Lᵀ in the profile, pure Go). Built with `-tags mumps`, the large
ones are factorised by [MUMPS](https://mumps-solver.org) (sequential, with CGO), much faster on meshes of solids:

| Model | Equations | Skyline | MUMPS |
|---|---|---|---|
| HEXA8 30×30×30, factorisation | 86 490 | 209 s, 1.9 GB | 5 s, 1.1 GB |
| TETRA10 15×15×15, factorisation | 86 490 | 121 s, 1.4 GB | 3.8 s, 1.1 GB |
| HEXA8 40×40×40, factorisation | 201 720 | (some 3·10¹² operations) | 16 s, 3.4 GB |
| HEXA8 26×26×26, static (`femgo run`) | 59 049 | 76 s | 6.5 s |
| HEXA8 20×20×20, 10 modes (`femgo run`) | 26 460 | 50 s | 9.7 s |

```
sudo apt install libmumps-seq-dev libopenblas-dev      # Debian, Ubuntu
go build -tags mumps ./cmd/femgo
femgo version                                          # solvers: skyline, MUMPS 5.4.1 (sequential, PORD ordering) …
```

- A matrix is factorised by MUMPS when the skyline would take `fem.MumpsMinWork` operations or more (10⁸ by default:
  some tenths of a second); the small ones stay in the skyline, whose cost is negligible.
- It is the symmetric indefinite factorisation (L·D·Lᵀ with pivoting): it counts the negative pivots as the skyline does,
  so the check of the modes (Sturm) and the stability of Newton are the same. Newton keeps the analysis (the ordering)
  from one iteration to the next.
- The factors live in memory of C that the collector of Go does not see: they are freed when the matrix is factorised
  again or collected, and the oldest when all of them would take more than half the memory of the machine.
- MUMPS is called by one goroutine at a time.
- A model with a mechanism is reported as before (the same equation and message) when it is not too large; above that,
  MUMPS names one of the degrees of freedom of the mechanism.
- The skyline still holds the matrix (the estimate of `femgo check` and `-max-memory` count it). The unsymmetric
  matrices (followers, friction) and the complex ones (harmonic analysis) are still factorised by the skyline.
- The MUMPS of Debian has neither METIS nor OpenMP: PORD orders the matrix. A MUMPS built with METIS and OpenMP would be
  faster still.

## Use

```go
import "github.com/osi4iot/fem_go_lib/fem"

model, err := fem.ParseJSON(data)
if err != nil {
	return err
}
estimate, err := fem.EstimateModel(model, fem.Options{}) // its equations and memory, without solving it
result, err := fem.Solve(ctx, model, fem.Options{})
```

The format of the models and of the results is described in [`fem/FORMAT.md`](fem/FORMAT.md).

## Development

```
go test ./...
go test -tags mumps ./...                         # with MUMPS for the large matrices
MUMPS_MIN_WORK=0 go test -tags mumps ./fem        # with MUMPS for all of them: the same results as the skyline
MUMPS_COMPARE=1 go test -tags mumps -run TestMumpsCompare -v -timeout 2h ./fem   # the two solvers on refined meshes
```

The tests of `results` read the Parquet files they write with DuckDB (`github.com/duckdb/duckdb-go`, only in the tests),
which needs CGO.

The scenes used by the tests are in `fem/testdata`. The table of materials (`fem/materials.csv`) is also the source of
the built-in skill `materials` of OSI4IOT, written from it by a test of that repository.

To work on the library and OSI4IOT together, `images/pipelines/go.mod` of OSI4IOT can point to a local copy with a
`replace` directive (or a `go.work` that uses both).
