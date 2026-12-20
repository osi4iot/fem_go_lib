package fem

import (
	"io"
	"slices"
	"strings"
)

// GiDOptions are what WriteGiDWith writes and with which numbers.
type GiDOptions struct {
	// Nodes and Elements are the numbers of the nodes and the elements, as in WriteGiDNumbered.
	Nodes, Elements []int
	// Every writes one of every so many load steps of a nonlinear static analysis, and the last one always; 0 or 1: all.
	Every int
	// Without leaves out results, by the names of GiDResults. The displacements, the temperatures and the shapes of the
	// modes are always written.
	Without []string
}

// GiDResults are the kinds of results that GiDOptions.Without may leave out.
var GiDResults = []string{"rotations", "reactions", "velocities", "barForces", "shellForces", "shellMoments", "shellShear",
	"shellStresses", "shellVonMises", "membranes", "stresses", "vonMises", "strains", "contact", "plasticStrain", "localAxes"}

// WriteGiDWith is WriteGiD with options.
func WriteGiDWith(m *Model, r *Result, msh, res io.Writer, o GiDOptions) error {
	return writeGiD(m, r, msh, res, o)
}

// gidKind is the kind (GiDResults) of a result by its name; "" for those that are always written.
func gidKind(name string) string {
	kind, rest, _ := strings.Cut(name, "//")
	switch kind {
	case "Rotations":
		return "rotations"
	case "Reactions", "Reactions_by_axis", "M_Reactions", "M_Reactions_by_axis", "Elastic_surfaces", "Elastic_lines":
		return "reactions"
	case "Vx", "Vy", "Vz", "Ax", "Ay", "Az":
		return "velocities"
	case "Contact_Pressure", "Wear":
		return "contact"
	case "Plastic_Strain":
		return "plasticStrain"
	case "Stresses", "Stress_1", "Stress_2":
		return "stresses"
	case "Von_Mises":
		return "vonMises"
	case "Strains", "Eps_1", "Eps_2", "Gamma_xy":
		return "strains"
	case "Solids":
		switch rest {
		case "Stresses":
			return "stresses"
		case "Von_Mises":
			return "vonMises"
		}
		return "strains" // Strains, Gamma_xy…
	case "Beams", "Diagrams":
		if strings.HasPrefix(rest, "Ground_") {
			return "reactions"
		}
		return "barForces"
	case "Membranes":
		return "membranes"
	case "Shells":
		switch rest {
		case "Axial_Force", "N1", "N2":
			return "shellForces"
		case "Moments", "M1", "M2":
			return "shellMoments"
		case "Shear":
			return "shellShear"
		case "Von_Mises_Top", "Von_Mises_Bottom":
			return "shellVonMises"
		}
		return "shellStresses"
	}
	return ""
}

// wants tells whether a result is written.
func (g *gidWriter) wants(name string) bool {
	return len(g.without) == 0 || !slices.Contains(g.without, gidKind(name))
}

// everyOf are one of every so many steps, and the last.
func everyOf[T any](steps []T, every int) []T {
	if every <= 1 {
		return steps
	}
	var out []T
	for i, s := range steps {
		if (i+1)%every == 0 || i == len(steps)-1 {
			out = append(out, s)
		}
	}
	return out
}

// gidGate lets through what is written but for the results left out.
type gidGate struct {
	w    io.Writer
	shut bool
}

func (g *gidGate) Write(p []byte) (int, error) {
	if g.shut {
		return len(p), nil
	}
	return g.w.Write(p)
}
