package femmodel

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"

	"github.com/osi4iot/fem_go_lib/fem"
)

// A model that is meshed here from a geometry, a CAD file or a scene (a glb). Its mesh has the key "geometry", with what
// the geometry is made of, so that it can be meshed again, with other sizes or from a corrected file, and its data kept.

// Meshing is how a geometry is meshed: what people choose in the platform.
type Meshing struct {
	// Scene is of a glb
	Scene *SceneMeshing `json:"scene,omitempty"`
	CAD   *CADMeshing   `json:"cad,omitempty"`
}

// SceneMeshing is how a scene is meshed: the options of fem.FromScene, and the parts that were given a name.
type SceneMeshing struct {
	fem.SceneOptions
	Groups map[string]GeometryGroup `json:"groups,omitempty"`
}

// groups are those that people named, nil if it is of nothing.
func (m *Meshing) groups() map[string]GeometryGroup {
	switch {
	case m == nil:
		return nil
	case m.CAD != nil:
		return m.CAD.Groups
	case m.Scene != nil:
		return m.Scene.Groups
	}
	return nil
}

// CADMeshing is how a CAD file is meshed.
type CADMeshing struct {
	// Element of the solids: TETRA10 (the default) or TETRA4. The properties of the model say which parts of the geometry are
	// solids, shells or bars (assign.go); with SHELL3D, those of a new one are given to all its surfaces, as shells.
	Element string `json:"element,omitempty"`
	// Size is the general size of the elements (m); 0: chosen by that of the geometry.
	Size float64 `json:"size,omitempty"`
	// Unit is that of a file that does not tell it (brep, xao): m (the default), cm, mm or in. A STEP file has its own.
	Unit string `json:"unit,omitempty"`
	// Curvature is how many elements a whole circle has at least (0: none asked for).
	Curvature int `json:"curvature,omitempty"`
	// Separate keeps apart the solids that touch: otherwise they share their nodes there.
	Separate bool `json:"separate,omitempty"`
	// Sizes are those of some groups, by name.
	Sizes map[string]LocalSize `json:"sizes,omitempty"`
	// Groups are the parts of the geometry that were given a name. The solids and faces with a name in the file are groups
	// without being here.
	Groups map[string]GeometryGroup `json:"groups,omitempty"`
}

// LocalSize is the size of the elements in a group (m). From a group of faces, edges or points it grows to the general one over Distance
// (m; 0: ten times the size).
type LocalSize struct {
	Size     float64 `json:"size"`
	Distance float64 `json:"distance,omitempty"`
}

// GeometryGroup are some points, edges, faces or solids of the geometry with a name: of one kind only.
type GeometryGroup struct {
	Points []GeometryRef `json:"points,omitempty"`
	Edges  []GeometryRef `json:"edges,omitempty"`
	Faces  []GeometryRef `json:"faces,omitempty"`
	Solids []GeometryRef `json:"solids,omitempty"`
}

// lists are those of a group, with the name of each kind, from the points to the solids.
func (g *GeometryGroup) lists() [4]*[]GeometryRef {
	return [4]*[]GeometryRef{&g.Points, &g.Edges, &g.Faces, &g.Solids}
}

// the kinds of the parts of a geometry, by their dimension, and how a xao names them
var (
	kinds    = [4]string{"points", "edges", "faces", "solids"}
	xaoKinds = map[string]int{"vertex": 0, "edge": 1, "face": 2, "solid": 3}
)

// GeometryRef is a point, an edge, a face or a solid: its number, and where it is and how large, by which it is found again in a corrected
// file, where the numbers are others.
type GeometryRef struct {
	Tag int `json:"tag"`
	// At is its centre in the box of the geometry, from 0 to 1 along each axis.
	At *[3]float64 `json:"at,omitempty"`
	// Measure is its length (m), area (m²) or volume (m³); 0 of a point.
	Measure float64 `json:"measure,omitempty"`
}

