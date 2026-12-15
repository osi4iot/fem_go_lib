package fem

import (
	"context"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// The forces along a bar at points equally spaced: between its stations, and at a jump the side of the nearer end.
func TestGiDResample(t *testing.T) {
	x := []float64{0, 1, 2, 2, 4}
	v := []float64{0, 10, 20, 50, 70}
	if got, want := gidResample(x, v, 5), []float64{0, 10, 20, 60, 70}; !slices.Equal(got, want) {
		t.Errorf("%v, want %v", got, want)
	}
	// the jump past the middle: towards the end, the value after it
	if got, want := gidResample([]float64{0, 3, 3, 4}, []float64{1, 1, 5, 5}, 5), []float64{1, 1, 1, 5, 5}; !slices.Equal(got, want) {
		t.Errorf("%v, want %v", got, want)
	}
}

// The numbers of the nodes and elements of the mesh of GiD, kept in the postprocess; past those given, after the largest.
func TestGiDNumbered(t *testing.T) {
	m, err := ParseJSON([]byte(`{"problem":"structural","elemType":"FRAME2D","nodes":[[0,0],[1,0],[2,0]],"elements":[[0,1],[1,2]],
		"materials":{"m":{"E":1e4}},"sections":{"s":{"A":1,"Iz":1e-2}},"supports":[{"nodes":0,"fix":"fixed"}],
		"loads":[{"nodes":2,"fy":-1}],"analysis":{"type":"static"}}`))
	if err != nil {
		t.Fatal(err)
	}
	r, err := Solve(context.Background(), m, Options{})
	if err != nil {
		t.Fatal(err)
	}
	var msh, res strings.Builder
	if err := WriteGiDNumbered(m, r, &msh, &res, []int{7, 3}, []int{40, 12}); err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{"\n7 0 0 0\n", "\n3 1 0 0\n", "\n8 2 0 0\n", "\n40 7 3 1\n", "\n12 3 8 1\n"} {
		if !strings.Contains(msh.String(), line) {
			t.Errorf("no %q in\n%s", line, msh.String())
		}
	}
	if !strings.Contains(res.String(), "\n8 ") || !strings.Contains(res.String(), "\n12 ") || strings.Contains(res.String(), "\n1 ") {
		t.Errorf("the results are not numbered as the mesh:\n%s", res.String())
	}
	for name, ids := range map[string][2][]int{"twice": {{7, 7}, nil}, "zero": {nil, {0}}, "too many": {{1, 2, 3, 4}, nil}} {
		if err := WriteGiDNumbered(m, r, io.Discard, io.Discard, ids[0], ids[1]); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

// A nonlinear static analysis with Options.LoadSteps: each load step a step of GiD, by its load factor, ten steps of
// 0.1 and not an eleventh of 1e-16; the strains as a tensor (εxy = γxy/2), the principal values in the plane, the
// reactions by axis.
func TestGiDLoadSteps(t *testing.T) {
	m, err := ParseJSON([]byte(`{"problem":"structural","mesh":{"rect":{"lx":2,"ly":0.5,"nx":8,"ny":2,"elemType":"QU04"}},
		"planeType":"planeStress","materials":{"m":{"E":2.1e11,"nu":0.3}},"sections":{"s":{"t":0.1}},
		"properties":[{"elements":"all","material":"m","section":"s"}],"supports":[{"nodes":"left","fix":"fixed"}],
		"loads":[{"nodes":"right","fy":-1e7}],"analysis":{"type":"static","geometry":"nonlinear","increments":10}}`))
	if err != nil {
		t.Fatal(err)
	}
	r, err := Solve(context.Background(), m, Options{LoadSteps: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Path) != 10 || len(r.LoadSteps) != 10 {
		t.Fatalf("%d points of the path and %d load steps, want 10", len(r.Path), len(r.LoadSteps))
	}
	for k, s := range r.LoadSteps {
		if want := float64(k+1) / 10; math.Abs(s.Load-want) > 1e-12 || r.Path[k].Iterations < 1 {
			t.Errorf("step %d: load %v, %d iterations", k, s.Load, r.Path[k].Iterations)
		}
	}
	if last := r.LoadSteps[9]; !slices.Equal(last.Nodes["uy"], r.Nodes["uy"]) {
		t.Errorf("the last load step is not the result")
	}
	var msh, res strings.Builder
	if err := WriteGiD(m, r, &msh, &res); err != nil {
		t.Fatal(err)
	}
	out := res.String()
	if n := strings.Count(out, "Result \"Displacements\" \"Static\""); n != 10 {
		t.Errorf("%d steps of the displacements", n)
	}
	for _, want := range []string{`Result "Displacements" "Static" 0.3 Vector`, `ComponentNames "Eps_xx", "Eps_yy", "Eps_xy", "Eps_zz"`,
		`Result "Eps_2" "Static" 1 Scalar`, `Result "Gamma_xy" "Static" 1 Scalar`, `Result "Stress_1" "Static" 1 Scalar`, `Result "Reactions_by_axis//Fy" "Static" 1 Vector`} {
		if !strings.Contains(out, want) {
			t.Errorf("no %s", want)
		}
	}
	// at the last step, node 0: εxy is half γxy, and the principal strains are those of the tensor in the plane
	block := func(name string) []float64 {
		head := "Result \"" + name + "\" \"Static\" 1 "
		i := strings.Index(out, head)
		if i < 0 {
			t.Fatalf("no %s", head)
		}
		rest := out[i:]
		rest = rest[strings.Index(rest, "Values\n")+7:]
		fields := strings.Fields(rest[:strings.Index(rest, "\n")])
		v := make([]float64, len(fields)-1)
		for j, f := range fields[1:] {
			v[j], _ = strconv.ParseFloat(f, 64)
		}
		return v
	}
	e, n := block("Strains"), r.Nodes
	if math.Abs(e[2]-n["gxy"][0]/2) > 1e-12*math.Abs(n["gxy"][0]) {
		t.Errorf("Eps_xy %g, γxy %g", e[2], n["gxy"][0])
	}
	c, d := (e[0]+e[1])/2, (e[0]-e[1])/2
	if e1, e2 := block("Eps_1")[0], block("Eps_2")[0]; math.Abs(e1-c-math.Hypot(d, e[2])) > 1e-9*math.Abs(e1) || math.Abs(e2-c+math.Hypot(d, e[2])) > 1e-9*math.Abs(e1) {
		t.Errorf("principal strains %g, %g", e1, e2)
	}
}
