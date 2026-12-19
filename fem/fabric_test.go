package fem

import (
	"bytes"
	"context"
	"math"
	"math/rand"
	"strings"
	"testing"
)

// Membranes, cables and prestress among the bars of a static analysis with geometry nonlinear (fabric.go).

func fabricAnalysis(extra map[string]any) map[string]any {
	a := map[string]any{"type": "static", "geometry": "nonlinear", "tolerance": 1e-9}
	for k, v := range extra {
		a[k] = v
	}
	return a
}

func isNear(t *testing.T, what string, got, want, tol float64) {
	t.Helper()
	if math.IsNaN(got) || math.Abs(got-want) > tol*math.Abs(want) {
		t.Errorf("%s: %.8g, not %.8g", what, got, want)
	}
}

// A prestressed cable with a load across its middle: 2·T·sin θ = P, T = (N₀ + EA·ε)·l/L, ε = tan²θ/2.
func TestCablePrestress(t *testing.T) {
	const EA, N0, P = 1e5, 3000.0, 1000.0
	model := func(loads ...any) map[string]any {
		return map[string]any{
			"problem": "structural", "elemType": "CABLE3D",
			"nodes":      [][]float64{{0, 0, 0}, {1, 0, 0}, {2, 0, 0}},
			"elements":   [][]int{{0, 1}, {1, 2}},
			"materials":  map[string]any{"steel": map[string]any{"E": EA, "alpha": 1e-5}},
			"sections":   map[string]any{"c": map[string]any{"A": 1}},
			"properties": []any{map[string]any{"elements": "all", "prestress": N0}},
			"supports":   []any{map[string]any{"nodes": []int{0, 2}, "fix": "pinned"}},
			"loads":      loads, "analysis": fabricAnalysis(nil),
		}
	}
	r := solveMap(t, model(map[string]any{"nodes": 1, "fz": -P}))
	lo, hi := 0.0, 1.0 // the sag w: 2·(N₀ + EA·w²/2)·w = P
	for range 200 {
		if w := (lo + hi) / 2; 2*(N0+EA*w*w/2)*w > P {
			hi = w
		} else {
			lo = w
		}
	}
	isNear(t, "sag", -r.Nodes["uz"][1], lo, 1e-7)
	isNear(t, "N", r.Elements.N[0][0], (N0+EA*lo*lo/2)*math.Hypot(1, lo), 1e-7)
	isNear(t, "strain", *r.Elements.Strain[0], lo*lo/2, 1e-6)
	isNear(t, "reaction", r.Reactions["fz"]["0"], P/2, 1e-7)
	if r.Summary.Equilibrium > 1e-8 {
		t.Errorf("equilibrium error %g", r.Summary.Equilibrium)
	}
	// the prestress alone: it stays, and does not move
	r = solveMap(t, model())
	isNear(t, "N alone", r.Elements.N[0][0], N0, 1e-12)
	if u := r.Summary.Max["uz"].Value; u != 0 {
		t.Errorf("it moves %g", u)
	}
	// warmer, it loses EA·α·ΔT; much warmer it is slack
	r = solveMap(t, model(map[string]any{"elements": "all", "dT": 1000}))
	isNear(t, "N warm", r.Elements.N[0][0], N0-EA*1e-5*1000, 1e-9)
	r = solveMap(t, model(map[string]any{"elements": "all", "dT": 4000}))
	if r.Elements.N[0][0] != 0 || r.Summary.Membrane.SlackCables != 2 {
		t.Errorf("slack: N = %g, %d slack cables", r.Elements.N[0][0], r.Summary.Membrane.SlackCables)
	}
}

