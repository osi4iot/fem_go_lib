package cfd

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"time"
)

// MeshRequest asks for the mesh of the case of a direction (degrees from the north, where the wind comes from; that of
// the cases nearest to it), to draw it: nothing is calculated
type MeshRequest struct {
	Direction float64 `json:"direction"`
}

// the parts of a mesh
const (
	MeshBuilding = "building" // Index is that of Cases.Buildings
	MeshSurface  = "surface"  // Index is that of Cases.Surfaces
	MeshGround   = "ground"   // under the grid
	MeshAround   = "around"   // the rest of the ground
	MeshInlet    = "inlet"
	MeshOutlet   = "outlet"
	MeshSides    = "sides"
	MeshTop      = "top"
	// the faces between the cells at each side of the upright plane along the wind through the centre of the grid: whole
	// faces of the mesh, so it goes in steps where the plane cuts cells
	MeshSection = "section"
)

// MeshPart is the faces of the mesh on a part of the case, polygons of any number of points: Counts has how many points
// each face has, and Corners those points, one face after another. The points are in metres east and north of the centre
// of the grid and up from the datum of the cases, as those of Shapes. The faces look at the air.
type MeshPart struct {
	Kind    string
	Name    string
	Index   int
	Points  [][3]float32
	Counts  []uint32
	Corners []uint32
}

// MeshInfo is what a mesh is
type MeshInfo struct {
	Direction float64 `json:"direction"`
	// the box, along the wind, across it and up from the ground at its edges, m
	Length float64 `json:"length"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
	// the size of the cells that the mesher starts from, and of those asked for on the buildings, m
	Cell     float64 `json:"cell"`
	CellSize float64 `json:"cellSize"`
	Cells    int     `json:"cells"`
	// the cells by their number of faces: 6 are hexahedra
	Hexahedra int `json:"hexahedra"`
	Faces     int `json:"faces"` // of all the parts
	// the buildings and surfaces drawn on which the mesh has no face: smaller than its cells
	Lost []string `json:"lost"`
	// the mesher stopped refining at the most cells (MaxCells)
	Full bool `json:"full"`
	// about the memory of the calculation of the direction (CaseMB)
	MemoryMB int     `json:"memoryMB"`
	Seconds  float64 `json:"seconds"`
}

// Mesh is the mesh of a case as OpenFOAM calculates it: its faces on the buildings, the ground and the box, and a section
type Mesh struct {
	MeshInfo
	Parts []MeshPart
}

// MakeMesh makes the mesh of a direction with the case and the tools of its calculation (Run), and reads it
func MakeMesh(ctx context.Context, m *Model, opt Options) (*Mesh, error) {
	c := &m.Cases
	c.Defaults()
	if err := m.Check(); err != nil {
		return nil, err
	}
	if m.Mesh == nil {
		return nil, errors.New("the direction of the mesh is not said")
	}
	begin := time.Now()
	log := &logf{w: opt.Log}
	dir := opt.Work
	if dir == "" {
		tmp, err := os.MkdirTemp("", "cfd-")
		if err != nil {
			return nil, err
		}
		defer os.RemoveAll(tmp)
		dir = tmp
	}
	direction := c.nearest(m.Mesh.Direction)
	d, err := writeCase(dir, c, direction)
	if err != nil {
		return nil, err
	}
	log.printf("direction %g°: background %d × %d × %d cells of %.2f m, %d levels down to %.2f m", direction, d.n[0], d.n[1], d.n[2], d.h0, d.levels, c.CellSize)
	command := opt.Command
	if command == nil {
		command = openfoam
	}
	for _, step := range meshSteps() {
		log.printf("%s", step[0])
		name := filepath.Join(dir, "log."+step[0])
		f, err := os.Create(name)
		if err != nil {
			return nil, err
		}
		err = command(ctx, dir, f, step[0], step[1:]...)
		f.Close()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err != nil && step[0] != "checkMesh" {
			return nil, toolError(direction, step[0], name, err, opt.MemoryMB)
		}
	}
	p, err := readPolyMesh(filepath.Join(dir, "constant", "polyMesh"))
	if err != nil {
		return nil, fmt.Errorf("the mesh of OpenFOAM: %w", err)
	}
	out, err := p.parts(c, d, newFrame(c.Grid, direction))
	if err != nil {
		return nil, err
	}
	out.Direction = direction
	out.Full = meshFull(dir, out.Cells, c.MaxCells)
	out.Seconds = time.Since(begin).Seconds()
	log.printf("direction %g°: %d cells, %d hexahedra, %d faces drawn, %.0f s", direction, out.Cells, out.Hexahedra, out.Faces, out.Seconds)
	return out, nil
}

// polyMesh is a mesh of OpenFOAM: each face has its points, the cell it is of (owner) and, those inside, the one at its
// other side (neighbour); its normal goes out of the owner. The faces of the patches go last.
type polyMesh struct {
	points    []vec
	offsets   []int32
	corners   []int32
	owner     []int32
	neighbour []int32
	patches   []polyPatch
	cells     int
}

type polyPatch struct {
	name       string
	start, len int
}

func (p *polyMesh) face(k int) []int32 { return p.corners[p.offsets[k]:p.offsets[k+1]] }

func (p *polyMesh) centre(k int) vec {
	var s vec
	f := p.face(k)
	for _, i := range f {
		for a := range 3 {
			s[a] += p.points[i][a]
		}
	}
	for a := range 3 {
		s[a] /= float64(len(f))
	}
	return s
}

var (
	foamFormat = regexp.MustCompile(`format\s+(\w+)\s*;`)
	foamArch   = regexp.MustCompile(`arch\s+"([^"]*)"`)
	foamPatch  = regexp.MustCompile(`(?s)(\w+)\s*\{[^{}]*?nFaces\s+(\d+)\s*;\s*startFace\s+(\d+)\s*;[^{}]*\}`)
)

