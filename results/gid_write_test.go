package results

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/osi4iot/fem_go_lib/fem"
)

// What fem.WriteGiD writes, read back: the meshes, the states and the results of each kind of element.
func TestFemWriteGiD(t *testing.T) {
	frame := `{"problem":"structural","elemType":"FRAME3D","nodes":[[0,0,0],[0,0,3],[4,0,3],[4,0,0]],"elements":[[0,1],[1,2],[2,3]],
		"materials":{"m":{"E":2.1e11,"nu":0.3,"rho":7850}},"sections":{"s":{"A":0.01,"Iz":1e-5,"Iy":2e-5,"J":1e-5}},
		"supports":[{"nodes":[0,3],"fix":"fixed"}],"loads":[{"nodes":1,"fx":1e4},{"nodes":2,"fz":-2e4}],"analysis":`
	shell := `{"problem":"structural","elemType":"SHELL3D","nodes":[[0,0,0],[1,0,0],[1,1,0],[0,1,0],[2,0,0],[2,1,0]],
		"elements":[[0,1,2],[0,2,3],[1,4,5],[1,5,2]],"materials":{"m":{"E":2.1e11,"nu":0.3}},"sections":{"s":{"t":0.01}},
		"supports":[{"nodes":[0,3],"fix":"fixed"}],"loads":[{"nodes":[4,5],"fz":-100}],"analysis":{"type":"static"}}`
	brick := `{"problem":"structural","mesh":{"brick":{"lx":1,"ly":1,"lz":4,"nx":2,"ny":2,"nz":4,"elemType":"HEXA8"}},
		"materials":{"m":{"E":2.1e11,"nu":0.3,"rho":7850}},"properties":[{"elements":"all","material":"m"}],
		"supports":[{"nodes":"bottom","fix":"fixed"}],"loads":[{"nodes":"top","fx":2e5}],"analysis":{"type":"static"}}`
	for _, c := range []struct {
		name, model, states string
		want                []string
		numbered            bool // with the numbers of a mesh of GiD, not from 1
	}{
		{"frame", frame + `{"type":"static"}}`, "Static", []string{"Disp_X", "Reactions_X", "M_Reactions", "Axial_Force", "Shear_Y", "Shear_Z", "Torsion", "Bending_Moment_Y", "Bending_Moment_Z"}, false},
		{"modes", frame + `{"type":"modal","modes":3}}`, "Mode_1 Mode_2 Mode_3", []string{"Disp_X", "Disp_Magnitude"}, false},
		{"transient", frame + `{"type":"transient","dt":0.01,"steps":20},"output":{"fields":[0.1,0.2]}}`, "", []string{"Disp_X", "Axial_Force", "Bending_Moment_Z"}, false},
		{"shell", shell, "Static", []string{"Disp_Z", "Shell_Nx'", "Shell_N1", "Shell_Mx'", "Shell_M2", "Shell_Qx'", "Shell_Top_Von_Mises", "Reactions"}, false},
		{"plane", `{"problem":"structural","mesh":{"rect":{"lx":2,"ly":0.5,"nx":4,"ny":2,"elemType":"QU08"}},"planeType":"planeStress",
			"materials":{"m":{"E":2.1e11,"nu":0.3}},"sections":{"s":{"t":0.1}},"properties":[{"elements":"all","material":"m","section":"s"}],
			"supports":[{"nodes":"left","fix":"fixed"}],"loads":[{"nodes":"right","fy":-1e3}],"analysis":{"type":"static"}}`,
			"Static", []string{"Disp_Y", "Reactions_X"}, false},
		{"brick", brick, "Static", []string{"Disp_X", "Stress_Sx", "Stress_Tzx", "Von_Mises", "Stress_S1", "Reactions_Y"}, false},
		{"frame numbered", frame + `{"type":"static"}}`, "Static", []string{"Disp_X", "Reactions_X", "Bending_Moment_Z"}, true},
		{"shell numbered", shell, "Static", []string{"Disp_Z", "Shell_Mx'", "Reactions"}, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			m, err := fem.ParseJSON([]byte(c.model))
			if err != nil {
				t.Fatal(err)
			}
			r, err := fem.Solve(context.Background(), m, fem.Options{})
			if err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			msh, res := filepath.Join(dir, "a.post.msh"), filepath.Join(dir, "a.post.res")
			fm, err := os.Create(msh)
			if err != nil {
				t.Fatal(err)
			}
			fr, err := os.Create(res)
			if err != nil {
				t.Fatal(err)
			}
			var nodes, elements []int
			if c.numbered {
				for i := range m.Nodes {
					nodes = append(nodes, 10*i+3)
				}
				var given struct{ Elements []any }
				if err := json.Unmarshal([]byte(c.model), &given); err != nil {
					t.Fatal(err)
				}
				for k := range given.Elements {
					elements = append(elements, 100+7*k)
				}
			}
			if err := fem.WriteGiDNumbered(m, r, fm, fr, nodes, elements); err != nil {
				t.Fatal(err)
			}
			fm.Close()
			fr.Close()
			if err := NewFemResultsProcessor(dir, "a.post.res", "today").ProcessGiDFiles(msh, res); err != nil {
				t.Fatal(err)
			}
			raw, err := os.ReadFile(filepath.Join(dir, FemManifest))
			if err != nil {
				t.Fatal(err)
			}
			var got testManifest
			if err := json.Unmarshal(raw, &got); err != nil {
				t.Fatal(err)
			}
			var names, states []string
			for _, f := range got.ResultFields {
				names = append(names, f.ResultName)
			}
			for _, s := range got.States {
				states = append(states, s.Name)
			}
			if slices.Contains(names, "Von_Mises_2") {
				t.Errorf("von Mises twice: %v", names)
			}
			for _, w := range c.want {
				if !slices.Contains(names, w) {
					t.Errorf("no %s in %v", w, names)
				}
			}
			if c.states != "" && strings.Join(states, " ") != c.states {
				t.Errorf("states %v, sequences %+v", states, got.Sequences)
			}
			if c.name == "transient" && (len(got.Sequences) != 1 || got.NumberOfSteps != 2) {
				t.Errorf("sequences %+v, %d steps", got.Sequences, got.NumberOfSteps)
			}
			for _, w := range got.Warnings {
				t.Log("warning:", w)
			}
		})
	}
}