// A stay between a wall and the top of a column: the column bends and the cable loses tension, N₀ − EA·d/L = 3·EI·d/h³.
func TestCableAgainstColumn(t *testing.T) {
	const EA, EI, N0, L, h = 2e7, 5e6, 1000.0, 5.0, 3.0
	r := solveMap(t, map[string]any{
		"problem": "structural", "elemType": "FRAME3D",
		"nodes":     [][]float64{{0, 0, 0}, {0, 0, h}, {L, 0, h}},
		"elements":  [][]int{{0, 1}, {1, 2}},
		"materials": map[string]any{"steel": map[string]any{"E": 2e11}},
		"sections": map[string]any{"col": map[string]any{"A": 1e-2, "Iy": EI / 2e11, "Iz": EI / 2e11, "J": EI / 2e11},
			"stay": map[string]any{"A": EA / 2e11}},
		"properties": []any{map[string]any{"elements": []int{0}, "section": "col"},
			map[string]any{"elements": []int{1}, "elemType": "CABLE3D", "section": "stay", "prestress": N0}},
		"supports": []any{map[string]any{"nodes": 0, "fix": "fixed"}, map[string]any{"nodes": 2, "fix": "pinned"}},
		"analysis": fabricAnalysis(nil),
	})
	d := N0 / (EA/L + 3*EI/(h*h*h))
	isNear(t, "movement", r.Nodes["ux"][1], d, 1e-4)
	isNear(t, "N", r.Elements.N[1][0], N0-EA*d/L, 1e-4)
	isNear(t, "M at the foot", math.Abs(r.Summary.Max["My"].Value)+math.Abs(r.Summary.Max["Mz"].Value), (N0-EA*d/L)*h, 1e-3)
}

// Two crossed cables that brace a frame: the one that the wind shortens is slack.
func TestCableBraces(t *testing.T) {
	model := func(typ string, extra map[string]any) map[string]any {
		brace := map[string]any{"elements": []int{3, 4}, "elemType": typ, "section": "brace"}
		for k, v := range extra {
			brace[k] = v
		}
		return map[string]any{
			"problem": "structural", "elemType": "FRAME3D",
			"nodes":      [][]float64{{0, 0, 0}, {0, 0, 3}, {4, 0, 3}, {4, 0, 0}},
			"elements":   [][]int{{0, 1}, {1, 2}, {2, 3}, {0, 2}, {3, 1}},
			"materials":  map[string]any{"steel": map[string]any{"E": 2e11}},
			"sections":   map[string]any{"f": map[string]any{"shape": map[string]any{"tube": []float64{0.1, 0.005}}}, "brace": map[string]any{"A": 2e-4}},
			"properties": []any{map[string]any{"elements": []int{0, 1, 2}, "section": "f"}, brace},
			"supports":   []any{map[string]any{"nodes": []int{0, 3}, "fix": "fixed"}},
			"loads":      []any{map[string]any{"nodes": 1, "fx": 2e4}},
			"analysis":   fabricAnalysis(nil),
		}
	}
	a, b := solveMap(t, model("CABLE3D", nil)), solveMap(t, model("TRUSS3D", map[string]any{"only": "tension"}))
	isNear(t, "ux, as the one-way truss", a.Nodes["ux"][1], b.Nodes["ux"][1], 2e-3) // (the trace of stiffness of the slack one)
	if a.Elements.N[4][0] != 0 || a.Elements.N[3][0] <= 0 || a.Summary.Membrane.SlackCables != 1 {
		t.Errorf("N = %g and %g, %d slack", a.Elements.N[3][0], a.Elements.N[4][0], a.Summary.Membrane.SlackCables)
	}
	// prestressed, both work: the frame is nearly twice as stiff
	c := solveMap(t, model("CABLE3D", map[string]any{"prestress": 3e4}))
	if c.Elements.N[4][0] <= 0 || c.Nodes["ux"][1] > 0.6*a.Nodes["ux"][1] {
		t.Errorf("prestressed: N = %g, ux = %g (%g without)", c.Elements.N[4][0], c.Nodes["ux"][1], a.Nodes["ux"][1])
	}
}

// disc is a round membrane of radius 1 in n rings, its edge the last 6·n nodes.
func disc(n int) (nodes [][]float64, elements [][]int, edge []int) {
	nodes = [][]float64{{0, 0, 0}}
	first := []int{0, 1}
	for r := 1; r <= n; r++ {
		for i := range 6 * r {
			a := 2 * math.Pi * float64(i) / float64(6*r)
			nodes = append(nodes, []float64{float64(r) / float64(n) * math.Cos(a), float64(r) / float64(n) * math.Sin(a), 0})
		}
		first = append(first, len(nodes))
	}
	at := func(r, i int) int {
		if r == 0 {
			return 0
		}
		return first[r] + i%(6*r)
	}
	for r := 1; r <= n; r++ {
		for s := range 6 {
			for i := range r {
				elements = append(elements, []int{at(r-1, s*(r-1)+i), at(r, s*r+i), at(r, s*r+i+1)})
				if i < r-1 {
					elements = append(elements, []int{at(r-1, s*(r-1)+i), at(r, s*r+i+1), at(r-1, s*(r-1)+i+1)})
				}
			}
		}
	}
	for i := range 6 * n {
		edge = append(edge, at(n, i))
	}
	return nodes, elements, edge
}

