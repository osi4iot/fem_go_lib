package gidmodel

import (
	"maps"
	"slices"
	"strings"
)

// foundations are the elastic constraints along lines (per unit length) and over surfaces (per unit area: the modulus of
// the ground). Along frames they are a foundation of fem, continuous; the others are springs at the nodes, each with the
// stiffness of its share of the length or the area.
func (b *builder) foundations() []any {
	var out []any
	for _, kind := range []string{"line", "surface"} {
		size := map[string]string{"line": "length", "surface": "area"}[kind]
		whole := b.held(kind)
		for _, g := range b.groupsOn("springs", kind) {
			along, atNodes := map[string]any{}, map[string]float64{}
			turned := b.axes(g, map[string]any{})
			pushes, _ := b.pushes(g)
			for _, d := range b.dofsOf(dofs) {
				v := number(g, kind+"_k"+d, 0)
				switch {
				case v < 0:
					fail("the stiffness k %s of %s must not be negative", d, where(g))
				case v == 0:
				case turned || b.large || d == pushes || strings.HasPrefix(d, "r"):
					atNodes[d] = v
				default:
					along[d] = v
				}
			}
			if len(along)+len(atNodes) == 0 {
				continue
			}
			frame := func(t string) bool { return strings.HasPrefix(t, "FRAME") }
			bars, at := b.spread(g, kind, 1, frame)
			if len(bars) > 0 && len(along) > 0 {
				name := "bars on " + g.Attrs["n"]
				b.elemSets[name] = bars
				out = append(out, map[string]any{"elements": name, "k": along})
			}
			add := func(at map[int]float64, dofs ...map[string]float64) {
				for _, same := range sameShare(at, whole) {
					k := map[string]any{}
					for _, values := range dofs {
						for d, v := range values {
							k[d] = v * same.v
						}
					}
					if len(k) > 0 {
						s := map[string]any{"nodes": same.nodes, "k": k, size: same.whole}
						b.axes(g, s)
						out = append(out, b.oneWay(g, s)...)
					}
				}
			}
			continuous := map[string]float64{}
			for d, v := range along {
				continuous[d] = v.(float64)
			}
			add(at, continuous, atNodes)
			if len(bars) > 0 && len(atNodes) > 0 {
				_, all := b.spread(g, kind, 1, func(string) bool { return false })
				for k, v := range at {
					if all[k] -= v; all[k] < 1e-9*v {
						delete(all, k) // of the other lines
					}
				}
				add(all, atNodes)
				b.warn("the springs of %s are at the nodes of its bars (with geometry nonlinear, axes of their own, rotations or Only pushes they are not continuous): mesh its lines with several elements", where(g))
			}
		}
	}
	return out
}

// held is the length or the area of the elastic constraints of a kind at each node, those of all the groups (each element
// once), which their reactions are given per.
func (b *builder) held(kind string) map[int]float64 {
	out, seen := map[int]float64{}, map[int]bool{}
	for _, g := range b.groupsOn("springs", kind) {
		for _, id := range b.group(g).Elements {
			e := b.mesh.Elements[id]
			shares := b.shares(e)
			if seen[id] || shares == nil || (e.Type == "Linear") != (kind == "line") {
				continue
			}
			seen[id] = true
			for i, n := range e.Nodes {
				if k, ok := b.nodeIndex[n]; ok {
					out[k] += shares[i]
				}
			}
		}
	}
	return out
}

// shareOf are nodes with the same share of a group, and of all the ground of its kind.
type shareOf struct {
	nodesOf
	whole float64
}

// sameShare groups the nodes by their value and their whole.
func sameShare(at, whole map[int]float64) []shareOf {
	var out []shareOf
	for _, same := range sameValue(at) {
		of := map[int]float64{}
		for _, n := range same.nodes {
			of[n] = whole[n]
		}
		for _, group := range sameValue(of) {
			out = append(out, shareOf{nodesOf{same.v, group.nodes}, group.v})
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

// oneWay sets apart of a spring the stiffness that only pushes.
func (b *builder) oneWay(g *Node, spring map[string]any) []any {
	dof, way := b.pushes(g)
	k := spring["k"].(map[string]any)
	v, ok := k[dof]
	if dof == "" || !ok {
		return []any{spring}
	}
	one, rest := maps.Clone(spring), map[string]any{}
	one["k"], one["unilateral"] = map[string]any{dof: v}, way
	for d, v := range k {
		if d != dof {
			rest[d] = v
		}
	}
	if len(rest) == 0 {
		return []any{one}
	}
	spring["k"] = rest
	return []any{spring, one}
}
