package fem

import (
	"bytes"
	"context"
	"io"
	"math"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// What GiDOptions leaves out, one of every so many load steps, and the von Mises stress of the faces of the shells.
func TestGiDOptions(t *testing.T) {
	m, err := ParseJSON([]byte(`{"problem":"structural","nodes":[[0,0,0],[1,0,0],[1,1,0],[0,1,0]],"elements":[[0,1,2],[0,2,3]],"elemType":"SHELL3D",
		"materials":{"s":{"E":2e11,"nu":0.3}},"sections":{"t":{"t":0.02}},"properties":[{"elements":"all","material":"s","section":"t"}],
		"supports":[{"nodes":[0,3],"fix":"fixed"}],"loads":[{"nodes":[1,2],"fz":-500,"fx":2000}],
		"analysis":{"type":"static","geometry":"nonlinear","increments":5}}`))
	if err != nil {
		t.Fatal(err)
	}
	r, err := Solve(context.Background(), m, Options{LoadSteps: true})
	if err != nil {
		t.Fatal(err)
	}
	header := regexp.MustCompile(`(?m)^Result "([^"]+)" "[^"]+" (\S+)`)
	read := func(o GiDOptions) (names, steps map[string]bool, text string) {
		var res bytes.Buffer
		if err := WriteGiDWith(m, r, io.Discard, &res, o); err != nil {
			t.Fatal(err)
		}
		names, steps = map[string]bool{}, map[string]bool{}
		for _, h := range header.FindAllStringSubmatch(res.String(), -1) {
			names[h[1]] = true
			if h[1] == "Displacements" {
				steps[h[2]] = true
			}
		}
		if h, e := strings.Count(res.String(), "\nValues\n"), strings.Count(res.String(), "End Values\n"); h != e {
			t.Errorf("%d results begin and %d end", h, e)
		}
		return names, steps, res.String()
	}
	names, steps, text := read(GiDOptions{})
	if len(steps) != len(r.LoadSteps) || !names["Shells//Von_Mises_Top"] || !names["Shells//Von_Mises_Bottom"] {
		t.Fatalf("%d steps of %d, results %v", len(steps), len(r.LoadSteps), names)
	}
	if _, steps, _ := read(GiDOptions{Every: 2}); len(steps) != 3 || !steps["1"] {
		t.Errorf("one of every two steps: %v", steps)
	}
	// each result is of a kind that leaves it out, but for the displacements
	left, _, _ := read(GiDOptions{Without: GiDResults})
	if len(left) != 1 || !left["Displacements"] {
		t.Errorf("with everything left out: %v", left)
	}
	few, _, _ := read(GiDOptions{Without: []string{"shellStresses", "reactions"}})
	if few["Shells//Stresses_Top"] || few["Shells//S1_Top"] || few["Reactions"] || !few["Shells//Von_Mises_Top"] || !few["Shells//Moments"] {
		t.Errorf("without stresses nor reactions: %v", few)
	}
	if err := WriteGiDWith(m, r, io.Discard, io.Discard, GiDOptions{Without: []string{"x"}}); err == nil {
		t.Error("an unknown result is taken")
	}
	// the von Mises stress is that of the stresses written
	first := func(name string) []float64 {
		_, after, _ := strings.Cut(text, `Result "`+name+`"`)
		_, after, _ = strings.Cut(after, "Values\n")
		line, _, _ := strings.Cut(after, "\n")
		var out []float64
		for _, f := range strings.Fields(line)[1:] {
			v, _ := strconv.ParseFloat(f, 64)
			out = append(out, v)
		}
		return out
	}
	s, vm := first("Shells//Stresses_Top"), first("Shells//Von_Mises_Top")[0]
	if want := math.Sqrt(s[0]*s[0] - s[0]*s[1] + s[1]*s[1] + 3*s[3]*s[3]); want == 0 || math.Abs(vm/want-1) > 1e-9 {
		t.Errorf("von Mises %g, want %g", vm, want)
	}
}
