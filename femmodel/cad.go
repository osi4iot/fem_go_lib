package femmodel

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
)

// CAD files are meshed with Gmsh (https://gmsh.info, GPL), run as a program of its own and not linked: first it tells the
// solids and faces of the geometry, with their names, and then it meshes them. Its script has only numbers and the fixed
// names of the files of its folder: nothing of a file or of what people wrote goes into it.

// cadFiles are the CAD files that are read, by their extension, and whether they tell their unit.
var cadFiles = map[string]struct {
	name string
	unit bool
}{".step": {"geometry.step", true}, ".stp": {"geometry.step", true}, ".brep": {"geometry.brep", false}, ".xao": {"geometry.xao", false}}

// IsCAD tells whether a file is meshed with Gmsh, by its name.
func IsCAD(file string) bool {
	_, ok := cadFiles[strings.ToLower(filepath.Ext(file))]
	return ok
}

const (
	probeFile = "probe.xao"
	meshFile  = "mesh.msh"
	// elements for each cube of the size, of the meshes of Gmsh
	tetrasPerCube = 8.5
	// what a mesh whose size is not given has at most, about
	automaticElements = 40_000
	maxGmshOutput     = 2 << 30
)

// what Gmsh says at the end when there was some error
var gmshSummary = regexp.MustCompile(`^(-+$|Mesh generation error summary| +\d+ (warning|error)|Check the full log)`)

// gmshRun runs Gmsh in a folder, tells its lines to log and gives them.
func gmshRun(ctx context.Context, program, dir string, log io.Writer, args ...string) ([]string, error) {
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.Dir = dir
	// (its options of the user are not read, and what it leaves goes with the folder)
	cmd.Env = append(os.Environ(), "HOME="+dir, "TMPDIR="+dir)
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("gmsh could not be started: %w", err)
	}
	var lines []string
	failure, distorted := "", false
	r := bufio.NewReaderSize(out, 1<<16)
	for {
		line, err := r.ReadString('\n')
		// (what it tells of its progress is written over)
		for part := range strings.SplitSeq(strings.TrimRight(line, "\n"), "\r") {
			part = strings.TrimRight(part, " ")
			if part == "" {
				continue
			}
			lines = append(lines, part)
			text, isInfo := strings.CutPrefix(part, "Info    : ")
			if message, ok := strings.CutPrefix(part, "Error   : "); ok && failure == "" {
				// (it writes the mesh all the same: straighten mends it)
				if strings.Contains(message, "below critical value") || strings.Contains(message, "reach critical value") {
					distorted = true
				} else if !distorted || !gmshSummary.MatchString(message) {
					failure = message
				}
			}
			if log != nil && !strings.HasPrefix(part, "geometry ") && !(isInfo && (strings.HasPrefix(text, "[") || strings.HasPrefix(text, "Iteration "))) {
				fmt.Fprintln(log, "gmsh: "+text)
			}
		}
		if err != nil {
			break
		}
	}
	err = cmd.Wait()
	if ctx.Err() != nil {
		return nil, context.Cause(ctx)
	}
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		if failure == "" && exit.ExitCode() < 0 {
			return nil, refuse("Gmsh ended suddenly (%v): the mesh may need more memory than there is; give a larger size", err)
		}
		err = nil
		if failure != "" || !distorted {
			failure = strings.TrimSpace(failure + " (" + exit.String() + ")")
		}
	}
	if err != nil {
		return nil, err
	}
	if failure != "" {
		return nil, refuse("Gmsh could not mesh the geometry: %s", failure)
	}
	return lines, nil
}

// stepUnit is that in which Gmsh takes a file that tells its own: mm, that of the tolerances of OpenCASCADE, so that a part of
// tenths of a millimetre is meshed as well as a building.
const stepUnit = 0.001

// cadGeometry is the script that reads the geometry.
func cadGeometry(file string, separate bool) string {
	s := "SetFactory(\"OpenCASCADE\");\nGeometry.OCCTargetUnit = \"MM\";\nGeneral.ProgressMeterStep = 100;\n"
	// (ShapeFromFile would take the solids, and leave out the surfaces and the lines beside them)
	s += fmt.Sprintf("Merge %q;\n", file)
	if !separate {
		s += joinScript
	}
	return s
}

// joinScript gives the solids, the surfaces beside them and the lines beside these the same points where they touch.
// (Coherence would do it only among the solids)
const joinScript = `v() = Volume{:};
s() = Surface{:};
l() = Curve{:};
If (#s() > 0)
  l() -= Abs(Boundary{ Surface{s()}; });
EndIf
If (#v() > 0)
  s() -= Abs(Boundary{ Volume{v()}; });
EndIf
If (#v() + #s() + #l() > 1)
  BooleanFragments{ Volume{v()}; Surface{s()}; Curve{l()}; Delete; }{ }
EndIf
`

