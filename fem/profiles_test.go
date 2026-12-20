package fem

import (
	"math"
	"strings"
	"testing"
)

// The properties of the published tables (cm).
func TestSteelProfiles(t *testing.T) {
	for _, c := range []struct {
		name                 string
		A, Iz, Iy, J, Zz, Zy float64
	}{
		{"IPE 200", 28.5, 1943, 142.4, 6.98, 220.6, 44.61},
		{"he 300 b", 149.1, 25170, 8563, 185, 1869, 870.1},
		{"HEA300", 112.5, 18260, 6310, 85.17, 1383, 641.2},
		{"INP 200", 33.4, 2140, 117, 13.5, 250, 43.5},
		{"UPN 200", 32.2, 1910, 148, 11.9, 228, 51.8},
		{"L 100x10", 19.2, 280, 73, 0, 0, 0},
		{"CHS 168,3x8", 40.3, 1297, 1297, 2595, 206, 206},
		{"RHS 200x100x8", 44.8, 2234, 739, 1804, 282, 172},
		{"SHS 100x100x5 cold", 18.36, 271, 271, 441, 64.6, 64.6},
	} {
		p := FindSteelProfile(c.name)
		if p == nil {
			t.Errorf("%s is not in the catalogue", c.name)
			continue
		}
		for _, v := range []struct {
			what      string
			got, want float64
			tol       float64
		}{{"A", p.A * 1e4, c.A, .01}, {"Iz", p.Iz * 1e8, c.Iz, .01}, {"Iy", p.Iy * 1e8, c.Iy, .01}, {"J", p.J * 1e8, c.J, .06},
			{"Zz", p.Zz * 1e6, c.Zz, .01}, {"Zy", p.Zy * 1e6, c.Zy, .01}} {
			if v.want > 0 && math.Abs(v.got/v.want-1) > v.tol {
				t.Errorf("%s: %s = %g, the tables give %g", c.name, v.what, v.got, v.want)
			}
		}
	}
	for _, p := range SteelProfiles() {
		for _, v := range []float64{p.A, p.Iz, p.Iy, p.J, p.Zz, p.Zy, p.Avy, p.Avz, p.Hy, p.Hz, p.P} {
			if !(v > 0) {
				t.Errorf("%s: %+v", p.Name, p)
				break
			}
		}
		if p.Iz < p.Iy*(1-1e-9) || p.Avy+p.Avz > 1.3*p.A || p.Zz*p.Hy/2 < p.Iz*(1-1e-9) && !strings.HasPrefix(p.Name, "L") {
			t.Errorf("%s: wrong properties: %+v", p.Name, p)
		}
	}
}

func TestProfileSection(t *testing.T) {
	model := func(section string) string {
		return `{"problem":"structural","elemType":"FRAME3D","nodes":[[0,0,0],[3,0,0]],"elements":[[0,1]],
			"materials":{"s":{"E":210e9,"nu":0.3,"rho":7850}},"sections":{"b":` + section + `},
			"supports":[{"nodes":0,"fix":"fixed"}],"loads":[{"nodes":1,"fz":-10000}]}`
	}
	res, err := SolveJSON(t.Context(), []byte(model(`{"shape":{"profile":"IPE 200"}}`)), Options{})
	if err != nil {
		t.Fatal(err)
	}
	want := -10000 * 27 / (3 * 210e9 * 1.943e-5)
	if got := res.Nodes["uz"][1]; math.Abs(got/want-1) > .005 {
		t.Errorf("deflection %g, must be %g (the strong axis)", got, want)
	}
	_, err = SolveJSON(t.Context(), []byte(model(`{"shape":{"profile":"IPE 210"}}`)), Options{})
	if err == nil || !strings.Contains(err.Error(), "IPE 220") || strings.Contains(err.Error(), "IPE A") {
		t.Errorf("an unknown profile: %v", err)
	}
	_, err = SolveJSON(t.Context(), []byte(model(`{"shape":{"profile":"XX 3"}}`)), Options{})
	if err == nil || !strings.Contains(err.Error(), "RHS cold") {
		t.Errorf("an unknown series: %v", err)
	}
}
