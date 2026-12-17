package fem

import (
	"context"
	"fmt"
	"math"
	"strings"
	"testing"
)

// a simply supported beam of 10 m with its weight, and a truck of two axles that crosses it
func movingBeam(loads, cases, superposition string) string {
	return fmt.Sprintf(`{"problem":"structural","elemType":"FRAME2D","nodes":[[0,0],[5,0],[10,0]],"elements":[[0,1],[1,2]],
	"materials":{"steel":{"E":2.1e11,"rho":7850}},"sections":{"s":{"A":0.01,"Iz":1e-4,"hy":0.3}},
	"supports":[{"nodes":0,"fix":{"ux":0,"uy":0}},{"nodes":2,"fix":{"uy":0}}],
	"loads":[{"elements":"all","qy":-2000,"case":"G"}%s],"loadCases":{"G":{"type":"permanent"}%s}}`, loads, cases) + "\x00" + superposition
}

func viewMoving(t *testing.T, model string) *fakeViewer {
	t.Helper()
	parts := strings.SplitN(model, "\x00", 2)
	return view(t, parts[0], parts[1])
}

const (
	truckValues = `[-4, 0, 2.5, 5, 7.5, 10, 14]`
	truckPath   = `{"name":"truck","label":"Truck","parameter":"x_truck","units":"m","values":` + truckValues + `,
		"path":[[0,0],[10,0]],"loads":[{"fy":-100000},{"offset":-4,"fy":-50000}]}`
)