const probeScript = `v() = Volume{:};
s() = Surface{:};
For i In {0:#v()-1}
  c() = CenterOfMass Volume{v(i)}; m = Mass Volume{v(i)}; b() = Abs(Boundary{ Volume{v(i)}; });
  Printf("geometry solid %.0f %.17g %.17g %.17g %.17g", v(i), m, c(0), c(1), c(2));
  For j In {0:#b()-1}
    Printf("geometry of %.0f %.0f", v(i), b(j));
  EndFor
EndFor
For i In {0:#s()-1}
  c() = CenterOfMass Surface{s(i)}; m = Mass Surface{s(i)}; b() = BoundingBox Surface{s(i)};
  Printf("geometry face %.0f %.17g %.17g %.17g %.17g", s(i), m, c(0), c(1), c(2));
  Printf("geometry box %.17g %.17g %.17g %.17g %.17g %.17g", b(0), b(1), b(2), b(3), b(4), b(5));
EndFor
l() = Curve{:};
For i In {0:#l()-1}
  c() = CenterOfMass Curve{l(i)}; m = Mass Curve{l(i)};
  Printf("geometry edge %.0f %.17g %.17g %.17g %.17g", l(i), m, c(0), c(1), c(2));
  b() = BoundingBox Curve{l(i)};
  Printf("geometry box %.17g %.17g %.17g %.17g %.17g %.17g", b(0), b(1), b(2), b(3), b(4), b(5));
EndFor
p() = Point{:};
For i In {0:#p()-1}
  c() = Point{p(i)};
  Printf("geometry point %.0f 0 %.17g %.17g %.17g", p(i), c(0), c(1), c(2));
EndFor
`

var probeLine = regexp.MustCompile(`geometry (solid|of|face|box|edge|point)((?: \S+)+)$`)

// xaoNames are the names in what Gmsh writes of a geometry.
type xaoNames struct {
	Points []xaoEntity `xml:"geometry>topology>vertices>vertex"`
	Edges  []xaoEntity `xml:"geometry>topology>edges>edge"`
	Faces  []xaoEntity `xml:"geometry>topology>faces>face"`
	Solids []xaoEntity `xml:"geometry>topology>solids>solid"`
	Groups []struct {
		Name      string `xml:"name,attr"`
		Dimension string `xml:"dimension,attr"`
		Elements  []struct {
			Index int `xml:"index,attr"`
		} `xml:"element"`
	} `xml:"groups>group"`
}

type xaoEntity struct {
	Index int    `xml:"index,attr"`
	Name  string `xml:"name,attr"`
}

// probed is what Gmsh tells of a geometry.
type probed struct {
	Geometry
	groups   map[string]GeometryGroup // those of the file
	area     float64
	warnings []string
}

func (g *Geometry) diagonal() float64 {
	var d float64
	for k := range 3 {
		d += (g.Box[1][k] - g.Box[0][k]) * (g.Box[1][k] - g.Box[0][k])
	}
	return math.Sqrt(d)
}

func probeCAD(ctx context.Context, program, dir, file string, c *CADMeshing, log io.Writer) (*probed, error) {
	if err := os.WriteFile(filepath.Join(dir, "probe.geo"), []byte(cadGeometry(file, c.Separate)+probeScript), 0o600); err != nil {
		return nil, err
	}
	lines, err := gmshRun(ctx, program, dir, log, "probe.geo", "-0", "-o", probeFile)
	if err != nil {
		return nil, err
	}
	unit := units[c.Unit]
	if cadFiles[filepath.Ext(file)].unit {
		unit = stepUnit
	}
	g := &probed{Geometry: Geometry{From: "cad", Box: &[2][3]float64{{math.Inf(1), math.Inf(1), math.Inf(1)}, {math.Inf(-1), math.Inf(-1), math.Inf(-1)}}}, groups: map[string]GeometryGroup{}}
	bounds := map[int][]int{}
	for _, line := range lines {
		m := probeLine.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		var v []float64
		for _, f := range strings.Fields(m[2]) {
			x, err := strconv.ParseFloat(f, 64)
			if err != nil {
				return nil, refuse("Gmsh told something of the geometry that is not a number: %.100s", line)
			}
			v = append(v, x)
		}
		switch {
		case m[1] == "of" && len(v) == 2:
			bounds[int(v[1])] = append(bounds[int(v[1])], int(v[0]))
		case m[1] == "box" && len(v) == 6:
			for k := range 3 {
				g.Box[0][k], g.Box[1][k] = math.Min(g.Box[0][k], v[k]*unit), math.Max(g.Box[1][k], v[k+3]*unit)
			}
		case len(v) == 5:
			e := GeometryEntity{Tag: int(v[0]), Centre: [3]float64{v[2] * unit, v[3] * unit, v[4] * unit}}
			switch m[1] {
			case "solid":
				e.Measure = v[1] * unit * unit * unit
				g.Solids = append(g.Solids, e)
			case "face":
				e.Measure = v[1] * unit * unit
				g.area += e.Measure
				g.Faces = append(g.Faces, e)
			case "edge":
				e.Measure = v[1] * unit
				g.Edges = append(g.Edges, e)
			case "point":
				g.Points = append(g.Points, e)
			}
		}
	}
	if len(g.Faces)+len(g.Edges) == 0 {
		return nil, refuse("the file has no solids, surfaces or lines")
	}
	diagonal := g.diagonal()
	if !(diagonal > 0) || math.IsInf(diagonal, 0) {
		return nil, refuse("the geometry has no size")
	}
	g.place()
	for i := range g.Faces {
		g.Faces[i].Solids = bounds[g.Faces[i].Tag]
	}
	return g, g.names(filepath.Join(dir, probeFile))
}

