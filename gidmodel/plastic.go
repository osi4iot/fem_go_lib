package gidmodel

import "strings"

// plasticHinges gives a property of frames its plastic hinges: Plasticity is of the static structural analysis, the only
// one that follows them.
func (b *builder) plasticHinges(g *Node, elemType string, p map[string]any) {
	if b.problem != "structural" || b.kind != "static" {
		return
	}
	if !strings.HasPrefix(elemType, "FRAME") || !flag(g, "plasticHinges") {
		if b.plasticMaterial(g.value("material")) != nil {
			b.warn("the bars of %s stay elastic, though their material has Plasticity: that of the frames is Plastic hinges, in Bars", where(g))
		}
		return
	}
	hinges, mp := map[string]any{}, map[string]any{}
	for _, d := range []string{"z", "y"} {
		if d == "y" && b.dim == 2 {
			break
		}
		if v := number(g, "Mp"+d, 0); v < 0 {
			fail("Mp %s of %s must be greater than 0", d, where(g))
		} else if v > 0 {
			mp[d] = v
		}
	}
	if len(mp) > 0 {
		hinges["Mp"] = mp
	}
	for from, to := range map[string]string{"hinge_hardening": "hardening", "capacity": "capacity"} {
		if v := number(g, from, 0); v != 0 {
			hinges[to] = v
		}
	}
	p["plasticHinges"] = hinges
	b.plastic = true
}

// plasticity gives a property of shells or of the continuum that of its material: in the static analysis, the
// thermomechanical one and the transient one by the explicit method, which follow it.
func (b *builder) plasticity(material string, p map[string]any) {
	if b.problem == "thermal" {
		return
	}
	m := b.plasticMaterial(material)
	if m == nil {
		return
	}
	if b.kind != "static" && b.kind != "thermomechanical" && !b.explicit {
		b.warn("the Plasticity of the material %q is of the static analysis and of the explicit method: this one takes it elastic", material)
		return
	}
	law := map[string]any{}
	for _, k := range []string{"fy", "hardening", "kinematic"} {
		if v := number(m, k, 0); v != 0 {
			law[k] = v
		}
	}
	p["plasticity"] = law
	b.plastic = true
}

// plasticMaterial is the material of that name if it has Plasticity.
func (b *builder) plasticMaterial(name string) *Node {
	for _, m := range b.blocks("material") {
		if m.Attrs["name"] == name && flag(m, "plasticity") && (b.dim != 3 || m.value("kind") != "fabric" || usualName(m.value("usual")) != "") {
			return m
		}
	}
	return nil
}

// hydrostatic is the pressure of a liquid: its level, its weight (with the gravity of Problem) and a point in it, which the
// shells need (the side they have it on).
func (b *builder) hydrostatic(g *Node, needsPoint bool) map[string]any {
	if g.value("level") == "" {
		fail("the hydrostatic pressure of %s needs the level of the surface of the liquid", where(g))
	}
	gamma := positive(g, "rho") * number(b.tree.find("container", "general"), "gravity", 9.81)
	if gamma <= 0 {
		fail("the hydrostatic pressure of %s needs the gravity g of Problem, which is 0", where(g))
	}
	out := map[string]any{"level": number(g, "level", 0), "gamma": gamma}
	var point []float64
	given := 0
	for _, k := range []string{"fluid_x", "fluid_y", "fluid_z"}[:b.dim] {
		if g.value(k) != "" {
			given++
		}
		point = append(point, number(g, k, 0))
	}
	switch {
	case given == b.dim:
		out["fluid"] = point
	case given > 0 || needsPoint:
		fail("the hydrostatic pressure of %s needs the coordinates of a point in the liquid: it tells on which side it is", where(g))
	}
	return out
}
