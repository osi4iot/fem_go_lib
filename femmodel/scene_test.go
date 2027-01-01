package femmodel

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/osi4iot/fem_go_lib/fem"
)

func partsIn(t *testing.T, p *Prepared) *Geometry {
	t.Helper()
	var mesh struct{ Geometry Geometry }
	if err := json.Unmarshal(p.Mesh, &mesh); err != nil {
		t.Fatal(err)
	}
	return &mesh.Geometry
}

// named is the group of the part of a kind that is nearest to a place.
func named(t *testing.T, g *Geometry, kind int, at [3]float64) GeometryGroup {
	t.Helper()
	best := slices.MinFunc(*g.lists()[kind], func(a, b GeometryEntity) int {
		return cmp.Compare(length(minus(a.Centre, at)), length(minus(b.Centre, at)))
	})
	if away := length(minus(best.Centre, at)); away > 0.02 {
		t.Fatalf("there is none of %s at %v: the nearest one at %v", kinds[kind], at, best.Centre)
	}
	out := GeometryGroup{}
	*out.lists()[kind] = []GeometryRef{{best.Tag, &best.At, best.Measure}}
	return out
}

func TestSceneParts(t *testing.T) {
	for _, c := range []struct {
		name  string
		parts [4]int // points, edges, faces and solids
	}{{"table", [4]int{22, 21, 7, 1}}, {"tank_surfaces", [4]int{0, 2, 3, 0}}, {"tank_parts", [4]int{11, 16, 3, 0}}, {"shells", [4]int{16, 14, 4, 0}}, {"cantilever", [4]int{10, 7, 1, 0}}} {
		t.Run(c.name, func(t *testing.T) {
			p := source(t, &Source{File: "../fem/testdata/scene_" + c.name + ".glb", Geometry: true, Meshing: &Meshing{Scene: &SceneMeshing{SceneOptions: fem.SceneOptions{Solids: true}}}})
			g := partsIn(t, p)
			if got := [4]int{len(g.Points), len(g.Edges), len(g.Faces), len(g.Solids)}; got != c.parts {
				t.Errorf("%v parts, and not %v: %+v", got, c.parts, g.Faces)
			}
			if p.Result().State != "geometry" || p.Summary.Elements != 0 || p.Summary.Measure.Area+p.Summary.Measure.Length == 0 {
				t.Errorf("%s %+v", p.Result().State, p.Summary.ModelSummary)
			}
			// (each element of a part is of one only)
			times := map[int]int{}
			for _, list := range g.lists() {
				for _, e := range *list {
					for i := 0; i+1 < len(e.Elements); i += 2 {
						for k := range e.Elements[i+1] {
							times[e.Elements[i]+k]++
						}
					}
				}
			}
			for k, n := range times {
				if n != 1 {
					t.Fatalf("the element %d is of %d parts", k, n)
				}
			}
		})
	}
}

