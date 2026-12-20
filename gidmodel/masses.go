package gidmodel

import (
	"math"
	"slices"
	"sort"
	"strconv"
)

// masses are those added to the materials': on points, along lines and over surfaces. It tells whether some are on nodes
// (whose weight fem takes only in the gravity of all the elements). Those along bars are of the bars, which have them
// along their length; the others go to the nodes of their elements, by the share of each.
func (b *builder) masses() bool {
	if b.problem == "thermal" {
		return false
	}
	var out []any
	nodal := false
	for _, g := range b.groupsOn("masses", "point") {
		if m := massOf(g, "m"); m != 0 {
			out, nodal = append(out, map[string]any{"nodes": b.nodes(g), "m": m}), true
		}
	}
	for _, kind := range []string{"line", "surface"} {
		for _, g := range b.groupsOn("masses", kind) {
			m := massOf(g, kind+"_m")
			if m == 0 {
				continue
			}
			bars, at := b.spread(g, kind, m, func(string) bool { return true })
			if len(bars) > 0 {
				name := "bars with the mass " + g.Attrs["n"]
				b.elemSets[name] = bars
				out = append(out, map[string]any{"elements": name, "mPerLength": m})
			}
			for _, same := range sameValue(at) {
				out, nodal = append(out, map[string]any{"nodes": same.nodes, "m": same.v}), true
			}
		}
	}
	if out != nil {
		b.model["masses"] = out
	}
	return nodal
}

// spread gives what is of a line or a surface (v per unit length or area) to the nodes of its elements, each the share of
// its shape function. The elements that are bars of the model whose type takes it along its length are given apart.
func (b *builder) spread(g *Node, kind string, v float64, along func(elemType string) bool) (bars []int, at map[int]float64) {
	if b.dim == 2 && b.tree.find("container", "general").value("planeType") == "axisymmetric" && b.groups("plane") != nil {
		fail("%s is per unit length or area, which a body of revolution does not take: give it On points, for the whole turn", where(g))
	}
	at = map[int]float64{}
	found, left := false, 0
	lines := kind == "line"
	for _, id := range b.group(g).Elements {
		e := b.mesh.Elements[id]
		shares := b.shares(e)
		if shares == nil || (e.Type == "Linear") != lines {
			continue
		}
		found = true
		if k, ok := b.elemIndex[id]; ok && lines && along(b.elemType[id]) {
			bars = append(bars, k)
			continue
		}
		for i, n := range e.Nodes {
			if k, ok := b.nodeIndex[n]; ok {
				at[k] += v * shares[i]
			} else {
				left++
			}
		}
	}
	if !found {
		fail("the lines or surfaces of %s are not meshed: generate the mesh again", where(g))
	}
	if left > 0 {
		b.warn("part of %s is on nodes that are in no element with properties: left out", where(g))
	}
	sort.Ints(bars)
	return slices.Compact(bars), at
}

// nodesOf are nodes with the same value.
type nodesOf struct {
	v     float64
	nodes []int
}

// sameValue groups the nodes by their value (those of 0 are left out), in the order of their first node.
func sameValue(at map[int]float64) []nodesOf {
	same := map[string][]int{}
	for k, v := range at {
		if v != 0 {
			key := strconv.FormatFloat(v, 'g', 12, 64)
			same[key] = append(same[key], k)
		}
	}
	var out []nodesOf
	for key, nodes := range same {
		v, _ := strconv.ParseFloat(key, 64)
		sort.Ints(nodes)
		out = append(out, nodesOf{v, nodes})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].nodes[0] < out[j].nodes[0] })
	return out
}

func massOf(g *Node, name string) float64 {
	m := number(g, name, 0)
	if m < 0 {
		fail("the mass of %s must not be negative", where(g))
	}
	return m
}

// shares are the parts of the length or the area of an element that go to each of its nodes (nil: it is neither a line nor
// a surface): those of its shape functions, and where these give a negative part (the quadrilateral of 8 nodes), those of
// the diagonal of its mass matrix (Hinton, Rock and Zienkiewicz).
func (b *builder) shares(e Element) []float64 {
	at := func(i int) [3]float64 { return b.mesh.Nodes[e.Nodes[i]] }
	side := func(i, j int) (d [3]float64) {
		p, q := at(i), at(j)
		for c := range d {
			d[c] = q[c] - p[c]
		}
		return d
	}
	norm := func(d [3]float64) float64 { return math.Sqrt(d[0]*d[0] + d[1]*d[1] + d[2]*d[2]) }
	area := func(i, j, k int) float64 {
		u, v := side(i, j), side(i, k)
		return norm([3]float64{u[1]*v[2] - u[2]*v[1], u[2]*v[0] - u[0]*v[2], u[0]*v[1] - u[1]*v[0]}) / 2
	}
	var parts []float64
	size := 0.0
	switch e.Type + " " + strconv.Itoa(len(e.Nodes)) {
	case "Linear 2":
		size, parts = norm(side(0, 1)), []float64{1. / 2, 1. / 2}
	case "Linear 3":
		size, parts = norm(side(0, 1)), []float64{1. / 6, 1. / 6, 2. / 3}
	case "Triangle 3":
		size, parts = area(0, 1, 2), []float64{1. / 3, 1. / 3, 1. / 3}
	case "Triangle 6":
		size, parts = area(0, 1, 2), []float64{0, 0, 0, 1. / 3, 1. / 3, 1. / 3}
	case "Quadrilateral 4": // the areas of the four triangles of its sides at each corner, also of one that is not a parallelogram
		out := make([]float64, 4)
		for i := range 4 {
			a, n, p := area((i+3)%4, i, (i+1)%4), (i+1)%4, (i+3)%4
			for _, k := range []int{i, n, p} {
				out[k] += a / 6
			}
		}
		return out
	case "Quadrilateral 8":
		size, parts = area(0, 1, 2)+area(0, 2, 3), []float64{1. / 36, 1. / 36, 1. / 36, 1. / 36, 2. / 9, 2. / 9, 2. / 9, 2. / 9}
	case "Quadrilateral 9":
		size, parts = area(0, 1, 2)+area(0, 2, 3), []float64{1. / 36, 1. / 36, 1. / 36, 1. / 36, 1. / 9, 1. / 9, 1. / 9, 1. / 9, 4. / 9}
	default:
		return nil
	}
	out := make([]float64, len(parts))
	for i, p := range parts {
		out[i] = p * size
	}
	return out
}
