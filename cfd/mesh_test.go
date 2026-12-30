package cfd

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeBlocks writes a mesh as OpenFOAM does, in binary: the cells of blockMesh of a case, but those with their centre in
// the box of a building
func writeBlocks(dir string, d domain, hole [2]vec) error {
	id := func(i, j, k int) int32 { return int32(i + (d.n[0]+1)*(j+(d.n[1]+1)*k)) }
	cells := map[[3]int]int32{}
	for k := range d.n[2] {
		for j := range d.n[1] {
			for i := range d.n[0] {
				at, in := [3]int{i, j, k}, true
				for a := range 3 {
					x := d.min[a] + (float64(at[a])+0.5)*d.h0
					in = in && x > hole[0][a] && x < hole[1][a]
				}
				if !in {
					cells[at] = int32(len(cells))
				}
			}
		}
	}
	type face struct {
		points           [4]int32
		owner, neighbour int32
	}
	var inner []face
	patches := map[string][]face{}
	for k := range d.n[2] {
		for j := range d.n[1] {
			for i := range d.n[0] {
				own, ok := cells[[3]int{i, j, k}]
				if !ok {
					continue
				}
				for _, s := range []struct {
					di, dj, dk int
					points     [4]int32
					patch      string
				}{
					{1, 0, 0, [4]int32{id(i+1, j, k), id(i+1, j+1, k), id(i+1, j+1, k+1), id(i+1, j, k+1)}, "outlet"},
					{-1, 0, 0, [4]int32{id(i, j, k), id(i, j, k+1), id(i, j+1, k+1), id(i, j+1, k)}, "inlet"},
					{0, 1, 0, [4]int32{id(i, j+1, k), id(i, j+1, k+1), id(i+1, j+1, k+1), id(i+1, j+1, k)}, "sides"},
					{0, -1, 0, [4]int32{id(i, j, k), id(i+1, j, k), id(i+1, j, k+1), id(i, j, k+1)}, "sides"},
					{0, 0, 1, [4]int32{id(i, j, k+1), id(i+1, j, k+1), id(i+1, j+1, k+1), id(i, j+1, k+1)}, "top"},
					{0, 0, -1, [4]int32{id(i, j, k), id(i, j+1, k), id(i+1, j+1, k), id(i+1, j, k)}, "ground"},
				} {
					next := [3]int{i + s.di, j + s.dj, k + s.dk}
					if n, ok := cells[next]; ok {
						if n > own {
							inner = append(inner, face{s.points, own, n})
						}
						continue
					}
					patch := s.patch
					if next[0] >= 0 && next[1] >= 0 && next[2] >= 0 && next[0] < d.n[0] && next[1] < d.n[1] && next[2] < d.n[2] {
						patch = "buildings"
					}
					patches[patch] = append(patches[patch], face{s.points, own, -1})
				}
			}
		}
	}
	boundary := "FoamFile { version 2.0; format binary; class polyBoundaryMesh; object boundary; }\n6\n(\n"
	all := inner
	for _, name := range []string{"inlet", "outlet", "ground", "top", "sides", "buildings"} {
		boundary += fmt.Sprintf("    %s\n    {\n        type patch;\n        inGroups 1(wall);\n        nFaces %d;\n        startFace %d;\n    }\n", name, len(patches[name]), len(all))
		all = append(all, patches[name]...)
	}
	var points, faces, owner, neighbour bytes.Buffer
	head := func(b *bytes.Buffer, class, name string) {
		fmt.Fprintf(b, "/* a banner */\nFoamFile\n{\n    version 2.0;\n    format binary;\n    arch \"LSB;label=32;scalar=64\";\n    class %s;\n    object %s;\n}\n// * * * //\n\n", class, name)
	}
	list := func(b *bytes.Buffer, n int, v any) {
		fmt.Fprintf(b, "\n%d\n(", n)
		binary.Write(b, binary.LittleEndian, v)
		b.WriteString(")\n")
	}
	var xyz []float64
	for k := range d.n[2] + 1 {
		for j := range d.n[1] + 1 {
			for i := range d.n[0] + 1 {
				xyz = append(xyz, d.min[0]+float64(i)*d.h0, d.min[1]+float64(j)*d.h0, d.min[2]+float64(k)*d.h0)
			}
		}
	}
	offsets, corners := []int32{0}, []int32{}
	var owners, neighbours []int32
	for k, f := range all {
		corners = append(corners, f.points[:]...)
		offsets = append(offsets, int32(len(corners)))
		owners = append(owners, f.owner)
		if k < len(inner) {
			neighbours = append(neighbours, f.neighbour)
		}
	}
	head(&points, "vectorField", "points")
	list(&points, len(xyz)/3, xyz)
	head(&faces, "faceCompactList", "faces")
	list(&faces, len(offsets), offsets)
	list(&faces, len(corners), corners)
	head(&owner, "labelList", "owner")
	list(&owner, len(owners), owners)
	head(&neighbour, "labelList", "neighbour")
	list(&neighbour, len(neighbours), neighbours)
	out := filepath.Join(dir, "constant", "polyMesh")
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	for name, data := range map[string][]byte{"points": points.Bytes(), "faces": faces.Bytes(), "owner": owner.Bytes(), "neighbour": neighbour.Bytes(), "boundary": []byte(boundary + ")\n")} {
		if err := os.WriteFile(filepath.Join(out, name), data, 0o644); err != nil {
			return err
		}
	}
	return nil
}