func TestMovingLoad(t *testing.T) {
	f := viewMoving(t, movingBeam("", "", `{"superposition":{"moving":[`+truckPath+`],
		"combinations":[{"name":"ULS","factors":{"G":1.35,"truck":1.5}}],"envelope":{"combinations":["ULS"]},"show":"ULS"}}`))
	m := f.Results.Metadata
	// a state for each value with an axle on the beam: -4 has none
	names := []string{}
	for _, s := range m.States {
		names = append(names, s.Name)
	}
	if got := strings.Join(names, " "); got != "G truck_2 truck_3 truck_4 truck_5 truck_6 truck_7" {
		t.Fatalf("states %s", got)
	}
	if m.States[3].Label != "Truck, x_truck = 5 m" {
		t.Errorf("label %q", m.States[3].Label)
	}
	if len(m.Parameters) != 1 || m.Parameters[0] != (StudyParameter{Name: "x_truck", Units: "m", Default: -4}) {
		t.Errorf("parameters %+v", m.Parameters)
	}
	if len(m.Histories) != 1 {
		t.Fatalf("histories %+v", m.Histories)
	}
	h := m.Histories[0]
	if h.Name != "truck" || h.Axis != "parameter" || h.Parameter != "x_truck" || h.Units != "m" || fmt.Sprint(h.States) != "[2 3 4 5 6 7]" || len(h.Coefficients) != 7 {
		t.Fatalf("history %+v", h)
	}
	if fmt.Sprint(h.Coefficients[0]) != "[0 0 0 0 0 0]" || fmt.Sprint(h.Coefficients[3]) != "[0 0 1 0 0 0]" {
		t.Errorf("coefficients %v", h.Coefficients)
	}
	if m.DefaultCombination != "ULS" || m.Animation != nil {
		t.Errorf("default %q, animation %v", m.DefaultCombination, m.Animation)
	}

	// at x = 5 the front axle is at the middle and the other at 1 m from the support
	k := f.index(t, "fem_mesh")
	middle := -1
	for v, p := range f.pos[k] {
		if math.Abs(p[0]-5) < 1e-9 {
			middle = v
		}
	}
	EI, L := 2.1e11*1e-4, 10.0
	want := 1e5*L*L*L/(48*EI) + 5e4*1*5*(L*L-25-1)/(6*L*EI)
	near(t, "deflection", -f.field(k, middle, "Disp_Y", f.mix(t, map[string]float64{"truck": 1}, 3)), want, 1e-3)

	// as the same cases given one by one
	var loads, cases, list []string
	for i, x := range []float64{0, 2.5, 5, 7.5, 10, 14} {
		name := fmt.Sprintf("p%d", i+1)
		for _, a := range [][2]float64{{0, -1e5}, {-4, -5e4}} {
			if at := x + a[0]; at >= 0 && at <= 10 {
				loads = append(loads, fmt.Sprintf(`{"point":[%g,0],"fy":%g,"case":"%s"}`, at, a[1], name))
			}
		}
		cases, list = append(cases, fmt.Sprintf(`"%s":{"group":"truck"}`, name)), append(list, `"`+name+`"`)
	}
	g := viewMoving(t, movingBeam(","+strings.Join(loads, ","), ","+strings.Join(cases, ","), `{"superposition":{"moving":[{"name":"truck","parameter":"x_truck","units":"m",
		"values":`+truckValues+`,"cases":["",`+strings.Join(list, ",")+`]}],"show":"truck"}}`))
	if fmt.Sprint(g.Results.Metadata.Histories[0].Coefficients) != fmt.Sprint(h.Coefficients) || g.Results.Metadata.DefaultCombination != "truck" {
		t.Errorf("by cases %+v", g.Results.Metadata.Histories[0])
	}
	for frame := range h.Values {
		q := f.mix(t, map[string]float64{"G": 1.35, "truck": 1.5}, frame)
		r := g.mix(t, map[string]float64{"G": 1.35, "truck": 1.5}, frame)
		for _, field := range []string{"Disp_Y", "Bending_Moment_Z"} {
			for mesh, name := range f.names {
				if f.Results.MeshResults[mesh].ResultFields[field].ModalValues == nil || strings.Contains(name, "loads") {
					continue
				}
				o := g.index(t, name)
				for v := range f.pos[mesh] {
					near(t, fmt.Sprintf("%s at %d of %s, frame %d", field, v, name, frame), f.field(mesh, v, field, q), g.field(o, v, field, r), 1e-6)
				}
			}
		}
	}

	// what is shown is the truck at its value by default, off the beam; the envelope, the least and greatest over its values
	n := len(m.States)
	if q := f.Results.MeshResults[k].ResultFields["Disp_Y"].DefaultModalValues; q[0] != 1.35 || q[1] != 0 {
		t.Errorf("shown %v", q)
	}
	for _, c := range []struct{ mesh, field string }{{"fem_mesh", "Disp_Y"}, {"fem_mesh_Mz", "Bending_Moment_Z"}} {
		k := f.index(t, c.mesh)
		for v := range f.pos[k] {
			lo, hi := math.Inf(1), math.Inf(-1)
			for frame := range h.Values {
				x := f.field(k, v, c.field, f.mix(t, map[string]float64{"G": 1.35, "truck": 1.5}, frame))
				lo, hi = math.Min(lo, x), math.Max(hi, x)
			}
			tol := 1e-6 * math.Max(1e-9, math.Abs(hi)+math.Abs(lo))
			near(t, c.field+" min", f.field(k, v, c.field, f.only(n+1)), lo, tol)
			near(t, c.field+" max", f.field(k, v, c.field, f.only(n+2)), hi, tol)
		}
	}
}

// Two trucks over the same cases are two variables: the envelope adds up the extremes of each.
func TestMovingLoadsTwo(t *testing.T) {
	second := strings.NewReplacer(`"truck"`, `"truck_b"`, `"x_truck"`, `"x_truck_b"`).Replace(truckPath)
	f := viewMoving(t, movingBeam("", "", `{"superposition":{"moving":[`+truckPath+`,`+second+`],
		"combinations":[{"name":"both","factors":{"truck":1,"truck_b":1}}],"envelope":true}}`))
	m := f.Results.Metadata
	if len(m.Histories) != 2 || len(m.Parameters) != 2 || m.Histories[1].Parameter != "x_truck_b" || len(m.States) != 1+6+6 {
		t.Fatalf("%d states, histories %+v", len(m.States), m.Histories)
	}
	k := f.index(t, "fem_mesh")
	n := len(m.States)
	for v := range f.pos[k] {
		lo, hi := math.Inf(1), math.Inf(-1)
		for a := range m.Histories[0].Values {
			for b := range m.Histories[1].Values {
				q := f.mix(t, map[string]float64{"truck": 1}, a)
				for s, x := range f.mix(t, map[string]float64{"truck_b": 1}, b) {
					q[s] += x
				}
				x := f.field(k, v, "Disp_Y", q)
				lo, hi = math.Min(lo, x), math.Max(hi, x)
			}
		}
		tol := 1e-6 * math.Max(1e-9, math.Abs(hi)+math.Abs(lo))
		near(t, "min", f.field(k, v, "Disp_Y", f.only(n+1)), lo, tol)
		near(t, "max", f.field(k, v, "Disp_Y", f.only(n+2)), hi, tol)
	}
}