// Geometry is what a geometry is made of, in the key "geometry" of the mesh.
type Geometry struct {
	From string `json:"from"` // cad or scene
	// Unmeshed is a geometry that is only drawn (drawing.go): it has no mesh yet
	Unmeshed bool `json:"unmeshed,omitempty"`
	// of a CAD file: the general size used, its box, its solids, its faces, their edges and the ends of these
	Size   float64          `json:"size,omitempty"`
	Box    *[2][3]float64   `json:"box,omitempty"`
	Solids []GeometryEntity `json:"solids,omitempty"`
	Faces  []GeometryEntity `json:"faces,omitempty"`
	Edges  []GeometryEntity `json:"edges,omitempty"`
	Points []GeometryEntity `json:"points,omitempty"`
	// Meshed are the parts that have elements (assign.go)
	Meshed *Parts `json:"meshed,omitempty"`
	// Bare are the parts that were not meshed, for they have no elements, to draw them
	Bare *Bare `json:"bare,omitempty"`
	// and the parts that each group of the mesh is of
	Groups map[string]GroupParts `json:"groups,omitempty"`
	// of a scene: its objects and what is still to be given
	Objects []fem.SceneObject `json:"objects,omitempty"`
	Missing []string          `json:"missing,omitempty"`
	// Made are the data that the mesher gave, to tell them from what people changed afterwards (keep.go)
	Made map[string]any `json:"made,omitempty"`
}

// lists are the parts of a geometry, from its points to its solids.
func (g *Geometry) lists() [4]*[]GeometryEntity {
	return [4]*[]GeometryEntity{&g.Points, &g.Edges, &g.Faces, &g.Solids}
}

// GeometryEntity is a solid, a face, an edge or a point.
type GeometryEntity struct {
	Tag  int    `json:"tag"`
	Name string `json:"name,omitempty"` // that of the file
	// Group is the name of the group it is alone in, if it has a name in the file
	Group   string     `json:"group,omitempty"`
	Centre  [3]float64 `json:"centre"`
	At      [3]float64 `json:"at"`
	Measure float64    `json:"measure"`
	// Solids are those that a face bounds: two for one inside
	Solids []int `json:"solids,omitempty"`
	// Mesh are the triangles of a face, the lines of an edge or the node of a point: the nodes of each, the corners first
	Mesh [][]int `json:"mesh,omitempty"`
	// Elements are those of a solid, of a face of shells or of an edge of bars, as runs: a first one and how many follow, from it
	Elements []int `json:"elements,omitempty"`
}

const (
	maxGeometryGroups = 1000
	maxGroupName      = 100
)

var units = map[string]float64{"": 1, "m": 1, "cm": 0.01, "mm": 0.001, "in": 0.0254}

// ReadMeshing reads how a geometry is meshed; empty or null, as the platform chooses.
func ReadMeshing(data []byte) (*Meshing, error) {
	m := &Meshing{}
	if len(data) == 0 {
		return m, nil
	}
	d := json.NewDecoder(strings.NewReader(string(data)))
	d.DisallowUnknownFields()
	if err := d.Decode(m); err != nil {
		return nil, refuse("how to mesh cannot be read: %v", err)
	}
	if m.CAD != nil {
		if err := m.CAD.check(); err != nil {
			return nil, err
		}
	}
	if m.Scene != nil {
		if err := checkGroups(m.Scene.Groups); err != nil {
			return nil, err
		}
	}
	return m, nil
}

func finite(v float64) bool { return v >= 0 && !math.IsInf(v, 0) }

func (c *CADMeshing) check() error {
	if !slices.Contains([]string{"", "TETRA10", "TETRA4", "SHELL3D"}, c.Element) {
		return refuse("the element %q is not TETRA10, TETRA4 or SHELL3D", c.Element)
	}
	if _, ok := units[c.Unit]; !ok {
		return refuse("the unit %q is not m, cm, mm or in", c.Unit)
	}
	if !finite(c.Size) || c.Curvature < 0 || c.Curvature > 200 {
		return refuse("the size cannot be negative, and the elements of a circle are from 0 to 200")
	}
	for name, s := range c.Sizes {
		if s.Size <= 0 || !finite(s.Size) || !finite(s.Distance) {
			return refuse("the size of %s must be greater than 0, and its distance not negative", name)
		}
	}
	return checkGroups(c.Groups)
}

