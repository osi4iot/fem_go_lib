package femmodel

import (
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// drawn makes a brep with a script of Gmsh.
func drawn(t *testing.T, gmsh, script string) string {
	t.Helper()
	dir := t.TempDir()
	geo, brep := filepath.Join(dir, "a.geo"), filepath.Join(dir, "a.brep")
	if err := os.WriteFile(geo, []byte("SetFactory(\"OpenCASCADE\");\n"+script+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(gmsh, geo, "-0", "-o", brep).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	return brep
}

func nearest(t *testing.T, list []GeometryEntity, x, y, z float64) GeometryRef {
	t.Helper()
	for _, e := range list {
		if math.Abs(e.Centre[0]-x)+math.Abs(e.Centre[1]-y)+math.Abs(e.Centre[2]-z) < 1e-6 {
			return refOf(e)
		}
	}
	t.Fatalf("nothing at %g %g %g", x, y, z)
	return GeometryRef{}
}

func object2(kv ...any) map[string]any {
	out := map[string]any{}
	for i := 0; i < len(kv); i += 2 {
		out[kv[i].(string)] = kv[i+1]
	}
	return out
}

func saysOf(p *Prepared, text string) bool {
	return slices.ContainsFunc(p.Problems, func(x Problem) bool { return strings.Contains(x.Message, text) })
}

// A block with a plate standing on it and a beam at the top of the plate: a solid, shells and bars of the same geometry, each
// by its properties, which are changed on the geometry and once it is meshed.
func TestMixedElements(t *testing.T) {
	gmsh := gmshHere(t)
	file := drawn(t, gmsh, `Box(1) = {0, 0, 0, 1, 1, 0.5}; Box(2) = {2, 0, 0, 1, 1, 0.5};
Rectangle(100) = {0, 0, 0, 1, 1}; Rotate {{1, 0, 0}, {0, 0, 0}, Pi/2} { Surface{100}; } Translate {0, 0.5, 0.5} { Surface{100}; }
Coherence;
`)
	first := source(t, &Source{File: file, Gmsh: gmsh, Geometry: true})
	g, _ := geometryOf(t, first)
	if len(g.Solids) != 2 || !first.Valid || first.Summary.Types["SHELL3D"] != 0 || viewOf(t, first).BareTriangles == "" {
		t.Fatalf("%d solids, %+v", len(g.Solids), first.Problems)
	}
	named := &Meshing{CAD: &CADMeshing{Size: 0.2, Groups: map[string]GeometryGroup{
		"Shells 1": {Faces: []GeometryRef{nearest(t, g.Faces, 0.5, 0.5, 1)}},
		"Bars 1":   {Edges: []GeometryRef{nearest(t, g.Edges, 0.5, 0.5, 1.5)}},
		"Foot":     {Faces: []GeometryRef{nearest(t, g.Faces, 0.5, 0.5, 0)}},
		"Top":      {Faces: []GeometryRef{nearest(t, g.Faces, 0.5, 0.75, 0.5), nearest(t, g.Faces, 0.5, 0.25, 0.5)}},
	}}}
	var other string
	for _, s := range g.Solids {
		if s.Centre[0] > 2 {
			other = s.Group
		}
	}
	give := func(more ...any) func(map[string]any) {
		return func(d map[string]any) {
			d["sections"] = object2("IPE", object2("shape", object2("profile", "IPE 200")))
			// (the second block is taken out of the model)
			list := slices.DeleteFunc(slices.Clone(d["properties"].([]any)), func(p any) bool { return object(p)["elements"] == other })
			d["properties"] = append(append(list, object2("elements", "Shells 1", "material", "S275", "thickness", 0.02),
				object2("elements", "Bars 1", "material", "S275", "section", "IPE", "orientation", []any{0.0, 1.0, 0.0})), more...)
			d["supports"] = []any{object2("nodes", "Foot", "fix", "pinned")}
			d["loads"] = []any{object2("elements", "Bars 1", "qz", -1000.0), object2("elements", "Shells 1", "p", 100.0)}
		}
	}
	mesh, data := saved(t, first, give())
	on, err := PrepareData(mesh, data, named, CAD, 1<<30, limits)
	if err != nil {
		t.Fatal(err)
	}
	has := on.Summary.ModelGroups
	if !on.Valid || on.Result().State != "geometry" || math.Abs(has["Shells 1"].Area-1) > 1e-9 || has["Shells 1"].Elements == 0 || has["Bars 1"].Elements == 0 || has[other].Elements != 0 ||
		math.Abs(on.Summary.Measure.Volume-0.5) > 1e-9 || math.Abs(on.Summary.Measure.Length-1) > 1e-9 || !saysOf(on, "as on a hinge") {
		t.Fatalf("%+v\n%+v\n%+v", on.Problems, has, on.Summary.Measure)
	}
	// without properties nothing is meshed, and it is still seen
	mesh, data = saved(t, on, func(d map[string]any) { d["properties"] = []any{}; d["loads"] = []any{}; d["supports"] = []any{} })
	none, err := PrepareData(mesh, data, named, CAD, 1<<30, limits)
	if err != nil || none.Valid || !saysOf(none, "no part of the geometry") || viewOf(t, none).BareTriangles == "" {
		t.Fatalf("%v %+v", err, none)
	}
	if _, err := PrepareSource(t.Context(), &Source{File: file, Gmsh: gmsh, Mesh: mesh, Data: data, Meshing: named, Limits: limits, Dir: t.TempDir()}); err == nil || !strings.Contains(err.Error(), "no part of the geometry") {
		t.Errorf("nothing is meshed: %v", err)
	}

	for _, clamped := range []bool{false, true} {
		more := []any{}
		if clamped {
			more = append(more, object2("elements", "Top", "material", "S275", "thickness", 0.02))
		}
		for _, element := range []string{"", "TETRA4"} {
			mesh, data = saved(t, on, func(d map[string]any) { d["properties"] = append(d["properties"].([]any), more...) })
			named.CAD.Element = element
			p := source(t, &Source{File: file, Gmsh: gmsh, Mesh: mesh, Data: data, Meshing: named})
			name := map[string]string{"": "TETRA10"}[element]
			if name == "" {
				name = element
			}
			n, has := p.Summary.Types, p.Summary.ModelGroups
			if n[name] == 0 || n["SHELL3D"] == 0 || n["FRAME3D"] == 0 || saysOf(p, "as on a hinge") == clamped || has[other].Elements != 0 || math.Abs(p.Summary.Measure.Volume-0.5) > 1e-9 {
				t.Fatalf("%v %+v %+v", n, p.Problems, p.Summary.Measure)
			}
			if !clamped {
				// (the plate would fall: on a hinge nothing holds it)
				mesh, data = saved(t, p, func(d map[string]any) {
					d["supports"] = append(d["supports"].([]any), object2("nodes", "Bars 1", "fix", []any{"uy"}))
				})
				if p, err = PrepareData(mesh, data, p.Meshing, CAD, 1<<30, limits); err != nil || p.MeshChanged {
					t.Fatal(err)
				}
			}
			r := solved(t, p)
			t.Logf("%v, clamped %v: %v, uy %.3g, uz %.3g", element, clamped, n, peak(r, "uy"), peak(r, "uz"))
			// (a cantilever, p·h⁴/8D, on a base that gives a little)
			if uy := peak(r, "uy"); clamped && (uy < 8.1e-5 || uy > 1e-4) {
				t.Errorf("the plate moves %g m", uy)
			}
			if fz := r.Summary.Reactions["fz"]; math.Abs(fz-1000) > 1e-3 {
				t.Errorf("a reaction of %g N, not 1000", fz)
			}
			if fy := r.Summary.Reactions["fy"]; math.Abs(math.Abs(fy)-100) > 1e-3 {
				t.Errorf("a reaction of %g N, not 100", fy)
			}
			// a force on the surface that is of the solid and, clamped, of shells too: only once
			mesh, data = saved(t, p, func(d map[string]any) {
				d["loads"] = []any{object2("on", "Top", "per", "area", "qz", -500.0)}
			})
			again, err := PrepareData(mesh, data, p.Meshing, CAD, 1<<30, limits)
			if err != nil {
				t.Fatal(err)
			}
			if fz := solved(t, again).Summary.Reactions["fz"]; math.Abs(fz-500) > 1e-3 {
				t.Errorf("a reaction of %g N, not 500", fz)
			}
			// properties on another part ask for another mesh
			mesh, data = saved(t, p, func(d map[string]any) {
				d["properties"] = append(d["properties"].([]any), object2("elements", "Foot", "material", "S275", "thickness", 0.01))
			})
			if stale, err := PrepareData(mesh, data, p.Meshing, CAD, 1<<30, limits); err != nil || stale.Valid || !saysOf(stale, "mesh it again (Foot without elements)") {
				t.Errorf("%v %+v", err, stale.Problems)
			}
		}
	}
}

// A mast of lines: frames in several pieces, and a stay of a truss in one.
func TestMeshLines(t *testing.T) {
	gmsh := gmshHere(t)
	file := drawn(t, gmsh, `Point(1) = {0, 0, 0}; Point(2) = {0, 0, 4}; Point(3) = {3, 0, 0}; Line(1) = {1, 2}; Line(2) = {2, 3}; Coherence;`)
	first := source(t, &Source{File: file, Gmsh: gmsh, Geometry: true})
	g, _ := geometryOf(t, first)
	if len(g.Edges) != 2 || len(g.Points) != 3 || first.Summary.Types["FRAME3D"] != 0 || len(first.Summary.ModelGroups) != 0 {
		t.Fatalf("%d lines, %+v", len(g.Edges), first.Summary)
	}
	m := &Meshing{CAD: &CADMeshing{Size: 0.5, Groups: map[string]GeometryGroup{
		"Mast": {Edges: []GeometryRef{nearest(t, g.Edges, 0, 0, 2)}}, "Stay": {Edges: []GeometryRef{nearest(t, g.Edges, 1.5, 0, 2)}},
		"Foot": {Points: []GeometryRef{nearest(t, g.Points, 0, 0, 0)}}, "Anchor": {Points: []GeometryRef{nearest(t, g.Points, 3, 0, 0)}}, "Head": {Points: []GeometryRef{nearest(t, g.Points, 0, 0, 4)}},
	}}}
	mesh, data := saved(t, first, func(d map[string]any) {
		d["sections"] = object2("tube", object2("shape", object2("tube", []any{0.1, 0.005})))
		d["properties"] = []any{object2("elements", "Mast", "material", "S275", "section", "tube"), object2("elements", "Stay", "elemType", "TRUSS3D", "material", "S275", "section", "tube")}
		d["supports"] = []any{object2("nodes", "Foot", "fix", "fixed"), object2("nodes", "Anchor", "fix", "pinned")}
		d["loads"] = []any{object2("nodes", "Head", "fx", 1000.0)}
	})
	on, err := PrepareData(mesh, data, m, CAD, 1<<30, limits)
	if err != nil || !on.Valid {
		t.Fatalf("%v %+v", err, on)
	}
	mesh, data = saved(t, on, func(map[string]any) {})
	p := source(t, &Source{File: file, Gmsh: gmsh, Mesh: mesh, Data: data, Meshing: m})
	if n := p.Summary.Types; n["FRAME3D"] != 8 || n["TRUSS3D"] != 1 {
		t.Fatalf("%v %+v", n, p.Problems)
	}
	r := solved(t, p)
	if fx := r.Summary.Reactions["fx"]; math.Abs(fx+1000) > 1e-6 {
		t.Errorf("a reaction of %g N", fx)
	}
	// (a truss made a frame would be of one piece)
	mesh, data = saved(t, p, func(d map[string]any) { object(d["properties"].([]any)[1])["elemType"] = "FRAME3D" })
	if other, err := PrepareData(mesh, data, m, CAD, 1<<30, limits); err != nil || other.Valid {
		t.Error("a truss is a frame of one piece", err)
	}
}

func TestEnds(t *testing.T) {
	for want, pieces := range map[string][][]int{"5 8 true": {{5, 6, 9}, {6, 7, 10}, {7, 8, 11}}, "1 3 true": {{1, 2}, {3, 2}}, "0 0 false": {{1, 2}, {2, 3}, {3, 1}}} {
		if a, b, ok := ends(pieces); fmt.Sprint(a, b, ok) != want {
			t.Errorf("%v: %d %d %v", pieces, a, b, ok)
		}
	}
}
