package gidmodel

import (
	"slices"
	"strings"
)

// springs are the elastic constraints: on points, and along lines (per unit length) and over surfaces (per unit area: the
// modulus of the ground), which fem spreads ({"on": group}): along frames as a foundation, continuous, and to the nodes of
// the others by the share of each.
func (b *builder) springs() []any {
	var out []any
	for _, kind := range []string{"point", "line", "surface"} {
		prefix := map[string]string{"point": "k", "line": "line_k", "surface": "surface_k"}[kind]
		for _, g := range b.groupsOn("springs", kind) {
			k := map[string]any{}
			atNodes := false // some of it is not continuous along frames
			spring := map[string]any{"k": k}
			turned := b.axes(g, spring)
			pushes, way := b.pushes(g)
			for _, d := range b.dofsOf(dofs) {
				v := number(g, prefix+d, 0)
				if v < 0 {
					fail("the stiffness k %s of %s must not be negative", d, where(g))
				}
				if v != 0 {
					k[d] = v
					atNodes = atNodes || turned || b.large || d == pushes || strings.HasPrefix(d, "r")
				}
			}
			if len(k) == 0 {
				continue
			}
			if k[pushes] != nil {
				spring["unilateral"] = map[string]any{pushes: way}
			}
			if kind == "point" {
				spring["nodes"] = b.nodes(g)
				out = append(out, spring)
				continue
			}
			spring["on"], spring["per"] = b.spread(g, kind), map[string]string{"line": "length", "surface": "area"}[kind]
			frame := func(id int) bool { return strings.HasPrefix(b.elemType[id], "FRAME") }
			if kind == "line" && atNodes && slices.ContainsFunc(b.group(g).Elements, frame) {
				b.warn("the springs of %s are at the nodes of its bars (with geometry nonlinear, axes of their own, rotations or Only pushes they are not continuous): mesh its lines with several elements", where(g))
			}
			out = append(out, spring)
		}
	}
	return out
}

// pushes is the displacement against which an elastic constraint only pushes, and the way it does (+ or −); "" when it
// works both ways. It is in global axes, and the tree hides it with others.
func (b *builder) pushes(g *Node) (dof, way string) {
	v := g.value("pushes")
	if v == "" || v == "no" || b.axes(g, map[string]any{}) {
		return "", ""
	}
	if len(v) != 2 || !strings.Contains("+-", v[:1]) || !strings.Contains("XYZ", v[1:]) {
		fail("Only pushes of %s is %q, not no, +X, -X, +Y, -Y, +Z or -Z", where(g), v)
	}
	dof = "u" + strings.ToLower(v[1:])
	if !slices.Contains(b.dofsOf(dofs), dof) {
		fail("%s only pushes along %s, which a plane model has not", where(g), v[1:])
	}
	return dof, v[:1]
}
