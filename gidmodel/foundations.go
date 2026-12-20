package gidmodel

import "strings"

// foundations are the elastic constraints along lines (per unit length) and over surfaces (per unit area: the modulus of
// the ground). Along frames they are a foundation of fem, continuous; the others are springs at the nodes, each with the
// stiffness of its share of the length or the area.
func (b *builder) foundations() []any {
	var out []any
	for _, kind := range []string{"line", "surface"} {
		for _, g := range b.groupsOn("springs", kind) {
			along, atNodes := map[string]any{}, map[string]float64{}
			turned := b.axes(g, map[string]any{})
			for _, d := range b.dofsOf(dofs) {
				v := number(g, kind+"_k"+d, 0)
				switch {
				case v < 0:
					fail("the stiffness k %s of %s must not be negative", d, where(g))
				case v == 0:
				case turned || b.large || strings.HasPrefix(d, "r"):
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
				for _, same := range sameValue(at) {
					k := map[string]any{}
					for _, values := range dofs {
						for d, v := range values {
							k[d] = v * same.v
						}
					}
					if len(k) > 0 {
						s := map[string]any{"nodes": same.nodes, "k": k}
						b.axes(g, s)
						out = append(out, s)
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
				b.warn("the springs of %s are at the nodes of its bars (with geometry nonlinear, axes of their own or rotations they are not continuous): mesh its lines with several elements", where(g))
			}
		}
	}
	return out
}
