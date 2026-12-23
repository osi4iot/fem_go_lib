package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/osi4iot/fem_go_lib/geoset"
)

const windJob = `{"kind": "wind",
 "wind": {"nx": 20, "ny": 12, "dx": 25, "elevation": %ELEV%, "roughness": 0.1, "layers": 10, "heights": [2.5, 10],
   "times": [{"t": 0, "stations": [{"x": 100, "y": 100, "speed": 6, "direction": 270}]},
             {"t": 3600, "stations": [{"x": 100, "y": 100, "speed": 9, "direction": 250}]}],
   "probes": [{"name": "crest", "x": 237.5, "y": 137.5}]},
 "geo": {"name": "wind", "start": "2026-12-23T06:00:00Z", "source": "test",
   "grid": {"crs": "EPSG:25830", "origin": [725005, 4372005], "dx": 25, "dy": 25, "nx": 20, "ny": 12},
   "bounds": [-0.4, 39.4, -0.39, 39.41], "corners": [[-0.4, 39.4], [-0.39, 39.4], [-0.39, 39.41], [-0.4, 39.41]]}}`

func TestJobWind(t *testing.T) {
	dir := jobFolder(t, strings.Replace(windJob, "%ELEV%", valley(), 1), false)
	code, out, errs := femgo(t, "job", dir)
	if code != 0 {
		t.Fatalf("%d %q %q", code, out, errs)
	}
	list := jobEvents(t, out)
	last := list[len(list)-1]
	var files []string
	for _, f := range last["files"].([]any) {
		files = append(files, f.(string))
	}
	if last["event"] != "done" || !slices.Contains(files, "geo/wind/manifest.json") || !slices.Contains(files, resultFile) {
		t.Fatalf("the last event: %v", last)
	}
	var res windResult
	data, _ := os.ReadFile(filepath.Join(dir, jobOut, resultFile))
	if err := json.Unmarshal(data, &res); err != nil {
		t.Fatal(err)
	}
	if len(res.Times) != 2 || len(res.Probes) != 1 || len(res.Probes[0].Speed) != 2 || res.Probes[0].Speed[1][1] <= res.Probes[0].Speed[0][1] || res.MaxSpeed[0] <= 0 {
		t.Fatalf("result %+v", res)
	}
	var m geoset.Manifest
	data, _ = os.ReadFile(filepath.Join(dir, jobOut, "geo/wind/manifest.json"))
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	if len(m.Times) != 2 || m.Times[1] != "2026-12-23T07:00:00Z" || len(m.Variables) != 2 || m.Variables[0].Name != "wind_2_5m" || m.Ranges["wind_10m.u"][1] <= 0 {
		t.Fatalf("manifest %+v", m)
	}
}

func TestJobWindRefused(t *testing.T) {
	job := strings.Replace(windJob, "%ELEV%", valley(), 1)
	cases := map[string]string{
		"no geo":         `{"kind": "wind", "wind": {"nx": 1}}`,
		"flood too":      `{"kind": "wind", "wind": {"nx": 1}, "flood": {}, "geo": {}}`,
		"wind elsewhere": `{"kind": "flood", "flood": {"nx": 1}, "wind": {}, "geo": {}}`,
		"other grid":     strings.Replace(job, `"dy": 25, "nx": 20`, `"dy": 25, "nx": 21`, 1),
		"same second":    strings.Replace(job, `{"t": 3600,`, `{"t": 0.4,`, 1),
	}
	for name, input := range cases {
		code, out, _ := femgo(t, "job", jobFolder(t, input, false))
		list := jobEvents(t, out)
		if code != 1 || list[len(list)-1]["model"] != true {
			t.Errorf("%s: %d %s", name, code, out)
		}
	}
}
