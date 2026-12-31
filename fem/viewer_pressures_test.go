package fem

import (
	"context"
	"encoding/json"
	"math"
	"slices"
	"strings"
	"testing"
)

// shed is a building of shells without a floor, 20 × 12 × 6 m, with elements of 1 m whose nodes go around in either
// direction; load gives the pressure on each element from outside.
func shed(t *testing.T, load func(c vec3) float64) *Model {
	t.Helper()
	index := map[[3]int]int{}
	var nodes [][3]int
	var elements [][3]int
	var loads []any
	at := func(p [3]int) int {
		if _, ok := index[p]; !ok {
			index[p] = len(nodes)
			nodes = append(nodes, p)
		}
		return index[p]
	}
	patch := func(nu, nv int, out vec3, point func(u, v int) [3]int) {
		for i := range nu {
			for j := range nv {
				q := [4][3]int{point(i, j), point(i+1, j), point(i+1, j+1), point(i, j+1)}
				for _, tri := range [][3]int{{0, 1, 2}, {0, 2, 3}} {
					if (i+j)%3 == 0 {
						tri[1], tri[2] = tri[2], tri[1]
					}
					var p [3]vec3
					var c vec3
					for k, n := range tri {
						for a := range 3 {
							p[k][a] = float64(q[n][a])
							c[a] += p[k][a] / 3
						}
					}
					z := p[1].sub(p[0]).cross(p[2].sub(p[0]))
					loads = append(loads, map[string]any{"elements": []int{len(elements)}, "p": -math.Copysign(1, z.dot(out)) * load(c)})
					elements = append(elements, [3]int{at(q[tri[0]]), at(q[tri[1]]), at(q[tri[2]])})
				}
			}
		}
	}
	for _, x := range []int{0, 20} {
		patch(12, 6, vec3{float64(x - 10), 0, 0}, func(u, v int) [3]int { return [3]int{x, u, v} })
	}
	for _, y := range []int{0, 12} {
		patch(20, 6, vec3{0, float64(y - 6), 0}, func(u, v int) [3]int { return [3]int{u, y, v} })
	}
	patch(20, 12, vec3{0, 0, 1}, func(u, v int) [3]int { return [3]int{u, v, 6} })
	data, err := json.Marshal(map[string]any{"problem": "structural", "elemType": "SHELL3D", "nodes": nodes, "elements": elements,
		"materials": map[string]any{"m": map[string]any{"E": 3e10, "nu": 0.2}}, "sections": map[string]any{"s": map[string]any{"t": 0.2}},
		"supports": []any{map[string]any{"nodes": map[string]any{"z": 0}, "fix": "fixed"}}, "loads": loads})
	if err != nil {
		t.Fatal(err)
	}
	return parsed(t, string(data))
}