// Data given on the geometry of a scene, and its mesh made afterwards: the groups are where they were, and it is calculated.
func TestSceneGeometryFirst(t *testing.T) {
	file := "../fem/testdata/scene_table.glb"
	options := fem.SceneOptions{Solids: true}
	first := source(t, &Source{File: file, Geometry: true, Meshing: &Meshing{Scene: &SceneMeshing{SceneOptions: options}}})
	g := partsIn(t, first)
	meshing := &Meshing{Scene: &SceneMeshing{SceneOptions: options, Groups: map[string]GeometryGroup{
		"foot":   named(t, g, 0, [3]float64{-0.75, -0.4, 0}),
		"others": {Points: []GeometryRef{named(t, g, 0, [3]float64{0.75, -0.4, 0}).Points[0], named(t, g, 0, [3]float64{-0.75, 0.4, 0}).Points[0], named(t, g, 0, [3]float64{0.75, 0.4, 0}).Points[0]}},
		"edge":   named(t, g, 1, [3]float64{0, 0.45, 0.765}),
		"top":    named(t, g, 2, [3]float64{-0.5, 0.2, 0.88}),
		"board":  named(t, g, 2, [3]float64{0, 0, 0.765}),
		"block":  named(t, g, 3, [3]float64{-0.5, 0.2, 0.83}),
		"leg":    named(t, g, 1, [3]float64{-0.75, -0.4, 0.3825}),
	}}}
	meshFile, data := saved(t, first, func(d map[string]any) {
		for _, p := range d["properties"].([]any) {
			if m, ok := object(p)["material"].(string); ok && m != "rigid_link" {
				object(d["materials"])[m] = "S275"
			}
		}
		d["supports"] = []any{map[string]any{"nodes": "foot", "fix": "fixed"}, map[string]any{"nodes": "others", "fix": "fixed"}}
		d["loads"] = []any{map[string]any{"boundary": "top", "p": 1000.0}, map[string]any{"on": "edge", "qz": -200.0}, map[string]any{"elements": "board", "p": 500.0}, map[string]any{"gravity": []any{0.0, 0.0, -9.81}}}
	})
	drawn, err := PrepareData(meshFile, data, meshing, Scene, 1<<28, limits)
	if err != nil {
		t.Fatal(err)
	}
	if !drawn.Valid || !drawn.MeshChanged || drawn.Result().State != "geometry" {
		t.Fatalf("%s %+v", drawn.Result().State, drawn.Problems)
	}
	area := drawn.Summary.ModelGroups["top"].Measure.Area
	if math.Abs(area-0.0625) > 1e-6 {
		t.Errorf("the top of the block has %g m²", area)
	}
	meshFile, data = saved(t, drawn, func(map[string]any) {})
	again := *drawn.Meshing.Scene
	again.ShellSize, again.SolidSize = 0.06, 0.02
	p := source(t, &Source{File: file, Mesh: meshFile, Data: data, Meshing: &Meshing{Scene: &again}})
	if !p.Valid || p.Result().State != "ready" || len(p.Summary.Kept.Missing) > 0 {
		t.Fatalf("%s %+v %+v", p.Result().State, p.Problems, p.Summary.Kept)
	}
	now := partsIn(t, p)
	for name, kind := range map[string]int{"foot": 0, "others": 0, "edge": 1, "leg": 1, "top": 2, "board": 2, "block": 3} {
		before := *meshing.groups()[name].at(kind)
		for i, r := range *again.Groups[name].at(kind) {
			for k := range 3 {
				if math.Abs(r.At[k]-before[i].At[k]) > 1e-3 {
					t.Errorf("%s has moved from %v to %v", name, *before[i].At, *r.At)
				}
			}
		}
		if of := now.Groups[name]; !of.Given || of.Kind != kinds[kind] {
			t.Errorf("%s is %+v", name, of)
		}
	}
	// 62.5 N on the block, 1.6 m with 200 N/m, 500 Pa on 1.44 m² upwards, and its weight
	if u := peak(solved(t, p), "u"); u < 1e-7 || u > 1e-2 {
		t.Errorf("it moves %g m", u)
	} else {
		t.Logf("it moves %g m", u)
	}
	// the block as a rigid one: what was on its parts is told, and the rest stays
	again.Solids = false
	p = source(t, &Source{File: file, Geometry: true, Mesh: meshFile, Data: data, Meshing: &Meshing{Scene: &again}})
	var lost []string
	for _, m := range p.Summary.Kept.Missing {
		lost = append(lost, m.Name)
	}
	if !slices.Equal(lost, []string{"top"}) || p.Result().State != "geometry" {
		t.Errorf("lost %v, %s", lost, p.Result().State)
	}
}

func (g GeometryGroup) at(kind int) *[]GeometryRef { return g.lists()[kind] }

