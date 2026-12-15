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

More will come: the writer and reader of the results as Parquet, the files of GiD, a command line program
(`femgo`) that solves a data file, and a sparse direct solver (MUMPS) behind a build tag.

## Use

```go
import "github.com/osi4iot/fem_go_lib/fem"

model, err := fem.ParseJSON(data)
if err != nil {
	return err
}
result, err := fem.Solve(ctx, model, fem.Options{})
```

The format of the models and of the results is described in [`fem/FORMAT.md`](fem/FORMAT.md).

## Development

```
go test ./...
```

The scenes used by the tests are in `fem/testdata`. The table of materials (`fem/materials.csv`) is also the source of
the built-in skill `materials` of OSI4IOT, written from it by a test of that repository.

To work on the library and OSI4IOT together, `images/pipelines/go.mod` of OSI4IOT can point to a local copy with a
`replace` directive (or a `go.work` that uses both).