// foamLists reads the lists of a binary file of OpenFOAM (as controlDict asks for): n of them, of items of size bytes
func foamLists(path string, n, size int) ([][]byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	name := filepath.Base(path)
	head := bytes.IndexByte(data, '}')
	if head < 0 {
		return nil, fmt.Errorf("%s has no header", name)
	}
	if m := foamFormat.FindSubmatch(data[:head]); m == nil || string(m[1]) != "binary" {
		return nil, fmt.Errorf("%s is not binary", name)
	}
	if m := foamArch.FindSubmatch(data[:head]); m == nil || string(m[1]) != "LSB;label=32;scalar=64" {
		return nil, fmt.Errorf("%s is not of 32 bits labels and 64 bits scalars", name)
	}
	rest := data[head+1:]
	var out [][]byte
	for range n {
		// comments and spaces, the number of items and "("
		for {
			rest = bytes.TrimLeft(rest, " \t\r\n")
			if !bytes.HasPrefix(rest, []byte("//")) {
				break
			}
			end := bytes.IndexByte(rest, '\n')
			if end < 0 {
				return nil, fmt.Errorf("%s ends early", name)
			}
			rest = rest[end:]
		}
		digits := 0
		for digits < len(rest) && rest[digits] >= '0' && rest[digits] <= '9' {
			digits++
		}
		count, err := strconv.Atoi(string(rest[:digits]))
		if err != nil {
			return nil, fmt.Errorf("%s has no list where it should", name)
		}
		rest = bytes.TrimLeft(rest[digits:], " \t\r\n")
		if count == 0 {
			// "0" alone, or "0()"
			rest = bytes.TrimPrefix(rest, []byte("()"))
			out = append(out, nil)
			continue
		}
		if len(rest) == 0 || rest[0] != '(' || count > (len(rest)-1)/size {
			return nil, fmt.Errorf("%s ends early", name)
		}
		out = append(out, rest[1:1+count*size])
		rest = rest[1+count*size:]
		if len(rest) == 0 || rest[0] != ')' {
			return nil, fmt.Errorf("a list of %s does not end where it should", name)
		}
		rest = rest[1:]
	}
	return out, nil
}

func labels(data []byte) []int32 {
	out := make([]int32, len(data)/4)
	for k := range out {
		out[k] = int32(binary.LittleEndian.Uint32(data[4*k:]))
	}
	return out
}