// A round drum under a small pressure: w₀ = p·R²/(4·N), and N does not change.
func TestMembranePrestress(t *testing.T) {
	nodes, elements, edge := disc(12)
	model := func(load map[string]any) map[string]any {
		return map[string]any{
			"problem": "structural", "elemType": "MEMBRANE3", "nodes": nodes, "elements": elements,
			"materials":  map[string]any{"pvc": map[string]any{"E": 1e9, "nu": 0.3, "rho": 1000, "alpha": 1e-5}},
			"sections":   map[string]any{"m": map[string]any{"t": 1e-3}},
			"properties": []any{map[string]any{"elements": "all", "prestress": 5000}},
			"supports":   []any{map[string]any{"nodes": edge, "fix": "pinned"}},
			"loads":      []any{load}, "analysis": fabricAnalysis(nil),
		}
	}
	const p, area = 10.0, math.Pi
	mesh := 0.0 // of the polygon
	for _, e := range elements {
		a, b, c := nodes[e[0]], nodes[e[1]], nodes[e[2]]
		mesh += ((b[0]-a[0])*(c[1]-a[1]) - (c[0]-a[0])*(b[1]-a[1])) / 2
	}
	for name, load := range map[string]map[string]any{
		"pressure": {"elements": "all", "p": p}, "follower": {"elements": "all", "p": p, "follower": true},
		"qz": {"elements": "all", "qz": p}, "weight": {"gravity": []float64{0, 0, 10}},
	} {
		r := solveMap(t, model(load))
		isNear(t, name+": w", r.Nodes["uz"][0], p/(4*5000), 5e-3)
		isNear(t, name+": N1", *r.Membranes.N1[0], 5000, 1e-3)
		isNear(t, name+": reaction", r.Summary.Reactions["fz"], -p*mesh, 1e-6)
	}
	r := solveMap(t, model(map[string]any{"elements": "all", "dT": 100})) // E·t/(1 − ν)·α·ΔT less
	isNear(t, "N2 warm", *r.Membranes.N2[7], 5000-1e6/0.7*1e-3, 1e-6)
	r = solveMap(t, model(map[string]any{"elements": "all", "dT": 1000}))
	if r.Summary.Membrane.SlackArea < 0.999 {
		t.Errorf("much warmer it is slack: %+v", *r.Summary.Membrane)
	}
}

// Without bars nor prestress it is the membrane analysis: a fabric held by three corners under its weight and a pull,
// part of it wrinkled.
func TestMembraneAsMembraneAnalysis(t *testing.T) {
	const n = 6
	var nodes [][]float64
	var elements [][]int
	for j := range n + 1 {
		for i := range n + 1 {
			x, y := float64(i)/n, float64(j)/n
			nodes = append(nodes, []float64{x, y, 0.3 * x * y})
		}
	}
	for j := range n {
		for i := range n {
			a := j*(n+1) + i
			elements = append(elements, []int{a, a + 1, a + n + 2}, []int{a, a + n + 2, a + n + 1})
		}
	}
	model := func(analysis map[string]any, mat map[string]any) map[string]any {
		return map[string]any{
			"problem": "structural", "elemType": "MEMBRANE3", "nodes": nodes, "elements": elements,
			"materials": map[string]any{"pvc": mat}, "sections": map[string]any{"m": map[string]any{"t": 1e-3}},
			"properties": []any{map[string]any{"elements": "all", "orientation": []float64{1, 0.5, 0}}},
			"supports":   []any{map[string]any{"nodes": []int{0, n, (n+1)*(n+1) - 1 - n}, "fix": "pinned"}},
			"loads": []any{map[string]any{"elements": "all", "p": 200.0, "follower": true},
				map[string]any{"nodes": (n+1)*(n+1) - 1, "fx": 400.0, "fy": 400.0, "fz": 100.0}},
			"analysis": analysis,
		}
	}
	own := solveMap(t, model(map[string]any{"type": "membrane", "tolerance": 1e-11}, map[string]any{"E1": 1e9, "E2": 6e8, "nu": 0.3, "G": 5e7, "rho": 1000}))
	a := fabricAnalysis(nil)
	mat := map[string]any{"E": 1e9, "E2": 6e8, "nu": 0.3, "G": 5e7, "rho": 1000}
	r := solveMap(t, model(a, mat))
	if !r.Convergence.Converged {
		t.Fatal("no convergence")
	}
	if own.Summary.Membrane.WrinkledArea == 0 {
		t.Error("the test wants some of it wrinkled")
	}
	for _, name := range []string{"ux", "uy", "uz"} {
		for i, v := range own.Nodes[name] {
			if math.Abs(v-r.Nodes[name][i]) > 1e-8 {
				t.Fatalf("%s of node %d: %g, and %g in the membrane analysis", name, i, r.Nodes[name][i], v)
			}
		}
	}
	isNear(t, "N1", r.Summary.Max["N1"].Value, own.Summary.Max["N1"].Value, 1e-4)
	isNear(t, "wrinkled", r.Summary.Membrane.WrinkledArea, own.Summary.Membrane.WrinkledArea, 1e-9)
}

