package main

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/klauspost/compress/zstd"

	"github.com/osi4iot/fem_go_lib/fem"
	"github.com/osi4iot/fem_go_lib/femmodel"
	"github.com/osi4iot/fem_go_lib/results"
)

// jobEvents are the events that femgo job wrote, in order.
func jobEvents(t *testing.T, out string) []map[string]any {
	t.Helper()
	var list []map[string]any
	for line := range strings.SplitSeq(strings.TrimSpace(out), "\n") {
		var e map[string]any
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			t.Fatalf("a line that is not an event: %q", line)
		}
		list = append(list, e)
	}
	return list
}

func jobFolder(t *testing.T, input string, compressed bool) string {
	t.Helper()
	dir := t.TempDir()
	name, data := jobInput, []byte(input)
	if compressed {
		z, err := zstd.NewWriter(nil)
		if err != nil {
			t.Fatal(err)
		}
		name, data = jobInputZstd, z.EncodeAll(data, nil)
	}
	if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestJobViewer(t *testing.T) {
	dir := jobFolder(t, `{"kind": "viewer", "model": `+cantilever+`}`, true)
	// what a job wrote before is replaced
	if err := os.MkdirAll(filepath.Join(dir, jobOut), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, jobOut, "old.txt"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, errs := femgo(t, "job", dir)
	if code != 0 {
		t.Fatalf("%d %q %q", code, out, errs)
	}
	list := jobEvents(t, out)
	last := list[len(list)-1]
	if last["event"] != "done" || last["set"] == "" {
		t.Fatalf("the last event: %v", last)
	}
	if list[0]["event"] != "log" {
		t.Errorf("the progress is not told: %v", list[0])
	}
	var files []string
	for _, f := range last["files"].([]any) {
		files = append(files, f.(string))
	}
	for _, want := range []string{modelFile, results.FemManifest, zipFile, resultFile} {
		if !slices.Contains(files, want) {
			t.Errorf("%s is not among the files %v", want, files)
		}
	}
	if slices.Contains(files, "old.txt") {
		t.Error("the files of before stayed")
	}
	set := last["set"].(string)
	if !slices.ContainsFunc(files, func(f string) bool { return strings.HasPrefix(f, set+"/") && strings.HasSuffix(f, ".parquet") }) {
		t.Errorf("no Parquet file of the set %s in %v", set, files)
	}
	for _, f := range files {
		if _, err := os.Stat(filepath.Join(dir, jobOut, filepath.FromSlash(f))); err != nil {
			t.Error(err)
		}
	}
}

// A model kept in two files, its mesh and its data, gives the same as the whole one.
func TestJobModelFiles(t *testing.T) {
	var model map[string]any
	if err := json.Unmarshal([]byte(cantilever), &model); err != nil {
		t.Fatal(err)
	}
	p, err := femmodel.Prepare(model, femmodel.JSON, nil, femmodel.Limits{MaxElements: 1000})
	if err != nil {
		t.Fatal(err)
	}
	apart := jobFolder(t, `{"kind": "viewer", "modelFiles": {"mesh": "mesh.json.gz", "data": "data.json.gz"}}`, true)
	for name, data := range map[string][]byte{"mesh.json.gz": p.Mesh, "data.json.gz": p.Data} {
		var b bytes.Buffer
		w := gzip.NewWriter(&b)
		_, _ = w.Write(data)
		_ = w.Close()
		if err := os.WriteFile(filepath.Join(apart, name), b.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	whole := jobFolder(t, `{"kind": "viewer", "model": `+cantilever+`}`, true)
	var sets [2]string
	for i, dir := range []string{whole, apart} {
		code, out, errs := femgo(t, "job", dir)
		if code != 0 {
			t.Fatalf("%d %q %q", code, out, errs)
		}
		list := jobEvents(t, out)
		sets[i], _ = list[len(list)-1]["set"].(string)
	}
	// (its name is that of the values in it)
	if sets[0] == "" || sets[0] != sets[1] {
		t.Errorf("the results %v", sets)
	}
	for _, input := range []string{
		`{"kind": "viewer", "model": {}, "modelFiles": {"mesh": "mesh.json.gz", "data": "data.json.gz"}}`,
		`{"kind": "viewer", "modelFiles": {"mesh": "../mesh.json.gz", "data": "data.json.gz"}}`,
		`{"kind": "viewer", "modelFiles": {"mesh": "mesh.json.gz"}}`,
		`{"kind": "reduced", "cases": [], "modelFiles": {"mesh": "mesh.json.gz", "data": "data.json.gz"}}`,
	} {
		if code, out, _ := femgo(t, "job", jobFolder(t, input, false)); code != 1 || !strings.Contains(out, `"failed"`) {
			t.Errorf("%s: %d %q", input, code, out)
		}
	}
}

// A model kept in files, with parameters: with the values of the job, and with those of a study.
func TestJobParameters(t *testing.T) {
	var model map[string]any
	if err := json.Unmarshal([]byte(cantilever), &model); err != nil {
		t.Fatal(err)
	}
	model["parameters"] = map[string]any{"P": map[string]any{"unit": "N", "default": -1000.0, "max": 0.0}}
	model["loads"] = []any{map[string]any{"nodes": "tip", "fy": "{{param.P}}"}}
	model["analysis"] = map[string]any{"type": "static"}
	p, err := femmodel.Prepare(model, femmodel.JSON, nil, femmodel.Limits{MaxElements: 1000})
	if err != nil || !p.Valid || p.Summary.Parameters["P"] == nil || !bytes.Contains(p.Data, []byte("{{param.P}}")) {
		t.Fatalf("%v %+v", err, p)
	}
	run := func(input string) (string, string) {
		t.Helper()
		dir := jobFolder(t, input, false)
		for name, data := range map[string][]byte{"mesh.json.gz": p.Mesh, "data.json.gz": p.Data} {
			var b bytes.Buffer
			w := gzip.NewWriter(&b)
			_, _ = w.Write(data)
			_ = w.Close()
			if err := os.WriteFile(filepath.Join(dir, name), b.Bytes(), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		_, out, _ := femgo(t, "job", dir)
		return dir, out
	}
	const files = `"modelFiles": {"mesh": "mesh.json.gz", "data": "data.json.gz"}`
	displacement := func(input string) float64 {
		t.Helper()
		dir, out := run(input)
		var r fem.Result
		data, err := os.ReadFile(filepath.Join(dir, jobOut, resultFile))
		if err != nil || json.Unmarshal(data, &r) != nil {
			t.Fatal(err, out)
		}
		return r.Nodes["uy"][2]
	}
	one, two := displacement(`{"kind": "solve", `+files+`}`), displacement(`{"kind": "solve", `+files+`, "parameters": {"P": -2000}}`)
	if one >= 0 || math.Abs(two/one-2) > 1e-9 {
		t.Errorf("twice the load: %g and %g", one, two)
	}
	if _, out := run(`{"kind": "solve", ` + files + `, "parameters": {"P": 5}}`); !strings.Contains(out, "greater than its maximum") {
		t.Errorf("a value out of its limits: %s", out)
	}
	if _, out := run(`{"kind": "reduced", "cases": [], "parameters": {"P": 5}}`); !strings.Contains(out, "parameters are of the model") {
		t.Errorf("the parameters of a reduced model: %s", out)
	}
	dir, out := run(`{"kind": "parametric", ` + files + `, "study": {"name": "load", "parameters": [{"name": "P", "units": "N", "default": -1000}], "families": [{"name": "loads", "grid": {"P": [-3000, -2000, -1000]}}]}}`)
	var points []fem.ParametricPoint
	data, err := os.ReadFile(filepath.Join(dir, jobOut, "points.json"))
	if err != nil || json.Unmarshal(data, &points) != nil || len(points) != 3 || points[0].Problem != "" {
		t.Errorf("the study: %v %+v %s", err, points, out)
	}
	var report fem.Report
	data, err = os.ReadFile(filepath.Join(dir, jobOut, reportFile))
	if err != nil || json.Unmarshal(data, &report) != nil || len(report.Points) != 3 {
		t.Fatalf("the report of the study: %v %s", err, data)
	}
	// "tip" is a set of the model: the greatest of the three is that of the first point, 3000 N
	low := report.Groups["tip"].Fields["uy"].Min
	if low.Point == nil || *low.Point != 0 || math.Abs(low.Value/one-3) > 1e-9 || report.Points[2].Groups["tip"].Fields["uy"].Min.Value != one {
		t.Errorf("the report of the study: %+v, %g", low, one)
	}
	dir, _ = run(`{"kind": "viewer", ` + files + `}`)
	report = fem.Report{}
	if data, err = os.ReadFile(filepath.Join(dir, jobOut, reportFile)); err != nil || json.Unmarshal(data, &report) != nil || report.Groups["tip"].Fields["uy"].Min.Value != one {
		t.Errorf("the report of a job viewer: %v %s", err, data)
	}
}

func TestJobSolve(t *testing.T) {
	dir := jobFolder(t, `{"kind": "solve", "model": `+cantilever+`, "maxMemoryMB": 100}`, false)
	code, out, errs := femgo(t, "job", dir)
	if code != 0 {
		t.Fatalf("%d %q %q", code, out, errs)
	}
	list := jobEvents(t, out)
	last := list[len(list)-1]
	if last["event"] != "done" || last["set"] != nil {
		t.Fatalf("the last event: %v", last)
	}
	if files := last["files"].([]any); len(files) != 2 || files[0] != reportFile || files[1] != resultFile {
		t.Fatalf("files %v", files)
	}
	data, err := os.ReadFile(filepath.Join(dir, jobOut, resultFile))
	if err != nil {
		t.Fatal(err)
	}
	var r struct {
		Modes []any `json:"modes"`
	}
	if err := json.Unmarshal(data, &r); err != nil || len(r.Modes) != 3 {
		t.Fatalf("%v: %d modes in %.200s", err, len(r.Modes), data)
	}
}

func TestJobFails(t *testing.T) {
	for _, c := range []struct {
		name, input string
		code        int
		model       bool
		message     string
	}{
		{"kind", `{"kind": "draw", "model": {}}`, 1, true, "kind must be one of viewer, solve, parametric, reduced"},
		{"no model", `{"kind": "solve"}`, 1, true, "has no model"},
		{"viewer options", `{"kind": "solve", "model": ` + cantilever + `, "viewer": {}}`, 1, true, "viewer is not for the kind solve"},
		{"study without points", `{"kind": "parametric", "study": {}}`, 1, true, "needs study and points"},
		{"study with a model", `{"kind": "parametric", "model": {}, "study": {}, "points": []}`, 1, true, "has no model, but"},
		{"no cases", `{"kind": "reduced"}`, 1, true, "needs cases"},
		{"points of a model", `{"kind": "viewer", "model": ` + cantilever + `, "points": []}`, 1, true, "are for parametric and reduced"},
		{"partials of a ROM", `{"kind": "reduced", "cases": [], "partials": true}`, 1, true, "partials are for parametric"},
		{"wrong study", `{"kind": "parametric", "study": {"parameters": []}, "points": []}`, 1, true, "families"},
		{"a point that fails", strings.Replace(studyInput(false, 1, 2), `"nodes": [[0, 0], [1, 0], [2, 0]]`, `"nodes": [[0, 0], [1, 0]]`, 1), 1, true, "points[0]"},
		{"wrong model", `{"kind": "solve", "model": {"problem": "structural"}}`, 1, true, "elemType"},
		{"not JSON", `{"kind": `, 1, true, "the input of the job"},
	} {
		t.Run(c.name, func(t *testing.T) {
			code, out, _ := femgo(t, "job", jobFolder(t, c.input, false))
			if code != c.code {
				t.Fatalf("status %d, want %d: %s", code, c.code, out)
			}
			list := jobEvents(t, out)
			last := list[len(list)-1]
			if last["event"] != "failed" || last["model"] != c.model || !strings.Contains(last["error"].(string), c.message) {
				t.Fatalf("the last event: %v", last)
			}
		})
	}
	// no input: not the model's fault
	code, out, _ := femgo(t, "job", t.TempDir())
	if list := jobEvents(t, out); code != 2 || list[0]["model"] != false || !strings.Contains(list[0]["error"].(string), "has neither") {
		t.Fatalf("%d %s", code, out)
	}
}

// a static cantilever with a load P at its tip: the model of a point of a study
func staticCantilever(p float64) string {
	return strings.Replace(strings.Replace(cantilever, `"analysis": { "type": "modal", "modes": 3 }`, `"analysis": { "type": "static" }`, 1),
		`"supports":`, fmt.Sprintf(`"loads": [{ "nodes": "tip", "fy": %g }], "supports":`, -p), 1)
}

func studyInput(partials bool, loads ...float64) string {
	var grid, points []string
	for _, p := range loads {
		grid = append(grid, fmt.Sprint(p))
		points = append(points, fmt.Sprintf(`{"parameters": {"P": %g}, "model": %s}`, p, staticCantilever(p)))
	}
	return fmt.Sprintf(`{"kind": "parametric", "partials": %v, "study": {"name": "load", "parameters": [{"name": "P", "units": "N"}],
		"families": [{"name": "f", "grid": {"P": [%s]}}]}, "points": [%s]}`, partials, strings.Join(grid, ", "), strings.Join(points, ", "))
}

func eventsOf(list []map[string]any, kind string) []map[string]any {
	var out []map[string]any
	for _, e := range list {
		if e["event"] == kind {
			out = append(out, e)
		}
	}
	return out
}

// A parametric model, point by point: a checkpoint each, the partial sets as the points double, and the whole set at
// the end. Started again in the same folder, it solves only the points without a checkpoint.
func TestJobParametric(t *testing.T) {
	dir := jobFolder(t, studyInput(true, 1000, 2000, 3000, 4000), true)
	code, out, errs := femgo(t, "job", "-partial-every", "0s", dir)
	if code != 0 {
		t.Fatalf("%d %q %q", code, out, errs)
	}
	list := jobEvents(t, out)
	points := eventsOf(list, "point")
	if len(points) != 4 || points[3]["done"] != 4.0 || points[3]["total"] != 4.0 || points[0]["file"] != "points/000000.ckpt" {
		t.Fatalf("points %v", points)
	}
	// 1, 2: the points double; 4 is the last, which comes whole
	partials := eventsOf(list, "partial")
	if len(partials) != 2 || partials[0]["folder"] != "partial/000001" || partials[1]["folder"] != "partial/000002" || partials[1]["done"] != 2.0 {
		t.Fatalf("partials %v", partials)
	}
	for _, p := range partials {
		for _, f := range p["files"].([]any) {
			if _, err := os.Stat(filepath.Join(dir, p["folder"].(string), f.(string))); err != nil {
				t.Error(err)
			}
		}
	}
	last := list[len(list)-1]
	if last["event"] != "done" {
		t.Fatalf("the last event: %v", last)
	}
	files := fmt.Sprint(last["files"])
	for _, want := range []string{modelFile, results.FemManifest, zipFile, "points.json"} {
		if !strings.Contains(files, want) {
			t.Errorf("%s is not among the files %v", want, files)
		}
	}
	var pts []struct{ Step *int }
	data, err := os.ReadFile(filepath.Join(dir, jobOut, "points.json"))
	if err != nil || json.Unmarshal(data, &pts) != nil || len(pts) != 4 || pts[3].Step == nil || *pts[3].Step != 3 {
		t.Fatalf("points.json %s %v", data, err)
	}
	manifest, err := os.ReadFile(filepath.Join(dir, jobOut, results.FemManifest))
	if err != nil {
		t.Fatal(err)
	}

	// again: everything restored, the same results
	code, out, errs = femgo(t, "job", dir)
	if code != 0 {
		t.Fatalf("%d %q %q", code, out, errs)
	}
	list = jobEvents(t, out)
	if r := eventsOf(list, "restored"); len(r) != 1 || r[0]["done"] != 4.0 || r[0]["refused"] != 0.0 || len(eventsOf(list, "point")) != 0 {
		t.Fatalf("restored %v, points %v", r, eventsOf(list, "point"))
	}
	if again, _ := os.ReadFile(filepath.Join(dir, jobOut, results.FemManifest)); string(again) != string(manifest) {
		t.Error("restored, the manifest differs")
	}
	if list[len(list)-1]["set"] != last["set"] {
		t.Errorf("restored, the set %v, want %v", list[len(list)-1]["set"], last["set"])
	}

	// a checkpoint lost and another broken: those two are solved again
	os.Remove(filepath.Join(dir, jobPoints, "000001.ckpt"))
	if err := os.WriteFile(filepath.Join(dir, jobPoints, "000002.ckpt"), []byte("broken"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, errs = femgo(t, "job", "-partial-every", "1h", dir)
	if code != 0 {
		t.Fatalf("%d %q %q", code, out, errs)
	}
	list = jobEvents(t, out)
	points = eventsOf(list, "point")
	if r := eventsOf(list, "restored"); len(r) != 1 || r[0]["done"] != 2.0 || r[0]["refused"] != 1.0 || len(points) != 2 || points[0]["index"] != 1.0 || points[1]["index"] != 2.0 {
		t.Fatalf("restored %v, points %v", r, points)
	}
	if len(eventsOf(list, "partial")) != 0 {
		t.Error("partial sets more often than asked")
	}
	if again, _ := os.ReadFile(filepath.Join(dir, jobOut, results.FemManifest)); string(again) != string(manifest) {
		t.Error("solved again in part, the manifest differs")
	}
}

// A reduced model: its fields and rom.json.
func TestJobReduced(t *testing.T) {
	var cases []string
	for _, p := range []float64{1000, 2000, 3000} {
		cases = append(cases, fmt.Sprintf(`{"parameters": {"P": %g}, "model": %s}`, p, staticCantilever(p)))
	}
	dir := jobFolder(t, `{"kind": "reduced", "cases": [`+strings.Join(cases, ", ")+`]}`, false)
	code, out, errs := femgo(t, "job", dir)
	if code != 0 {
		t.Fatalf("%d %q %q", code, out, errs)
	}
	list := jobEvents(t, out)
	if len(eventsOf(list, "point")) != 3 || list[len(list)-1]["event"] != "done" {
		t.Fatalf("events %v", list)
	}
	var rom struct{ States []string }
	data, err := os.ReadFile(filepath.Join(dir, jobOut, "rom.json"))
	if err != nil || json.Unmarshal(data, &rom) != nil || len(rom.States) == 0 {
		t.Fatalf("rom.json %s %v", data, err)
	}
}