func readPolyMesh(dir string) (*polyMesh, error) {
	p := &polyMesh{}
	points, err := foamLists(filepath.Join(dir, "points"), 1, 24)
	if err != nil {
		return nil, err
	}
	p.points = make([]vec, len(points[0])/24)
	for k := range p.points {
		for a := range 3 {
			p.points[k][a] = math.Float64frombits(binary.LittleEndian.Uint64(points[0][24*k+8*a:]))
		}
	}
	faces, err := foamLists(filepath.Join(dir, "faces"), 2, 4) // faceCompactList: where each face starts, and the points
	if err != nil {
		return nil, err
	}
	p.offsets, p.corners = labels(faces[0]), labels(faces[1])
	owner, err := foamLists(filepath.Join(dir, "owner"), 1, 4)
	if err != nil {
		return nil, err
	}
	neighbour, err := foamLists(filepath.Join(dir, "neighbour"), 1, 4)
	if err != nil {
		return nil, err
	}
	p.owner, p.neighbour = labels(owner[0]), labels(neighbour[0])
	if len(p.owner) == 0 || len(p.offsets) != len(p.owner)+1 || len(p.neighbour) > len(p.owner) {
		return nil, errors.New("its faces and their cells do not match")
	}
	for k := range p.owner {
		if a, b := p.offsets[k], p.offsets[k+1]; a < 0 || b < a+3 || int(b) > len(p.corners) {
			return nil, fmt.Errorf("the face %d has no points", k)
		}
		p.cells = max(p.cells, int(p.owner[k])+1)
	}
	for _, n := range p.neighbour {
		p.cells = max(p.cells, int(n)+1)
	}
	for _, i := range p.corners {
		if i < 0 || int(i) >= len(p.points) {
			return nil, errors.New("a face has a point that is not there")
		}
	}
	boundary, err := os.ReadFile(filepath.Join(dir, "boundary"))
	if err != nil {
		return nil, err
	}
	for _, m := range foamPatch.FindAllSubmatch(boundary, -1) {
		n, _ := strconv.Atoi(string(m[2]))
		start, _ := strconv.Atoi(string(m[3]))
		if start < len(p.neighbour) || start+n > len(p.owner) {
			return nil, fmt.Errorf("the patch %s has faces that are not there", m[1])
		}
		p.patches = append(p.patches, polyPatch{string(m[1]), start, n})
	}
	if len(p.patches) == 0 {
		return nil, errors.New("it has no patches")
	}
	return p, nil
}

// partBuilder gathers the faces of a part, with only its points
type partBuilder struct {
	part MeshPart
	at   map[int32]uint32
}

func (b *partBuilder) add(p *polyMesh, f frame, k int, turn bool) {
	face := p.face(k)
	b.part.Counts = append(b.part.Counts, uint32(len(face)))
	for j := range face {
		i := face[j]
		if turn {
			i = face[len(face)-1-j]
		}
		n, ok := b.at[i]
		if !ok {
			n = uint32(len(b.part.Points))
			b.at[i] = n
			q := p.points[i]
			x, y := f.back(q[0], q[1])
			b.part.Points = append(b.part.Points, [3]float32{float32(x), float32(y), float32(q[2])})
		}
		b.part.Corners = append(b.part.Corners, n)
	}
}

