package fem

import (
	"bufio"
	"fmt"
	"io"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// The text files of the postprocess of GiD (https://gidsimulation.atlassian.net/wiki/spaces/GCM/pages/2385543532):
// <project>.post.msh, the mesh, and <project>.post.res, the results. GiD opens them with Files ▸ Open in its postprocess;
// results.ProcessGiDFiles reads them back.
//
// The mesh: a mesh of each type of element (named as it), its nodes numbered from 1 in the order of the model and its
// elements too, with the number of their material (in the order of the names of the materials, from 1). The rigid links
// are left out. 2D models are written in the plane z = 0.
//
// The results: of a static analysis, one step of the analysis "Static" (with the name of the combination, if there is
// one); of the snapshots of a transient analysis, a step at each of their times; of each mode an analysis Mode_1,
// Mode_2… of one step, its frequency (Hz), and of each buckling shape Buckling_1… of one step, its factor. On the nodes the displacements, the rotations, the reactions (and their moments), the
// temperature or the potential, and the stresses, the strains and the other values of the continuum averaged at the
// nodes (as in Result.Nodes). On the bars their forces along them, at Stations + 1 points equally spaced, ends included
// (the jumps of a point load are taken on the side of the end); on the shells their forces and moments per unit length
// and the stresses of their faces (with their von Mises stress, Shells//Von_Mises_Top and _Bottom), at their corners and averaged at the nodes, in the local axes of each element. The names are those that
// results.ProcessGiDFiles knows: Displacements, Rotations, Reactions, M_Reactions, Beams//Axial_Force…, Shells//…,
// Solids//Stresses, and the von Mises stress (Solids//Von_Mises, or Von_Mises in 2D), which GiD does not calculate.
//
// The local axes of the frames, the shells and the membranes (x the warp) are in an analysis of their own, Local_axes, as
// they are the same in all the steps: Beams//Local_axes, Shells//Local_axes and Membranes//Local_axes, at the middle of
// each element, those of the geometry not deformed. The step of each is the length to draw its arrows with (the factor of
// GiD), somewhat less than an element.

// WriteGiD writes the mesh of m in msh and the results r of its analysis in res, its nodes and elements numbered from 1
// in their order.
func WriteGiD(m *Model, r *Result, msh, res io.Writer) error {
	return WriteGiDNumbered(m, r, msh, res, nil, nil)
}

// WriteGiDNumbered is WriteGiD with the numbers of the nodes and the elements: those of the mesh the model was made
// from (the preprocess of GiD), nodes[i] of node i and elements[k] of element k. Nodes or elements past those given
// (none: nil) are numbered after the largest given.
func WriteGiDNumbered(m *Model, r *Result, msh, res io.Writer, nodes, elements []int) error {
	return writeGiD(m, r, msh, res, GiDOptions{Nodes: nodes, Elements: elements})
}

func writeGiD(m *Model, r *Result, msh, res io.Writer, o GiDOptions) error {
	nodes, elements := o.Nodes, o.Elements
	for _, name := range o.Without {
		if !slices.Contains(GiDResults, name) {
			return fmt.Errorf("the result %q is not one of %s", name, strings.Join(GiDResults, ", "))
		}
	}
	g := &gidWriter{m: m, r: r, nodeIDs: nodes, elemIDs: elements, every: o.Every, without: o.Without}
	if len(nodes) > len(m.Nodes) || len(elements) > len(m.elems) {
		return fmt.Errorf("%d numbers of nodes and %d of elements for a model of %d nodes and %d elements", len(nodes), len(elements), len(m.Nodes), len(m.elems))
	}
	if err := numbered(nodes); err != nil {
		return fmt.Errorf("the numbers of the nodes: %w", err)
	}
	if err := numbered(elements); err != nil {
		return fmt.Errorf("the numbers of the elements: %w", err)
	}
	g.nodeTop, g.elemTop = slices.Max(append([]int{0}, nodes...)), slices.Max(append([]int{0}, elements...))
	if err := g.check(); err != nil {
		return err
	}
	bm := bufio.NewWriter(msh)
	g.mesh(bm)
	if err := bm.Flush(); err != nil {
		return err
	}
	g.gate = &gidGate{w: res}
	br := bufio.NewWriter(g.gate)
	g.results(br)
	return br.Flush()
}

type gidWriter struct {
	m                *Model
	r                *Result
	nodeIDs, elemIDs []int // the numbers of the nodes and elements; nil: from 1
	nodeTop, elemTop int   // the largest of them
	bars             bool  // there are bars with forces
	shells           bool
	membranes        bool
	stations         int
	every            int      // one of every so many load steps
	without          []string // the results left out
	gate             *gidGate
}

// gidState is what is written of one step.
type gidState struct {
	analysis  string
	step      float64
	nodes     map[string][]float64
	reactions map[string]map[string]float64
	elements  *ElementResults
	shells    *ShellResults
	membranes *MembraneResults
	mode      bool // the nodes are a shape: written as "Mode"
}

// gidTypes: the element of GiD of each element of the library, whose nodes are in the same order.
var gidTypes = map[string]string{
	"BAR02": "Linear", "BAR03": "Linear", "TRUSS2D": "Linear", "FRAME2D": "Linear", "TRUSS3D": "Linear", "FRAME3D": "Linear",
	"CABLE3D": "Linear", "MEMBRANE3": "Triangle", "SHELL3D": "Triangle", "TR03": "Triangle", "TR06": "Triangle", "QU04": "Quadrilateral", "QU08": "Quadrilateral", "QU09": "Quadrilateral",
	"TETRA4": "Tetrahedra", "TETRA10": "Tetrahedra", "HEXA8": "Hexahedra", "WEDGE6": "Prism", "PYRA5": "Pyramid",
}

func (g *gidWriter) check() error {
	if g.r == nil {
		return fmt.Errorf("there are no results to write")
	}
	n := len(g.m.Nodes)
	for _, s := range g.states() {
		for name, v := range s.nodes {
			if len(v) != n {
				return fmt.Errorf("the result %s has %d values and the model %d nodes: the results are not those of this model", name, len(v), n)
			}
		}
		if e := s.elements; e != nil {
			for _, list := range [][][]float64{e.X, e.N} {
				if list != nil && len(list) != len(g.m.elems) {
					return fmt.Errorf("the results have %d elements and the model %d: they are not those of this model", len(list), len(g.m.elems))
				}
			}
		}
	}
	return nil
}

func (g *gidWriter) mesh(w *bufio.Writer) {
	materials := map[string]int{}
	var names []string
	for _, el := range g.m.elems {
		if _, ok := materials[el.matName]; !ok && !el.hidden() {
			materials[el.matName] = 0
			names = append(names, el.matName)
		}
	}
	sort.Strings(names)
	for i, name := range names {
		materials[name] = i + 1
	}
	var types []string
	for _, el := range g.m.elems {
		if !el.hidden() && !slices.Contains(types, el.typ.name) {
			types = append(types, el.typ.name)
		}
	}
	for t, name := range types {
		per := elemTypes[name].nodes
		fmt.Fprintf(w, "MESH %q dimension 3 ElemType %s Nnode %d\n", name, gidTypes[name], per)
		w.WriteString("Coordinates\n")
		if t == 0 { // all the nodes, in the first mesh
			for i, p := range g.m.Nodes {
				fmt.Fprintf(w, "%d %s %s %s\n", g.node(i), gidNumber(p[0]), gidNumber(p[1]), gidNumber(p[2]))
			}
		}
		w.WriteString("End Coordinates\nElements\n")
		for k, el := range g.m.elems {
			if el.hidden() || el.typ.name != name {
				continue
			}
			w.WriteString(strconv.Itoa(g.element(k)))
			for _, node := range el.nodes {
				w.WriteString(" " + strconv.Itoa(g.node(node)))
			}
			fmt.Fprintf(w, " %d\n", materials[el.matName])
		}
		w.WriteString("End Elements\n")
	}
}

// states are the steps of the results.
func (g *gidWriter) states() []gidState {
	r := g.r
	switch {
	case len(r.Modes) > 0:
		var out []gidState
		for k, mode := range r.Modes {
			out = append(out, gidState{analysis: fmt.Sprintf("Mode_%d", k+1), step: mode.F, nodes: mode.Shape, mode: true})
		}
		return out
	case len(r.Buckling) > 0:
		var out []gidState
		for k, mode := range r.Buckling {
			out = append(out, gidState{analysis: fmt.Sprintf("Buckling_%d", k+1), step: mode.Factor, nodes: mode.Shape, mode: true})
		}
		return out
	case len(r.Snapshots) > 0:
		analysis := gidLabel(r.Analysis)
		var out []gidState
		for _, s := range r.Snapshots {
			out = append(out, gidState{analysis: analysis, step: s.Time, nodes: s.Nodes, reactions: s.Reactions, elements: s.Elements, shells: s.Shells})
		}
		return out
	}
	if len(r.LoadSteps) > 0 { // a nonlinear static analysis: each load step, by its load factor
		var out []gidState
		for _, s := range everyOf(r.LoadSteps, g.every) {
			out = append(out, gidState{analysis: "Static", step: s.Load, nodes: s.Nodes, reactions: s.Reactions, elements: s.Elements, shells: s.Shells, membranes: s.Membranes})
		}
		return out
	}
	analysis := "Static"
	if r.Combination != nil {
		analysis = *r.Combination
	} else if r.Analysis != "" && r.Analysis != "static" {
		analysis = gidLabel(r.Analysis)
	}
	return []gidState{{analysis: analysis, step: 1, nodes: r.Nodes, reactions: r.Reactions, elements: r.Elements, shells: r.Shells, membranes: r.Membranes}}
}

func (g *gidWriter) results(w *bufio.Writer) {
	states := g.states()
	g.stations = max(2, g.m.Stations+1)
	for _, s := range states {
		if e := s.elements; e != nil && (e.N != nil || e.Mz != nil) {
			g.bars = true
		}
		if s.shells != nil && s.shells.Nx != nil {
			g.shells = true
		}
		g.membranes = g.membranes || s.membranes != nil
	}
	w.WriteString("GiD Post Results File 1.0\n")
	if g.bars {
		fmt.Fprintf(w, "GaussPoints \"Bars\" ElemType Linear\nNumber Of Gauss Points: %d\nNodes included\nNatural Coordinates: Internal\nEnd GaussPoints\n", g.stations)
	}
	if g.shells {
		w.WriteString("GaussPoints \"Shells\" ElemType Triangle\nNumber Of Gauss Points: 3\nNatural Coordinates: Given\n0 0\n1 0\n0 1\nEnd GaussPoints\n")
	}
	if g.membranes {
		w.WriteString("GaussPoints \"Membranes\" ElemType Triangle\nNumber Of Gauss Points: 1\nNatural Coordinates: Internal\nEnd GaussPoints\n")
	}
	for _, s := range states {
		g.state(w, s)
	}
	if !slices.Contains(g.without, "localAxes") {
		g.localAxes(w)
	}
}

// localAxes writes the local axes of the elements that have them, as GiD draws them (x red, y green, z blue).
func (g *gidWriter) localAxes(w *bufio.Writer) {
	for _, kind := range []struct{ name, shape string }{{"Beams", "Linear"}, {"Shells", "Triangle"}, {"Membranes", "Triangle"}} {
		started := false
		for k, el := range g.m.elems {
			of, axes := g.axesOf(k)
			if of != kind.name || el.hidden() {
				continue
			}
			if !started {
				started = true
				fmt.Fprintf(w, "GaussPoints \"%s_axes\" ElemType %s\nNumber Of Gauss Points: 1\nNatural Coordinates: Internal\nEnd GaussPoints\n", kind.name, kind.shape)
				fmt.Fprintf(w, "Result \"%s//Local_axes\" \"Local_axes\" %s LocalAxes OnGaussPoints \"%s_axes\"\nValues\n", kind.name, g.axesLength(kind.name), kind.name)
			}
			a, b, c := gidEuler(axes)
			fmt.Fprintf(w, "%d %s %s %s\n", g.element(k), gidNumber(a), gidNumber(b), gidNumber(c))
		}
		if started {
			w.WriteString("End Values\n")
		}
	}
}

// axesLength is the length of the arrows of the local axes of a kind of elements: 0.6 of the median side of them, so that
// those of neighbours do not cover each other, between 1 % and 10 % of the diagonal of the model.
func (g *gidWriter) axesLength(kind string) string {
	var sides []float64
	for k, el := range g.m.elems {
		if of, _ := g.axesOf(k); of == kind && !el.hidden() {
			sides = append(sides, g.m.Nodes[el.nodes[1]].sub(g.m.Nodes[el.nodes[0]]).norm())
		}
	}
	slices.Sort(sides)
	low, high := g.m.Nodes[0], g.m.Nodes[0]
	for _, p := range g.m.Nodes {
		for c := range 3 {
			low[c], high[c] = min(low[c], p[c]), max(high[c], p[c])
		}
	}
	diagonal := high.sub(low).norm()
	return strconv.FormatFloat(min(max(0.8*sides[len(sides)/2], 0.01*diagonal), 0.1*diagonal), 'g', 4, 64)
}

// axesOf gives the local axes of an element and the group of results it is in; "" for those without axes that matter
// (trusses, cables, solids).
func (g *gidWriter) axesOf(k int) (string, [3]vec3) {
	el := g.m.elems[k]
	switch {
	case el.typ.name == "MEMBRANE3" && g.m.mem != nil: // the membrane analysis
		a := g.m.mem.el[k].axes
		return "Membranes", [3]vec3{a[0], a[1], a[0].cross(a[1])}
	case el.typ.name == "MEMBRANE3" && el.shell != nil:
		return "Membranes", el.shell.axes
	case el.typ.name == "SHELL3D" && el.shell != nil:
		return "Shells", el.shell.axes
	case (el.typ.name == "FRAME2D" || el.typ.name == "FRAME3D") && el.bar != nil:
		return "Beams", el.bar.axes
	}
	return "", [3]vec3{}
}

// gidEuler gives the three angles (z, x, z, in radians) with which GiD has some axes: x = (cc·ca − sc·cb·sa,
// −sc·ca − cc·cb·sa, sb·sa), y = (cc·sa + sc·cb·ca, −sc·sa + cc·cb·ca, −sb·ca), z = (sc·sb, cc·sb, cb).
func gidEuler(axes [3]vec3) (a, b, c float64) {
	x, y, z := axes[0], axes[1], axes[2]
	s := math.Hypot(z[0], z[1])
	b = math.Atan2(s, z[2])
	if s < 1e-9 { // z is ± the global one: one angle is enough
		return math.Atan2(0-x[1]*math.Copysign(1, z[2]), x[0]), b, 0
	}
	return math.Atan2(x[2], 0-y[2]), b, math.Atan2(z[0], z[1])
}

func (g *gidWriter) state(w *bufio.Writer, s gidState) {
	header := func(name, kind, location string, components ...string) {
		if !g.wants(name) { // what comes until its end is not written
			w.Flush()
			g.gate.shut = true
		}
		fmt.Fprintf(w, "Result %q %q %s %s %s\n", name, s.analysis, gidNumber(s.step), kind, location)
		if len(components) > 0 {
			quoted := make([]string, len(components))
			for i, c := range components {
				quoted[i] = strconv.Quote(c)
			}
			w.WriteString("ComponentNames " + strings.Join(quoted, ", ") + "\n")
		}
		if unit := gidUnit(name); unit != "" { // GiD shows it in the legend
			fmt.Fprintf(w, "Unit %q\n", unit)
		}
		w.WriteString("Values\n")
	}
	end := func() {
		w.WriteString("End Values\n")
		if g.gate.shut {
			w.Flush()
			g.gate.shut = false
		}
	}
	n := len(g.m.Nodes)
	// three components on the nodes, those without values at 0
	vector := func(name string, of [3]string, components ...string) bool {
		var cols [3][]float64
		some := false
		for c, key := range of {
			cols[c] = s.nodes[key]
			some = some || cols[c] != nil
		}
		if !some {
			return false
		}
		noise := 0.0 // a rotation that is only the rounding of the solution is written as 0, as the forces of the bars
		if name == "Rotations" {
			for _, col := range cols {
				for _, v := range col {
					if !math.IsNaN(v) && !math.IsInf(v, 0) {
						noise = max(noise, 1e-8*math.Abs(v))
					}
				}
			}
		}
		header(name, "Vector", "OnNodes", components...)
		for i := range n {
			w.WriteString(strconv.Itoa(g.node(i)))
			for c := range 3 {
				v := 0.0
				if cols[c] != nil {
					v = cols[c][i]
				}
				if math.Abs(v) < noise {
					v = 0
				}
				w.WriteString(" " + gidNumber(v))
			}
			w.WriteByte('\n')
		}
		end()
		return true
	}
	used := map[string]bool{}
	if s.mode {
		vector("Mode", [3]string{"ux", "uy", "uz"}, "X-Mode", "Y-Mode", "Z-Mode")
		vector("Mode_Rotations", [3]string{"rx", "ry", "rz"}, "X-Rotation", "Y-Rotation", "Z-Rotation")
		return
	}
	for _, k := range dofNames {
		used[k] = true
	}
	vector("Displacements", [3]string{"ux", "uy", "uz"}, "X-Displ", "Y-Displ", "Z-Displ")
	vector("Rotations", [3]string{"rx", "ry", "rz"}, "X-Rotation", "Y-Rotation", "Z-Rotation")
	g.reactions(w, s, header, end)
	for _, k := range [][2]string{{"T", "Temperature"}, {"V", "Potential"}} {
		if v := s.nodes[k[0]]; v != nil {
			used[k[0]] = true
			g.scalar(w, header, end, k[1], v)
		}
	}
	// the stresses and the strains of the continuum, as a tensor GiD knows: the shear strains of the tensor are half the
	// engineering ones (γxy = 2·εxy), else the principal strains that GiD calculates from it would be wrong; the
	// engineering ones are written apart (Gamma_xy…)
	tensors := [][]string{{"sxx", "syy", "szz", "sxy", "syz", "sxz"}, {"exx", "eyy", "ezz", "gxy", "gyz", "gxz"}}
	plane := [][]string{{"sxx", "syy", "sxy", "szz"}, {"exx", "eyy", "gxy", "ezz"}}
	names := [][]string{{"Sxx", "Syy", "Szz", "Sxy", "Syz", "Sxz"}, {"Eps_xx", "Eps_yy", "Eps_zz", "Eps_xy", "Eps_yz", "Eps_xz"}}
	planeNames := [][]string{{"Sxx", "Syy", "Sxy", "Szz"}, {"Eps_xx", "Eps_yy", "Eps_xy", "Eps_zz"}}
	for t, name := range []string{"Stresses", "Strains"} {
		full, flat := tensors[t], plane[t]
		half := func(c string) float64 { // of a column
			if t == 1 && strings.HasPrefix(c, "g") {
				return 0.5
			}
			return 1
		}
		switch {
		case all(s.nodes, full):
			g.tensor(w, header, end, "Solids//"+name, "Matrix", s.nodes, full, names[t], half)
			mark(used, full)
			if t == 1 { // the engineering shear strains, as they are usually shown
				for _, c := range []string{"xy", "yz", "xz"} {
					g.scalar(w, header, end, "Solids//Gamma_"+c, s.nodes["g"+c])
				}
			}
		case all(s.nodes, flat[:3]):
			cols := flat
			if s.nodes[flat[3]] == nil {
				cols = append(slices.Clone(flat[:3]), "")
			}
			g.tensor(w, header, end, name, "PlainDeformationMatrix", s.nodes, cols, planeNames[t], half)
			mark(used, flat)
			// the principal values in the plane: those that GiD calculates sort zz among them (0 in plane stress),
			// so its second one is 0 where the first is a tension and the other a compression
			if t == 1 {
				g.scalar(w, header, end, "Gamma_xy", s.nodes["gxy"])
			}
			p1, p2 := planePrincipal(s.nodes[flat[0]], s.nodes[flat[1]], s.nodes[flat[2]], half(flat[2]))
			prefix := []string{"Stress_", "Eps_"}[t]
			g.scalar(w, header, end, prefix+"1", p1)
			g.scalar(w, header, end, prefix+"2", p2)
		default:
			continue
		}
		if t == 0 && s.nodes["vonMises"] != nil { // GiD does not calculate it from the tensor
			used["vonMises"] = true
			vm := "Von_Mises"
			if all(s.nodes, full) {
				vm = "Solids//Von_Mises"
			}
			g.scalar(w, header, end, vm, s.nodes["vonMises"])
		}
	}
	var rest []string
	for k := range s.nodes {
		if !used[k] {
			rest = append(rest, k)
		}
	}
	sort.Strings(rest)
	for _, k := range rest {
		g.scalar(w, header, end, gidName(k), s.nodes[k])
	}
	g.ground(w, s, header, end)
	g.barForces(w, s, header, end)
	g.shellForces(w, s, header, end)
	g.membraneForces(w, s, header, end)
}

func all(nodes map[string][]float64, keys []string) bool {
	for _, k := range keys {
		if nodes[k] == nil {
			return false
		}
	}
	return true
}

func mark(used map[string]bool, keys []string) {
	for _, k := range keys {
		used[k] = true
	}
}

// gidUnit is the unit of a result by its name, in the units of the models (SI); "" for those without one.
func gidUnit(name string) string {
	kind, rest, inside := strings.Cut(name, "//")
	if !inside {
		rest = ""
	}
	switch kind {
	case "Displacements", "Wear":
		return "m"
	case "Rotations":
		return "rad"
	case "Reactions", "Reactions_by_axis":
		return "N"
	case "M_Reactions", "M_Reactions_by_axis":
		return "N·m"
	case "Temperature":
		return "°C"
	case "Potential":
		return "V"
	case "Stresses", "Stress_1", "Stress_2", "Von_Mises", "Contact_Pressure":
		return "Pa"
	case "Vx", "Vy", "Vz":
		return "m/s"
	case "Ax", "Ay", "Az":
		return "m/s²"
	case "Solids":
		if rest == "Stresses" || rest == "Von_Mises" {
			return "Pa"
		}
	case "Elastic_surfaces":
		if strings.HasPrefix(rest, "m") {
			return "N·m/m²"
		}
		return "Pa"
	case "Elastic_lines":
		if strings.HasPrefix(rest, "m") || rest == "All_moments" {
			return "N·m/m"
		}
		return "N/m"
	case "Beams", "Diagrams":
		switch rest {
		case "Ground_qx", "Ground_qy", "Ground_qz":
			return "N/m"
		case "Axial_Force", "Y'_Shear", "Z'_Shear", "N", "Qy'", "Qz'":
			return "N"
		case "Torsion", "Y'_Moments", "Z'_Moments", "T", "My'", "Mz'":
			return "N·m"
		}
	case "Shells", "Membranes":
		switch rest {
		case "Axial_Force", "Shear", "N1", "N2":
			return "N/m"
		case "Moments", "M1", "M2":
			return "N·m/m"
		case "Stresses_Top", "Stresses_Bottom", "S1_Top", "S2_Top", "S1_Bottom", "S2_Bottom", "Von_Mises_Top", "Von_Mises_Bottom":
			return "Pa"
		}
	}
	return ""
}

type gidHeader func(name, kind, location string, components ...string)

func (g *gidWriter) scalar(w *bufio.Writer, header gidHeader, end func(), name string, v []float64) {
	if !g.wants(name) {
		return
	}
	header(name, "Scalar", "OnNodes")
	for i, x := range v {
		fmt.Fprintf(w, "%d %s\n", g.node(i), gidNumber(x))
	}
	end()
}

// tensor writes some values of the nodes as a tensor; a column without a name is 0.
func (g *gidWriter) tensor(w *bufio.Writer, header gidHeader, end func(), name, kind string, nodes map[string][]float64, cols, components []string, scale func(string) float64) {
	if !g.wants(name) {
		return
	}
	header(name, kind, "OnNodes", components...)
	for i := range g.m.Nodes {
		w.WriteString(strconv.Itoa(g.node(i)))
		for _, c := range cols {
			v := 0.0
			if c != "" {
				v = nodes[c][i] * scale(c)
			}
			w.WriteString(" " + gidNumber(v))
		}
		w.WriteByte('\n')
	}
	end()
}

// reactions writes the forces and the moments of the supports and of the springs at points on the nodes that have them:
// the whole vectors, and each component as arrows along its axis.
func (g *gidWriter) reactions(w *bufio.Writer, s gidState, header gidHeader, end func()) {
	for _, set := range []struct {
		keys, names  [3]string
		name, prefix string
		moments      bool
	}{{[3]string{"fx", "fy", "fz"}, [3]string{"Fx", "Fy", "Fz"}, "Reactions", "R", false},
		{[3]string{"mx", "my", "mz"}, [3]string{"Mrx", "Mry", "Mrz"}, "M_Reactions", "M", true}} {
		// a component held by a support has in its reaction the force of its springs
		at := g.pointSprings(s.nodes, set.moments)
		sprung := len(at) > 0
		var held [3]bool
		for c, key := range set.keys {
			held[c] = s.reactions[key] != nil
			for node, v := range s.reactions[key] {
				i, err := strconv.Atoi(node)
				if err != nil {
					continue
				}
				row := at[i]
				row[c] = v
				at[i] = row
			}
		}
		if len(at) == 0 {
			continue
		}
		for _, row := range at {
			for c := range 3 {
				held[c] = held[c] || sprung && row[c] != 0
			}
		}
		clean(at)
		nodes := nodesIn(at)
		g.arrows(w, header, end, set.name, set.prefix, at, nodes, -1)
		for c := range 3 {
			if held[c] {
				g.arrows(w, header, end, set.name+"_by_axis//"+set.names[c], set.names[c], at, nodes, c)
			}
		}
	}
}

// barForces writes the forces along the bars at their points.
func (g *gidWriter) barForces(w *bufio.Writer, s gidState, header gidHeader, end func()) {
	e := s.elements
	if e == nil || e.X == nil || !g.wants("Beams//Axial_Force") {
		return
	}
	// what is only the rounding of the solution (the torsion of a frame loaded symmetrically) is written as 0, so that it
	// is not drawn as if it were a force
	var noise [2]float64 // of the forces and of the moments
	for kind, lists := range [2][3][][]float64{{e.N, e.Vy, e.Vz}, {e.T, e.My, e.Mz}} {
		for _, list := range lists {
			for _, values := range list {
				for _, v := range values {
					if !math.IsNaN(v) && !math.IsInf(v, 0) {
						noise[kind] = max(noise[kind], 1e-8*math.Abs(v))
					}
				}
			}
		}
	}
	denoise := func(unit string, v float64) float64 {
		if unit == "N" && math.Abs(v) < noise[0] || unit != "N" && math.Abs(v) < noise[1] {
			return 0
		}
		return v
	}
	for _, f := range []struct {
		name, symbol string
		values       [][]float64
	}{{"Beams//Axial_Force", "N", e.N}, {"Beams//Y'_Shear", "Qy'", e.Vy}, {"Beams//Z'_Shear", "Qz'", e.Vz}, {"Beams//Torsion", "T", e.T},
		{"Beams//Y'_Moments", "My'", e.My}, {"Beams//Z'_Moments", "Mz'", e.Mz}} {
		if f.values == nil {
			continue
		}
		header(f.name, "Scalar", `OnGaussPoints "Bars"`, f.symbol)
		for k, values := range f.values {
			if len(values) == 0 || len(e.X[k]) != len(values) || g.m.elems[k].hidden() {
				continue
			}
			for i, v := range gidResample(e.X[k], values, g.stations) {
				if i == 0 {
					w.WriteString(strconv.Itoa(g.element(k)))
				}
				w.WriteString(" " + gidNumber(denoise(gidUnit(f.name), v)) + "\n")
			}
		}
		end()
	}
	// The same as vectors across the bar, for the diagrams of GiD: a scalar one is drawn in the plane of the screen, to a
	// side that depends on the view. The moments go towards the fibre in tension (Mz > 0: −y; My > 0: +z), the shears
	// towards their axis, the axial force and the torsion towards y (in the local plane xy). The fourth component is the force with its sign.
	for _, f := range []struct {
		name   string
		values [][]float64
		axis   int
		sign   float64
	}{{"N", e.N, 1, 1}, {"T", e.T, 1, 1}, {"Qy'", e.Vy, 1, 1}, {"Qz'", e.Vz, 2, 1}, {"My'", e.My, 2, 1}, {"Mz'", e.Mz, 1, -1}} {
		if f.values == nil {
			continue
		}
		header(gidDiagrams+f.name, "Vector", `OnGaussPoints "Bars"`, "x", "y", "z", f.name)
		for k, values := range f.values {
			if len(values) == 0 || len(e.X[k]) != len(values) || g.m.elems[k].hidden() || g.m.elems[k].bar == nil {
				continue
			}
			side := g.m.elems[k].bar.axes[f.axis].scale(f.sign)
			for i, v := range gidResample(e.X[k], values, g.stations) {
				v = denoise(gidUnit(gidDiagrams+f.name), v)
				if i == 0 {
					w.WriteString(strconv.Itoa(g.element(k)))
				}
				fmt.Fprintf(w, " %s %s %s %s\n", gidNumber(side[0]*v), gidNumber(side[1]*v), gidNumber(side[2]*v), gidNumber(v))
			}
		}
		end()
	}
}

// gidDiagrams begins the names of the diagrams of the bars as vectors, which are only to be drawn.
const gidDiagrams = "Diagrams//"

// gidResample gives the values at count points equally spaced from the first x to the last. At a jump (two values at
// one x) the one towards the nearer end.
func gidResample(x, v []float64, count int) []float64 {
	out := make([]float64, count)
	a, b := x[0], x[len(x)-1]
	for i := range out {
		t := a + (b-a)*float64(i)/float64(count-1)
		toEnd := i > (count-1)/2 // the side of the end: the last of the values at t
		j := sort.Search(len(x), func(j int) bool {
			if toEnd {
				return x[j] > t
			}
			return x[j] >= t
		})
		switch {
		case j == 0:
			out[i] = v[0]
		case j == len(x):
			out[i] = v[len(v)-1]
		case toEnd && x[j-1] == t:
			out[i] = v[j-1]
		case !toEnd && x[j] == t:
			out[i] = v[j]
		default:
			x0, x1 := x[j-1], x[j]
			out[i] = v[j-1] + (v[j]-v[j-1])*(t-x0)/(x1-x0)
		}
	}
	return out
}

// shellForces writes the forces, moments and stresses of the shells at their corners, averaged at each node with those of
// the elements round it that go on in its plane, of the same thickness and material (continues), as the viewer draws
// them: continuous over a wall, but not round its edges. Those of each element alone are in the results of fem.
func (g *gidWriter) shellForces(w *bufio.Writer, s gidState, header gidHeader, end func()) {
	sh := s.shells
	if sh == nil || sh.Nx == nil {
		return
	}
	// The matrices: xx, yy, zz, xy, yz, xz, named by their symbol and the local axes (Nx', Ny', Nxy'). And their principal
	// values in the plane of the shell (N1, N2), each as a result of its own: GiD sorts the 0 of the normal among those that
	// it calculates, so its second one is 0 where the first is a tension and the other a compression.
	matrix := func(name, symbol, suffix string, xx, yy, xy [][]float64, smooth [][][]float64) {
		if smooth[0] != nil && smooth[1] != nil && smooth[2] != nil {
			xx, yy, xy = smooth[0], smooth[1], smooth[2]
		}
		if xx == nil || yy == nil || xy == nil || !g.wants(name) {
			return
		}
		corners := func(value func(k, c int) string) {
			for k := range xx {
				if len(xx[k]) < 3 {
					continue
				}
				w.WriteString(strconv.Itoa(g.element(k)))
				for c := range 3 {
					w.WriteString(" " + value(k, c) + "\n")
				}
			}
			end()
		}
		shear := symbol
		if symbol == "S" {
			shear = "T" // the stresses: Sx', Sy', Txy'
		}
		header(name, "Matrix", `OnGaussPoints "Shells"`, symbol+"x'", symbol+"y'", symbol+"z'", shear+"xy'", shear+"yz'", shear+"xz'")
		corners(func(k, c int) string {
			return gidNumber(xx[k][c]) + " " + gidNumber(yy[k][c]) + " 0 " + gidNumber(xy[k][c]) + " 0 0"
		})
		for i, label := range []string{symbol + "1", symbol + "2"} {
			header("Shells//"+label+suffix, "Scalar", `OnGaussPoints "Shells"`, label)
			corners(func(k, c int) string {
				p1, p2 := planePrincipal(xx[k][c:c+1], yy[k][c:c+1], xy[k][c:c+1], 1)
				return gidNumber([2]float64{p1[0], p2[0]}[i])
			})
		}
	}
	matrix("Shells//Axial_Force", "N", "", sh.Nx, sh.Ny, sh.Nxy, sh.smooth[:3])
	matrix("Shells//Moments", "M", "", sh.Mx, sh.My, sh.Mxy, sh.smooth[3:])
	if sh.Qx != nil && sh.Qy != nil {
		header("Shells//Shear", "Vector", `OnGaussPoints "Shells"`, "Qx'", "Qy'", "Q0")
		for k := range sh.Qx {
			if sh.Qx[k] == nil || sh.Qy[k] == nil {
				continue
			}
			for c := range 3 {
				if c == 0 {
					w.WriteString(strconv.Itoa(g.element(k)))
				}
				qx, qy := *sh.Qx[k], *sh.Qy[k]
				if x, y := sh.smoothQ[0], sh.smoothQ[1]; x != nil && y != nil && len(x[k]) > c && len(y[k]) > c {
					qx, qy = x[k][c], y[k][c]
				}
				fmt.Fprintf(w, " %s %s 0\n", gidNumber(qx), gidNumber(qy))
			}
		}
		end()
	}
	for _, face := range []struct {
		name string
		s    *ShellStress
	}{{"_Top", sh.Top}, {"_Bottom", sh.Bottom}} {
		if face.s != nil {
			matrix("Shells//Stresses"+face.name, "S", face.name, face.s.Sxx, face.s.Syy, face.s.Sxy, face.s.smooth[:])
			g.shellVonMises(w, "Shells//Von_Mises"+face.name, face.s, header, end)
		}
	}
}

// shellVonMises writes the von Mises stress of a face at the corners: that of the stresses averaged at each node, as they
// are written.
func (g *gidWriter) shellVonMises(w *bufio.Writer, name string, s *ShellStress, header gidHeader, end func()) {
	values := s.Smoothed
	if values == nil {
		values = s.VonMises
	}
	if values == nil || !g.wants(name) {
		return
	}
	header(name, "Scalar", `OnGaussPoints "Shells"`, "Von_Mises")
	for k, v := range values {
		if len(v) < 3 {
			continue
		}
		w.WriteString(strconv.Itoa(g.element(k)))
		for _, x := range v[:3] {
			w.WriteString(" " + gidNumber(x) + "\n")
		}
	}
	end()
}

// membraneForces writes the principal forces per width of the membranes and their state, at their centre.
func (g *gidWriter) membraneForces(w *bufio.Writer, s gidState, header gidHeader, end func()) {
	mr := s.membranes
	if mr == nil {
		return
	}
	for _, f := range []struct {
		name   string
		values []*float64
	}{{"Membranes//N1", mr.N1}, {"Membranes//N2", mr.N2}, {"Membranes//State", mr.State}} {
		header(f.name, "Scalar", `OnGaussPoints "Membranes"`)
		for k, v := range f.values {
			if v != nil && !g.m.elems[k].hidden() {
				fmt.Fprintf(w, "%d %s\n", g.element(k), gidNumber(*v))
			}
		}
		end()
	}
}

// gidLabel is the name of an analysis as GiD shows it.
func gidLabel(s string) string {
	if s == "" {
		return "Analysis"
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// gidName is the name of a value of the nodes: plasticStrain → Plastic_Strain.
func gidName(key string) string {
	var b strings.Builder
	for i, c := range key {
		switch {
		case i == 0:
			b.WriteString(strings.ToUpper(string(c)))
		case c >= 'A' && c <= 'Z':
			b.WriteByte('_')
			b.WriteRune(c)
		default:
			b.WriteRune(c)
		}
	}
	return b.String()
}

// gidNumber writes a number exactly enough for GiD (as float64, shortest form); NaN and ±Inf as 0.
func gidNumber(v float64) string {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return "0"
	}
	return strconv.FormatFloat(v, 'g', -1, 64)
}

// numbered checks the numbers of nodes or elements: positive and each once.
func numbered(ids []int) error {
	seen := make(map[int]bool, len(ids))
	for _, id := range ids {
		if id < 1 {
			return fmt.Errorf("%d is not a number of GiD (1 or more)", id)
		}
		if seen[id] {
			return fmt.Errorf("%d is given twice", id)
		}
		seen[id] = true
	}
	return nil
}

// gidNumberOf is the number of item i: ids[i], or past top, the largest of ids.
func gidNumberOf(ids []int, top, i int) int {
	if i < len(ids) {
		return ids[i]
	}
	return top + i - len(ids) + 1
}

func (g *gidWriter) node(i int) int    { return gidNumberOf(g.nodeIDs, g.nodeTop, i) }
func (g *gidWriter) element(k int) int { return gidNumberOf(g.elemIDs, g.elemTop, k) }

// planePrincipal are the largest and the smallest principal values of a tensor in the plane (xy times scale: ½ for the
// engineering shear strain).
func planePrincipal(xx, yy, xy []float64, scale float64) (p1, p2 []float64) {
	p1, p2 = make([]float64, len(xx)), make([]float64, len(xx))
	for i := range xx {
		c, d := (xx[i]+yy[i])/2, (xx[i]-yy[i])/2
		r := math.Hypot(d, scale*xy[i])
		p1[i], p2[i] = c+r, c-r
	}
	return p1, p2
}
