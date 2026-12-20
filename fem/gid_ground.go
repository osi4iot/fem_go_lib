package fem

import (
	"bufio"
	"math"
	"slices"
	"strconv"
)

// The reactions of the elastic supports for GiD: the force of the ground on the structure, −k·u in the global axes. Those
// of the springs of nodes go with the reactions of the supports; those spread over a line or a surface, per unit length
// (Elastic_lines, Beams//Ground) or area (Elastic_surfaces), which do not depend on the mesh.

// springForce is the force of a spring of a node on it (a moment if it holds a rotation), in global axes, with the
// displacements of a step.
func (g *gidWriter) springForce(sp nodeSpring, nodes map[string][]float64) [3]float64 {
	base := 3 * (sp.dof / 3)
	u := func(c int) float64 {
		if v := nodes[dofNames[base+c]]; v != nil {
			return v[sp.node]
		}
		return 0
	}
	var out [3]float64
	if sp.axes == nil {
		f := -sp.k * u(sp.dof-base)
		if sp.sign != 0 && g.m.uni != nil { // one way: it does not pull
			// with geometry linear, each step of a path has been found with the springs that push at its end
			if path := len(g.r.LoadSteps) > 0 && !g.m.geo.on; path && sp.off || !path && f*sp.sign < 0 {
				f = 0
			}
		}
		out[sp.dof-base] = f
		return out
	}
	axis := sp.axes[sp.dof-base]
	along := axis[0]*u(0) + axis[1]*u(1) + axis[2]*u(2)
	for c := range 3 {
		out[c] = -sp.k * along * axis[c]
	}
	return out
}

// springs are all those of the nodes, the one-way ones that do not push too (the model solved is left without them).
func (g *gidWriter) springs() []nodeSpring {
	if g.m.uni != nil {
		return g.m.uni.springs
	}
	return g.m.springs
}

// pointSprings are the forces and the moments of the springs at points: by node, and which components they hold.
func (g *gidWriter) pointSprings(nodes map[string][]float64, moments bool) (at map[int][3]float64) {
	at = map[int][3]float64{}
	for _, sp := range g.springs() {
		if sp.area > 0 || sp.length > 0 || (sp.dof >= 3) != moments {
			continue
		}
		f, sum := g.springForce(sp, nodes), at[sp.node]
		for c := range 3 {
			sum[c] += f[c]
		}
		at[sp.node] = sum
	}
	return at
}

// groundAt is what the ground spread over lines or surfaces does at the nodes it holds, per unit length or area: the
// forces, or the moments; held tells which components have a stiffness.
func (g *gidWriter) groundAt(nodes map[string][]float64, surfaces, moments bool) (at map[int][3]float64, held [3]bool) {
	at = map[int][3]float64{}
	size := map[int]float64{} // the largest given at each node: each spring gives that of all the ground there
	add := func(node int, f [3]float64) {
		sum := at[node]
		for c := range 3 {
			sum[c] += f[c]
		}
		at[node] = sum
	}
	for _, sp := range g.springs() {
		share := sp.length
		if surfaces {
			share = sp.area
		}
		if share <= 0 || (sp.dof >= 3) != moments {
			continue
		}
		size[sp.node] = math.Max(size[sp.node], share)
		add(sp.node, g.springForce(sp, nodes))
		for c := range 3 {
			held[c] = held[c] || (sp.axes == nil && c == sp.dof%3) || (sp.axes != nil && math.Abs(sp.axes[sp.dof%3][c]) > 1e-12)
		}
	}
	if surfaces && !moments { // the foundations of shells, a third of the area to each corner
		shells := map[int]float64{}
		for k, f := range g.m.foundations {
			el := g.m.elems[k]
			if el.shell == nil {
				continue
			}
			w := el.shell.area / 3
			for _, node := range el.nodes {
				var q [3]float64
				for i := range 3 {
					for j := range 3 {
						held[i] = held[i] || f[i][j] != 0
						if v := nodes[dofNames[j]]; v != nil {
							q[i] -= w * f[i][j] * v[node]
						}
					}
				}
				shells[node] += w
				add(node, q)
			}
		}
		for node, a := range shells {
			size[node] += a
		}
	}
	for node, f := range at {
		for c := range 3 {
			f[c] /= size[node]
		}
		at[node] = f
	}
	return at, held
}

// ground writes the reactions of the elastic supports spread over surfaces and lines.
func (g *gidWriter) ground(w *bufio.Writer, s gidState, header gidHeader, end func()) {
	for _, set := range []struct {
		surfaces, moments bool
		names             [3]string
	}{{true, false, [3]string{"px", "py", "pz"}}, {true, true, [3]string{"mx", "my", "mz"}},
		{false, false, [3]string{"qx", "qy", "qz"}}, {false, true, [3]string{"mx", "my", "mz"}}} {
		at, held := g.groundAt(s.nodes, set.surfaces, set.moments)
		if len(at) == 0 {
			continue
		}
		clean(at)
		nodes := nodesIn(at)
		if set.surfaces { // contours, on the surface held alone: the other nodes have no value
			for c, name := range set.names {
				if !held[c] {
					continue
				}
				header("Elastic_surfaces//"+name, "Scalar", "OnNodes", name)
				for _, i := range nodes {
					w.WriteString(strconv.Itoa(g.node(i)) + " " + gidNumber(at[i][c]) + "\n")
				}
				end()
			}
			continue
		}
		all := "All"
		if set.moments {
			all = "All_moments"
		}
		g.arrows(w, header, end, "Elastic_lines//"+all, "", at, nodes, -1)
		for c, name := range set.names {
			if held[c] {
				g.arrows(w, header, end, "Elastic_lines//"+name, name, at, nodes, c)
			}
		}
	}
	g.groundAlong(w, s, header, end)
}