// parts shares the faces of the mesh among the parts of the case
func (p *polyMesh) parts(c *Cases, d domain, f frame) (*Mesh, error) {
	out := &Mesh{MeshInfo: MeshInfo{Length: d.max[0] - d.min[0], Width: d.max[1] - d.min[1], Height: d.max[2], Cell: d.h0, CellSize: c.CellSize,
		Cells: p.cells, Lost: []string{}, MemoryMB: CaseMB(p.cells)}}
	perCell := make([]uint8, p.cells)
	for _, cells := range [2][]int32{p.owner, p.neighbour} {
		for _, k := range cells {
			if perCell[k] < math.MaxUint8 {
				perCell[k]++
			}
		}
	}
	for _, n := range perCell {
		if n == 6 {
			out.Hexahedra++
		}
	}
	var parts []*partBuilder
	part := func(kind, name string, index int) *partBuilder {
		b := &partBuilder{part: MeshPart{Kind: kind, Name: name, Index: index}, at: map[int32]uint32{}}
		parts = append(parts, b)
		return b
	}
	// the bodies of the patch buildings: each face is of the nearest one
	type body struct {
		s *solid
		b *partBuilder
	}
	var bodies []body
	for k := range c.Buildings {
		s := newSolid()
		addBuilding(s, c, &c.Buildings[k], f, c.datum())
		bodies = append(bodies, body{s, part(MeshBuilding, c.Buildings[k].Name, k)})
	}
	for k := range c.Surfaces {
		s := newSolid()
		addSurface(s, &c.Surfaces[k], f, c.datum())
		bodies = append(bodies, body{s, part(MeshSurface, c.Surfaces[k].Name, k)})
	}
	ground, around := part(MeshGround, "", 0), part(MeshAround, "", 0)
	whole := map[string]*partBuilder{}
	for _, kind := range []string{MeshInlet, MeshOutlet, MeshSides, MeshTop} {
		whole[kind] = part(kind, "", 0) // as the patches are called
	}
	hx, hy := float64(c.Grid.Nx)*c.Grid.Dx/2, float64(c.Grid.Ny)*c.Grid.Dx/2
	for _, patch := range p.patches {
		for k := patch.start; k < patch.start+patch.len; k++ {
			to := whole[patch.name]
			switch patch.name {
			case "buildings":
				q, least := p.centre(k), math.Inf(1)
				for _, b := range bodies {
					if len(b.s.tris) == 0 || b.s.boxDistance2(q) >= least {
						continue
					}
					if away := b.s.distance2(q); away < least {
						to, least = b.b, away
					}
				}
			case "ground", "terrain":
				q := p.centre(k)
				x, y := f.back(q[0], q[1])
				if to = around; math.Abs(x) < hx && math.Abs(y) < hy {
					to = ground
				}
			}
			if to == nil {
				return nil, fmt.Errorf("the mesh has a patch %s that is not of the case", patch.name)
			}
			// their normals go out of the air
			to.add(p, f, k, true)
		}
	}
	// the section: the centre of a cell is about that of its faces
	section := part(MeshSection, "", 0)
	side, count := make([]float64, p.cells), make([]int32, p.cells)
	for k := range p.owner {
		y := p.centre(k)[1]
		side[p.owner[k]] += y
		count[p.owner[k]]++
		if k < len(p.neighbour) {
			side[p.neighbour[k]] += y
			count[p.neighbour[k]]++
		}
	}
	right := func(cell int32) bool { return side[cell]/float64(count[cell]) >= 0 }
	for k, n := range p.neighbour {
		if a := right(p.owner[k]); a != right(n) {
			section.add(p, f, k, a)
		}
	}
	for _, b := range parts {
		if len(b.part.Counts) == 0 {
			if b.part.Kind == MeshBuilding || b.part.Kind == MeshSurface {
				name := b.part.Name
				if name == "" {
					name = fmt.Sprintf("%s %d", map[string]string{MeshBuilding: "Building", MeshSurface: "Surface"}[b.part.Kind], b.part.Index+1)
				}
				out.Lost = append(out.Lost, name)
			}
			continue
		}
		out.Faces += len(b.part.Counts)
		out.Parts = append(out.Parts, b.part)
	}
	return out, nil
}

// boxDistance2 is the square of the distance to the box of the triangles
func (s *solid) boxDistance2(p vec) float64 {
	sum := 0.0
	for a := range 3 {
		if away := math.Max(s.min[a]-p[a], p[a]-s.max[a]); away > 0 {
			sum += away * away
		}
	}
	return sum
}

// distance2 is the square of the distance to the nearest triangle
func (s *solid) distance2(p vec) float64 {
	least := math.Inf(1)
	for _, t := range s.tris {
		d := p.sub(nearestOnTriangle(p, t[0], t[1], t[2]))
		least = math.Min(least, dot(d, d))
	}
	return least
}

func dot(a, b vec) float64 { return a[0]*b[0] + a[1]*b[1] + a[2]*b[2] }

// nearestOnTriangle is the point of a triangle nearest to p (Ericson, Real-Time Collision Detection, 5.1.5)
func nearestOnTriangle(p, a, b, c vec) vec {
	along := func(o, d vec, t float64) vec { return vec{o[0] + t*d[0], o[1] + t*d[1], o[2] + t*d[2]} }
	ab, ac, ap := b.sub(a), c.sub(a), p.sub(a)
	d1, d2 := dot(ab, ap), dot(ac, ap)
	if d1 <= 0 && d2 <= 0 {
		return a
	}
	bp := p.sub(b)
	d3, d4 := dot(ab, bp), dot(ac, bp)
	if d3 >= 0 && d4 <= d3 {
		return b
	}
	vc := d1*d4 - d3*d2
	if vc <= 0 && d1 >= 0 && d3 <= 0 && d1 != d3 {
		return along(a, ab, d1/(d1-d3))
	}
	cp := p.sub(c)
	d5, d6 := dot(ab, cp), dot(ac, cp)
	if d6 >= 0 && d5 <= d6 {
		return c
	}
	vb := d5*d2 - d1*d6
	if vb <= 0 && d2 >= 0 && d6 <= 0 && d2 != d6 {
		return along(a, ac, d2/(d2-d6))
	}
	va := d3*d6 - d5*d4
	if va <= 0 && d4-d3 >= 0 && d5-d6 >= 0 && (d4-d3)+(d5-d6) > 0 {
		return along(b, c.sub(b), (d4-d3)/((d4-d3)+(d5-d6)))
	}
	sum := va + vb + vc
	if sum == 0 {
		return a // without area
	}
	return along(along(a, ab, vb/sum), ac, vc/sum)
}