// The tangents against differences of the forces, taut and wrinkled; and the forces, the derivative of the energy: their
// tangent is symmetric.
func TestFabricTangent(t *testing.T) {
	m, err := Parse(roundTrip(t, map[string]any{
		"problem": "structural", "elemType": "MEMBRANE3",
		"nodes":     [][]float64{{0, 0, 0}, {1, 0.1, 0.2}, {0.2, 0.9, -0.1}, {1.3, 1, 0.5}},
		"elements":  [][]int{{0, 1, 2}, {1, 3}},
		"materials": map[string]any{"pvc": map[string]any{"E": 1e6, "E2": 6e5, "nu": 0.3, "G": 1e5, "alpha": 1e-5}, "rope": map[string]any{"E": 1e6}},
		"sections":  map[string]any{"m": map[string]any{"t": 1e-3, "A": 1e-3}},
		"properties": []any{map[string]any{"elements": []int{0}, "material": "pvc", "prestress": []float64{20, 10}},
			map[string]any{"elements": []int{1}, "elemType": "CABLE3D", "material": "rope", "prestress": 5}},
		"supports": []any{map[string]any{"nodes": 0, "fix": "pinned"}},
		"analysis": fabricAnalysis(nil),
	}))
	if err != nil {
		t.Fatal(err)
	}
	s := newSystem(m)
	if err := s.number(context.Background(), Options{}); err != nil {
		t.Fatal(err)
	}
	s.staticRHS()
	p := s.newGeoProblem()
	c, cable := p.membranes[0], p.trusses[0]
	rnd := rand.New(rand.NewSource(3))
	states := map[int8]int{}
	for range 60 {
		for d := range p.u {
			p.u[d] = 0.08 * rnd.NormFloat64()
		}
		p.membrane(c, 1)
		if h := c.S[0] + c.S[1]; c.state == 2 || c.state == 1 && h < 1 {
			continue // (the trace of compression is left out of the tangent)
		}
		states[c.state]++
		k := p.membraneTangent(c)
		big := 0.0
		for _, v := range k {
			big = math.Max(big, math.Abs(v))
		}
		for j, d := range c.dofs() {
			const h = 1e-6
			u := p.u[d]
			p.u[d] = u + h
			fp := p.membrane(c, 1)
			p.u[d] = u - h
			fm := p.membrane(c, 1)
			p.u[d] = u
			for i := range 9 {
				if got, want := k[i*9+j], (fp[i]-fm[i])/(2*h); math.Abs(got-want) > 4e-3*big {
					t.Fatalf("state %d: k[%d][%d] = %g, not %g (the largest %g)", c.state, i, j, got, want, big)
				}
			}
		}
		p.membrane(c, 1)
		var kt [36]float64
		if p.truss(cable, 1, &kt); cable.N == 0 {
			continue
		}
		for j, d := range trussDofs(cable) {
			const h = 1e-6
			u := p.u[d]
			p.u[d] = u + h
			fp := p.truss(cable, 1, nil)
			p.u[d] = u - h
			fm := p.truss(cable, 1, nil)
			p.u[d] = u
			for i := range 6 {
				if got, want := kt[i*6+j], (fp[i]-fm[i])/(2*h); math.Abs(got-want) > 1e-5*cable.ea {
					t.Fatalf("cable: k[%d][%d] = %g, not %g", i, j, got, want)
				}
			}
		}
	}
	if states[0] < 3 || states[1] < 3 {
		t.Errorf("the states tried: %v", states)
	}
}

