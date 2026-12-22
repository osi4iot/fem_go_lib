package fem

import (
	"context"
	"strings"
	"testing"
	"time"
)

// The progress of a calculation: what is analysed, the equations, each load step or time step, and the end.
func TestProgress(t *testing.T) {
	every := progressEvery
	progressEvery = 0 // every step
	defer func() { progressEvery = every }()
	for name, c := range map[string]struct {
		model string
		want  []string
	}{
		"arc length": {`{"problem":"structural","elemType":"TRUSS2D","nodes":[[0,0],[2,0.5]],"elements":[[0,1]],
			"materials":{"m":{"E":1e3}},"sections":{"s":{"A":1}},"supports":[{"nodes":0,"fix":"pinned"},{"nodes":1,"fix":["ux"]}],
			"loads":[{"nodes":1,"fy":-20}],"analysis":{"type":"static","geometry":"nonlinear","control":"arcLength","increments":20,"maxSteps":3,
			"monitor":{"node":1,"dof":"uy"}}}`,
			[]string{"static analysis (structural, geometry nonlinear), 2D: 2 nodes, 1 elements", "equations", "iterations, residual",
				"uy of node 1", "the path stops at load"}},
		"load steps": {`{"problem":"structural","elemType":"FRAME2D","nodes":[[0,0],[0,1]],"elements":[[0,1]],
			"materials":{"m":{"E":1e4}},"sections":{"s":{"A":100,"Iz":1e-4}},"supports":[{"nodes":0,"fix":"fixed"}],
			"loads":[{"nodes":1,"fx":0.5}],"analysis":{"type":"static","geometry":"nonlinear","increments":4}}`,
			[]string{"Load 0.25: ", "Load 1: ", "largest displacement", "solved in"}},
		"nonlinear transient": {`{"problem":"structural","elemType":"FRAME2D","nodes":[[0,0],[0,1]],"elements":[[0,1]],
			"materials":{"m":{"E":1e4,"rho":0.01}},"sections":{"s":{"A":100,"Iz":1e-4}},"supports":[{"nodes":0,"fix":"fixed"}],
			"loads":[{"nodes":1,"fx":0.002}],"analysis":{"type":"transient","geometry":"nonlinear","dt":0.01,"steps":5}}`,
			[]string{"5 time steps of 0.01 s, energy-conserving", "time step 1/5: t = 0.01 s", "time step 5/5: t = 0.05 s"}},
		"imperfection": {`{"problem":"structural","elemType":"FRAME2D","nodes":[[0,0],[0,0.5],[0,1]],"elements":[[0,1],[1,2]],
			"elementSets":{"top":[1]},"materials":{"m":{"E":1e4}},"sections":{"s":{"A":1,"Iz":1e-4}},
			"supports":[{"nodes":0,"fix":"pinned"},{"nodes":2,"fix":["ux"]}],"loads":[{"nodes":2,"fy":-1}],
			"analysis":{"type":"static","geometry":"nonlinear","increments":2,"imperfection":{"mode":1,"amplitude":0.003,"elements":"top"}}}`,
			[]string{"imperfection: first the linear buckling", "imperfection: mode 1 (buckling factor ", "largest translation 0.003 on 1 elements",
				"imperfection: the static analysis starts from the imperfect geometry", "Load 1: "}},
		"transient": {`{"problem":"structural","elemType":"FRAME2D","nodes":[[0,0],[0,1]],"elements":[[0,1]],
			"materials":{"m":{"E":1e4,"rho":0.01}},"sections":{"s":{"A":100,"Iz":1e-4}},"supports":[{"nodes":0,"fix":"fixed"}],
			"loads":[{"nodes":1,"fx":0.002}],"analysis":{"type":"transient","dt":0.01,"steps":4}}`,
			[]string{"4 time steps of 0.01 s", "time step 4/4: t = 0.04 s"}},
	} {
		m, err := ParseJSON([]byte(c.model))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		var log strings.Builder
		if _, err := Solve(context.Background(), m, Options{Log: &log}); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		for _, w := range c.want {
			if !strings.Contains(log.String(), w) {
				t.Errorf("%s: no %q in\n%s", name, w, log.String())
			}
		}
	}
}

// The lines of the steps come at most every progressEvery, and the last one is written.
func TestProgressThrottle(t *testing.T) {
	var log strings.Builder
	p := &progress{w: &log, begin: time.Now()}
	p.logf("start")
	for i := 1; i <= 1000; i++ {
		p.stepCount("time step", i, 1000, "")
	}
	p.flush()
	lines := strings.Split(strings.TrimSpace(log.String()), "\n")
	if len(lines) != 2 || !strings.HasSuffix(lines[1], "time step 1000/1000") {
		t.Errorf("%q", lines)
	}
	var none *progress
	none.logf("nothing") // a nil progress writes nothing
}

// The times are written in the unit of their value as rounded: never "60 s", "3 min 60 s" or "1e+03 ms".
func TestSeconds(t *testing.T) {
	for _, c := range []struct {
		t    float64
		want string
	}{
		{5e-6, "5 µs"}, {0.0009996, "1 ms"}, {0.0761, "76.1 ms"}, {0.9996, "1 s"}, {3.23, "3.23 s"}, {59.4, "59.4 s"},
		{59.97, "1 min 0 s"}, {62.4, "1 min 2 s"}, {239.6, "4 min 0 s"}, {303, "5 min 3 s"},
	} {
		if got := Seconds(c.t); got != c.want {
			t.Errorf("Seconds(%g) = %q, want %q", c.t, got, c.want)
		}
	}
}