// arrows writes a vector of the nodes, or its component c alone as one along its axis (GiD draws as vectors only the
// whole of one).
func (g *gidWriter) arrows(w *bufio.Writer, header gidHeader, end func(), name, label string, at map[int][3]float64, nodes []int, c int) {
	if label == "" {
		label = "R"
	}
	header(name, "Vector", "OnNodes", "X-"+label, "Y-"+label, "Z-"+label)
	for _, i := range nodes {
		v := at[i]
		for d := range 3 {
			if c >= 0 && d != c {
				v[d] = 0
			}
		}
		w.WriteString(strconv.Itoa(g.node(i)) + " " + gidNumber(v[0]) + " " + gidNumber(v[1]) + " " + gidNumber(v[2]) + "\n")
	}
	end()
}

// groundAlong writes the force of the ground under the frames, per unit length, as diagrams along them.
func (g *gidWriter) groundAlong(w *bufio.Writer, s gidState, header gidHeader, end func()) {
	e := s.elements
	if e == nil || e.X == nil || e.Ux == nil || e.Uy == nil {
		return
	}
	at := func(list [][]float64, k, i int) float64 {
		if list == nil || len(list[k]) <= i {
			return 0
		}
		return list[k][i]
	}
	var ks []int
	for k := range g.m.foundations {
		if el := g.m.elems[k]; el.bar != nil && !el.hidden() && len(e.X[k]) > 0 {
			ks = append(ks, k)
		}
	}
	slices.Sort(ks)
	forces := map[int][]vec3{}
	var held [3]bool
	most := 0.0
	for _, k := range ks {
		f, axes := g.m.foundations[k], g.m.elems[k].bar.axes
		for i := range e.X[k] {
			u := vec3{at(e.Ux, k, i), at(e.Uy, k, i), at(e.Uz, k, i)}
			var q vec3 // the displacements and f are in the local axes
			for a := range 3 {
				for b := range 3 {
					q = q.add(axes[a].scale(-f[a][b] * u[b]))
				}
			}
			forces[k] = append(forces[k], q)
		}
		for c := range 3 { // the stiffness along the global axis c
			sum := 0.0
			for a := range 3 {
				sum += math.Abs(f[a][a] * axes[a][c])
			}
			held[c] = held[c] || sum > 1e-12*(f[0][0]+f[1][1]+f[2][2])
		}
		for _, q := range forces[k] {
			most = math.Max(most, q.norm())
		}
	}
	for c, name := range [3]string{"qx", "qy", "qz"} {
		if !held[c] {
			continue
		}
		values := map[int][]float64{}
		for _, k := range ks {
			v := make([]float64, len(forces[k]))
			for i, q := range forces[k] {
				if math.Abs(q[c]) > 1e-8*most {
					v[i] = q[c]
				}
			}
			values[k] = gidResample(e.X[k], v, g.stations)
		}
		header("Beams//Ground_"+name, "Scalar", `OnGaussPoints "Bars"`, name)
		for _, k := range ks {
			for i, v := range values[k] {
				if i == 0 {
					w.WriteString(strconv.Itoa(g.element(k)))
				}
				w.WriteString(" " + gidNumber(v) + "\n")
			}
		}
		end()
		// the diagram goes the way of the force, or across the bar where that is along it
		header(gidDiagrams+"Ground_"+name, "Vector", `OnGaussPoints "Bars"`, "x", "y", "z", name)
		for _, k := range ks {
			axes := g.m.elems[k].bar.axes
			var side vec3
			if side[c] = 1; math.Abs(axes[0][c]) > 0.9 {
				side = axes[1]
			}
			for i, v := range values[k] {
				if i == 0 {
					w.WriteString(strconv.Itoa(g.element(k)))
				}
				w.WriteString(" " + gidNumber(side[0]*v) + " " + gidNumber(side[1]*v) + " " + gidNumber(side[2]*v) + " " + gidNumber(v) + "\n")
			}
		}
		end()
	}
}

// clean takes as 0 what is only the rounding of the solution, beside the largest of the components.
func clean(at map[int][3]float64) {
	most := 0.0
	for _, v := range at {
		for c := range 3 {
			if !math.IsNaN(v[c]) && !math.IsInf(v[c], 0) {
				most = math.Max(most, math.Abs(v[c]))
			}
		}
	}
	for i, v := range at {
		for c := range 3 {
			if math.Abs(v[c]) < 1e-8*most {
				v[c] = 0
			}
		}
		at[i] = v
	}
}

func nodesIn(at map[int][3]float64) []int {
	nodes := make([]int, 0, len(at))
	for i := range at {
		nodes = append(nodes, i)
	}
	slices.Sort(nodes)
	return nodes
}