// place tells where each part is in the box of the geometry.
func (g *Geometry) place() {
	diagonal := g.diagonal()
	for _, l := range g.lists() {
		list := *l
		for i := range list {
			for k := range 3 {
				// (0.5 across a flat geometry)
				list[i].At[k] = 0.5
				if d := g.Box[1][k] - g.Box[0][k]; d > 1e-9*diagonal {
					list[i].At[k] = (list[i].Centre[k] - g.Box[0][k]) / d
				}
			}
		}
	}
}

// names takes those of the file, and its groups.
func (g *probed) names(file string) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	var x xaoNames
	if err := xml.NewDecoder(bufio.NewReaderSize(f, 1<<20)).Decode(&x); err != nil {
		return refuse("the names of the geometry cannot be read: %v", err)
	}
	// (they are in the order in which the script told them)
	if len(x.Faces) != len(g.Faces) || len(x.Solids) != len(g.Solids) || len(x.Edges) != len(g.Edges) || len(x.Points) != len(g.Points) {
		g.warnings = append(g.warnings, "the names of the parts of the geometry could not be read")
		return nil
	}
	for _, s := range x.Solids {
		if s.Index >= 0 && s.Index < len(g.Solids) {
			g.Solids[s.Index].Name = nameOf(s.Name)
		}
	}
	for _, s := range x.Faces {
		if s.Index >= 0 && s.Index < len(g.Faces) {
			g.Faces[s.Index].Name = nameOf(s.Name)
		}
	}
	other := 0
	for _, group := range x.Groups {
		var out GeometryGroup
		named := 0
		if kind, ok := xaoKinds[group.Dimension]; ok {
			list, all := out.lists()[kind], *g.lists()[kind]
			for _, e := range group.Elements {
				if e.Index >= 0 && e.Index < len(all) {
					*list = append(*list, GeometryRef{Tag: all[e.Index].Tag})
				}
			}
			named = len(*list)
		}
		if named == 0 {
			other++
		} else if name := strings.TrimSpace(group.Name); name != "" {
			g.groups[name] = out
		}
	}
	if other > 0 {
		g.warnings = append(g.warnings, fmt.Sprintf("%d groups of the file have nothing of the geometry: they are not used", other))
	}
	return nil
}

// cadGroup is a group of the mesh, by the numbers of the geometry.
type cadGroup struct {
	name   string
	points []int
	edges  []int
	solids []int
	faces  []int
	own    bool // of the solids: each one is in one of these
}

// (by their kinds, as lists gives them)
func groupOf(name string, tags [4][]int) cadGroup {
	return cadGroup{name: name, points: tags[0], edges: tags[1], faces: tags[2], solids: tags[3]}
}

