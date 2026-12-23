package fem

import (
	"errors"
	"fmt"
)

// PressureFace is a face of a 3D model that may take a pressure: a shell or a membrane, its normal +z local (the
// right-hand rule over its first three nodes; a pressure p of the model pushes along it), or a free face of the 3D
// continuum, its normal outwards (a pressure p pushes against it, towards the element). For the wind of a CFD on a
// model (the package cfd).
type PressureFace struct {
	Element  int          `json:"element"`
	Nodes    []int        `json:"nodes"`
	Corners  [][3]float64 `json:"corners"`
	Centroid [3]float64   `json:"centroid"`
	Normal   [3]float64   `json:"normal"`
	Area     float64      `json:"area"`
	Shell    bool         `json:"shell"`
}

// PressureFaces reads a model (as Parse) and gives the faces of its elements selected (an element selector, §3 of
// FORMAT.md; nil: all) that may take a pressure: its shells and membranes, and the free faces of its 3D continuum.
func PressureFaces(v any, elements any) (_ []PressureFace, err error) {
	defer caught(&err, nil)
	m, err := Parse(v)
	if err != nil {
		return nil, err
	}
	if m.Dim != 3 {
		return nil, errors.New("the pressures of a wind go on a 3D model")
	}
	chosen := map[int]bool{}
	if elements == nil {
		for k := range m.elems {
			chosen[k] = true
		}
	} else {
		e := &errorList{}
		sel := m.sel
		if sel == nil {
			sel = newSelector(m, nil, nil)
		}
		list := sel.resolve("elements", elements, e, false)
		if len(e.list) > 0 {
			return nil, &ValidationError{e.list}
		}
		for _, k := range list {
			chosen[k] = true
		}
	}
	var out []PressureFace
	face := func(k int, nodes []int, corners int, shell bool) {
		pts := make([]vec3, corners)
		f := PressureFace{Element: k, Nodes: nodes, Shell: shell}
		for i := range corners {
			pts[i] = m.Nodes[nodes[i]]
			f.Corners = append(f.Corners, [3]float64(pts[i]))
		}
		// the area vector of the polygon of its corners: along the normal by the right-hand rule
		var a, c vec3
		for i := 1; i+1 < corners; i++ {
			a = a.add(pts[i].sub(pts[0]).cross(pts[i+1].sub(pts[0])).scale(0.5))
		}
		for _, p := range pts {
			c = c.add(p.scale(1 / float64(corners)))
		}
		f.Area = a.norm()
		if f.Area <= 0 {
			return
		}
		f.Normal, f.Centroid = [3]float64(a.scale(1/f.Area)), [3]float64(c)
		out = append(out, f)
	}
	for k, el := range m.elems {
		if chosen[k] && (el.typ.kind == kindShell || el.typ.kind == kindMembrane) && len(el.nodes) >= 3 {
			face(k, el.nodes, 3, true)
		}
	}
	for _, x := range m.freeFaces() {
		if chosen[x.elem] {
			face(x.elem, x.nodes, faceType(len(x.nodes)).corners, false)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("the elements selected have no shells, membranes nor free faces of the 3D continuum")
	}
	return out, nil
}