// The wind on a building: the arrows are outside, towards it where it pushes (red) and leaving it where it sucks (blue),
// whatever the side of the elements, and the result Load_Pressure has the same signs.
func TestPressuresOfABuilding(t *testing.T) {
	m := shed(t, func(c vec3) float64 {
		if c[0] == 0 {
			return 800
		}
		return -400
	})
	err := buildViewer(context.Background(), m, Options{}, map[string]any{"symbols": true}, func(x *viewerExporter, _ *Result) error {
		inside := func(p vec3) bool {
			return p[0] > 0.2 && p[0] < 19.8 && p[1] > 0.2 && p[1] < 11.8 && p[2] < 5.8
		}
		seen := map[bool]int{}
		for _, v := range x.meshes {
			if v.symbols != "loads" {
				continue
			}
			seen[v.suction] = len(v.labels)
			for _, l := range v.labels {
				if want := map[bool]string{false: "p = 800 Pa", true: "p = −400 Pa"}[v.suction]; l != want {
					t.Errorf("%s: %q", v.name, l)
				}
			}
			for _, p := range v.points {
				if inside(p) {
					t.Fatalf("%s: a point inside, %v", v.name, p)
				}
				if !v.suction && p[0] > 0.5 {
					t.Fatalf("a push at %v", p)
				}
			}
		}
		if seen[false] < 60 || seen[true] < 500 || seen[false]+seen[true] > maxSurfaceArrows {
			t.Errorf("%d arrows that push and %d that suck", seen[false], seen[true])
		}
		shells := x.meshes[0]
		for i, p := range shells.onVertex[loadPressure][0] {
			k := i / 3
			want := -400.0
			if centroid(m, k)[0] == 0 {
				want = 800
			}
			near(t, "pressure", p, want, 1e-6)
		}
		res, err := x.write()
		if err != nil {
			return err
		}
		for _, f := range res.Metadata.ResultFields {
			if f.ResultName == loadPressure {
				if math.Abs(f.MaxValue-800) > 1e-6 || math.Abs(f.MinValue+400) > 1e-6 {
					t.Errorf("%+v", f)
				}
				return nil
			}
		}
		t.Error("no " + loadPressure)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// With load cases, each has its arrows and its pressures, and those that do not press have none.
func TestPressuresOfCases(t *testing.T) {
	m := parsed(t, `{"problem":"structural","mesh":{"rect":{"lx":6,"ly":4,"nx":6,"ny":4,"elemType":"SHELL3D"}},"materials":{"m":{"E":3e10,"nu":0.2,"rho":2500}},
"sections":{"s":{"t":0.2}},"supports":[{"nodes":"left","fix":"fixed"},{"nodes":"right","fix":"fixed"}],
"loads":[{"elements":"all","p":-2000,"case":"Q"},{"elements":"all","p":1000,"case":"W"},{"gravity":[0,0,-9.81],"case":"G"}]}`)
	err := buildViewer(context.Background(), m, Options{}, map[string]any{"symbols": true, "superposition": true}, func(x *viewerExporter, _ *Result) error {
		for s, st := range x.content.states {
			want := map[string]float64{"Q": 2000, "W": -1000}[st.Name]
			for _, p := range x.meshes[0].onVertex[loadPressure][s] {
				near(t, st.Name, p, want, 1e-6)
			}
		}
		for _, v := range x.meshes {
			if v.symbols != "loads" {
				continue
			}
			some := len(v.labels) > 0
			if want := v.of[0] == "Q" && !v.suction || v.of[0] == "W" && v.suction; some != want {
				t.Errorf("%s: %q", v.name, v.labels)
			}
			// a slab encloses nothing: each load is on the side it acts from
			for _, p := range v.points {
				if some && (v.suction && p[2] > 0.05 || !v.suction && p[2] < -0.05) {
					t.Fatalf("%s: %v", v.name, p)
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// The water in a tank pushes outwards: its arrows leave the walls, in red, longer towards the bottom.
func TestPressuresOfATank(t *testing.T) {
	m := parsed(t, `{"problem":"structural","mesh":{"box":{"lx":4,"ly":4,"lz":4,"cell":1}},"materials":{"c":{"E":30e9,"nu":0.2}},
"sections":{"s":{"t":0.2}},"springs":[{"elements":"bottom","k":{"ux":5e7,"uy":5e7,"uz":5e7}}],
"loads":[{"elements":"walls","hydrostatic":{"level":3,"fluid":[2,2,1]}}]}`)
	err := buildViewer(context.Background(), m, Options{}, map[string]any{"symbols": true}, func(x *viewerExporter, _ *Result) error {
		for _, v := range x.meshes {
			if v.symbols != "loads" {
				continue
			}
			if v.suction != (len(v.labels) == 0) {
				t.Errorf("%s: %q", v.name, v.labels)
			}
			for _, p := range v.points {
				if !v.suction && p[0] > 0.1 && p[0] < 3.9 && p[1] > 0.1 && p[1] < 3.9 {
					t.Fatalf("an arrow inside: %v", p)
				}
			}
			for _, l := range v.labels {
				if strings.Contains(l, "−") {
					t.Errorf("%q", l)
				}
			}
		}
		lo, hi := rangeOfList(x.meshes[0].onVertex[loadPressure][0])
		near(t, "least", lo, 0, 1e-6)
		near(t, "most", hi, 3*9810, 20)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// The arrows go in rows and columns over the whole surface: level and evenly around a tank and over its dome, and on its
// flat roof; whatever the mesh, with fewer in a message.
func TestZonesOfSurfaces(t *testing.T) {
	const sides = 36
	nodes, index := [][3]float64{}, map[[3]float64]int{}
	var elements [][3]int
	at := func(r, z float64, i int) int {
		sin, cos := math.Sincos(2 * math.Pi * float64(i%sides) / sides)
		p := [3]float64{math.Round(1e6*(3+r*cos)) / 1e6, math.Round(1e6*(r*sin-2)) / 1e6, z}
		if _, ok := index[p]; !ok {
			index[p] = len(nodes)
			nodes = append(nodes, p)
		}
		return index[p]
	}
	// a wall of radius 4 up to 6 m and a dome, or a cone, over it
	profile := [][2]float64{{4, 0}, {4, 1.5}, {4, 3}, {4, 4.5}, {4, 6}}
	for k := 1; k <= 9; k++ {
		sin, cos := math.Sincos(float64(k) * math.Pi / 18)
		profile = append(profile, [2]float64{4 * cos, 6 + 4*sin})
	}
	profile[len(profile)-1][0] = 0
	for k := range len(profile) - 1 {
		a, b := profile[k], profile[k+1]
		for i := range sides {
			elements = append(elements, [3]int{at(a[0], a[1], i), at(a[0], a[1], i+1), at(b[0], b[1], i+1)})
			if b[0] > 0 {
				elements = append(elements, [3]int{at(a[0], a[1], i), at(b[0], b[1], i+1), at(b[0], b[1], i)})
			}
		}
	}
	data, err := json.Marshal(map[string]any{"problem": "structural", "elemType": "SHELL3D", "nodes": nodes, "elements": elements,
		"materials": map[string]any{"m": map[string]any{"E": 3e10, "nu": 0.2}}, "sections": map[string]any{"s": map[string]any{"t": 0.2}},
		"supports": []any{map[string]any{"nodes": map[string]any{"z": 0}, "fix": "fixed"}}, "loads": []any{map[string]any{"elements": "all", "p": 500}}})
	if err != nil {
		t.Fatal(err)
	}
	m := parsed(t, string(data))
	x := &viewerExporter{m: m, p: &viewerOptions{}, states: make([]viewerState, 1)}
	faces := x.pressedFaces()
	pieces := smoothPieces(faces)
	if len(pieces) != 1 || !pieces[0].whole {
		t.Fatalf("%d pieces", len(pieces))
	}
	list, _ := x.surfaceArrows(13)
	rows := map[int][]float64{}
	for _, a := range list {
		if math.Abs(a.f.norm()-500) > 1 {
			t.Fatalf("a load of %g", a.f.norm())
		}
		d := math.Hypot(a.at[0]-3, a.at[1]+2)
		if d > 4.001 || a.at[2] < 5.9 && d < 3.98 {
			t.Fatalf("an arrow at %v, off the surface", a.at)
		}
		rows[int(math.Round(a.at[2]*100))] = append(rows[int(math.Round(a.at[2]*100))], math.Atan2(a.at[1]+2, a.at[0]-3))
	}
	if len(rows) < 10 || len(list) < 300 || len(list) > maxSurfaceArrows {
		t.Fatalf("%d arrows in %d rows", len(list), len(rows))
	}
	for z, angles := range rows {
		slices.Sort(angles)
		for i := range angles[1:] {
			if step := angles[i+1] - angles[i]; z < 590 && math.Abs(step-2*math.Pi/float64(len(angles))) > 0.02 {
				t.Fatalf("at z = %g m, %d arrows, two %g rad apart", float64(z)/100, len(angles), step)
			}
		}
	}
	x.p.message = true
	if few, _ := x.surfaceArrows(13); len(few) > maxLiveSurfaceArrows || len(few) < 100 {
		t.Fatalf("%d arrows in a message", len(few))
	}
}

func rangeOfList(list []float64) (lo, hi float64) {
	lo, hi = math.Inf(1), math.Inf(-1)
	for _, v := range list {
		lo, hi = math.Min(lo, v), math.Max(hi, v)
	}
	return
}
