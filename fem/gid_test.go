package fem

import (
	"context"
	"io"
	"slices"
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
