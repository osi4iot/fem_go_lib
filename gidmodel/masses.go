package gidmodel

// masses are those added to the materials': on points, along lines and over surfaces. It tells whether some are on nodes
// (whose weight fem takes only in the gravity of all the elements): those along bars are of the bars, and fem gives the
// others to the nodes of their elements, by the share of each.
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
			key := map[string]string{"line": "mPerLength", "surface": "mPerArea"}[kind]
			out = append(out, map[string]any{"on": b.spread(g, kind), key: m})
			for _, id := range b.group(g).Elements {
				_, inModel := b.elemIndex[id]
				if e := b.mesh.Elements[id]; surfaceOrLine(e) == kind && !(kind == "line" && inModel) {
					nodal = true
				}
			}
		}
	}
	if out != nil {
		b.model["masses"] = out
	}
	return nodal
}

func massOf(g *Node, name string) float64 {
	m := number(g, name, 0)
	if m < 0 {
		fail("the mass of %s must not be negative", where(g))
	}
	return m
}
