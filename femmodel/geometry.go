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
	// Scene are the options of fem.FromScene, of a glb.
	Scene *fem.SceneOptions `json:"scene,omitempty"`
	CAD   *CADMeshing       `json:"cad,omitempty"`
}

// CADMeshing is how a CAD file is meshed.
type CADMeshing struct {
	// Element: TETRA10 (the default, for solids), TETRA4 or SHELL3D (the surfaces, as plates and shells).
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

// LocalSize is the size of the elements in a group (m). From a group of faces it grows to the general one over Distance
// (m; 0: ten times the size).
type LocalSize struct {
	Size     float64 `json:"size"`
	Distance float64 `json:"distance,omitempty"`
}

// GeometryGroup are some faces or some solids of the geometry with a name.
type GeometryGroup struct {
	Faces  []GeometryRef `json:"faces,omitempty"`
	Solids []GeometryRef `json:"solids,omitempty"`
}

// GeometryRef is a face or a solid: its number, and where it is and how large, by which it is found again in a corrected
// file, where the numbers are others.
type GeometryRef struct {
	Tag int `json:"tag"`
	// At is its centre in the box of the geometry, from 0 to 1 along each axis.
	At *[3]float64 `json:"at,omitempty"`
	// Measure is its area (m²) or volume (m³).
	Measure float64 `json:"measure,omitempty"`
}

// Geometry is what a geometry is made of, in the key "geometry" of the mesh.
type Geometry struct {
	From string `json:"from"` // cad or scene
	// of a CAD file: the general size used, its box, its solids and its faces
	Size   float64          `json:"size,omitempty"`
	Box    *[2][3]float64   `json:"box,omitempty"`
	Solids []GeometryEntity `json:"solids,omitempty"`
	Faces  []GeometryEntity `json:"faces,omitempty"`
	// of a scene: its objects and what is still to be given
	Objects []fem.SceneObject `json:"objects,omitempty"`
	Missing []string          `json:"missing,omitempty"`
	// Made are the data that the mesher gave, to tell them from what people changed afterwards (keep.go)
	Made map[string]any `json:"made,omitempty"`
}

// GeometryEntity is a solid or a face.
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
	// Mesh are the triangles of a face, the nodes of each, the corners first
	Mesh [][]int `json:"mesh,omitempty"`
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
	if len(c.Groups) > maxGeometryGroups {
		return refuse("the geometry has more than %d groups with a name", maxGeometryGroups)
	}
	for name, s := range c.Sizes {
		if s.Size <= 0 || !finite(s.Size) || !finite(s.Distance) {
			return refuse("the size of %s must be greater than 0, and its distance not negative", name)
		}
	}
	for name, g := range c.Groups {
		if name == "" || name == "all" || len(name) > maxGroupName {
			return refuse("%q is not a name for a group", name)
		}
		if len(g.Faces) > 0 == (len(g.Solids) > 0) {
			return refuse("the group %s must have either faces or solids", name)
		}
	}
	return nil
}

// find gives the entities that some references are: the same number at the same place or, in a corrected file, the
// nearest one of a like size. moved are those found at another place, and lost those that are not found.
func find(refs []GeometryRef, among []GeometryEntity) (found []*GeometryEntity, moved, lost int) {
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
			if far, ratio := away(r, e); far > 1e-3 || ratio > 1e-2 {
				e = nil
			}
		}
		if e == nil {
			best := math.Inf(1)
			for i := range among {
				far, ratio := away(r, &among[i])
				if d := far + 0.05*ratio; far <= 0.05 && ratio <= 1 && d < best && !taken[among[i].Tag] {
					best, e = d, &among[i]
				}
			}
			if e == nil {
				lost++
				continue
			}
			if best > 1e-3 {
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