func checkGroups(groups map[string]GeometryGroup) error {
	if len(groups) > maxGeometryGroups {
		return refuse("the geometry has more than %d groups with a name", maxGeometryGroups)
	}
	for name, g := range groups {
		if name == "" || name == "all" || len(name) > maxGroupName {
			return refuse("%q is not a name for a group", name)
		}
		with := 0
		for _, list := range g.lists() {
			with += min(1, len(*list))
		}
		if with != 1 {
			return refuse("the group %s must have points, edges, faces or solids, of one kind only", name)
		}
	}
	return nil
}

// how far apart a part may be from where it was, in the box of the geometry, to be the same one: in a CAD file, and in a
// scene, whose parts are measured on their meshes
const (
	sameInCAD   = 1e-3
	sameInScene = 0.02
)

// find gives the entities that some references are: the same number at the same place or, in a corrected file, the
// nearest one of a like size. moved are those found at another place, and lost those that are not found.
func find(refs []GeometryRef, among []GeometryEntity, same float64) (found []*GeometryEntity, moved, lost int) {
	byTag := map[int]*GeometryEntity{}
	for i := range among {
		byTag[among[i].Tag] = &among[i]
	}
	// how far apart two are: 0 the same place and size
	away := func(r GeometryRef, e *GeometryEntity) (far, ratio float64) {
		for k := range 3 {
			far = max(far, math.Abs(r.At[k]-e.At[k]))
		}
		return far, math.Abs(math.Log(max(r.Measure, 1e-300) / max(e.Measure, 1e-300)))
	}
	apart := func(r GeometryRef, e *GeometryEntity, far, ratio float64) float64 {
		if d := far + 0.05*ratio; r.Tag != e.Tag {
			return d + 1e-9
		} else {
			return d
		}
	}
	taken := map[int]bool{}
	for _, r := range refs {
		e := byTag[r.Tag]
		if r.At == nil { // chosen by its number alone
			if e == nil {
				lost++
			} else if !taken[e.Tag] {
				taken[e.Tag] = true
				found = append(found, e)
			}
			continue
		}
		if e != nil {
			if far, ratio := away(r, e); far > same || ratio > 10*same || same > sameInCAD {
				// (the numbers of those of a scene may change with its mesh: the nearest one)
				e = nil
			}
		}
		if e == nil {
			best := math.Inf(1)
			for i := range among {
				far, ratio := away(r, &among[i])
				if d := apart(r, &among[i], far, ratio); far <= 0.05 && ratio <= 1 && d < best && !taken[among[i].Tag] {
					best, e = d, &among[i]
				}
			}
			if e == nil {
				lost++
				continue
			}
			if best > same {
				moved++
			}
		}
		if !taken[e.Tag] {
			taken[e.Tag] = true
			found = append(found, e)
		}
	}
	return found, moved, lost
}

var (
	unnamed   = regexp.MustCompile(`(?i)^(open cascade step translator|solid|shape|body|compound|part|face|surface|none)?[\s\d._-]*$`)
	afterPath = regexp.MustCompile(`[^/]+$`)
)

// nameOf is the name that a CAD file gives to a part, without its path in the assembly; "" when it says nothing.
func nameOf(label string) string {
	name := strings.TrimSpace(afterPath.FindString(strings.ToValidUTF8(label, "_")))
	if unnamed.MatchString(name) {
		return ""
	}
	for len(name) > maxGroupName {
		r := []rune(name)
		name = string(r[:len(r)-1])
	}
	return name
}

// free is a name that is not taken yet.
func free(name string, taken map[string]bool) string {
	out := name
	for k := 2; taken[out] || out == "all"; k++ {
		out = fmt.Sprintf("%s_%d", name, k)
	}
	taken[out] = true
	return out
}
