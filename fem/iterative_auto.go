package fem

import (
	"fmt"
	"math"

	"github.com/osi4iot/fem_go_lib/fem/amg"
)

// What analysis.solver "auto" gives to the iterative solver: the large static analyses of compact solids, where it was
// ahead of MUMPS in every model measured (README). In a thin or slender piece, with elements much stretched, a material
// nearly incompressible or stiffnesses far apart it takes too many iterations, or does not converge.
const (
	autoThickness = 0.045 // the mean thickness, 2·V/S, relative to the length of the piece: 0.33 in a cube, 0.11 in a column of 1×1×4, 0.045 in a plate of 1/20
	// length to thickness of an element, by the spread of its corners: those of a cell of 1:3 (a tetrahedron of a cube has 2.4)
	autoAspectHexa  = 3.1
	autoAspectTetra = 5.2
	autoStretched   = 0.05 // the share of elements that may go beyond it
	autoPoisson     = 0.45
	autoContrast    = 10 // the largest modulus over the smallest
	autoLoads       = 4  // combinations of loads: each one iterates again, and only a solution with the factors
)

var ( // which the tests change
	autoEquations = 20000 // from these equations
	// autoIterations: not converged then, a direct solver goes on (iterativeMax when the model asks for the iterative one)
	autoIterations = 200
)

// autoIterative tells whether "auto" gives the model to the iterative solver, if it has autoEquations, and why not ("":
// nothing to tell, the model is not one of 3D solids or this build has not that solver).
func (m *Model) autoIterative() (yes bool, why string) {
	if !amg.Linked || m.mem != nil || m.Problem != "structural" || m.Analysis != "static" || len(m.elems) == 0 {
		return false, ""
	}
	for _, el := range m.elems {
		if el.typ.kind != kindSolid || el.typ.dim != 3 {
			return false, ""
		}
	}
	if no := m.iterativeFor(); no != "" {
		return false, "it " + no
	}
	switch {
	case m.geo.on:
		return false, "it does not follow the stability of large displacements"
	case m.superposed || len(m.combos) > autoLoads:
		return false, "many load cases, which the factors of a direct solver solve at once"
	}
	low, high := math.Inf(1), 0.0
	for _, el := range m.elems {
		switch el.typ.name {
		case "TETRA4", "TETRA10", "HEXA8":
		default:
			return false, "it was not measured with " + el.typ.name
		}
		if el.mat.Nu > autoPoisson {
			return false, fmt.Sprintf("a material nearly incompressible, ν = %g", el.mat.Nu)
		}
		low, high = math.Min(low, el.mat.E), math.Max(high, el.mat.E)
	}
	if high > autoContrast*low {
		return false, fmt.Sprintf("materials of very different stiffness, %.3g to 1", high/low)
	}
	thickness, stretched := m.compactness()
	switch {
	case !(thickness >= autoThickness):
		return false, fmt.Sprintf("a thin or slender piece, its mean thickness %.2g of its length", thickness)
	case stretched > autoStretched:
		return false, fmt.Sprintf("%.0f %% of the elements are much stretched", 100*stretched)
	}
	return true, ""
}

// compactness measures a model of 3D solids, however it is turned: its mean thickness 2·V/S (that of a plate; half the
// side of a long bar) relative to its length, and the share of its elements stretched beyond autoAspectHexa or autoAspectTetra.
func (m *Model) compactness() (thickness, stretched float64) {
	var volume, surface, moved float64
	var first vec3
	var second [6]float64 // xx, yy, zz, xy, yz, zx
	faces := make(map[[3]int32]struct{}, len(m.elems))
	for _, el := range m.elems {
		t := solid3Types[el.typ.name]
		corners, aspect := 4, autoAspectTetra
		if el.typ.name == "HEXA8" {
			corners, aspect = 8, autoAspectHexa
		}
		var c vec3
		for _, n := range el.nodes[:corners] {
			c = c.add(vec3(m.Nodes[n]))
		}
		c = c.scale(1 / float64(corners))
		var own [6]float64
		for _, n := range el.nodes[:corners] {
			addSquares(&own, vec3(m.Nodes[n]).sub(c), 1)
		}
		if small, large := extremes(own); !(large <= aspect*aspect*small) {
			moved++
		}
		v := 0.0
		for _, f := range t.faces {
			k := 3
			if corners == 8 {
				k = 4
			}
			a := vec3(m.Nodes[el.nodes[f[0]]]).sub(c)
			var area vec3
			for i := 1; i+1 < k; i++ {
				area = area.add(a.sub(vec3(m.Nodes[el.nodes[f[i]]]).sub(c)).cross(a.sub(vec3(m.Nodes[el.nodes[f[i+1]]]).sub(c))).scale(0.5))
			}
			v += math.Abs(area.dot(a)) / 3
			// two elements have a face between them: it goes at the second
			key := faceKey(el.nodes, f[:k])
			if _, twice := faces[key]; twice {
				delete(faces, key)
				surface -= area.norm()
			} else {
				faces[key] = struct{}{}
				surface += area.norm()
			}
		}
		volume += v
		first = first.add(c.scale(v))
		addSquares(&second, c, v)
	}
	c := first.scale(1 / volume)
	addSquares(&second, c, -volume)
	_, large := extremes(second)
	length := math.Sqrt(12 * large / volume) // that of a bar with the same spread
	return 2 * volume / surface / length, moved / float64(len(m.elems))
}

// faceKey names a face by its three lowest corners.
func faceKey(nodes, face []int) [3]int32 {
	k := [3]int32{math.MaxInt32, math.MaxInt32, math.MaxInt32}
	for _, i := range face {
		n := int32(nodes[i])
		switch {
		case n < k[0]:
			k = [3]int32{n, k[0], k[1]}
		case n < k[1]:
			k = [3]int32{k[0], n, k[1]}
		case n < k[2]:
			k[2] = n
		}
	}
	return k
}

func addSquares(s *[6]float64, x vec3, w float64) {
	s[0] += w * x[0] * x[0]
	s[1] += w * x[1] * x[1]
	s[2] += w * x[2] * x[2]
	s[3] += w * x[0] * x[1]
	s[4] += w * x[1] * x[2]
	s[5] += w * x[2] * x[0]
}

// extremes are the least and the largest eigenvalues of a symmetric matrix: xx, yy, zz, xy, yz, zx.
func extremes(s [6]float64) (least, largest float64) {
	q := (s[0] + s[1] + s[2]) / 3
	a, b, c := s[0]-q, s[1]-q, s[2]-q
	p := math.Sqrt((a*a + b*b + c*c + 2*(s[3]*s[3]+s[4]*s[4]+s[5]*s[5])) / 6)
	if p == 0 {
		return q, q
	}
	det := a*(b*c-s[4]*s[4]) - s[3]*(s[3]*c-s[4]*s[5]) + s[5]*(s[3]*s[4]-b*s[5])
	phi := math.Acos(math.Max(-1, math.Min(1, det/(2*p*p*p)))) / 3
	return q + 2*p*math.Cos(phi+2*math.Pi/3), q + 2*p*math.Cos(phi)
}
