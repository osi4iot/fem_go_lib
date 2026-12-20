package fem

import (
	"bytes"
	"fmt"
	"math"
	"strings"
	"testing"
)

// The Euler angles give back the axes, with the formula of GiD, also where the z is that of the model or its opposite.
func TestGiDEuler(t *testing.T) {
	back := func(a, b, c float64) [3]vec3 {
		sa, ca := math.Sincos(a)
		sb, cb := math.Sincos(b)
		sc, cc := math.Sincos(c)
		return [3]vec3{{cc*ca - sc*cb*sa, -sc*ca - cc*cb*sa, sb * sa}, {cc*sa + sc*cb*ca, -sc*sa + cc*cb*ca, -sb * ca}, {sc * sb, cc * sb, cb}}
	}
	for _, x := range []vec3{{1, 0, 0}, {-1, 0, 0}, {0, 1, 0}, {0, 0, 1}, {0, 0, -1}, {1, 2, 3}, {-3, 1, -2}, {1, -1, 1e-12}} {
		for _, side := range []vec3{{0, 0, 1}, {0, 0, -1}, {0, 1, 0}, {0, -1, 0}, {1, 0, 0}, {2, -1, 0.3}} {
			z := x.cross(side)
			if z.norm() < 1e-9 {
				continue
			}
			x1, z1 := x.scale(1/x.norm()), z.scale(1/z.norm())
			axes := [3]vec3{x1, z1.cross(x1), z1}
			got := back(gidEuler(axes))
			for i := range 3 {
				if got[i].sub(axes[i]).norm() > 1e-9 {
					t.Errorf("axes %v: back %v", axes, got)
					break
				}
			}
		}
	}
}

// The local axes are written once, for the frames and the shells, whatever the analysis.
func TestGiDLocalAxes(t *testing.T) {
	for _, analysis := range []map[string]any{{"type": "static"}, {"type": "modal", "modes": 2}} {
		data := map[string]any{"problem": "structural", "nodes": [][]float64{{0, 0, 0}, {2, 0, 0}, {2, 1, 0}, {4, 0, 0}},
			"elemType":  "SHELL3D",
			"elements":  [][]int{{0, 1, 2}, {1, 3}},
			"materials": map[string]any{"m": "S275"}, "sections": map[string]any{"b": map[string]any{"shape": map[string]any{"rect": []float64{0.1, 0.2}}}, "p": map[string]any{"t": 0.02}},
			"properties": []any{map[string]any{"elements": 0, "material": "m", "section": "p"}, map[string]any{"elements": 1, "elemType": "FRAME3D", "material": "m", "section": "b"}},
			"supports":   []any{map[string]any{"nodes": []int{0, 2}, "fix": "fixed"}}, "analysis": analysis}
		if analysis["type"] == "static" {
			data["loads"] = []any{map[string]any{"nodes": 3, "fz": -1000}}
		}
		m, err := Parse(roundTrip(t, data))
		if err != nil {
			t.Fatal(err)
		}
		var msh, res bytes.Buffer
		if err := WriteGiD(m, solveMap(t, data), &msh, &res); err != nil {
			t.Fatal(err)
		}
		for kind, element := range map[string]int{"Beams": 2, "Shells": 1} {
			head := fmt.Sprintf("Result \"%s//Local_axes\" \"Local_axes\" 0.4123 LocalAxes OnGaussPoints \"%s_axes\"\nValues\n%d ", kind, kind, element)
			if strings.Count(res.String(), head) != 1 || strings.Count(res.String(), kind+"//Local_axes") != 1 {
				t.Errorf("%v: the local axes of %s are not there once", analysis, kind)
			}
		}
	}
}
