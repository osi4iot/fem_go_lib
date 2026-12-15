# The problemtype femgo of GiD

`femgo.gid` is a problemtype of [GiD](https://www.gidsimulation.com) (15 or later, with its data tree, CustomLib) that
calculates with `femgo`: frames and trusses (2D and 3D), shells, the 2D continuum and solids; structural, thermal and
thermomechanical problems; static (also geometry nonlinear), modal, buckling, transient, thermal transient and
thermomechanical analyses. The results come back to the postprocess of GiD. It works in Windows, Linux and macOS.

## Install

1. `femgo`: with Go, `go install github.com/osi4iot/fem_go_lib/cmd/femgo@latest` (it lands in `~/go/bin`, where the
   problemtype finds it even if it is not in the PATH). Without Go: `femgo.gid.zip` (made by `package.sh`, in the
   releases) has it for each system in `femgo.gid/exec`. Or give its path in the tree: Calculation ▸ femgo program.
   On macOS a program downloaded from the web is held by Gatekeeper: `xattr -d com.apple.quarantine femgo-darwin-*`.
2. The problemtype: copy the folder `femgo.gid` into the folder `problemtypes` of GiD, and choose Data ▸ Problem type ▸
   femgo. Or load it from wherever it is: Data ▸ Problem type ▸ Load.

## Use

1. Draw the geometry; a 2D model in the plane XY (Problem ▸ Model: 2D).
2. Make groups of what has the same data, and give them their conditions in the tree:
   - Properties: Bars (lines: frames or trusses, material, section), Shells (surfaces meshed with linear triangles,
     thickness), 2D continuum (surfaces of a 2D model), Solids (volumes). The materials and the sections are in the
     tree: copy one (right button) to make another. A usual material (S275, C25/30, 6061-T6, C24…) takes its values
     from femgo.
   - Supports: the displacements and rotations held (at 0 or at a value), springs, temperatures.
   - Loads: on points, along bars, on shells, on the faces of solids and the edges of the 2D continuum, the weight,
     temperature changes, masses, and the thermal ones. Each may name a load case and a time function.
   - Load cases, combinations (ULS and SLS of EN 1990, or their factors), time functions and the analysis.
3. Mesh: each line of bars as one element (femgo divides the frames inside: Divisions); shells with linear triangles.
4. Calculate. GiD writes `<project>.dat` (the mesh and the groups), `<project>-tree.xml` (the tree) and
   `<project>.femgo-path` (the program), and runs `femgo gid <folder>/<project>`, which writes `<project>.json` (the
   model of fem, which `femgo run` also takes), `<project>.post.msh` and `<project>.post.res`. Its messages are in
   `<project>.log` and its errors in `<project>.err` (Calculate ▸ View process info).
5. Postprocess: the displacements, reactions, forces of the bars along them, forces and stresses of the shells and
   stresses of the continuum; the snapshots of a transient as its steps, each mode and buckling shape as an analysis.

The model is in SI units. With Calculation ▸ Results for OSI4IOT, femgo also leaves `<project>_results/results.zip`,
which the 3D Model panel of OSI4IOT loads.

## How it is made

`femgo.tcl` only writes what GiD has (the mesh, the groups of the conditions, the tree); the package
[`gidmodel`](../gidmodel) of this module makes the model from them, so that its rules are tested with `go test`
(`gidmodel/model_test.go` uses `femgo.spd`; `cmd/femgo/gid_test.go` runs `femgo.tcl` with GiD imitated in Tcl).
`femgo.unix.bat` (Linux, macOS) and `femgo.win.bat` (Windows, CRLF) only run the program.