// group gives the groups of the mesh: the solids, by their name; the faces and the groups named in the file; and those of
// people, whose references are brought up to date in c.
func (g *probed) group(c *CADMeshing) []cadGroup {
	var out []cadGroup
	taken := map[string]bool{}
	for name := range c.Groups {
		taken[name] = true
	}
	named := func(list []GeometryEntity, faces bool) {
		byName := map[string]int{}
		for i := range list {
			e := &list[i]
			if e.Name == "" && faces {
				continue
			}
			name := e.Name
			if name == "" {
				name = "Solid"
				if len(list) > 1 {
					name = fmt.Sprintf("Solid %d", e.Tag)
				}
			}
			k, ok := byName[name]
			if !ok {
				if len(out) >= maxGeometryGroups {
					if faces {
						continue
					}
					name = "Other solids"
					if k, ok = byName[name]; !ok {
						k = len(out)
					}
				} else {
					k = len(out)
				}
				if !ok {
					byName[name] = k
					out = append(out, cadGroup{name: free(name, taken), own: !faces})
				}
			}
			e.Group = out[k].name
			if faces {
				out[k].faces = append(out[k].faces, e.Tag)
			} else {
				out[k].solids = append(out[k].solids, e.Tag)
			}
		}
	}
	named(g.Solids, false)
	named(g.Faces, true)
	for _, name := range slices.Sorted(maps.Keys(g.groups)) {
		if taken[name] {
			continue
		}
		refs := g.groups[name]
		var tags [4][]int
		for kind, list := range refs.lists() {
			for _, r := range *list {
				tags[kind] = append(tags[kind], r.Tag)
			}
		}
		given := groupOf(free(name, taken), tags)
		// (the parts tell the group they are in, if they have no other)
		for kind, list := range g.lists() {
			for i := range *list {
				if e := &(*list)[i]; e.Group == "" && slices.Contains(tags[kind], e.Tag) {
					e.Group = given.name
				}
			}
		}
		out = append(out, given)
	}
	return append(out, g.given(c.Groups, c.Sizes)...)
}

// given are the groups that people named, whose references are brought up to date there.
func (g *probed) given(named map[string]GeometryGroup, sizes map[string]LocalSize) (out []cadGroup) {
	same := sameInCAD
	if g.From == Scene {
		same = sameInScene
	}
	for _, name := range slices.Sorted(maps.Keys(named)) {
		refs, now := named[name], GeometryGroup{}
		var tags [4][]int
		n := 0
		for kind, list := range refs.lists() {
			found, moved, lost := find(*list, *g.lists()[kind], same)
			if lost > 0 {
				g.warnings = append(g.warnings, fmt.Sprintf("%s: %d of its %s are not in the geometry any more: name them again", name, lost, kinds[kind]))
			}
			if moved > 0 {
				g.warnings = append(g.warnings, fmt.Sprintf("%s: %d of its %s have moved or changed, and the nearest ones were taken: check them", name, moved, kinds[kind]))
			}
			for _, e := range found {
				at := e.At
				*now.lists()[kind] = append(*now.lists()[kind], GeometryRef{e.Tag, &at, e.Measure})
				tags[kind] = append(tags[kind], e.Tag)
				n++
			}
		}
		if n == 0 {
			delete(named, name)
			delete(sizes, name)
			continue
		}
		named[name] = now
		out = append(out, groupOf(name, tags))
	}
	return out
}

func (g *Geometry) measure(list []GeometryEntity, tags []int) (sum float64) {
	for _, e := range list {
		if slices.Contains(tags, e.Tag) {
			sum += e.Measure
		}
	}
	return sum
}

// around is the area of the surfaces of some solids.
func (g *Geometry) around(solids []int) (sum float64) {
	for _, f := range g.Faces {
		if slices.ContainsFunc(f.Solids, func(s int) bool { return slices.Contains(solids, s) }) {
			sum += f.Measure
		}
	}
	return sum
}

// size is the general size of the elements: that given, or one that suits the thickness of the parts without too many.
func (g *probed) size(c *CADMeshing, p *Parts) float64 {
	if c.Size > 0 {
		return c.Size
	}
	h := g.diagonal() / 20
	volume, area := g.measure(g.Solids, p.Solids), g.measure(g.Faces, p.Faces)
	if volume > 0 {
		h = min(h, 2*volume/g.around(p.Solids))
	}
	h = max(h, math.Cbrt(tetrasPerCube*volume/automaticElements), math.Sqrt(c.shells(p)*area/automaticElements))
	digits := math.Pow(10, 2-math.Ceil(math.Log10(h)))
	return math.Round(h*digits) / digits
}

// quadratic: the solids have elements with nodes at the middle of their sides.
func (c *CADMeshing) quadratic(p *Parts) bool { return len(p.Solids) > 0 && c.Element != "TETRA4" }

// shells is how many shells there are in a square of the size of the elements: four in each triangle of a quadratic mesh.
func (c *CADMeshing) shells(p *Parts) float64 {
	if c.quadratic(p) {
		return 4 * 2.3
	}
	return 2.3
}

