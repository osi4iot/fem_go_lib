package gidmodel

import (
	"slices"
	"sort"
)

// The groups of GiD are those of the model (fem/FORMAT.md §3.1), with their names: each datum of the tree names its
// group, so that it is found and changed by it, as in GiD.

// modelGroup is a group in the numbers of the model.
type modelGroup struct {
	nodes, elements []int
	lines, faces    [][]int
}

// allGroups takes the groups of the mesh into the model, once its nodes and elements are numbered: also those without data.
func (b *builder) allGroups() {
	b.inModel = map[string]*modelGroup{}
	for name, g := range b.mesh.Groups {
		m := &modelGroup{}
		for _, id := range g.Nodes {
			if i, ok := b.nodeIndex[id]; ok {
				m.nodes = append(m.nodes, i)
			}
		}
		for _, id := range g.Elements {
			if i, ok := b.elemIndex[id]; ok {
				m.elements = append(m.elements, i)
			}
		}
		m.nodes, m.elements = sorted(m.nodes), sorted(m.elements)
		b.inModel[name] = m
	}
}

func sorted(list []int) []int {
	sort.Ints(list)
	return slices.Compact(list)
}

// nameOf is the name of a group in the model: that of GiD, but for one that fem has for everything.
func nameOf(group string) string {
	if group == "all" {
		return "all (group)"
	}
	return group
}

// writeGroups gives the model its groups. The nodes are left out where they are those of the rest of the group.
func (b *builder) writeGroups() {
	out := map[string]any{}
	for name, g := range b.inModel {
		m := map[string]any{}
		if len(g.elements) > 0 {
			m["elements"] = g.elements
		}
		if len(g.lines) > 0 {
			m["lines"] = g.lines
		}
		if len(g.faces) > 0 {
			m["faces"] = g.faces
		}
		of := []int{}
		elements := b.model["elements"].([][]int)
		for _, k := range g.elements {
			of = append(of, elements[k]...)
		}
		for _, list := range [][][]int{g.lines, g.faces} {
			for _, nodes := range list {
				of = append(of, nodes...)
			}
		}
		if len(g.nodes) > 0 && !slices.Equal(g.nodes, sorted(of)) {
			m["nodes"] = g.nodes
		}
		if len(m) > 0 {
			out[nameOf(name)] = m
		}
	}
	if len(out) > 0 {
		b.model["groups"] = out
	}
}

// nodes checks that a group has nodes in the model, and gives its name there; those that are in no element are left out,
// with a warning.
func (b *builder) nodes(g *Node) string {
	name := g.Attrs["n"]
	in := b.inModel[name]
	if in == nil {
		b.group(g) // (it says that it is not in the mesh)
	}
	if len(in.nodes) == 0 {
		fail("the group %q has no nodes of the elements of the model (mesh it, or assign its condition to entities that are meshed)", name)
	}
	given := slices.Clone(b.group(g).Nodes)
	if left := len(sorted(given)) - len(in.nodes); left > 0 && !b.told[name] {
		b.told[name] = true
		b.warn("%d nodes of the group %q are in no element with properties: left out", left, name)
	}
	return nameOf(name)
}

// elems checks that a group has elements in the model, and gives its name there.
func (b *builder) elems(g *Node) string {
	name := g.Attrs["n"]
	b.group(g)
	if len(b.inModel[name].elements) == 0 {
		fail("the group %q has no elements of the model (mesh it, and give it properties)", name)
	}
	return nameOf(name)
}

// surfaceOrLine tells what an element of GiD is.
func surfaceOrLine(e Element) string {
	switch e.Type {
	case "Linear":
		return "line"
	case "Triangle", "Quadrilateral":
		return "surface"
	}
	return ""
}

// spread gives the group its lines or its surfaces that are not elements of the model, for what it has per unit length or
// area, and gives its name.
func (b *builder) spread(g *Node, kind string) string {
	if b.revolution {
		fail("%s is per unit length or area, which a body of revolution does not take: give it On points, for the whole turn", where(g))
	}
	name := g.Attrs["n"]
	var list [][]int
	found, left := false, false
	for _, id := range b.group(g).Elements {
		e := b.mesh.Elements[id]
		if surfaceOrLine(e) != kind {
			continue
		}
		if _, ok := b.elemIndex[id]; ok {
			found = true
			continue
		}
		found = true
		nodes := make([]int, 0, len(e.Nodes))
		for _, n := range e.Nodes {
			if k, ok := b.nodeIndex[n]; ok {
				nodes = append(nodes, k)
			}
		}
		if len(nodes) < len(e.Nodes) {
			left = true
			continue
		}
		list = append(list, nodes)
	}
	if !found {
		fail("the lines or surfaces of %s are not meshed: generate the mesh again", where(g))
	}
	if left {
		b.warn("part of %s is on nodes that are in no element with properties: left out", where(g))
	}
	if kind == "line" {
		b.inModel[name].lines = list
	} else {
		b.inModel[name].faces = list
	}
	return nameOf(name)
}

// one gives a list of names as fem takes it: a name when it is one.
func one(names []string) any {
	if len(names) == 1 {
		return names[0]
	}
	return names
}
