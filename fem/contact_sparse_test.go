//go:build mumps

package fem

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

// blockOnBlock is a block pressed on a larger one and dragged over it, tilted supports under the larger one if asked for.
func blockOnBlock(contact, analysis string, tilted bool) string {
	var nodes, elems []string
	block := func(x0, y0, z0, lx, ly, lz float64, nx, ny, nz int) (first, last int) {
		base := len(nodes)
		for k := range nz + 1 {
			for j := range ny + 1 {
				for i := range nx + 1 {
					nodes = append(nodes, fmt.Sprintf("[%g,%g,%g]", x0+lx*float64(i)/float64(nx), y0+ly*float64(j)/float64(ny), z0+lz*float64(k)/float64(nz)))
				}
			}
		}
		first = len(elems)
		at := func(i, j, k int) int { return base + i + (nx+1)*(j+(ny+1)*k) }
		for k := range nz {
			for j := range ny {
				for i := range nx {
					elems = append(elems, fmt.Sprintf("[%d,%d,%d,%d,%d,%d,%d,%d]", at(i, j, k), at(i+1, j, k), at(i+1, j+1, k), at(i, j+1, k),
						at(i, j, k+1), at(i+1, j, k+1), at(i+1, j+1, k+1), at(i, j+1, k+1)))
				}
			}
		}
		return first, len(elems) - 1
	}
	span := func(a, b int) string {
		var s []string
		for e := a; e <= b; e++ {
			s = append(s, fmt.Sprint(e))
		}
		return "[" + strings.Join(s, ",") + "]"
	}
	a0, a1 := block(0, 0, 0, 3, 2, 1, 6, 4, 2)
	nA := len(nodes)
	b0, b1 := block(0.6, 0.5, 1, 1.1, 0.9, 0.8, 3, 3, 2)
	nodeSet := func(from, n int) string {
		var s []string
		for i := from; i < from+n; i++ {
			s = append(s, fmt.Sprint(i))
		}
		return "[" + strings.Join(s, ",") + "]"
	}
	support := `{"nodes":` + nodeSet(0, 35) + `,"fix":"fixed"}`
	if tilted { // free along the second of their axes
		support = `{"nodes":` + nodeSet(1, 34) + `,"fix":["ux","uz"],"axes":{"x":[0.8,0.1,0.6],"y":[0,1,0]}},{"nodes":[0],"fix":"fixed"}`
	}
	return `{"problem":"structural","elemType":"HEXA8","nodes":[` + strings.Join(nodes, ",") + `],"elements":[` + strings.Join(elems, ",") + `],
		"sets":{"bottom":` + nodeSet(nA, 16) + `,"top":` + nodeSet(nA-35, 35) + `},
		"materials":{"m":{"E":2e8,"nu":0.3}},"properties":[{"elements":"all","material":"m"}],
		"supports":[` + support + `,{"nodes":` + nodeSet(nA+32, 16) + `,"fix":{"ux":0.004,"uy":0.001,"uz":-0.003}}],
		"contacts":[{"slave":{"elements":` + span(b0, b1) + `,"boundary":"bottom"},"master":{"elements":` + span(a0, a1) + `,"boundary":"top"}` + contact + `}],
		"analysis":` + analysis + `}`
}

// With contact the matrices of a static analysis stay sparse, with the results of the skyline.
func TestMumpsContactSparse(t *testing.T) {
	linear, large := `{"type":"static","increments":3}`, `{"type":"static","geometry":"nonlinear","increments":3}`
	for _, c := range []struct {
		name, contact, analysis string
		tilted                  bool
	}{
		{"exact", ``, `{"type":"static"}`, false},
		{"friction", `,"friction":0.2,"method":"penalty"`, linear, false},
		{"friction, supports in local axes", `,"friction":0.2,"method":"penalty"`, linear, true},
		{"large displacements", `,"friction":0.2,"method":"penalty"`, large, false},
		{"large displacements, local axes", `,"friction":0.2,"method":"penalty"`, large, true},
		{"dual", `,"method":"dual"`, large, false},
		{"dual with friction", `,"friction":0.2,"method":"dual"`, large, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			model := blockOnBlock(c.contact, c.analysis, c.tilted)
			var r [2]*Result
			withMumps(func(run int) {
				before := profiled
				r[run] = solve(t, model)
				if run == 0 && profiled != before {
					t.Errorf("%d matrices became a profile", profiled-before)
				}
			})
			if r[0].Contact == nil || r[0].Contact.Pairs[0].Active == 0 {
				t.Fatal("no contact")
			}
			if strings.Contains(c.contact, "friction") && r[0].Contact.Pairs[0].Slipping == 0 {
				t.Error("nothing slips: the part that is not symmetric is not tried")
			}
			big := 0.0
			for _, u := range r[1].Nodes["uz"] {
				big = max(big, u, -u)
			}
			for _, d := range []string{"ux", "uy", "uz"} {
				for i, u := range r[1].Nodes[d] {
					if x := r[0].Nodes[d][i] - u; max(x, -x) > 1e-6*big {
						t.Fatalf("%s of node %d: %g, not %g", d, i, r[0].Nodes[d][i], u)
					}
				}
			}
			for d, f := range r[1].Contact.Pairs[0].Force {
				near(t, "force", r[0].Contact.Pairs[0].Force[d]+1e3, f+1e3, 1e-5)
			}
		})
	}
}

// reserve keeps the values of a sparse matrix and makes room for the groups given; the copies made before stay as they were.
func TestReserve(t *testing.T) {
	s := newSparse[float64]([]int{0, 0, 2, 2}, []int{0, 1, 3, 4, 6}, []int32{0, 0, 1, 2, 2, 3})
	copy(s.v, []float64{4, 1, 3, 5, -1, 2})
	c, before := s.clone(), profiled
	s.reserve([][]int{{3, -1, 0}, {0, 1}})
	s.add(0, 3, 0.5)
	x := []float64{1, 2, 3, 4}
	for i, want := range []float64{8, 7, 11, 5.5} {
		if got := s.mul(x)[i]; got != want {
			t.Errorf("row %d: %g, not %g", i, got, want)
		}
	}
	if len(c.v) != 6 || c.ref(0, 3) != nil || len(s.v) != 7 {
		t.Error(c.rows, s.rows)
	}
	s.copyFrom(c)
	if *s.ref(0, 3) != 0 || *s.ref(2, 3) != -1 || len(s.v) != 7 || profiled != before {
		t.Error(s.v, profiled-before)
	}
	s.toProfile()
	if s.first[3] != 0 || *s.ref(2, 3) != -1 {
		t.Error(s.first, s.v)
	}
	if _, err := s.factorise(context.Background()); err != nil {
		t.Error(err)
	}
}