// count estimates how many elements the mesh will have.
func (g *probed) count(size float64, c *CADMeshing, p *Parts, groups []cadGroup) float64 {
	volume, area := g.measure(g.Solids, p.Solids), g.measure(g.Faces, p.Faces)
	of := func(volume, area, size float64) float64 {
		return c.shells(p)*area/(size*size) + tetrasPerCube*volume/(size*size*size)
	}
	n := of(volume, area, size) + 2*g.measure(g.Edges, p.Edges)/size
	deep := 0.0
	if volume > 0 {
		deep = 2 * volume / g.around(p.Solids)
	}
	for _, group := range groups {
		s, ok := c.Sizes[group.name]
		if !ok || s.Size >= size {
			continue
		}
		// (around an edge and a point, those of a cylinder and a ball as far as they are of about that size)
		if around := s.distance() / 4; len(group.edges)+len(group.points) > 0 {
			length, points := g.measure(g.Edges, group.edges), float64(len(group.points))
			n += of(min(volume, math.Pi*around*around*length+4*around*around*around*points), min(area, 2*around*length+4*around*around*points), s.Size)
		}
		surface := g.measure(g.Faces, group.faces)
		// (a layer of a few elements of its size beside a surface; more, as they grow over the distance)
		n += of(min(volume, g.measure(g.Solids, group.solids)+surface*min(s.distance()/4, deep)), min(area, surface), s.Size)
	}
	return n
}

func (s LocalSize) distance() float64 {
	if s.Distance > 0 {
		return s.Distance
	}
	return 10 * s.Size
}

func numbers(list []int) string {
	return strings.Trim(strings.ReplaceAll(fmt.Sprint(list), " ", ", "), "[]")
}

// meshScript meshes the geometry. unit is that of the coordinates of the file, in m.
func (c *CADMeshing) meshScript(size, unit float64, p *Parts, solids []GeometryEntity, groups []cadGroup) string {
	var s strings.Builder
	var out []int
	for _, e := range solids {
		if !slices.Contains(p.Solids, e.Tag) {
			out = append(out, e.Tag)
		}
	}
	if len(out) > 0 { // (its surfaces stay)
		fmt.Fprintf(&s, "Delete { Volume{%s}; }\n", numbers(out))
	}
	fmt.Fprintf(&s, "Delete Physicals;\nMesh.MeshSizeMax = %.17g;\nMesh.MeshSizeFromPoints = 0;\nMesh.MeshSizeFromCurvature = %d;\n", size/unit, c.Curvature)
	fmt.Fprintf(&s, "Mesh.SaveAll = 1;\nMesh.MshFileVersion = 2.2;\nMesh.Binary = 0;\nGeneral.NumThreads = %d;\n", min(8, runtime.GOMAXPROCS(0)))
	if c.quadratic(p) {
		s.WriteString("Mesh.ElementOrder = 2;\nMesh.HighOrderOptimize = 1;\n")
	}
	n := 0
	var fields []int
	for _, g := range groups {
		local, ok := c.Sizes[g.name]
		if !ok || local.Size >= size {
			continue
		}
		in := slices.DeleteFunc(slices.Clone(g.solids), func(tag int) bool { return slices.Contains(out, tag) })
		if len(in) > 0 {
			n++
			fmt.Fprintf(&s, "Field[%d] = Constant;\nField[%d].VIn = %.17g;\nField[%d].VOut = 1e22;\nField[%d].VolumesList = {%s};\nField[%d].IncludeBoundary = 1;\n", n, n, local.Size/unit, n, n, numbers(in), n)
			fields = append(fields, n)
		}
		for _, from := range []struct {
			list string
			tags []int
		}{{"SurfacesList", g.faces}, {"CurvesList", g.edges}, {"PointsList", g.points}} {
			if len(from.tags) == 0 {
				continue
			}
			n += 2
			fmt.Fprintf(&s, "Field[%d] = Distance;\nField[%d].%s = {%s};\nField[%d].Sampling = 60;\n", n-1, n-1, from.list, numbers(from.tags), n-1)
			fmt.Fprintf(&s, "Field[%d] = Threshold;\nField[%d].InField = %d;\nField[%d].SizeMin = %.17g;\nField[%d].SizeMax = %.17g;\nField[%d].DistMin = 0;\nField[%d].DistMax = %.17g;\n",
				n, n, n-1, n, local.Size/unit, n, size/unit, n, n, local.distance()/unit)
			fields = append(fields, n)
		}
	}
	if len(fields) > 0 {
		fmt.Fprintf(&s, "Field[%d] = Min;\nField[%d].FieldsList = {%s};\nBackground Field = %d;\nMesh.MeshSizeExtendFromBoundary = 0;\n", n+1, n+1, numbers(fields), n+1)
	}
	return s.String()
}

// cadMesh is what Gmsh writes: its nodes, the elements of its solids and faces, the lines of its edges and the nodes of its
// points, with the number of each one's.
type cadMesh struct {
	nodes  [][3]float64
	tetras [][]int
	solids []int
	faces  map[int][][]int
	edges  map[int][][]int
	points map[int][][]int
}