// A sail between four masts with stays, under its prestress and the wind: all together, its results in the viewer and
// in GiD.
func sail() map[string]any {
	const n = 8
	var nodes [][]float64
	var fabric [][]int
	for j := range n + 1 {
		for i := range n + 1 {
			x, y := 2*float64(i)/n-1, 2*float64(j)/n-1
			nodes = append(nodes, []float64{5 * x, 5 * y, 4 + x*y})
		}
	}
	for j := range n {
		for i := range n {
			a := j*(n+1) + i
			fabric = append(fabric, []int{a, a + 1, a + n + 2}, []int{a, a + n + 2, a + n + 1})
		}
	}
	elements := append([][]int{}, fabric...)
	var edges, masts, stays, feet, anchors, skin []int
	for k := range fabric {
		skin = append(skin, k)
	}
	add := func(list *[]int, a, b int) {
		*list = append(*list, len(elements))
		elements = append(elements, []int{a, b})
	}
	for i := range n {
		add(&edges, i, i+1)
		add(&edges, n*(n+1)+i, n*(n+1)+i+1)
		add(&edges, i*(n+1), (i+1)*(n+1))
		add(&edges, i*(n+1)+n, (i+1)*(n+1)+n)
	}
	for _, c := range []int{0, n, n * (n + 1), (n+1)*(n+1) - 1} {
		x := nodes[c]
		foot := len(nodes)
		nodes = append(nodes, []float64{x[0], x[1], 0}, []float64{1.6 * x[0], x[1], 0}, []float64{x[0], 1.6 * x[1], 0})
		feet, anchors = append(feet, foot), append(anchors, foot+1, foot+2)
		add(&masts, foot, c)
		add(&stays, c, foot+1)
		add(&stays, c, foot+2)
	}
	return map[string]any{
		"problem": "structural", "elemType": "MEMBRANE3", "nodes": nodes, "elements": elements,
		"elementSets": map[string]any{"fabric": skin, "edges": edges, "masts": masts, "stays": stays},
		"materials":   map[string]any{"pvc": map[string]any{"E": 8e8, "nu": 0.3, "rho": 1200}, "steel": map[string]any{"E": 1.6e11, "rho": 7850}},
		"sections": map[string]any{"skin": map[string]any{"t": 1e-3}, "rope": map[string]any{"A": 2e-4},
			"mast": map[string]any{"shape": map[string]any{"tube": []float64{0.15, 0.006}}}},
		"properties": []any{map[string]any{"elements": "fabric", "material": "pvc", "section": "skin", "prestress": 2000},
			map[string]any{"elements": "edges", "elemType": "CABLE3D", "material": "steel", "section": "rope", "prestress": 12000},
			map[string]any{"elements": "stays", "elemType": "CABLE3D", "material": "steel", "section": "rope", "prestress": 10000},
			map[string]any{"elements": "masts", "elemType": "FRAME3D", "material": "steel", "section": "mast"}},
		"supports": []any{map[string]any{"nodes": feet, "fix": []string{"ux", "uy", "uz", "rz"}}, map[string]any{"nodes": anchors, "fix": "pinned"}},
		"loads":    []any{map[string]any{"gravity": []float64{0, 0, -9.81}, "fixed": true}, map[string]any{"elements": "fabric", "p": 400, "follower": true}},
		"analysis": fabricAnalysis(map[string]any{"increments": 4}),
	}
}

func TestSail(t *testing.T) {
	m, err := Parse(roundTrip(t, sail()))
	if err != nil {
		t.Fatal(err)
	}
	r, err := Solve(context.Background(), m, Options{LoadSteps: true})
	if err != nil {
		t.Fatal(err)
	}
	if !r.Convergence.Converged || r.Summary.Equilibrium > 1e-7 {
		t.Fatalf("converged %v, equilibrium %g: %v", r.Convergence.Converged, r.Summary.Equilibrium, r.Warnings)
	}
	if len(r.LoadSteps) != 4 || r.LoadSteps[0].Membranes == nil {
		t.Errorf("%d load steps", len(r.LoadSteps))
	}
	// the weight is there, whole, and the wind
	if w := r.Summary.Applied["fz"]; w == 0 || math.Abs(w+r.Summary.Reactions["fz"]) > 1e-4*math.Abs(w) {
		t.Errorf("applied %g, reactions %g", w, r.Summary.Reactions["fz"])
	}
	out, err := ExportViewer(context.Background(), m, Options{}, map[string]any{"name": "sail"})
	if err != nil {
		t.Fatal(err)
	}
	fields := map[string]bool{}
	for _, f := range out.Results.Metadata.ResultFields {
		fields[f.ResultName] = true
	}
	for _, f := range []string{"Disp_X", "Membrane_N1", "Membrane_State", "Axial_Force"} {
		if !fields[f] {
			t.Errorf("the viewer has no %s (%v)", f, fields)
		}
	}
	var msh, res bytes.Buffer
	if err := WriteGiD(m, r, &msh, &res); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.String(), "Membranes//N1") || !strings.Contains(msh.String(), "MEMBRANE3") {
		t.Error("GiD has no membranes")
	}
}

