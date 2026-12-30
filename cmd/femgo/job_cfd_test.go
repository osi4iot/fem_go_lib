package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/osi4iot/fem_go_lib/cfd"
)

const cfdJob = `{"kind": "cfd_wind",
 "cfd": {"cases": {"buildings": [{"name": "Nave", "footprint": [[0, 0], [30, 0], [30, 20], [0, 20]], "height": 10}],
   "grid": {"x0": 725000, "y0": 4372000, "dx": 5, "nx": 12, "ny": 10}, "directions": 4, "maxCells": 100000},
   "times": [{"t": 0, "speed": 6, "direction": 270}, {"t": 3600, "speed": 4, "direction": 0}],
   "probes": [{"name": "puerta", "x": 725010, "y": 4372010}]},
 "geo": {"name": "cfd_wind", "start": "2026-12-23T06:00:00Z", "source": "test",
   "grid": {"crs": "EPSG:25830", "origin": [725000, 4372000], "dx": 5, "dy": 5, "nx": 12, "ny": 10},
   "bounds": [-0.4, 39.4, -0.39, 39.41], "corners": [[-0.4, 39.4], [-0.39, 39.4], [-0.39, 39.41], [-0.4, 39.41]]}}`

// uniformFoam plays OpenFOAM: 1 m/s along +x of each case at every point
func uniformFoam(ctx context.Context, dir string, log io.Writer, tool string, args ...string) error {
	if tool != "simpleFoam" {
		return nil
	}
	fmt.Fprintln(log, "SIMPLE solution converged in 50 iterations")
	points, err := os.ReadFile(filepath.Join(dir, "system", "points"))
	if err != nil {
		return err
	}
	out := filepath.Join(dir, "postProcessing", "gridSample", "50")
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	var b strings.Builder
	for line := range strings.SplitSeq(string(points), "\n") {
		if line = strings.Trim(strings.TrimSpace(line), "()"); strings.Count(line, " ") == 2 {
			b.WriteString(line + " 0.04 1 0 0\n")
		}
	}
	return os.WriteFile(filepath.Join(out, "grid_k_U.xy"), []byte(b.String()), 0o644)
}

// A job cfd_wind whose cases are all in its cache (as the runner leaves them): it only mixes them, without OpenFOAM
func TestJobCfdFromCache(t *testing.T) {
	dir := jobFolder(t, cfdJob, false)
	var spec struct {
		Cfd cfd.Model `json:"cfd"`
	}
	if err := json.Unmarshal([]byte(cfdJob), &spec); err != nil {
		t.Fatal(err)
	}
	if _, err := cfd.Run(context.Background(), &spec.Cfd, cfd.Options{Command: uniformFoam, Cache: filepath.Join(dir, jobCache)}); err != nil {
		t.Fatal(err)
	}
	code, out, errs := femgo(t, "job", "-key", dir)
	m := spec.Cfd
	m.Cases.Defaults()
	if list := jobEvents(t, out); code != 0 || len(list) != 1 || list[0]["key"] != m.Cases.Hash() {
		t.Fatalf("%d %q %q", code, out, errs)
	}
	code, out, errs = femgo(t, "job", dir)
	if code != 0 {
		t.Fatalf("%d %q %q", code, out, errs)
	}
	list := jobEvents(t, out)
	last := list[len(list)-1]
	var files []string
	for _, f := range last["files"].([]any) {
		files = append(files, f.(string))
	}
	if last["event"] != "done" || !slices.Contains(files, "geo/cfd_wind/manifest.json") || len(eventsOf(list, "case")) != 0 {
		t.Fatalf("%v", list)
	}
	data, err := os.ReadFile(filepath.Join(dir, jobOut, resultFile))
	if err != nil {
		t.Fatal(err)
	}
	var r cfdResult
	if err := json.Unmarshal(data, &r); err != nil {
		t.Fatal(err)
	}
	if len(r.Cases) != 4 || r.Start != "2026-12-23T06:00:00Z" || !r.Cases[0].Cached || *r.Probes[0].Speed[0][1] != 6 || *r.Probes[0].Direction[1][0] != 0 || r.MaxSpeed[0] != 6 {
		t.Fatalf("%s", data)
	}
	// without OpenFOAM and without the cases: it says so
	other := strings.Replace(cfdJob, `"directions": 4`, `"directions": 6`, 1)
	t.Setenv("PATH", t.TempDir())
	code, out, _ = femgo(t, "job", jobFolder(t, other, false))
	if list := jobEvents(t, out); code == 0 || !strings.Contains(fmt.Sprint(list[len(list)-1]["error"]), "blockMesh failed") {
		t.Fatalf("%d %v", code, list)
	}
}