// readMsh reads a mesh of Gmsh (MSH 2.2, text), without the nodes that no solid, face or edge has.
func readMsh(r io.Reader, unit float64) (*cadMesh, error) {
	in := bufio.NewReaderSize(io.LimitReader(r, maxGmshOutput), 1<<20)
	bad := func(what string) error { return fmt.Errorf("the mesh of Gmsh cannot be read: %s", what) }
	fields := func() ([]string, error) {
		line, err := in.ReadString('\n')
		if err != nil {
			return nil, bad("it ends too soon")
		}
		return strings.Fields(line), nil
	}
	count := func() (int, error) {
		f, err := fields()
		if err != nil || len(f) != 1 {
			return 0, bad("a count is missing")
		}
		n, err := strconv.Atoi(f[0])
		if err != nil || n < 0 {
			return 0, bad("a count is not a number")
		}
		return n, nil
	}
	m := &cadMesh{faces: map[int][][]int{}, edges: map[int][][]int{}, points: map[int][][]int{}}
	at := map[int][3]float64{}
	index := map[int]int{}
	node := func(tag int) (int, bool) {
		if k, ok := index[tag]; ok {
			return k, true
		}
		p, ok := at[tag]
		index[tag] = len(m.nodes)
		m.nodes = append(m.nodes, p)
		return len(m.nodes) - 1, ok
	}
	// the nodes of each type of element, and the place of each in go.fem: Gmsh gives the edges of a tetrahedron as
	// 0-1, 1-2, 2-0, 3-0, 3-2 and 3-1
	types := map[int][]int{15: {0}, 1: {0, 1}, 8: {0, 1, 2}, 2: {0, 1, 2}, 9: {0, 1, 2, 3, 4, 5}, 4: {0, 1, 2, 3}, 11: {0, 1, 2, 3, 4, 5, 6, 7, 9, 8}}
	dims := map[int]int{15: 0, 1: 1, 8: 1, 2: 2, 9: 2, 4: 3, 11: 3}
	type element struct {
		dim   int
		of    int
		nodes []int
	}
	var elements []element
	for {
		line, err := in.ReadString('\n')
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		switch strings.TrimSpace(line) {
		case "$Nodes":
			n, err := count()
			if err != nil {
				return nil, err
			}
			for range n {
				f, err := fields()
				if err != nil || len(f) != 4 {
					return nil, bad("a node is wrong")
				}
				tag, err := strconv.Atoi(f[0])
				var p [3]float64
				for k := range 3 {
					x, e := strconv.ParseFloat(f[k+1], 64)
					err = errors.Join(err, e)
					p[k] = x * unit
				}
				if err != nil {
					return nil, bad("a node is wrong")
				}
				at[tag] = p
			}
		case "$Elements":
			n, err := count()
			if err != nil {
				return nil, err
			}
			for range n {
				f, err := fields()
				if err != nil {
					return nil, err
				}
				v := make([]int, len(f))
				for i, x := range f {
					if v[i], err = strconv.Atoi(x); err != nil {
						return nil, bad("an element is wrong")
					}
				}
				// its number, its type, how many tags (of a physical group and of the geometry first), and its nodes
				if len(v) < 3 {
					return nil, bad("an element is wrong")
				}
				order, ok := types[v[1]]
				if !ok {
					continue
				}
				if len(v) < 4+len(order) || v[2] < 2 || len(v) != 3+v[2]+len(order) {
					return nil, bad("an element is wrong")
				}
				nodes := make([]int, len(order))
				for i, k := range order {
					nodes[i] = v[3+v[2]+k]
				}
				elements = append(elements, element{dims[v[1]], v[4], nodes})
			}
		}
	}
	for _, e := range elements {
		if e.dim == 0 {
			continue
		}
		for i, tag := range e.nodes {
			k, ok := node(tag)
			if !ok {
				return nil, bad(fmt.Sprintf("there is no node %d", tag))
			}
			e.nodes[i] = k
		}
		switch e.dim {
		case 1:
			m.edges[e.of] = append(m.edges[e.of], e.nodes)
		case 2:
			m.faces[e.of] = append(m.faces[e.of], e.nodes)
		default:
			m.tetras, m.solids = append(m.tetras, e.nodes), append(m.solids, e.of)
		}
	}
	// (the points of no line are not of the model)
	for _, e := range elements {
		if e.dim > 0 {
			continue
		}
		if k, ok := index[e.nodes[0]]; ok {
			m.points[e.of] = append(m.points[e.of], []int{k})
		}
	}
	return m, nil
}

