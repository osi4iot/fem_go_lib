package femmodel

import (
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

func viewOf(t *testing.T, p *Prepared) *fem.ModelView {
	t.Helper()
	v := &fem.ModelView{}
	if err := json.Unmarshal(p.View, v); err != nil {
		t.Fatal(err)
	}
	return v
}

func refOf(e GeometryEntity) GeometryRef { return GeometryRef{e.Tag, &e.At, e.Measure} }

// The data of a plate with a hole are given on its geometry, with groups named then, and it is meshed afterwards.
func TestGeometryFirst(t *testing.T) {
	gmsh := gmshHere(t)
	file := "testdata/plate.xao"
	first := source(t, &Source{File: file, Gmsh: gmsh, Geometry: true})
	if r := first.Result(); r.State != "geometry" || !first.Valid || len(r.Problems) != 1 {
		t.Fatalf("%s %+v", r.State, r.Problems)
	}
	g, groups := geometryOf(t, first)
	s, v := first.Summary, viewOf(t, first)
	volume := 0.2*0.1*0.05 - math.Pi*0.02*0.02*0.05
	if s.Nodes+s.Elements+s.Equations != 0 || s.Estimate != nil || math.Abs(s.Measure.Volume/volume-1) > 1e-9 || g.Size == 0 {
		t.Errorf("%+v, size %g", s.ModelSummary, g.Size)
	}
	if has := s.ModelGroups; has["Load"].Area == 0 || has["Load"].Elements != 0 || has["Plate"].Volume == 0 && has["Body"].Volume == 0 || !slices.Equal(has["Load"].DOFs, []string{"ux", "uy", "uz"}) {
		t.Errorf("%+v", has)
	}
	if v.Edges != "" || v.GeometryLines == "" || v.GeometryPoints == "" || len(v.TriangleFaces) == 0 || v.Geometry["groups"] == nil {
		t.Error("the view has the sides of its triangles, or not the parts of the geometry")
	}
	if groups["Load"] == nil || len(g.Edges) != 15 || len(g.Points) != 10 {
		t.Errorf("%d edges, %d points", len(g.Edges), len(g.Points))
	}
	// the crust is all of it well turned: its triangles enclose the volume, but for the chords of the hole
	whole, err := Join(first.Mesh, first.Data)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fem.ParseJSON(whole); err == nil || !strings.Contains(err.Error(), "no mesh yet") {
		t.Errorf("a geometry can be calculated: %v", err)
	}

	var hole, rim GeometryEntity
	for _, f := range g.Faces {
		if math.Abs(f.Measure-2*math.Pi*0.02*0.05) < 1e-6 {
			hole = f
		}
	}
	for _, e := range g.Edges {
		if math.Abs(e.Measure-2*math.Pi*0.02) < 1e-6 {
			rim = e
		}
	}
	mesh, data := saved(t, first, func(d map[string]any) {
		d["materials"].(map[string]any)["S275"] = map[string]any{"E": 2.1e11, "nu": 0.3}
		d["supports"] = []any{map[string]any{"nodes": "Clamp", "fix": "fixed"}}
		d["loads"] = []any{map[string]any{"boundary": "Bore", "p": 1e6}, map[string]any{"on": "Rim", "per": "length", "qx": 1e4}}
	})
	named := &Meshing{CAD: &CADMeshing{Groups: map[string]GeometryGroup{"Bore": {Faces: []GeometryRef{refOf(hole)}}, "Rim": {Edges: []GeometryRef{refOf(rim)}}}}}
	given, err := PrepareData(mesh, data, named, CAD, 1<<30, limits)
	if err != nil {
		t.Fatal(err)
	}
	if !given.MeshChanged || given.Result().State != "geometry" || !given.Valid || given.Summary.ModelGroups["Bore"].Area != hole.Measure || given.Summary.ModelGroups["Rim"].Length != rim.Measure {
		t.Fatalf("%+v %+v", given.Problems, given.Summary.ModelGroups)
	}
	if v := viewOf(t, given); len(v.Symbols) != 2 || len(v.Selections["groups.Rim"].Lines) == 0 {
		t.Errorf("%d kinds of symbols", len(v.Symbols))
	}
	wrong := func(d map[string]any) { d["supports"] = []any{map[string]any{"nodes": "Nowhere", "fix": "fixed"}} }
	m2, d2 := saved(t, given, wrong)
	if bad, err := PrepareData(m2, d2, named, CAD, 1<<30, limits); err != nil || bad.Valid || bad.MeshChanged || bad.Result().State != "geometry" {
		t.Errorf("a group that is not there, in a geometry: %v", err)
	}
	// a name taken away, and one of the file
	if less, err := PrepareData(m2, d2, &Meshing{CAD: &CADMeshing{}}, CAD, 1<<30, limits); err != nil || !less.MeshChanged || has(less.Summary.ModelGroups, "Rim") || !has(less.Summary.ModelGroups, "Load") {
		t.Errorf("without names: %v", err)
	}
	if _, err := PrepareData(m2, d2, &Meshing{CAD: &CADMeshing{Groups: map[string]GeometryGroup{"Load": {Faces: []GeometryRef{refOf(hole)}}}}}, CAD, 1<<30, limits); err == nil {
		t.Error("a name of the file is given to another group")
	}

	mesh, data = saved(t, given, func(map[string]any) {})
	p := source(t, &Source{File: file, Gmsh: gmsh, Mesh: mesh, Data: data, Meshing: given.Meshing})
	if k := p.Summary.Kept; p.Result().State != "ready" || len(k.Missing)+len(k.Added) > 0 || p.Summary.Elements == 0 {
		t.Fatalf("%+v %+v", p.Problems, k)
	}
	// a model meshed before its geometry told its groups, whose data are changed
	var m map[string]any
	if err := json.Unmarshal(p.Mesh, &m); err != nil {
		t.Fatal(err)
	}
	delete(m["geometry"].(map[string]any), "groups")
	before := *p
	if before.Mesh, err = json.Marshal(m); err != nil {
		t.Fatal(err)
	}
	older, data := saved(t, &before, func(map[string]any) {})
	if old, err := PrepareData(older, data, p.Meshing, CAD, 1<<30, limits); err != nil || old.Result().State != "ready" || len(old.Summary.ModelGroups) != len(p.Summary.ModelGroups) {
		t.Errorf("a model without the groups of its geometry: %v", err)
	}
	r := solved(t, p)
	// (the pressure of a whole hole is in balance)
	if fx, want := r.Summary.Reactions["fx"], -1e4*p.Summary.ModelGroups["Rim"].Length; math.Abs(fx/want-1) > 1e-3 {
		t.Errorf("a reaction of %g N, not %g", fx, want)
	}
	// and a group named on the mesh there is does not mesh it again
	mesh, data = saved(t, p, func(map[string]any) {})
	names := &CADMeshing{Groups: maps.Clone(p.Meshing.CAD.Groups)}
	names.Groups["Corner"] = GeometryGroup{Points: []GeometryRef{refOf(g.Points[0])}}
	names.Groups["Whole"] = GeometryGroup{Solids: []GeometryRef{refOf(g.Solids[0])}}
	again, err := PrepareData(mesh, data, &Meshing{CAD: names}, CAD, 1<<30, limits)
	if err != nil {
		t.Fatal(err)
	}
	if has := again.Summary.ModelGroups; !again.Valid || again.Summary.Elements != p.Summary.Elements || has["Corner"].Nodes != 1 || has["Whole"].Elements != p.Summary.Elements {
		t.Errorf("%+v %+v", again.Problems, has)
	}
}

// The crust of a cube with a void and a hole, and a cube on it that touches it: its triangles are seen from outside.
func TestCrust(t *testing.T) {
	gmsh := gmshHere(t)
	dir := t.TempDir()
	script := `SetFactory("OpenCASCADE");
Box(1) = {0, 0, 0, 1, 1, 1}; Sphere(2) = {0.3, 0.5, 0.5, 0.15}; Cylinder(3) = {0.75, 0.5, 0, 0, 0, 1, 0.1};
BooleanDifference(4) = { Volume{1}; Delete; }{ Volume{2, 3}; Delete; };
Box(5) = {0, 0, 1, 1, 1, 0.5};
Coherence;
`
	if err := os.WriteFile(filepath.Join(dir, "cube.geo"), []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(gmsh, filepath.Join(dir, "cube.geo"), "-0", "-o", filepath.Join(dir, "cube.brep")).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	p := source(t, &Source{File: filepath.Join(dir, "cube.brep"), Gmsh: gmsh, Geometry: true})
	g, _ := geometryOf(t, p)
	var mesh struct {
		Nodes    [][3]float64
		Elements [][]int
	}
	if err := json.Unmarshal(p.Mesh, &mesh); err != nil {
		t.Fatal(err)
	}
	if len(g.Solids) != 2 {
		t.Fatalf("%d solids", len(g.Solids))
	}
	for _, s := range g.Solids {
		volume := 0.0
		for i := 0; i < len(s.Elements); i += 2 {
			for _, e := range mesh.Elements[s.Elements[i] : s.Elements[i]+s.Elements[i+1]] {
				a, b, c := mesh.Nodes[e[0]], mesh.Nodes[e[2]], mesh.Nodes[e[1]]
				volume += dot(a, cross(b, c)) / 6
				if dot(minus(mesh.Nodes[e[3]], a), cross(minus(b, a), minus(c, a))) >= 0 {
					t.Fatal("a tetrahedron inside out")
				}
			}
		}
		// (of chords: the ball loses most)
		if math.Abs(volume/s.Measure-1) > 0.01 {
			t.Errorf("solid %d: its triangles enclose %g, not %g", s.Tag, volume, s.Measure)
		}
	}
	// the face between both is not seen
	both := 0
	for _, f := range g.Faces {
		if len(f.Solids) == 2 {
			both = f.Tag
		}
	}
	if both == 0 || len(viewOf(t, p).TriangleFaces) == 0 {
		t.Fatal("no face is of both")
	}
	t.Logf("%d elements to draw it", len(mesh.Elements))
}

func TestGeometryOfShells(t *testing.T) {
	gmsh := gmshHere(t)
	p := source(t, &Source{File: "testdata/plate.xao", Gmsh: gmsh, Geometry: true, Meshing: &Meshing{CAD: &CADMeshing{Element: "SHELL3D"}}})
	if has := p.Summary.ModelGroups["Load"]; p.Result().State != "geometry" || has.Elements == 0 || has.Area == 0 || !slices.Contains(has.DOFs, "rx") {
		t.Errorf("%+v %+v", has, p.Problems)
	}
	if _, err := PrepareSource(context.Background(), &Source{File: "testdata/plate.xao", Gmsh: gmsh, Geometry: true, Dir: t.TempDir(), Limits: Limits{MaxBytes: 1 << 30, MaxElements: 10}}); err == nil {
		t.Error("there is no limit")
	}
}