// A job of comfort: the climate instead of the times, a geo set of the classes
func TestJobCfdComfort(t *testing.T) {
	job := strings.Replace(cfdJob, `"times": [{"t": 0, "speed": 6, "direction": 270}, {"t": 3600, "speed": 4, "direction": 0}],`,
		`"times": [], "comfort": {"criteria": "nen8100", "roughness": 0.3, "bin": 1, "hours": [[10, 10, 10, 10, 10, 10, 10, 10, 10, 10]]},`, 1)
	job = strings.Replace(job, `"name": "cfd_wind"`, `"name": "cfd_comfort"`, 1)
	dir := jobFolder(t, job, false)
	var spec struct {
		Cfd cfd.Model `json:"cfd"`
	}
	if err := json.Unmarshal([]byte(job), &spec); err != nil {
		t.Fatal(err)
	}
	if _, err := cfd.Run(context.Background(), &spec.Cfd, cfd.Options{Command: uniformFoam, Cache: filepath.Join(dir, jobCache)}); err != nil {
		t.Fatal(err)
	}
	code, out, errs := femgo(t, "job", dir)
	if code != 0 {
		t.Fatalf("%d %q %q", code, out, errs)
	}
	data, err := os.ReadFile(filepath.Join(dir, jobOut, resultFile))
	if err != nil {
		t.Fatal(err)
	}
	var r cfdResult
	if err := json.Unmarshal(data, &r); err != nil {
		t.Fatal(err)
	}
	// 1 m/s for 1 m/s everywhere, the speeds of the climate even from 0 to 10 m/s: half the time above 5 m/s (E)
	c := r.Comfort
	if c == nil || c.Criteria != "nen8100" || c.Factor != 1 || len(c.Probes) != 1 || *c.Probes[0].Class[0] != 5 || *c.Probes[0].Over5[0] != 50 ||
		*c.Probes[0].Speed5[0] != 9.5 || c.Areas[0][4] != 1 || len(r.Times) != 0 || r.Sets[0] != "cfd_comfort" {
		t.Fatalf("%s", data)
	}
	manifest, err := os.ReadFile(filepath.Join(dir, jobOut, "geo", "cfd_comfort", "manifest.json"))
	if err != nil || !strings.Contains(string(manifest), `"comfort_1_75m"`) || !strings.Contains(string(manifest), `"over5_10m"`) {
		t.Fatalf("%v %s", err, manifest)
	}
}

func TestJobCfdRefused(t *testing.T) {
	cases := map[string]string{
		"no geo":      `{"kind": "cfd_wind", "cfd": {}}`,
		"wind too":    `{"kind": "cfd_wind", "cfd": {}, "wind": {}, "geo": {}}`,
		"cfd in wind": `{"kind": "wind", "wind": {}, "cfd": {}, "geo": {}}`,
		"other grid":  strings.Replace(cfdJob, `"dy": 5, "nx": 12`, `"dy": 5, "nx": 13`, 1),
		"too large":   strings.Replace(cfdJob, `"maxCells": 100000`, `"maxCells": 9000000`, 1),
		"no times":    strings.Replace(cfdJob, `"times": [{"t": 0, "speed": 6, "direction": 270}, {"t": 3600, "speed": 4, "direction": 0}]`, `"times": []`, 1),
	}
	for name, input := range cases {
		code, out, _ := femgo(t, "job", "-max-memory", "4096", jobFolder(t, input, false))
		list := jobEvents(t, out)
		if code != 1 || list[len(list)-1]["model"] != true {
			t.Errorf("%s: %d %v", name, code, list)
		}
	}
}

// The memory limits the steady cases calculated at a time, not the processes of a transient one
func TestCfdThreads(t *testing.T) {
	c := &cfd.Cases{MaxCells: 1_000_000} // 2200 MB
	if n := cfdThreads(c, 8, 7000); n != 3 {
		t.Errorf("steady: %d", n)
	}
	if n := cfdThreads(c, 8, 2300); n != 1 {
		t.Errorf("steady, a single one: %d", n)
	}
	c.Method = cfd.MethodLES
	if n := cfdThreads(c, 8, 2300); n != 8 {
		t.Errorf("transient: %d", n)
	}
}

// A job of the mesh of a direction runs the mesher and nothing else, and does not need the grid of a geo set.
// CFD_DOCKER=1 makes it with OpenFOAM in docker.
func TestJobCfdMesh(t *testing.T) {
	job := strings.Replace(cfdJob[:strings.Index(cfdJob, `"geo":`)], `"times"`, `"mesh": {"direction": 100}, "times"`, 1) + `"geo": {"name": "mesh"}}`
	// the building in the grid
	job = strings.Replace(job, "[[0, 0], [30, 0], [30, 20], [0, 20]]", "[[725010, 4372010], [725040, 4372010], [725040, 4372030], [725010, 4372030]]", 1)
	bin := t.TempDir()
	script := "#!/bin/sh\necho $1 >>" + bin + "/tools\n[ $1 = snappyHexMesh ] && { echo no mesher; exit 1; }\nexit 0\n"
	docker := os.Getenv("CFD_DOCKER") != ""
	if docker {
		script = "#!/bin/sh\necho $1 >>" + bin + "/tools\nexec docker run --rm --cpus=1 --memory=2g --memory-swap=2g -e HOME=/tmp -u $(id -u):$(id -g) -v $PWD:$PWD -w $PWD --entrypoint openfoam opencfd/openfoam-run:2606 \"$@\"\n"
	}
	if err := os.WriteFile(filepath.Join(bin, "openfoam"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	dir := jobFolder(t, job, false)
	code, out, _ := femgo(t, "job", "-max-memory", "4096", dir)
	list := jobEvents(t, out)
	last := list[len(list)-1]
	tools, _ := os.ReadFile(filepath.Join(bin, "tools"))
	if !docker {
		if code != 1 || !strings.Contains(fmt.Sprint(last["error"]), "no mesher") || string(tools) != "blockMesh\nsurfaceFeatureExtract\nsnappyHexMesh\n" {
			t.Fatalf("%d %v %s", code, last, tools)
		}
		return
	}
	if code != 0 || fmt.Sprint(last["files"]) != "[mesh.bin result.json]" || strings.Contains(string(tools), "simpleFoam") {
		t.Fatalf("%d %v %s", code, last, tools)
	}
	f, err := os.Open(filepath.Join(dir, "out", meshFile))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	mesh, err := cfd.ReadMesh(f)
	if err != nil || mesh.Direction != 90 || len(mesh.Parts) < 7 {
		t.Fatalf("%v %+v", err, mesh)
	}
	data, _ := os.ReadFile(filepath.Join(dir, "out", resultFile))
	t.Logf("%s", data)
}