// the corners of each edge of a TETRA10, in the order of its middle nodes, and where its shape is looked at (the last three
// of the four coordinates): its nodes, its Gauss points and its centre
var (
	tetraEdges  = [6][2]int{{0, 1}, {1, 2}, {2, 0}, {3, 0}, {3, 1}, {3, 2}}
	tetraPoints = func() [][4]float64 {
		const a, b = 0.5854101966249685, 0.1381966011250105
		out := [][4]float64{{0.25, 0.25, 0.25, 0.25}}
		for i := range 4 {
			corner, gauss := [4]float64{}, [4]float64{b, b, b, b}
			corner[i], gauss[i] = 1, a
			out = append(out, corner, gauss)
		}
		for _, e := range tetraEdges {
			middle := [4]float64{}
			middle[e[0]], middle[e[1]] = 0.5, 0.5
			out = append(out, middle)
		}
		return out
	}()
)

// leastTetra is how little of its volume with straight edges a TETRA10 has at some of its points; not positive, it is folded.
const leastTetra = 0.02

func (m *cadMesh) folded(tetra []int) bool {
	det := func(v [4][3]float64) float64 {
		var d [3][3]float64
		for i := range 3 {
			for k := range 3 {
				d[i][k] = v[i+1][k] - v[0][k]
			}
		}
		return d[0][0]*(d[1][1]*d[2][2]-d[1][2]*d[2][1]) - d[0][1]*(d[1][0]*d[2][2]-d[1][2]*d[2][0]) + d[0][2]*(d[1][0]*d[2][1]-d[1][1]*d[2][0])
	}
	var corners [4][3]float64
	for i := range 4 {
		corners[i] = m.nodes[tetra[i]]
	}
	least := leastTetra * det(corners)
	for _, l := range tetraPoints {
		var v [4][3]float64
		for k := range 3 {
			for i := range 4 {
				v[i][k] = (4*l[i] - 1) * corners[i][k]
			}
			for j, e := range tetraEdges {
				x := m.nodes[tetra[4+j]][k]
				v[e[0]][k] += 4 * l[e[1]] * x
				v[e[1]][k] += 4 * l[e[0]] * x
			}
		}
		if det(v) < least {
			return true
		}
	}
	return false
}

// straighten gives straight edges to the TETRA10 that the curves of the geometry fold, as those larger than the hole they
// are beside, which cannot be calculated; their neighbours are looked at again. It says how many there were.
func (m *cadMesh) straighten() int {
	done := map[int]bool{}
	for {
		before := len(done)
		for i, t := range m.tetras {
			if len(t) != 10 || done[i] || !m.folded(t) {
				continue
			}
			done[i] = true
			for j, e := range tetraEdges {
				for k := range 3 {
					m.nodes[t[4+j]][k] = (m.nodes[t[e[0]]][k] + m.nodes[t[e[1]]][k]) / 2
				}
			}
		}
		if len(done) == before {
			return before
		}
	}
}

// defaultMaterial is that of a geometry, which has none, until another one is given.
const defaultMaterial = "S275"

// meshCAD makes the model of a CAD file, or its geometry alone (o.Geometry). c is changed: its references are those of this geometry.
func meshCAD(ctx context.Context, file string, c *CADMeshing, o *Source) (model map[string]any, warnings []string, err error) {
	kind := cadFiles[strings.ToLower(filepath.Ext(file))]
	dir, err := os.MkdirTemp(o.Dir, "gmsh_")
	if err != nil {
		return nil, nil, err
	}
	defer os.RemoveAll(dir)
	source, err := filepath.Abs(file)
	if err != nil {
		return nil, nil, err
	}
	if err := os.Symlink(source, filepath.Join(dir, kind.name)); err != nil {
		return nil, nil, err
	}
	g, err := probeCAD(ctx, o.Gmsh, dir, kind.name, c, o.Log)
	if err != nil {
		return nil, nil, err
	}
	groups := g.group(c)
	g.Groups = partsOfGroups(groups, c)
	g.Made = g.made(c, groups)
	data, err := o.dataFor(g)
	if err != nil {
		return nil, nil, err
	}
	parts := g.assign(g.Groups, data["properties"], c.Element == "SHELL3D")
	if parts.none() && !o.Geometry {
		return nil, nil, refuse(noProperties)
	}
	size := g.size(c, parts)
	for name := range c.Sizes {
		if !slices.ContainsFunc(groups, func(x cadGroup) bool { return x.name == name }) {
			g.warnings = append(g.warnings, fmt.Sprintf("there is no group %s to mesh with a size of its own", name))
			delete(c.Sizes, name)
		}
	}
	if n := g.count(size, c, parts, groups); !o.Geometry && n > float64(o.Limits.MaxElements) {
		return nil, nil, refuse("the mesh would have about %.2g elements: at most %d. Give larger sizes", n, o.Limits.MaxElements)
	}
	unit := units[c.Unit]
	if kind.unit {
		unit = stepUnit
	}
	script := cadGeometry(kind.name, c.Separate)
	if o.Geometry {
		script += g.drawingScript(unit)
	} else {
		script += c.meshScript(size, unit, parts, g.Solids, groups)
	}
	if err := os.WriteFile(filepath.Join(dir, "mesh.geo"), []byte(script), 0o600); err != nil {
		return nil, nil, err
	}
	dim := "-3"
	if len(parts.Solids) == 0 || o.Geometry {
		dim = "-2"
	}
	if _, err := gmshRun(ctx, o.Gmsh, dir, o.Log, "mesh.geo", dim, "-format", "msh2", "-o", meshFile); err != nil {
		return nil, nil, err
	}
	f, err := os.Open(filepath.Join(dir, meshFile))
	if err != nil {
		return nil, nil, refuse("Gmsh made no mesh of the geometry")
	}
	defer f.Close()
	mesh, err := readMsh(f, unit)
	if err != nil {
		return nil, nil, err
	}
	if g.Unmeshed = o.Geometry; g.Unmeshed {
		mesh.crust(&g.Geometry, parts.Solids)
	}
	if n := len(mesh.tetras); n > o.Limits.MaxElements && g.Unmeshed {
		return nil, nil, refuse("the geometry has too many details: it takes %d triangles to draw it, at most %d. Leave out the smallest ones in its program", n, o.Limits.MaxElements)
	}
	if n := mesh.straighten(); n > 0 {
		g.warnings = append(g.warnings, fmt.Sprintf("%d elements do not follow the curves of the geometry, which are too tight for their size: give a smaller one there, or more elements around a circle", n))
	}
	model, err = g.model(mesh, parts, size, groups)
	return model, g.warnings, err
}

