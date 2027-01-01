package femmodel

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"maps"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/osi4iot/fem_go_lib/fem"
)

func source(t *testing.T, s *Source) *Prepared {
	t.Helper()
	s.Limits, s.Dir = limits, t.TempDir()
	p, err := PrepareSource(context.Background(), s)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// saved writes the mesh and the data of a model as OSI4IOT keeps them, its data changed.
func saved(t *testing.T, p *Prepared, change func(data map[string]any)) (mesh, data string) {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(p.Data, &m); err != nil {
		t.Fatal(err)
	}
	change(m)
	text, _ := json.Marshal(m)
	dir := t.TempDir()
	for name, content := range map[string][]byte{"mesh": p.Mesh, "data": text} {
		var b bytes.Buffer
		w := gzip.NewWriter(&b)
		w.Write(content)
		w.Close()
		if err := os.WriteFile(filepath.Join(dir, name), b.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return filepath.Join(dir, "mesh"), filepath.Join(dir, "data")
}

func solved(t *testing.T, p *Prepared) *fem.Result {
	t.Helper()
	if !p.Valid {
		t.Fatalf("%+v", p.Problems)
	}
	whole, err := Join(p.Mesh, p.Data)
	if err != nil {
		t.Fatal(err)
	}
	m, err := fem.ParseJSON(whole)
	if err != nil {
		t.Fatal(err)
	}
	r, err := fem.Solve(context.Background(), m, fem.Options{MaxMemoryMB: 8000, MaxValues: 50_000_000})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// peak is the largest value of a field, "u" that of the displacements in any direction.
func peak(r *fem.Result, field string) float64 {
	if field == "u" {
		return max(peak(r, "ux"), peak(r, "uy"), peak(r, "uz"))
	}
	return math.Abs(r.Summary.Max[field].Value)
}

func dataOf(t *testing.T, p *Prepared) map[string]any {
	t.Helper()
	var d map[string]any
	if err := json.Unmarshal(p.Data, &d); err != nil {
		t.Fatal(err)
	}
	return d
}

// A tank drawn as a scene, meshed with two sizes: its data are kept, and its displacement converges.
func TestMeshScene(t *testing.T) {
	file := "../fem/testdata/scene_tank_surfaces.glb"
	first := source(t, &Source{File: file})
	var g Geometry
	var mesh map[string]json.RawMessage
	json.Unmarshal(first.Mesh, &mesh)
	if err := json.Unmarshal(mesh["geometry"], &g); err != nil {
		t.Fatal(err)
	}
	if first.Origin != Scene || first.Meshing.Scene == nil || len(g.Objects) == 0 {
		t.Fatalf("%+v %+v", first.Meshing, g)
	}
	var name string
	for _, o := range g.Objects {
		t.Logf("%+v", o)
		if o.Role == "shell" {
			name = o.Name
		}
	}
	t.Log(g.Missing, string(first.Data))
	change := func(d map[string]any) {
		sections := d["sections"].(map[string]any)
		for key := range sections {
			sections[key] = map[string]any{"t": 0.01}
		}
		d["materials"] = map[string]any{}
		for _, p := range d["properties"].([]any) {
			if m, ok := p.(map[string]any)["material"].(string); ok {
				d["materials"].(map[string]any)[m] = map[string]any{"E": 2.1e11, "nu": 0.3, "rho": 7850.0}
			}
		}
		d["supports"] = []any{map[string]any{"nodes": "base", "fix": "fixed"}}
		d["loads"] = []any{map[string]any{"elements": name, "p": 1000.0}, map[string]any{"nodes": []any{3.0, 4.0}, "fz": 0.0}}
	}
	meshFile, data := saved(t, first, change)
	var before float64
	for i, size := range []float64{0.4, 0.05} {
		p := source(t, &Source{File: file, Mesh: meshFile, Data: data, Meshing: &Meshing{Scene: &SceneMeshing{SceneOptions: fem.SceneOptions{MeshSizes: map[string]float64{name: size}}}}})
		k := p.Summary.Kept
		if k == nil || len(k.Missing) != 1 || !k.Missing[0].ByNumber || k.Missing[0].Name != "2 nodes of the earlier mesh" || k.Missing[0].Paths[0] != "loads[1].nodes" {
			t.Fatalf("kept %+v", k)
		}
		if p.Valid {
			t.Error("a load on nodes of the earlier mesh is taken")
		}
		d := dataOf(t, p)
		d["loads"] = d["loads"].([]any)[:1]
		p.Data, _ = json.Marshal(d)
		p.Valid = true
		s := object(d["sections"])["t_"+name]
		if object(s)["t"] != 0.01 {
			t.Errorf("the thickness given was lost: %v", d["sections"])
		}
		u := peak(solved(t, p), "u")
		t.Logf("size %g: %d elements, %.6g m", size, p.Summary.Elements, u)
		if i > 0 && math.Abs(u/before-1) > 0.05 {
			t.Errorf("%g and %g m", before, u)
		}
		before = u
	}
}

// Data of a model whose file is corrected: those that name what there is stay.
func TestKeepData(t *testing.T) {
	first := prepared(t, strings.Replace(box, `"supports"`, `"groups":{"tip":{"nodes":{"x":2}},"root":{"nodes":{"x":0}}},"springs":[{"on":"root","k":{"uz":1}}],"supports"`, 1))
	mesh, data := saved(t, first, func(d map[string]any) {
		d["loads"] = append(d["loads"].([]any), map[string]any{"nodes": "tip", "fz": -5.0}, map[string]any{"nodes": map[string]any{"union": []any{"tip", 7.0}}, "fz": 1.0})
	})
	file := filepath.Join(t.TempDir(), "new.json")
	next := strings.Replace(box, `"supports"`, `"groups":{"end":{"nodes":{"x":2}},"root":{"nodes":{"x":0}}},"supports"`, 1)
	next = strings.Replace(next, `"nx":4`, `"nx":8`, 1)
	if err := os.WriteFile(file, []byte(next), 0o600); err != nil {
		t.Fatal(err)
	}
	p := source(t, &Source{File: file, Mesh: mesh, Data: data})
	k := p.Summary.Kept
	if k == nil || len(k.Missing) != 2 || k.Missing[1].Name != "tip" || !slices.Equal(k.Missing[1].Paths, []string{"loads[2].nodes", "loads[3].nodes"}) || !slices.Contains(k.Added, "end") {
		t.Fatalf("%+v", k)
	}
	if p.Valid || p.Summary.Elements != 32 {
		t.Errorf("%v, %d elements", p.Valid, p.Summary.Elements)
	}
	if p := source(t, &Source{File: file, Mesh: mesh, Data: data, KeepFile: true}); !p.Valid || p.Summary.Kept != nil {
		t.Errorf("with the data of the file: %+v", p.Problems)
	}
}

// What the mesher gave and nobody changed follows the new mesh; the rest stays.
func TestMergeMade(t *testing.T) {
	entry := func(on string, more ...string) any {
		o := map[string]any{"elements": on}
		for i := 0; i < len(more); i += 2 {
			o[more[i]] = more[i+1]
		}
		return o
	}
	made := map[string]any{"materials": map[string]any{"a": "S275", "b": "S275"}, "properties": []any{entry("A", "material", "a"), entry("B", "material", "b"), entry("C", "material", "a")}}
	old := map[string]any{"materials": map[string]any{"a": "S275", "b": "S355"}, "properties": []any{entry("A", "material", "a"), entry("B", "material", "mine"), entry("D", "section", "x")}}
	next := map[string]any{"materials": map[string]any{"a": "C24", "b": "C24", "c": "C24"}, "properties": []any{entry("A", "material", "c"), entry("B", "material", "b"), entry("C", "material", "a")}}
	model := map[string]any{"elementSets": map[string]any{"A": 1, "B": 1, "C": 1, "D": 1}}
	for key, v := range next {
		model[key] = v
	}
	k := keepData(model, map[string]any{}, old, made)
	got, _ := json.Marshal(map[string]any{"m": model["materials"], "p": model["properties"], "k": k.Missing})
	want := `{"k":null,"m":{"a":"C24","b":"S355","c":"C24"},"p":[{"elements":"A","material":"c"},{"elements":"B","material":"mine"},{"elements":"D","section":"x"}]}`
	if string(got) != want {
		t.Errorf("%s\n%s", got, want)
	}
}

func gmshHere(t *testing.T) string {
	t.Helper()
	program := os.Getenv("FEMGO_GMSH")
	if program == "" {
		program = "gmsh"
	}
	path, err := exec.LookPath(program)
	if err != nil {
		t.Skip("there is no gmsh (FEMGO_GMSH)")
	}
	return path
}

func geometryOf(t *testing.T, p *Prepared) (g Geometry, groups map[string]any) {
	t.Helper()
	var mesh map[string]json.RawMessage
	json.Unmarshal(p.Mesh, &mesh)
	if err := json.Unmarshal(mesh["geometry"], &g); err != nil {
		t.Fatal(err)
	}
	json.Unmarshal(mesh["groups"], &groups)
	return g, groups
}

// A plate with a hole (0.2 × 0.1 × 0.05 m), pulled: with two sizes it keeps its data and converges.
func TestMeshCAD(t *testing.T) {
	gmsh := gmshHere(t)
	first := source(t, &Source{File: "testdata/plate.xao", Gmsh: gmsh})
	g, groups := geometryOf(t, first)
	if len(g.Solids) != 1 || len(g.Faces) != 7 || groups["Clamp"] == nil || groups["Load"] == nil || groups["Plate"] == nil || groups["Body"] == nil {
		t.Fatalf("%d solids, %d faces, %v", len(g.Solids), len(g.Faces), first.Summary.ModelGroups)
	}
	volume := 0.2*0.1*0.05 - math.Pi*0.02*0.02*0.05
	if v := first.Summary.Measure.Volume; first.Summary.Types["TETRA10"] == 0 || math.Abs(v/volume-1) > 5e-3 {
		t.Errorf("%v, a volume of %g, not %g", first.Summary.Types, v, volume)
	}
	var v fem.ModelView
	json.Unmarshal(first.View, &v)
	if len(v.TriangleFaces) != len(v.TriangleElements) || v.Geometry["from"] != "cad" || v.Geometry["made"] != nil {
		t.Errorf("the view: %d faces of triangles, %d elements, %v", len(v.TriangleFaces), len(v.TriangleElements), v.Geometry["from"])
	}
	hole := -1
	for i, f := range g.Faces {
		if math.Abs(f.Measure-2*math.Pi*0.02*0.05) < 1e-6 {
			hole = i
		}
	}
	mesh, data := saved(t, first, func(d map[string]any) {
		d["materials"].(map[string]any)["S275"] = map[string]any{"E": 2.1e11, "nu": 0.3}
		d["supports"] = []any{map[string]any{"nodes": "Clamp", "fix": "fixed"}}
		d["loads"] = []any{map[string]any{"boundary": "Load", "qx": 1e6}}
	})
	var last [2]float64
	for i, size := range []float64{0.018, 0.012} {
		m := &Meshing{CAD: &CADMeshing{Size: size, Sizes: map[string]LocalSize{"Hole": {Size: size / 2, Distance: 0.02}},
			Groups: map[string]GeometryGroup{"Hole": {Faces: []GeometryRef{{Tag: g.Faces[hole].Tag, At: &g.Faces[hole].At, Measure: g.Faces[hole].Measure}}}}}}
		p := source(t, &Source{File: "testdata/plate.xao", Gmsh: gmsh, Mesh: mesh, Data: data, Meshing: m})
		if k := p.Summary.Kept; len(k.Missing) > 0 || !slices.Equal(k.Added, []string{"Hole"}) {
			t.Fatalf("%+v", k)
		}
		r := solved(t, p)
		now := [2]float64{peak(r, "ux"), peak(r, "vonMises")}
		t.Logf("size %g: %d elements, %.5g m, %.4g Pa, quality %.2g", size, p.Summary.Elements, now[0], now[1], p.Summary.Quality.Min)
		if i > 0 && math.Abs(now[0]/last[0]-1) > 0.005 {
			t.Errorf("%v and %v", last, now)
		}
		last = now
	}
	// another file with the face at another place: longer and thicker
	ref := g.Faces[hole]
	ref.At[0] += 0.02
	found, moved, lost := find([]GeometryRef{{Tag: 99, At: &ref.At, Measure: ref.Measure * 1.2}}, g.Faces, sameInCAD)
	if len(found) != 1 || found[0].Tag != ref.Tag || moved != 1 || lost != 0 {
		t.Errorf("%v %d %d", found, moved, lost)
	}
}

// The edges and the points of a plate are groups too: held by two edges, and loaded along another one and at a corner.
func TestMeshEdgesAndPoints(t *testing.T) {
	gmsh := gmshHere(t)
	first := source(t, &Source{File: "testdata/plate.xao", Gmsh: gmsh, Meshing: &Meshing{CAD: &CADMeshing{Size: 0.02}}})
	g, _ := geometryOf(t, first)
	if len(g.Edges) != 15 || len(g.Points) != 10 {
		t.Fatalf("%d edges, %d points", len(g.Edges), len(g.Points))
	}
	ref := func(list []GeometryEntity, x, y, z float64) []GeometryRef {
		t.Helper()
		for _, e := range list {
			if math.Abs(e.Centre[0]-x)+math.Abs(e.Centre[1]-y)+math.Abs(e.Centre[2]-z) < 1e-9 {
				return []GeometryRef{{e.Tag, &e.At, e.Measure}}
			}
		}
		t.Fatalf("nothing at %g %g %g", x, y, z)
		return nil
	}
	parts := map[string]GeometryGroup{"Left": {Edges: ref(g.Edges, 0, 0.05, 0)}, "Right": {Edges: ref(g.Edges, 0.2, 0.05, 0)},
		"Rim": {Edges: ref(g.Edges, 0.1, 0.05, 0.05)}, "Corner": {Points: ref(g.Points, 0, 0, 0.05)}}
	mesh, data := saved(t, first, func(d map[string]any) {
		d["materials"].(map[string]any)["S275"] = map[string]any{"E": 2.1e11, "nu": 0.3}
		d["supports"] = []any{map[string]any{"nodes": "Left", "fix": "fixed"}, map[string]any{"nodes": "Right", "fix": []any{"uy", "uz"}}}
		d["loads"] = []any{map[string]any{"on": "Rim", "per": "length", "qz": -1e5}, map[string]any{"nodes": "Corner", "fz": -500.0}}
	})
	for _, c := range []*CADMeshing{{Size: 0.02}, {Size: 0.02, Element: "TETRA4"}, {Size: 0.02, Sizes: map[string]LocalSize{"Rim": {Size: 0.006}, "Corner": {Size: 0.004}}}} {
		c.Groups = maps.Clone(parts)
		p := source(t, &Source{File: "testdata/plate.xao", Gmsh: gmsh, Mesh: mesh, Data: data, Meshing: &Meshing{CAD: c}})
		if len(p.Meshing.CAD.Groups) != 4 || len(p.Summary.Kept.Missing) > 0 {
			t.Fatalf("%+v %+v", p.Meshing.CAD.Groups, p.Summary.Kept)
		}
		has := p.Summary.ModelGroups
		// (a circle of chords is a little shorter)
		if l := has["Rim"].Length; has["Corner"].Nodes != 1 || has["Left"].Lines == 0 || math.Abs(has["Left"].Length-0.1) > 1e-9 || math.Abs(l/(2*math.Pi*0.02)-1) > 0.06 {
			t.Errorf("%+v", has)
		}
		r := solved(t, p)
		if fz, want := r.Summary.Reactions["fz"], 500+1e5*has["Rim"].Length; math.Abs(fz/want-1) > 1e-6 {
			t.Errorf("a reaction of %g N, not %g", fz, want)
		}
		var v fem.ModelView
		json.Unmarshal(p.View, &v)
		if v.GeometryLines == "" || v.GeometryPoints == "" || len(v.Selections["groups.Rim"].Lines) == 0 {
			t.Error("the edges and the points are not in the view")
		}
		t.Logf("%+v: %d elements, %d of the rim", c.Sizes, p.Summary.Elements, has["Rim"].Lines)
	}
	shell := source(t, &Source{File: "testdata/plate.xao", Gmsh: gmsh, Meshing: &Meshing{CAD: &CADMeshing{Size: 0.02, Element: "SHELL3D", Groups: maps.Clone(parts)}}})
	if has := shell.Summary.ModelGroups; has["Rim"].Lines == 0 || has["Corner"].Nodes != 1 || !slices.Contains(has["Rim"].DOFs, "rx") {
		t.Errorf("as shells: %+v", has)
	}
	if err := (&CADMeshing{Groups: map[string]GeometryGroup{"both": {Edges: parts["Rim"].Edges, Points: parts["Corner"].Points}}}).check(); err == nil {
		t.Error("a group of two kinds is taken")
	}
}

// A TETRA10 that its curves fold gets straight edges, and so do its neighbours if that folds them; the others keep theirs.
func TestStraighten(t *testing.T) {
	m := &cadMesh{nodes: [][3]float64{{0, 0, 0}, {1, 0, 0}, {0, 1, 0}, {0, 0, 1}}}
	tetra := []int{0, 1, 2, 3}
	for _, e := range tetraEdges {
		var p [3]float64
		for k := range 3 {
			p[k] = (m.nodes[e[0]][k] + m.nodes[e[1]][k]) / 2
		}
		tetra = append(tetra, len(m.nodes))
		m.nodes = append(m.nodes, p)
	}
	m.tetras = [][]int{tetra}
	m.nodes[4] = [3]float64{0.5, -0.1, 0} // a curve
	if n := m.straighten(); n != 0 || m.nodes[4][1] != -0.1 {
		t.Fatalf("%d, %v", n, m.nodes[4])
	}
	m.nodes[4] = [3]float64{0.5, 0.45, 0.3}
	if n := m.straighten(); n != 1 || m.nodes[4] != [3]float64{0.5, 0, 0} {
		t.Fatalf("%d, %v", n, m.nodes[4])
	}
}

// With elements larger than the curves of the geometry, Gmsh folds some of them: the model can be calculated all the same.
func TestMeshTooCoarse(t *testing.T) {
	gmsh := gmshHere(t)
	for _, c := range []*CADMeshing{{Size: 0.03}, {Size: 5e-5}, {Size: 5e-5, Curvature: 6}, {}} {
		p := source(t, &Source{File: "testdata/plate_mm.step", Gmsh: gmsh, Meshing: &Meshing{CAD: c}})
		warned := slices.ContainsFunc(p.Problems, func(x Problem) bool { return strings.Contains(x.Message, "do not follow the curves") })
		wrong := slices.ContainsFunc(p.Problems, func(x Problem) bool { return strings.Contains(x.Message, "Jacobian") })
		t.Logf("size %g: %d elements, warned %v", c.Size, p.Summary.Elements, warned)
		if wrong || c.Size == 0.03 && !warned || c.Size == 0 && warned {
			t.Errorf("size %g: %v", c.Size, p.Problems)
		}
	}
}

// Solids that touch share their nodes, unless they are asked for apart; surfaces alone are shells.
func TestMeshAssembly(t *testing.T) {
	gmsh := gmshHere(t)
	p := source(t, &Source{File: "testdata/assembly.xao", Gmsh: gmsh, Meshing: &Meshing{CAD: &CADMeshing{Element: "TETRA4", Size: 0.012}}})
	g, groups := geometryOf(t, p)
	for _, name := range []string{"Base plate", "Block", "Pin"} {
		if groups[name] == nil {
			t.Errorf("no group %s: %v", name, p.Summary.ModelGroups)
		}
	}
	inner := 0
	for _, f := range g.Faces {
		if len(f.Solids) == 2 {
			inner++
		}
	}
	if inner != 2 {
		t.Errorf("%d faces between solids", inner)
	}
	apart := source(t, &Source{File: "testdata/assembly.xao", Gmsh: gmsh, Meshing: &Meshing{CAD: &CADMeshing{Element: "TETRA4", Size: 0.012, Separate: true}}})
	if apart.Summary.Nodes <= p.Summary.Nodes {
		t.Errorf("%d nodes apart, %d together", apart.Summary.Nodes, p.Summary.Nodes)
	}
	shell := source(t, &Source{File: "testdata/assembly.xao", Gmsh: gmsh, Meshing: &Meshing{CAD: &CADMeshing{Element: "SHELL3D"}}})
	if shell.Summary.Types["SHELL3D"] == 0 || shell.Valid {
		t.Errorf("%v %v", shell.Summary.Types, shell.Problems)
	}
	t.Logf("%+v", shell.Problems)
	step := source(t, &Source{File: "testdata/plate_mm.step", Gmsh: gmsh, Meshing: &Meshing{CAD: &CADMeshing{Unit: "in"}}})
	if s := step.Summary; math.Abs(s.Box[1][0]-0.2e-3) > 1e-9 {
		t.Errorf("a STEP file has its own unit: %v", s.Box)
	}
	if _, err := PrepareSource(context.Background(), &Source{File: "testdata/plate.xao", Gmsh: gmsh, Limits: limits, Dir: t.TempDir(), Meshing: &Meshing{CAD: &CADMeshing{Size: 1e-5}}}); err == nil || !strings.Contains(err.Error(), "larger sizes") {
		t.Errorf("too small a size: %v", err)
	}
	if _, err := PrepareSource(context.Background(), &Source{File: "../go.mod", Gmsh: gmsh, Limits: limits}); err == nil {
		t.Error("a file that is not a model is taken")
	}
}
