# The problemtype femgo of GiD

`femgo.gid` is a problemtype of [GiD](https://www.gidsimulation.com) (15 or later, with its data tree, CustomLib) that
calculates with `femgo`: frames and trusses (2D and 3D), cables, membranes, shells, the 2D continuum and solids; structural, thermal and
thermomechanical problems; static (also geometry nonlinear), modal, buckling, transient (direct, by modes or explicit), thermal transient and
thermomechanical analyses. The results come back to the postprocess of GiD. It works in Windows, Linux and macOS.

## Install

Without Go, from the [releases](https://github.com/osi4iot/fem_go_lib/releases): download the zip of your system, which
brings `femgo` built for it in `femgo.gid/exec`.

| System | Zip |
|---|---|
| Windows x64 | `femgo.gid-<version>-windows-x64.zip` |
| Linux x64 | `femgo.gid-<version>-linux-x64.zip` |
| Linux arm64 | `femgo.gid-<version>-linux-arm64.zip` |
| macOS (Intel and Apple silicon) | `femgo.gid-<version>-macos.zip` |

Unzip it and copy the folder `femgo.gid` into the folder `problemtypes` of GiD, then choose Data ▸ Problem type ▸ femgo;
or load it from wherever it is: Data ▸ Problem type ▸ Load. On macOS a program downloaded from the web is held by
Gatekeeper: after unzipping, `xattr -dr com.apple.quarantine femgo.gid`.

### MUMPS and the iterative solver

With them large models take a fraction of the time (a tank of shells with 30 000 equations and large displacements, 27 s
instead of 4 minutes), and Solver: auto chooses among them. The log says the solver that calculated.

- **Linux**: the zips bring a second program, `exec/femgo-linux-<machine>-solvers`, with both inside; nothing has to be
  installed. It needs the C library 2.34 or later (Ubuntu 22.04, Debian 12, RHEL 9); in an older system the problemtype
  takes the other one, which has the skyline solver alone. Their licences are in `exec/licenses`.
- **macOS**: the zip brings the program with the skyline alone, and the script `solvers/install-solvers.command`, which
  builds the complete one in the Mac and puts it in `exec`: double click on it, or `sh install-solvers.command` in a terminal.
  It needs [Homebrew](https://brew.sh) and the command line tools of Xcode, and installs gcc, openblas and go where they are missing. Run it again
  with each version of the problemtype. It is only for Macs with Apple silicon (M1 or later): those
  with an Intel processor have the skyline alone, as Homebrew has no gcc built for them.
- **Windows**: as in Linux, the zip brings `exec/femgo-windows-amd64-solvers.exe` with both inside, and the other program, with the
  skyline alone, for where that does not run. It needs no library but those of Windows.

MUMPS is built with OpenMP and takes the processors of the machine, up to 8 threads; `OMP_NUM_THREADS` sets another number. The
log tells how many ("MUMPS needs about … MB …; 8 threads").

With Go: `go install github.com/osi4iot/fem_go_lib/cmd/femgo@latest` (it lands in `~/go/bin`, where the problemtype
finds it even if it is not in the PATH), and load the folder `gid/femgo.gid` of this repository.

A project keeps its own copy of the data tree. When one saved with another version of the problemtype (or with one
before 0.8.1, which did not write its version in `<project>.gid/<project>.xml`) is opened, its tree is brought to that
of the problemtype installed, keeping its data: new sections, such as Contact, appear then.

The problemtype calculates with the `femgo` of Calculation ▸ femgo program, if it is given; else with the one in its
folder `exec` (that with MUMPS if it is there and runs); else with the one in the PATH or in the bin folder of Go.

## Use

1. Draw the geometry; a 2D model in the plane XY (Problem ▸ Model: 2D). A body of revolution (Model: Revolution solids),
   half its section in the plane XY: x ≥ 0 is the radius and Y the axis. Forces at points, reactions and springs are those of the whole turn.
   The tree shows only what the problem (structural, thermal, thermomechanical), the model (2D, 3D) and the analysis
   chosen use: shells and solids only in 3D, the supports and loads of the structure or the temperatures and heat by
   the problem, the time functions only in analyses in time, the follower loads only with large displacements, the
   dimensions of a section by its shape. Changing the problem sets an analysis of it. What the tree hides is ignored
   by the calculation, even if it was given before.
2. Make groups of what has the same data (the model of femgo keeps them, with their names, and OSI4IOT shows and changes
   the data of each: `fem/FORMAT.md` §3.1), and give them their conditions in the tree:
   - Properties: Bars (lines: frames or trusses, material, section), Shells (surfaces meshed with linear triangles,
     thickness), Membranes (the same, see below), 2D continuum (surfaces of a 2D model), Revolution solids (surfaces of the section), Solids (volumes). The materials and the sections are in the
     tree: copy one (right button) to make another. A section is a steel profile of the catalogue (Shape: profile, then
     its Series and Profile: IPE, HE, UPN, angles, hollow sections, UB, UC…), a rectangle, a circle, a tube, or its
     own properties (none). A material is one of the list of femgo (Material: S275, C25/30, 6061-T6, C24…, with all
     its values; ρ may be given, to scale the mass) or Custom material, whose Type (isotropic; orthotropic, of shells;
     fabric, of membranes) shows only the values it needs.
     The ends of a frame may be hinges (both bendings or one) or semi-rigid: the stiffness of each rotation, empty for
     a rigid one and 0 for a free one (also the twist). Line hinges of shells: lines along which the shells turn.
   - Tensile structures (3D, static analysis with Geometry nonlinear): bars of type cable, which only pull, and
     Membranes, fabrics that wrinkle and go slack, isotropic or orthotropic (Type fabric and E2 in the material; the warp by its
     direction). The prestress of cables, trusses (N) and membranes (N/m, warp and weft) is that of the geometry drawn:
     the result is its equilibrium with the loads, so the tension at the end is not the one given. Bar loads on cables and trusses go to their
     nodes: mesh a cable with several elements, so that it takes its shape.
   - Constraints: Fix constraints, the displacements and rotations held (at 0 or at a value); Elastic constraints, springs; temperatures. An inclined support or
     spring
     chooses its Axes: turned about Z by an angle or, in 3D, its local x and y as vectors; an inclined support holds only
     at 0. Elastic constraints (the buttons points, lines and surfaces change the units; Only pushes: the ground pushes
     towards an axis, +Z under a slab, and the structure comes off where it would be pulled): springs on
     points (N/m), along lines (per metre: N/m²) and on surfaces (per m²: the modulus of the ground, N/m³), whatever the
     mesh. Under frames they are continuous in linear analyses.
   - Loads: on points, along bars, on shells, on the faces of solids and the edges of the 2D continuum, the self weight of the groups given (with the g and the direction of Problem),
     temperature changes, the rotation of a body of revolution about its axis (its centrifugal force, by the speed in rpm; static analyses), and the thermal ones. Each may name a load case and a time function.
     Shell loads and Pressures on solids are uniform or hydrostatic: the level of the liquid, its density and a point in
     it (the shells need it: they are pushed away from it).
   - Plasticity (static analysis): of the shells, the 2D continuum and the solids, in their material (fy, hardening); of
     the frames, Plastic hinges in Bars (Mp, or fy·Z). Analysis - Up to collapse goes on past the loads to the factor by
     which the structure collapses, which is in the Summary.
   - Masses, Added masses: on points (kg), along lines (kg/m: of the bars, or of the nodes of the sides of surfaces) and on surfaces
     (kg/m²), besides those of the materials. They weigh in Self weight when it is of all the elements.
   - Contact: Contact surfaces (lines of the 2D continuum, faces of solids, shells) with their pair and role (slave,
     master, or self), and in Pairs the method (auto, penalty, dual), friction, search distance, penalty, wear and,
     for the heat, conductance. Two bodies at the same place with their own nodes: give each surface its body (the
     group of its elements). In static analyses and in transient ones with geometry nonlinear; the contact pressure
     is in the postprocess.
   - Load cases, combinations (ULS and SLS of EN 1990, or their factors), time functions and the analysis (also the
     iterations and the tolerance of the nonlinear ones, and the solver).
   - Output results: what the postprocess has. Results every (steps): one of every so many load steps or steps in time, and always
     the last (0: all the load steps of a static analysis, twenty states of one in time); and each kind of results, Yes or No
     (rotations, reactions, forces of the bars, forces, moments, stresses and Von Mises of the shells…). The displacements and the temperatures
     are always there. Fewer results make smaller files, which GiD reads sooner; the calculation is the same.
3. Mesh: each line of bars as one element (femgo divides the frames inside: Divisions; those on the
   edges of a membrane or a shell take its mesh, and the problemtype tells GiD to mesh them); shells with linear triangles.
4. Calculate. GiD writes `<project>.dat` (the mesh and all the groups), `<project>-tree.xml` (the tree) and
   `<project>.femgo-path` (the program), and runs `femgo gid <folder>/<project>`, which writes `<project>.json` (the
   model of fem, which `femgo run` also takes), `<project>.post.msh` and `<project>.post.res`. How the calculation goes
   (the time steps; each load step of a nonlinear static analysis with the largest force out of balance at each iteration of Newton, over the largest
   load: far more than 1 in the first ones of a slender structure, down to the tolerance; the trial steps, several more
   iterations without damping after one that makes it grow, are kept only if they end up nearer the equilibrium, else discarded; on the
   left of each line, the time since the calculation started) is written to `<project>.log` while it runs; its summary
   (convergence, load steps, loads and reactions, largest values, modes) to `<project>.summary`, and its errors to
   `<project>.err`
   (Calculate ▸ View process info).
5. Postprocess, with the nodes and the elements numbered as in the preprocess (also in the summary): the
   displacements, reactions, forces of the bars along them, forces and stresses of the shells and
   stresses and strains of the continuum; the load steps of a nonlinear static analysis and the snapshots of a
   transient as its steps, each mode and buckling shape as an analysis. The strains are written as the tensor
   (εxy = γxy/2), so that the principal strains GiD calculates from them are right, and the engineering shear strains
   apart (Gamma_xy…), which the tree shows; in 2D the principal stresses and
   strains in the plane (Stress_1, Stress_2, Eps_1, Eps_2) are written apart, since those of GiD sort σzz or εzz among
   them.
   The panel **femgo results** opens on the left of the drawing with a tree of what the calculation gave, by kind of
   element, and each item is drawn the way it is usually seen with one click: the reactions, forces and
   moments, as vectors (whole or a component; the longest, a twelfth of the diagonal of the model), with those of the
   elastic constraints on points; those of the elastic constraints on surfaces as a contour of the pressure of the ground
   on the structure (px, py, pz in Pa, global axes, on the surface held alone), and on lines per unit length, as diagrams
   along the bars or as arrows at the nodes of other lines; the axial and shear forces, torsion and bending moments as
   diagrams along the bars (the axial force and the torsion in the local plane x'-y', the bending moments on the side of the fibre in tension; the torsion is there although it is 0, as the three rotations of a 3D model), coloured by their value, with the units in the legend (GiD's own style of diagrams comes back when the panel closes); the forces, moments and stresses of the shells (averaged at each node with those of the elements round it in the same plane, of the same thickness and material) and the stresses and strains of the continuum as contours,
   with their principal directions as vectors; and the local axes of the bars, the shells and the membranes (x' red,
   y' green, z' blue), in which their forces are given. Components that are only noise beside the others of their kind (uz of
   a plane model, My' of bars that bend only about z') are left out. Above, the analysis and the step (with the
   frequency of a mode, the factor of a buckling shape, the load factor of a load step or the time of a transient), and
   Deformed shape, which draws the item on the deformed geometry (off when the postprocess opens), with its Scale,
   the true one (1) to begin with (that of GiD for a mode or a buckling shape): the factor typed, the slider, from none
   to three times the scale of GiD (the largest displacement drawn as a tenth of the diagonal of the model), or Auto,
   that scale; below the tree, the slider of the animation (the step, or
   where the swing of a shape is: moving it stops the animation there) and Loop (off: the animation runs once); below, Animate (a mode or buckling
   shape swings; a transient or a path goes through its steps, at the scale of the last), Graph (the evolution in time
   of the item at the nodes that are picked, in the graphs of GiD) and Summary (that of the calculation).

The model is in SI units. With Calculation ▸ Results for OSI4IOT, femgo also leaves `<project>_results/results.zip`,
which the 3D Model panel of OSI4IOT loads.

## How it is made

`femgo.tcl` only writes what GiD has (the mesh, the groups, the tree); the package
[`gidmodel`](../gidmodel) of this module makes the model from them, so that its rules are tested with `go test`
(`gidmodel/model_test.go` uses `femgo.spd`; `cmd/femgo/gid_test.go` runs `femgo.tcl` with GiD imitated in Tcl).
`femgo_post.tcl` is the panel of the results: its catalog says how each result of femgo is shown, and only the
panel itself needs Tk. It is a pane beside the drawing, as the tree of CustomLib in the preprocess. `femgo.unix.bat` (Linux, macOS) and `femgo.win.bat` (Windows, CRLF) only run the program. On Windows GiD does not run
the `.bat` with `cmd.exe` but with its own interpreter (`scripts/command.tcl` of GiD), which knows few commands (no
`%~1`, no `set /p`, and a program it runs is waited for): `femgo.win.bat` gives the work to its command `tcl`, which runs
the rest of the file as Tcl with the arguments in `rargv`. So it does not run in `cmd.exe`; `cmd/femgo/gid_test.go`
runs its Tcl.

The zips of a release are made by `package.sh [version] [folder]` (by default the version of `git describe` and the
folder `gid/dist`); the programs with MUMPS need docker (`solvers/Dockerfile`; `SOLVERS=no` leaves them out). The workflow `.github/workflows/release.yml` runs it when a tag `v*` is pushed and attaches them to
the release of the tag; it can also be run by hand for a tag (Actions ▸ Release ▸ Run workflow).
The workflow `macos-solvers.yml`, by hand, tries the script of macOS in a Mac with Apple silicon.