// made are the data of a new geometry: a material, and its solids with it or, if it has none, its surfaces as shells. The
// lines of one that has nothing else are bars, whose section is still to be given.
func (g *probed) made(c *CADMeshing, groups []cadGroup) map[string]any {
	made := map[string]any{"problem": "structural", "materials": map[string]any{defaultMaterial: defaultMaterial}, "analysis": map[string]any{"type": "static"}}
	all := map[string]any{"elements": "all", "material": defaultMaterial}
	switch {
	case len(g.Faces) == 0:
		made["sections"], all["section"] = map[string]any{"bar": map[string]any{}}, "bar"
	case c.Element == "SHELL3D" || len(g.Solids) == 0:
		// (they have no thickness yet: it is given in Shells)
	default:
		properties := []any{}
		for _, group := range groups {
			if group.own {
				properties = append(properties, map[string]any{"elements": group.name, "material": defaultMaterial})
			}
		}
		made["properties"] = properties
		return made
	}
	made["properties"] = []any{all}
	return made
}

// model puts the mesh of a geometry in the format of fem, with its groups.
func (g *probed) model(mesh *cadMesh, p *Parts, size float64, groups []cadGroup) (map[string]any, error) {
	g.Size = size
	for i := range g.Faces {
		g.Faces[i].Mesh = mesh.faces[g.Faces[i].Tag]
	}
	// (one that has no mesh, as the pole of a sphere, cannot be chosen)
	meshed := func(list []GeometryEntity, of map[int][][]int) (out []GeometryEntity) {
		for _, e := range list {
			if e.Mesh = of[e.Tag]; len(e.Mesh) > 0 {
				out = append(out, e)
			}
		}
		return out
	}
	g.Edges, g.Points = meshed(g.Edges, mesh.edges), meshed(g.Points, mesh.points)
	model := map[string]any{"nodes": mesh.nodes}
	g.put(model, mesh.tetras, mesh.solids, p, groups)
	if len(model["elements"].([][]int)) == 0 && !p.none() {
		return nil, refuse("Gmsh made no mesh of the geometry")
	}
	empty := 0
	for _, s := range g.Solids {
		if slices.Contains(p.Solids, s.Tag) && len(s.Elements) == 0 {
			empty++
		}
	}
	if empty > 0 {
		g.warnings = append(g.warnings, fmt.Sprintf("%d of the %d solids could not be meshed", empty, len(g.Solids)))
	}
	maps.Copy(model, g.Made)
	model["geometry"] = g.Geometry
	g.warnings = append(g.warnings, fmt.Sprintf("the geometry has no materials: %s is that of all of it until another one is given", defaultMaterial))
	return plain(model)
}

// plain gives a model with the types of what is read from JSON.
func plain(model map[string]any) (map[string]any, error) {
	text, err := json.Marshal(model)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	d := json.NewDecoder(bytes.NewReader(text))
	err = d.Decode(&out)
	return out, err
}
