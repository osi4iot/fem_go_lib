package fem

import (
	"math"
	"testing"
)

// The section drawn of each profile of the catalogue: its sizes along y and z are hy and hz, its area that of the
// catalogue but for the fillets, its centroid and the mean of its points (with the balance) at the axis, and its ends
// cover it once.
func TestProfileOutlines(t *testing.T) {
	kinds := map[string]int{}
	for _, p := range SteelProfiles() {
		s := &Section{steel: p}
		if !s.shapeOwn() {
			t.Errorf("%s (%s) is drawn as a rectangle", p.Name, p.Series)
			continue
		}
		kinds[p.kind()]++
		o := s.ownOutline()
		var lo, hi [2]float64
		var sy, sz float64
		for _, q := range o.pts {
			for a := range 2 {
				lo[a], hi[a] = math.Min(lo[a], q[a]), math.Max(hi[a], q[a])
			}
			sy, sz = sy+q[0], sz+q[1]
		}
		if o.balance != nil {
			sy, sz = sy+o.balance[0], sz+o.balance[1]
		}
		near := func(got, want, tol float64) bool { return math.Abs(got-want) <= tol*want }
		// the toes of an angle are rounded in the catalogue
		wide := 0.03
		if p.kind() == "angle" {
			wide = 0.06
		}
		if !near(hi[0]-lo[0], p.Hy, 0.03) || !near(hi[1]-lo[1], p.Hz, wide) {
			t.Errorf("%s: %.4g × %.4g drawn, hy × hz %.4g × %.4g", p.Name, hi[0]-lo[0], hi[1]-lo[1], p.Hy, p.Hz)
		}
		if math.Hypot(sy, sz) > 1e-9*p.H {
			t.Errorf("%s: the mean of the points is not at the axis (%g, %g)", p.Name, sy, sz)
		}
		// the area of the loops (the hole clockwise, so negative), its centroid, and that of the ends
		var area, my, mz float64
		for _, l := range o.loops {
			a, cy, cz := polygonCentroid(o.pts[l[0] : l[0]+l[1]])
			area, my, mz = area+a, my+a*cy, mz+a*cz
		}
		if math.Hypot(my, mz)/area > 1e-9*p.H {
			t.Errorf("%s: the centroid is at (%g, %g)", p.Name, my/area, mz/area)
		}
		// without the fillets; the flanges of an IPN are tapered
		tol := 0.1
		if p.Series == "IPN" || p.Series == "UPN" {
			tol = 0.14
		}
		if !near(area, p.A, tol) {
			t.Errorf("%s: area %.4g drawn, %.4g in the catalogue", p.Name, area, p.A)
		}
		capped := 0.0
		for _, c := range o.caps {
			a, _, _ := polygonCentroid([][2]float64{o.pts[c[0]], o.pts[c[1]], o.pts[c[2]]})
			if a < -1e-15 {
				t.Errorf("%s: an end triangle goes clockwise", p.Name)
			}
			capped += a
		}
		if !near(capped, area, 1e-9) {
			t.Errorf("%s: the ends cover %.6g of %.6g", p.Name, capped, area)
		}
	}
	for _, k := range []string{"I", "channel", "angle", "box", "tube"} {
		if kinds[k] == 0 {
			t.Errorf("no profile is drawn as %s", k)
		}
	}
}

// A frame of each kind of profile is drawn with its section: the points of each station (with the balance of a
// channel), and the viewer finds the axis of the bar at their mean.
func TestViewerProfileFrame(t *testing.T) {
	for _, c := range []struct {
		profile string
		points  int
	}{{"IPE 200", 12}, {"UPN 200", 9}, {"L 100x50x6", 7}, {"RHS 200x100x8", 32}, {"CHS 168.3x8", 32}} {
		model := `{"problem":"structural","elemType":"FRAME3D","nodes":[[0,0,0],[3,0,0]],"elements":[[0,1]],
			"materials":{"s":{"E":210e9,"nu":0.3,"rho":7850}},"sections":{"b":{"shape":{"profile":"` + c.profile + `"}}},
			"supports":[{"nodes":0,"fix":"fixed"}],"loads":[{"nodes":1,"fz":-10000}]}`
		m, err := ParseJSON([]byte(model))
		if err != nil {
			t.Fatal(err)
		}
		v, err := ExportViewer(t.Context(), m, Options{}, nil)
		if err != nil {
			t.Fatalf("%s: %v", c.profile, err)
		}
		var bars *ViewerMesh
		for i := range v.Results.MeshResults {
			if v.Results.MeshResults[i].Rings != nil {
				bars = &v.Results.MeshResults[i]
			}
		}
		if bars == nil {
			t.Fatalf("%s: no bars drawn", c.profile)
		}
		perRing := map[int]int{}
		for _, r := range bars.Rings {
			perRing[r]++
		}
		if perRing[0] != c.points {
			t.Errorf("%s: %d points at a station, want %d", c.profile, perRing[0], c.points)
		}
	}
}