// the file of a mesh, in gzip: its magic, the length of its head, the head in JSON, and of each part its points
// (float32), the points of each face and its corners (uint32), little endian
var meshMagic = []byte("OSI4MSH1")

type meshHead struct {
	MeshInfo
	Parts []meshPartHead `json:"parts"`
}

type meshPartHead struct {
	Kind    string `json:"kind"`
	Name    string `json:"name,omitempty"`
	Index   int    `json:"index"`
	Points  int    `json:"points"`
	Faces   int    `json:"faces"`
	Corners int    `json:"corners"`
}

// Write writes the mesh for ReadMesh
func (m *Mesh) Write(w io.Writer) error {
	head := meshHead{MeshInfo: m.MeshInfo}
	for _, p := range m.Parts {
		head.Parts = append(head.Parts, meshPartHead{p.Kind, p.Name, p.Index, len(p.Points), len(p.Counts), len(p.Corners)})
	}
	data, err := json.Marshal(head)
	if err != nil {
		return err
	}
	z := gzip.NewWriter(w)
	values := []any{meshMagic, uint32(len(data)), data}
	for _, p := range m.Parts {
		values = append(values, p.Points, p.Counts, p.Corners)
	}
	for _, v := range values {
		if err := binary.Write(z, binary.LittleEndian, v); err != nil {
			return err
		}
	}
	return z.Close()
}

// MaxMeshBytes is the most that a mesh takes once read
const MaxMeshBytes = 256 << 20

// ReadMesh reads what Write wrote
func ReadMesh(r io.Reader) (*Mesh, error) {
	z, err := gzip.NewReader(r)
	if err != nil {
		return nil, fmt.Errorf("the file of the mesh: %w", err)
	}
	data, err := io.ReadAll(io.LimitReader(z, MaxMeshBytes+1))
	if err != nil {
		return nil, fmt.Errorf("the file of the mesh: %w", err)
	}
	broken := errors.New("the file is not a mesh, or it is broken")
	if len(data) > MaxMeshBytes || len(data) < 12 || !bytes.Equal(data[:8], meshMagic) {
		return nil, broken
	}
	n := int(binary.LittleEndian.Uint32(data[8:]))
	data = data[12:]
	var head meshHead
	if n > len(data) || json.Unmarshal(data[:n], &head) != nil {
		return nil, broken
	}
	data = data[n:]
	out := &Mesh{MeshInfo: head.MeshInfo}
	for _, h := range head.Parts {
		for _, count := range []int{h.Points, h.Faces, h.Corners} {
			if count < 0 || count > len(data)/4 {
				return nil, broken
			}
		}
		if 12*h.Points+4*h.Faces+4*h.Corners > len(data) {
			return nil, broken
		}
		p := MeshPart{Kind: h.Kind, Name: h.Name, Index: h.Index, Points: make([][3]float32, h.Points), Counts: make([]uint32, h.Faces), Corners: make([]uint32, h.Corners)}
		in := bytes.NewReader(data)
		for _, v := range []any{p.Points, p.Counts, p.Corners} {
			if err := binary.Read(in, binary.LittleEndian, v); err != nil {
				return nil, broken
			}
		}
		data = data[len(data)-in.Len():]
		corners := 0
		for _, k := range p.Counts {
			if k < 3 || int(k) > len(p.Corners) {
				return nil, broken
			}
			corners += int(k)
		}
		for _, k := range p.Corners {
			if int(k) >= len(p.Points) {
				return nil, broken
			}
		}
		if corners != len(p.Corners) {
			return nil, broken
		}
		out.Parts = append(out.Parts, p)
	}
	return out, nil
}