func TestMovingLoadErrors(t *testing.T) {
	cases := `,{"point":[2,0],"fy":-1000,"case":"P1"},{"point":[4,0],"fy":-1000,"case":"P2"}`
	export := func(model, options string) error {
		m, err := ParseJSON([]byte(model))
		if err != nil {
			t.Fatal(err)
		}
		_, err = ExportViewer(context.Background(), m, Options{}, jsonValue(t, options))
		return err
	}
	with := func(moving string) string { return `{"superposition":{"moving":[` + moving + `]}}` }
	beam := strings.SplitN(movingBeam(cases, "", ""), "\x00", 2)[0]
	for options, want := range map[string]string{
		with(`{"name":"t","values":[0,1],"cases":["P1","P2"]}`):                                                                                             "parameter: is required",
		with(`{"name":"t","parameter":"x","values":[1,0],"cases":["P1","P2"]}`):                                                                             "from the least to the greatest",
		with(`{"name":"t","parameter":"x","values":[0,1],"cases":["P1"]}`):                                                                                  "one for each value",
		with(`{"name":"t","parameter":"x","values":[0,1],"cases":["P1","P3"]}`):                                                                             `no load case "P3"`,
		with(`{"name":"t","parameter":"x","values":[0,1],"cases":["",""]}`):                                                                                 "nothing acts",
		with(`{"name":"t","parameter":"x","values":[0,1],"cases":["P1","P2"],"path":[[0,0],[1,0]]}`):                                                        "one or the other",
		with(`{"name":"t","parameter":"x","values":[0,1]}`):                                                                                                 "cases: is required",
		with(`{"name":"t","parameter":"x","values":[0,1],"path":[[0,0],[10,0]]}`):                                                                           "loads: is required",
		with(`{"name":"t","parameter":"x","values":[0,1],"path":[[0,0,0],[10,0,0]],"loads":[{"fy":1}]}`):                                                    "of 2 coordinates",
		with(`{"name":"t","parameter":"x","values":[0,1],"path":[[0,0],[10,0]],"loads":[{"fx":0}]}`):                                                        "a force or a moment",
		with(`{"name":"t","parameter":"x","values":[20,30],"path":[[0,0],[10,0]],"loads":[{"fy":1}]}`):                                                      "nothing acts",
		with(`{"name":"P","parameter":"x","values":[0,1],"path":[[0,0],[10,0]],"loads":[{"fy":1}]}`):                                                        `has a load case "P_1"`,
		with(`{"name":"t","parameter":"x","values":[0,1],"path":[[0,3],[10,3]],"loads":[{"fy":1}]}`):                                                        "moving[0].loads: at 0:",
		with(`{"name":"t","parameter":"x","values":[0,1],"cases":["P1","P2"]},{"name":"u","parameter":"x","units":"m","values":[0,1],"cases":["P1","P2"]}`): "other units",
		with(`{"name":"G","parameter":"x","values":[0,1],"cases":["P1","P2"]}`):                                                                             "is a load case of the model",
	} {
		model := beam
		if strings.Contains(options, `"name":"P"`) {
			model = strings.Replace(beam, `"P1"`, `"P_1"`, 1)
		}
		if err := export(model, options); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", options, err, want)
		}
	}
}
