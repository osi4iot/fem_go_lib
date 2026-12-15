//go:build mumps

package fem

import (
	"context"
	"fmt"
	"math"
	"os"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"
	"time"
)

// The skyline and MUMPS on the same stiffness matrices of models made by the generators: the time of the analysis,
// of the factorisation and of a solution, the memory, the difference of the solutions and the negative pivots of a
// shifted matrix (what the subspace iteration counts to know that no mode is missing).
//
//	MUMPS_COMPARE=1 [MUMPS_CASES=TETRA10,HEXA8] go test -tags mumps -run TestMumpsCompare -v -timeout 2h ./fem
func TestMumpsCompare(t *testing.T) {
	if os.Getenv("MUMPS_COMPARE") == "" {
		t.Skip("MUMPS_COMPARE=1 go test -tags mumps -run TestMumpsCompare -v ./fem")
	}
	defer func(w float64) { MumpsMinWork = w }(MumpsMinWork)
	MumpsMinWork = math.Inf(1) // the skyline's own factorisation
	brick := func(n int, elem ...string) string {
		typ := "HEXA8"
		if len(elem) > 0 {
			typ = elem[0]
		}
		return fmt.Sprintf(`{"problem":"structural","mesh":{"brick":{"lx":1,"ly":1,"lz":1,"nx":%d,"ny":%d,"nz":%d,"elemType":"%s"}},
			"materials":{"m":{"E":2.1e11,"nu":0.3}},"properties":[{"elements":"all","material":"m"}],
			"supports":[{"nodes":"bottom","fix":"fixed"}],"loads":[{"nodes":"top","fz":-1000}],"analysis":{"type":"static"}}`, n, n, n, typ)
	}
	shell := func(n int) string {
		return fmt.Sprintf(`{"problem":"structural","mesh":{"rect":{"lx":10,"ly":10,"nx":%d,"ny":%d,"elemType":"SHELL3D"}},
			"materials":{"m":{"E":2.1e11,"nu":0.3}},"sections":{"s":{"t":0.1}},
			"properties":[{"elements":"all","material":"m","section":"s"}],
			"supports":[{"nodes":{"union":["left","right"]},"fix":"fixed"}],"loads":[{"elements":"all","p":-1000}],
			"analysis":{"type":"static"}}`, n, n)
	}
	cases := []struct {
		name  string
		model string
	}{
		{"HEXA8 10³", brick(10)}, {"HEXA8 20³", brick(20)}, {"HEXA8 30³", brick(30)}, {"HEXA8 40³", brick(40)},
		{"HEXA8 50³", brick(50)},
		{"TETRA10 10³", brick(10, "TETRA10")}, {"TETRA10 15³", brick(15, "TETRA10")}, {"TETRA10 20³", brick(20, "TETRA10")},
		{"TETRA10 25³", brick(25, "TETRA10")},
		{"SHELL3D 100²", shell(100)}, {"SHELL3D 200²", shell(200)}, {"SHELL3D 300²", shell(300)},
	}
	if order := os.Getenv("MUMPS_ORDER"); order != "" { // ICNTL(7)
		fmt.Sscan(order, &mumpsOrdering)
	}
	defer func(was int) { maxGenerated = was }(maxGenerated)
	maxGenerated = 1 << 31 // finer meshes than the generators give
	// MUMPS_CASES=TETRA10,50 runs only the cases whose names have one of those
	if only := os.Getenv("MUMPS_CASES"); only != "" {
		kept := cases[:0]
		for _, c := range cases {
			for _, part := range strings.Split(only, ",") {
				if strings.Contains(c.name, part) {
					kept = append(kept, c)
					break
				}
			}
		}
		cases = kept
	}
	// the skyline only where it ends in a few minutes and fits
	const skylineMaxWork, skylineMaxMB = 1e12, 4000 // (the matrix and its copy: twice that)
	t.Logf("%-13s %8s %12s | %9s %9s %8s | %8s %8s %8s %8s %6s %9s | %8s %8s | %s",
		"model", "eqs", "profile", "sky MB", "sky fact", "sky sol",
		"mu anal", "mu fact", "mu sol", "mu MB", "order", "diff", "neg sky", "neg mu", "spd (sym 1)")
	for _, c := range cases {
		runtime.GC()
		debug.FreeOSMemory()
		m, err := ParseJSON([]byte(c.model))
		if err != nil {
			t.Fatal(c.name, err)
		}
		s := newSystem(m)
		if err := s.number(context.Background(), Options{MaxMemoryMB: 1 << 30}); err != nil {
			t.Fatal(c.name, err)
		}
		rhs := s.staticRHS()
		a := s.k
		n := a.n
		rows, cols, values := skylineEntries(a)
		w := work(a.first)
		line := fmt.Sprintf("%-13s %8d %12d |", c.name, n, len(a.v))

		// the skyline
		var xs []float64
		if mb := float64(len(a.v)) * 8 / (1 << 20); w <= skylineMaxWork && mb <= skylineMaxMB {
			k := a.clone()
			begin := time.Now()
			if _, err := k.factorise(context.Background()); err != nil {
				t.Fatal(c.name, err)
			}
			factor := time.Since(begin)
			xs = append([]float64(nil), rhs...)
			begin = time.Now()
			k.solve(xs)
			line += fmt.Sprintf(" %9.0f %8.2fs %7.3fs |", mb, factor.Seconds(), time.Since(begin).Seconds())
			k = nil
		} else {
			line += fmt.Sprintf(" %9.0f %9s %8s |", mb, fmt.Sprintf("(%.0e)", w), "-")
		}
		runtime.GC()

		// MUMPS, symmetric (also indefinite, as in Newton): LDLᵀ with pivoting
		mu := newMumps(n, rows, cols, values, 2)
		begin := time.Now()
		if err := mu.analyse(); err != nil {
			t.Fatal(c.name, err)
		}
		analysis := time.Since(begin)
		begin = time.Now()
		if err := mu.factorise(); err != nil {
			t.Fatal(c.name, err)
		}
		factor := time.Since(begin)
		xm := append([]float64(nil), rhs...)
		begin = time.Now()
		if err := mu.solve(xm); err != nil {
			t.Fatal(c.name, err)
		}
		solve := time.Since(begin)
		used, _ := mu.memoryMB()
		orders := map[int]string{0: "AMD", 2: "AMF", 3: "SCOTCH", 4: "PORD", 5: "METIS", 6: "QAMD"}
		diff := "-"
		if xs != nil {
			big, d := 0.0, 0.0
			for i := range xs {
				big, d = math.Max(big, math.Abs(xs[i])), math.Max(d, math.Abs(xs[i]-xm[i]))
			}
			diff = fmt.Sprintf("%.1e", d/big)
		} else { // against A·x = b
			r := residual(a, xm, rhs)
			big, d := 0.0, 0.0
			for i := range r {
				big, d = math.Max(big, math.Abs(rhs[i])), math.Max(d, math.Abs(r[i]))
			}
			diff = fmt.Sprintf("r %.0e", d/big)
		}
		line += fmt.Sprintf(" %7.2fs %7.2fs %7.3fs %8d %6s %9s |", analysis.Seconds(), factor.Seconds(), solve.Seconds(), used, orders[mu.infog(7)], diff)

		// the negative pivots of A − σ·I, σ a hundredth of the mean diagonal (with the same analysis)
		mean := 0.0
		for j := range n {
			mean += a.diag(j)
		}
		sigma := mean / float64(n) / 100
		shifted := append([]float64(nil), values...)
		for k := range shifted {
			if rows[k] == cols[k] {
				shifted[k] -= sigma
			}
		}
		copy(mu.values(), shifted)
		negSky := "-"
		if xs != nil {
			k := a.clone()
			for j := range n {
				k.v[k.start[j+1]-1] -= sigma
			}
			if neg, err := k.factorise(context.Background()); err == nil {
				negSky = fmt.Sprint(neg)
			} else {
				negSky = "err"
			}
		}
		negMu := "err"
		if err := mu.factorise(); err == nil {
			negMu = fmt.Sprint(mu.negative())
		}
		mu.free()
		line += fmt.Sprintf(" %8s %8s |", negSky, negMu)

		// MUMPS positive definite: LLᵀ
		spd := newMumps(n, rows, cols, values, 1)
		begin = time.Now()
		if err := spd.analyse(); err != nil {
			t.Fatal(c.name, err)
		}
		if err := spd.factorise(); err != nil {
			t.Fatal(c.name, err)
		}
		used, _ = spd.memoryMB()
		line += fmt.Sprintf(" %.2fs %d MB", time.Since(begin).Seconds(), used)
		spd.free()
		t.Log(line)
	}
}

// skylineEntries are the entries of the upper triangle that are not zero, from 0.
func skylineEntries(s *skyline[float64]) (rows, cols []int32, values []float64) {
	for j := range s.n {
		f := s.first[j]
		for k, v := range s.column(j) {
			if v != 0 {
				rows, cols, values = append(rows, int32(f+k)), append(cols, int32(j)), append(values, v)
			}
		}
	}
	return rows, cols, values
}