func meshModel() *Model {
	return &Model{
		Cases: Cases{
			Buildings: []Building{
				{Name: "tower", Footprint: [][2]float64{{490, 990}, {510, 990}, {510, 1010}, {490, 1010}}, Height: 20},
				{Name: "kiosk", Footprint: [][2]float64{{530, 1000}, {531, 1000}, {531, 1001}, {530, 1001}}, Height: 2},
			},
			Grid: Grid{X0: 460, Y0: 960, Dx: 5, Nx: 17, Ny: 17}, Directions: 4, CellSize: 2.5, MaxCells: 60_000,
		},
		Mesh: &MeshRequest{Direction: 80},
	}
}

func area(p MeshPart) (total float64, normal vec) {
	at := 0
	for _, n := range p.Counts {
		f := p.Corners[at : at+int(n)]
		at += int(n)
		for k := 1; k+1 < len(f); k++ {
			q := [3]vec{}
			for j, i := range []uint32{f[0], f[k], f[k+1]} {
				for a := range 3 {
					q[j][a] = float64(p.Points[i][a])
				}
			}
			v := q[1].sub(q[0]).cross(q[2].sub(q[0]))
			total += math.Sqrt(dot(v, v)) / 2
			for a := range 3 {
				normal[a] += v[a] / 2
			}
		}
	}
	return total, normal
}

func TestMakeMesh(t *testing.T) {
	m := meshModel()
	c := &m.Cases
	c.Defaults()
	f := newFrame(c.Grid, 90)
	d := newDomain(c, f, buildingsIn(c, f))
	var tools []string
	foam := func(_ context.Context, dir string, log io.Writer, tool string, args ...string) error {
		tools = append(tools, tool)
		if tool == "snappyHexMesh" {
			return writeBlocks(dir, d, [2]vec{{-10, -10, -1}, {10, 10, 20}})
		}
		return nil
	}
	mesh, err := MakeMesh(context.Background(), m, Options{Command: foam})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(tools, " "); got != "blockMesh surfaceFeatureExtract snappyHexMesh checkMesh" {
		t.Fatalf("the tools: %s", got)
	}
	// the direction calculated nearest to 80° is 90°: the wind goes west
	if mesh.Direction != 90 || mesh.Cell != d.h0 || mesh.Hexahedra != mesh.Cells || mesh.Full {
		t.Fatalf("%+v", mesh.MeshInfo)
	}
	if fmt.Sprint(mesh.Lost) != "[kiosk]" {
		t.Fatalf("the buildings without faces: %v", mesh.Lost)
	}
	parts := map[string]MeshPart{}
	for _, p := range mesh.Parts {
		parts[p.Kind] = p
	}
	L, W, H := mesh.Length, mesh.Width, mesh.Height
	near := func(what string, got, want float64) {
		t.Helper()
		if math.Abs(got-want) > 1e-3*math.Max(1, math.Abs(want)) {
			t.Errorf("%s: %g, not %g", what, got, want)
		}
	}
	// the wind goes to the west: the inlet looks there; all the faces look at the air
	a, n := area(parts[MeshInlet])
	near("the area of the inlet", a, W*H)
	near("the inlet looks at the air", n[0], -W*H)
	a, n = area(parts[MeshOutlet])
	near("the area of the outlet", a, W*H)
	near("the outlet looks at the air", n[0], W*H)
	a, n = area(parts[MeshTop])
	near("the area of the top", a, L*W)
	near("the top looks at the air", n[2], -L*W)
	a, _ = area(parts[MeshSides])
	near("the area of the sides", a, 2*L*H)
	tower := parts[MeshBuilding]
	if tower.Name != "tower" || tower.Index != 0 || len(tower.Counts) == 0 {
		t.Fatalf("the building: %s %d", tower.Name, tower.Index)
	}
	_, n = area(tower)
	roof := n[2]
	if roof <= 0 {
		t.Error("the roof does not look up")
	}
	g, gn := area(parts[MeshGround])
	o, on := area(parts[MeshAround])
	near("the ground", g+o+roof, L*W)
	near("the ground looks up", gn[2]+on[2]+roof, L*W)
	// the section, upright along the wind through the centre
	s, sn := area(parts[MeshSection])
	near("the section is flat", math.Abs(sn[1]), s)
	if s >= L*H || s < 0.9*L*H {
		t.Errorf("the section has %g m² of %g", s, L*H)
	}
	for _, p := range parts[MeshSection].Points {
		if math.Abs(float64(p[1])) > d.h0/2+1e-6 {
			t.Fatalf("the section goes by %v", p)
		}
	}
	// its file
	var b bytes.Buffer
	if err := mesh.Write(&b); err != nil {
		t.Fatal(err)
	}
	file := b.Bytes()
	back, err := ReadMesh(bytes.NewReader(file))
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(back) != fmt.Sprint(mesh) {
		t.Fatal("the mesh read is not that written")
	}
	if _, err := ReadMesh(bytes.NewReader(file[:len(file)/2])); err == nil {
		t.Fatal("half a file is a mesh")
	}
}