// cubeGLB is a scene with a cube of 2 m, as Blender starts with.
func cubeGLB(t *testing.T) string {
	t.Helper()
	var bin bytes.Buffer
	for i := range 8 {
		for k := range 3 {
			_ = binary.Write(&bin, binary.LittleEndian, float32(2*(i>>k&1)-1))
		}
	}
	for _, i := range []uint16{0, 2, 3, 0, 3, 1, 4, 5, 7, 4, 7, 6, 0, 1, 5, 0, 5, 4, 2, 6, 7, 2, 7, 3, 0, 4, 6, 0, 6, 2, 1, 3, 7, 1, 7, 5} {
		_ = binary.Write(&bin, binary.LittleEndian, i)
	}
	text := []byte(`{"asset":{"version":"2.0"},"scene":0,"scenes":[{"nodes":[0]}],"nodes":[{"mesh":0,"name":"Cube"}],"meshes":[{"primitives":[{"attributes":{"POSITION":0},"indices":1}]}],` +
		`"accessors":[{"bufferView":0,"componentType":5126,"count":8,"type":"VEC3","min":[-1,-1,-1],"max":[1,1,1]},{"bufferView":1,"componentType":5123,"count":36,"type":"SCALAR"}],` +
		`"bufferViews":[{"buffer":0,"byteLength":96},{"buffer":0,"byteOffset":96,"byteLength":72}],"buffers":[{"byteLength":168}]}`)
	for len(text)%4 != 0 {
		text = append(text, ' ')
	}
	var glb bytes.Buffer
	for _, v := range []uint32{0x46546C67, 2, uint32(28 + len(text) + bin.Len()), uint32(len(text)), 0x4E4F534A} {
		_ = binary.Write(&glb, binary.LittleEndian, v)
	}
	glb.Write(text)
	for _, v := range []uint32{uint32(bin.Len()), 0x004E4942} {
		_ = binary.Write(&glb, binary.LittleEndian, v)
	}
	glb.Write(bin.Bytes())
	file := filepath.Join(t.TempDir(), "cube.glb")
	if err := os.WriteFile(file, glb.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return file
}

// A scene that only has blocks is one of solids, and the recipe says so; a block that is asked to be rigid stays so.
func TestSceneOfBlocks(t *testing.T) {
	file := cubeGLB(t)
	p := source(t, &Source{File: file, Geometry: true})
	g := partsIn(t, p)
	if len(g.Solids) != 1 || len(g.Faces) != 6 || len(g.Edges) != 12 || len(g.Points) != 8 {
		t.Errorf("%d volumes, %d surfaces, %d lines and %d points", len(g.Solids), len(g.Faces), len(g.Edges), len(g.Points))
	}
	if p.Result().State != "geometry" || p.Meshing.Scene == nil || !p.Meshing.Scene.Solids {
		t.Errorf("%s %+v", p.Result().State, p.Meshing.Scene)
	}
	// (its material has no name) it is complete, and with no changes its mesh is the same one
	if len(g.Missing) > 0 || !p.Valid {
		t.Errorf("missing %v, %+v", g.Missing, p.Problems)
	}
	mesh, data := saved(t, p, func(map[string]any) {})
	again := source(t, &Source{File: file, Mesh: mesh, Data: data, Meshing: p.Meshing})
	mesh, data = saved(t, again, func(map[string]any) {})
	third := source(t, &Source{File: file, Mesh: mesh, Data: data, Meshing: again.Meshing})
	if !bytes.Equal(again.Mesh, third.Mesh) || !bytes.Equal(again.Data, third.Data) {
		t.Error("the same mesh is another one")
	}
	rigid := &Meshing{Scene: &SceneMeshing{SceneOptions: fem.SceneOptions{Roles: map[string]string{"Cube": "rigid"}}}}
	if _, err := PrepareSource(t.Context(), &Source{File: file, Geometry: true, Meshing: rigid, Dir: t.TempDir(), Limits: limits}); err == nil || !strings.Contains(err.Error(), "nothing to calculate") {
		t.Errorf("a rigid block alone: %v", err)
	}
}
