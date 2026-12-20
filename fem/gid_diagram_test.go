package fem

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
)

// The vectors of the diagram of the bending moments go to the fibre in tension: the top of a cantilever pulled down,
// whichever way its bar is drawn; and, pushed along +y, its side −y.
func TestGiDDiagrams(t *testing.T) {
	for _, c := range []struct {
		load, force string
		ends        []int
		axis        int
		want        float64
	}{{"fz", "Mz", []int{0, 1}, 2, 1}, {"fz", "Mz", []int{1, 0}, 2, 1}, {"fy", "My", []int{0, 1}, 1, 1}, {"fy", "My", []int{1, 0}, 1, 1}} {
		data := map[string]any{"problem": "structural", "elemType": "FRAME3D", "nodes": [][]float64{{0, 0, 0}, {2, 0, 0}},
			"elements": [][]int{c.ends}, "materials": map[string]any{"m": "S275"}, "sections": map[string]any{"s": map[string]any{"shape": map[string]any{"rect": []float64{0.1, 0.2}}}},
			"properties": []any{map[string]any{"elements": "all", "material": "m", "section": "s"}},
			"supports":   []any{map[string]any{"nodes": 0, "fix": "fixed"}}, "loads": []any{map[string]any{"nodes": 1, c.load: -1000}},
			"analysis": map[string]any{"type": "static"}}
		m, err := Parse(roundTrip(t, data))
		if err != nil {
			t.Fatal(err)
		}
		r := solveMap(t, data)
		var msh, res bytes.Buffer
		if err := WriteGiD(m, r, &msh, &res); err != nil {
			t.Fatal(err)
		}
		_, after, ok := strings.Cut(res.String(), `Result "Diagrams//`+c.force+`'"`)
		if !ok {
			t.Fatalf("no diagram of %s", c.force)
		}
		after, _, _ = strings.Cut(after, "End Values")
		largest := 0.0
		for _, line := range strings.Split(after, "\n") {
			f := strings.Fields(line)
			if len(f) < 4 || f[0] == "Values" {
				continue
			}
			var v [4]float64
			if _, err := fmt.Sscan(strings.Join(f[len(f)-4:], " "), &v[0], &v[1], &v[2], &v[3]); err != nil {
				continue
			}
			if v[c.axis]*c.want < -1e-6 {
				t.Errorf("%v: the moment goes to the fibre in compression: %v", c, v)
			}
			largest = max(largest, v[c.axis]*c.want)
		}
		isNear(t, "moment", largest, 2000, 1e-6)
	}
	for mb, want := range map[float64]string{104 * 8. / (1 << 20): "832 bytes", 0.5: "512 KB", 2.5: "2.5 MB", 340.2: "340 MB"} {
		if got := Megabytes(mb); got != want {
			t.Errorf("%g MB: %s, not %s", mb, got, want)
		}
	}
}
