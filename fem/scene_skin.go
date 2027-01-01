package fem

import (
	"math"
	"slices"
)

// SkinFace is a triangle of the outside of a solid of a scene: its nodes, counter-clockwise seen from outside, and the
// surface of the object as it was drawn on which it is, from 0.
type SkinFace struct {
	Nodes   [3]int
	Surface int
}

// SharpAngle is from how many degrees two triangles side by side are of two surfaces.
const SharpAngle = 40.0

// SmoothSurfaces tells on which surface each triangle of a mesh is, from 0: a surface goes on over the sides of two
// triangles that do not turn sharply there.
func SmoothSurfaces(points [][3]float64, triangles [][3]int) []int {
	normal := make([]vec3, len(triangles))
	sides := map[[2]int][]int{}
	for i, t := range triangles {
		a, b, c := vec3(points[t[0]]), vec3(points[t[1]]), vec3(points[t[2]])
		if normal[i] = b.sub(a).cross(c.sub(a)); normal[i].norm() > 0 {
			normal[i] = normal[i].scale(1 / normal[i].norm())
		}
		for k := range 3 {
			p, q := t[k], t[(k+1)%3]
			key := [2]int{min(p, q), max(p, q)}
			sides[key] = append(sides[key], i)
		}
	}
	// (two triangles turned alike go along their common side in opposite ways)
	along := func(t [3]int, p, q int) bool {
		return t[0] == p && t[1] == q || t[1] == p && t[2] == q || t[2] == p && t[0] == q
	}
	least := math.Cos(SharpAngle * math.Pi / 180)
	out := make([]int, len(triangles))
	for i := range out {
		out[i] = -1
	}
	n := 0
	for first := range triangles {
		if out[first] >= 0 {
			continue
		}
		out[first] = n
		for list := []int{first}; len(list) > 0; {
			i := list[len(list)-1]
			list = list[:len(list)-1]
			t := triangles[i]
			for k := range 3 {
				p, q := t[k], t[(k+1)%3]
				beside := sides[[2]int{min(p, q), max(p, q)}]
				if len(beside) != 2 {
					continue
				}
				j := beside[0] + beside[1] - i
				if out[j] >= 0 {
					continue
				}
				turn := normal[i].dot(normal[j])
				if along(triangles[j], p, q) {
					turn = -turn
				}
				// (one without area goes with any)
				if turn >= least || normal[i].norm() == 0 || normal[j].norm() == 0 {
					out[j] = n
					list = append(list, j)
				}
			}
		}
		n++
	}
	return out
}

// skin gives the outside of a solid, each triangle on the surface of the object that is nearest and looks to its side.
func (b *sceneBuilder) skin(o *sobj) []SkinFace {
	sm := o.solidMesh
	if len(o.elems) != len(sm.tets) {
		return nil
	}
	points := make([][3]float64, len(sm.sPts))
	for i, p := range sm.sPts {
		points[i] = p
	}
	drawn := SmoothSurfaces(points, sm.sTris)
	times := map[[3]int]int{}
	for _, t := range sm.tets {
		for _, f := range tetFaces {
			times[sortedFace(t[f[0]], t[f[1]], t[f[2]])]++
		}
	}
	var out []SkinFace
	var local [][3]int
	for e, t := range sm.tets {
		nodes := b.elems[o.elems[e]]
		for _, f := range tetFaces {
			if times[sortedFace(t[f[0]], t[f[1]], t[f[2]])] != 1 {
				continue
			}
			f := f
			p, q, r, top := sm.points[t[f[0]]], sm.points[t[f[1]]], sm.points[t[f[2]]], sm.points[t[6-f[0]-f[1]-f[2]]]
			n := q.sub(p).cross(r.sub(p))
			if n.dot(top.sub(p)) > 0 {
				f[1], f[2] = f[2], f[1]
				n = n.scale(-1)
			}
			if n.norm() > 0 {
				n = n.scale(1 / n.norm())
			}
			c := p.add(q).add(r).scale(1.0 / 3)
			best, surface := math.Inf(1), 0
			for reach := sm.h; math.IsInf(best, 1) && reach <= 8*sm.h; reach *= 2 {
				arm := vec3{reach, reach, reach}
				for _, k := range sm.grid.near(c.sub(arm), c.add(arm), map[int]int{}, 1) {
					tr := sm.sTris[k]
					u, v, w := sm.sPts[tr[0]], sm.sPts[tr[1]], sm.sPts[tr[2]]
					m := v.sub(u).cross(w.sub(u))
					if m.norm() == 0 {
						continue
					}
					away := closestOnTriangle(c, u, v, w).sub(c).norm() + 0.5*sm.h*(1-n.dot(m.scale(1/m.norm())))
					if away < best {
						best, surface = away, drawn[k]
					}
				}
			}
			out = append(out, SkinFace{[3]int{nodes[f[0]], nodes[f[1]], nodes[f[2]]}, surface})
			local = append(local, [3]int{nodes[f[0]], nodes[f[1]], nodes[f[2]]})
		}
	}
	// one triangle alone among those of another surface is of that one
	sides := map[[2]int][]int{}
	for i, t := range local {
		for k := range 3 {
			p, q := t[k], t[(k+1)%3]
			key := [2]int{min(p, q), max(p, q)}
			sides[key] = append(sides[key], i)
		}
	}
	for range 3 {
		now := slices.Clone(out)
		changed := false
		for i, t := range local {
			count := map[int]int{}
			for k := range 3 {
				p, q := t[k], t[(k+1)%3]
				for _, j := range sides[[2]int{min(p, q), max(p, q)}] {
					if j != i {
						count[out[j].Surface]++
					}
				}
			}
			for surface, n := range count {
				if n >= 2 && surface != out[i].Surface {
					now[i].Surface, changed = surface, true
				}
			}
		}
		if out = now; !changed {
			break
		}
	}
	return out
}