func TestNearestOnTriangle(t *testing.T) {
	a, b, c := vec{0, 0, 0}, vec{4, 0, 0}, vec{0, 4, 0}
	for _, x := range []struct{ p, want vec }{
		{vec{1, 1, 3}, vec{1, 1, 0}}, {vec{-1, -1, 0}, a}, {vec{9, -1, 1}, b}, {vec{-1, 9, 1}, c},
		{vec{2, -3, 1}, vec{2, 0, 0}}, {vec{-3, 2, 1}, vec{0, 2, 0}}, {vec{4, 4, 0}, vec{2, 2, 0}},
	} {
		if got := nearestOnTriangle(x.p, a, b, c); math.Abs(got[0]-x.want[0])+math.Abs(got[1]-x.want[1])+math.Abs(got[2]-x.want[2]) > 1e-12 {
			t.Errorf("%v: %v, not %v", x.p, got, x.want)
		}
	}
}

// TestOpenFOAMMesh makes the mesh with OpenFOAM in docker, and compares it with that of a calculation:
// CFD_DOCKER=1 go test ./cfd -run OpenFOAMMesh
func TestOpenFOAMMesh(t *testing.T) {
	docker := dockerFoam(t)
	m := meshModel()
	m.Cases.Iterations, m.Cases.Directions = 10, 1
	m.Mesh.Direction = 0
	mesh, err := MakeMesh(context.Background(), m, Options{Command: docker, Log: testLog{t}, Work: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%+v", mesh.MeshInfo)
	for _, p := range mesh.Parts {
		sizes := map[uint32]int{}
		for _, n := range p.Counts {
			sizes[n]++
		}
		a, n := area(p)
		t.Logf("%s %s: %d faces, %v points each, %.0f m², looks to %.0f", p.Kind, p.Name, len(p.Counts), sizes, a, n)
		if p.Name == "tower" && (math.Abs(a-2000) > 60 || math.Abs(n[2]-400) > 15) {
			t.Errorf("the tower has %.0f m², not 2000, and its roof %.0f, not 400", a, n[2])
		}
	}
	work := t.TempDir()
	m.Mesh, m.Times = nil, []Time{{T: 0, Speed: 5, Direction: 0}}
	if _, err := Run(context.Background(), m, Options{Command: docker, Threads: 1, Work: work, Keep: true}); err != nil {
		t.Fatal(err)
	}
	p, err := readPolyMesh(filepath.Join(work, "dir_000.0", "constant", "polyMesh"))
	if err != nil {
		t.Fatal(err)
	}
	f := newFrame(m.Cases.Grid, 0)
	same, err := p.parts(&m.Cases, newDomain(&m.Cases, f, buildingsIn(&m.Cases, f)), f)
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(same.Parts) != fmt.Sprint(mesh.Parts) || same.Cells != mesh.Cells {
		t.Error("the mesh drawn is not that calculated")
	}
}