// The end is the same however many the load steps, and whether the weight is fixed or not.
func TestSailSteps(t *testing.T) {
	a := solveMap(t, sail())
	one := sail()
	one["analysis"] = fabricAnalysis(nil)
	delete(one["loads"].([]any)[0].(map[string]any), "fixed")
	b := solveMap(t, one)
	for i := range a.Nodes["uz"] {
		if d := math.Abs(a.Nodes["uz"][i] - b.Nodes["uz"][i]); d > 1e-6 {
			t.Fatalf("uz of node %d: %g and %g", i, a.Nodes["uz"][i], b.Nodes["uz"][i])
		}
	}
}

func TestFabricRefused(t *testing.T) {
	for want, change := range map[string]func(map[string]any){
		"static analysis with geometry nonlinear": func(m map[string]any) { m["analysis"] = map[string]any{"type": "static"} },
		"takes no only":            func(m map[string]any) { prop(m, 1)["only"] = "tension" },
		"must be a tension":        func(m map[string]any) { prop(m, 1)["prestress"] = -5 },
		"is a number":              func(m map[string]any) { prop(m, 1)["prestress"] = []float64{1, 2} },
		"takes no prestress":       func(m map[string]any) { prop(m, 3)["prestress"] = 5 },
		"only frames and shells":   func(m map[string]any) { m["loads"] = []any{map[string]any{"nodes": 40, "fx": 1, "follower": true}} },
		"which only takes uniform": func(m map[string]any) { m["loads"] = []any{map[string]any{"elements": "fabric", "mx": 1}} },
	} {
		m := sail()
		change(m)
		if _, err := Parse(roundTrip(t, m)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v", want, err)
		}
	}
}

func prop(m map[string]any, i int) map[string]any { return m["properties"].([]any)[i].(map[string]any) }

// A prestressed cable of forty pieces whose end comes nearer than its length: every piece goes slack on the way, and it
// ends hanging in the catenary, free length = 2a·sinh(D/2a), with a fiftieth of the tension it had.
func TestCableHangs(t *testing.T) {
	const n, S, N0, EA, w = 40, 40.0, 1e5, 1e8, 60.0
	nodes, elements := [][]float64{}, [][]int{}
	for i := range n + 1 {
		nodes = append(nodes, []float64{S * float64(i) / n, 0, 0})
		if i > 0 {
			elements = append(elements, []int{i - 1, i})
		}
	}
	r := solveMap(t, map[string]any{
		"problem": "structural", "elemType": "CABLE3D", "nodes": nodes, "elements": elements,
		"materials":  map[string]any{"steel": map[string]any{"E": EA, "rho": w}},
		"sections":   map[string]any{"c": map[string]any{"A": 1}},
		"properties": []any{map[string]any{"elements": "all", "prestress": N0}},
		"supports": []any{map[string]any{"nodes": 0, "fix": "pinned"},
			map[string]any{"nodes": n, "fix": map[string]any{"ux": -2, "uy": 0, "uz": 0}}},
		"loads":    []any{map[string]any{"elements": "all", "gravity": []float64{0, 0, -1}}},
		"analysis": fabricAnalysis(map[string]any{"maxIterations": 300}),
	})
	if !r.Convergence.Converged {
		t.Fatalf("it does not converge: %+v", r.Convergence)
	}
	D, free := S-2, S*math.Sqrt(1-2*N0/EA) // its length without tension
	lo, hi := 1.0, 1000.0
	for range 200 {
		if a := (lo + hi) / 2; 2*a*math.Sinh(D/2/a) > free {
			lo = a
		} else {
			hi = a
		}
	}
	isNear(t, "sag", -r.Nodes["uz"][n/2], lo*(math.Cosh(D/2/lo)-1), 3e-3)
	isNear(t, "tension", r.Elements.N[n/2][0], w*lo, 3e-3)
	t.Logf("%d iterations", r.Convergence.Iterations)
}
