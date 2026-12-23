package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/apache/arrow/go/v14/arrow/memory"
	"github.com/apache/arrow/go/v14/parquet/file"
	"github.com/apache/arrow/go/v14/parquet/pqarrow"

	"github.com/osi4iot/fem_go_lib/hydro"
)

// a valley 20 × 12 cells of 10 m that falls towards the east, an inflow at its west and a free edge at the east
const floodJob = `{"kind": "flood",
 "flood": {"nx": 20, "ny": 12, "dx": 10, "elevation": %ELEV%, "manning": 0.04, "duration": 1800, "outputEvery": 600,
   "inflows": [{"i": 0, "j": 6, "name": "river", "hydrograph": [{"t": 0, "v": 2}, {"t": 900, "v": 8}, {"t": 1800, "v": 2}]}],
   "probes": [{"name": "inlet", "i": 0, "j": 6}],
   "boundaries": [{"side": "east", "kind": "free"}]},
 "geo": {"name": "flood", "start": "2026-12-22T10:00:00Z", "source": "test",
   "grid": {"crs": "EPSG:25830", "origin": [725005, 4372005], "dx": 10, "dy": 10, "nx": 20, "ny": 12},
   "bounds": [-0.4, 39.4, -0.39, 39.41], "corners": [[-0.4, 39.4], [-0.39, 39.4], [-0.39, 39.41], [-0.4, 39.41]]}}`

func valley() string {
	z := make([]float64, 20*12)
	for j := range 12 {
		for i := range 20 {
			// the bottom along j = 6, the sides rise; the whole falls 1 m towards the east
			d := float64(j - 6)
			z[j*20+i] = 10 - 0.05*float64(i) + 0.08*d*d
		}
	}
	data, _ := json.Marshal(z)
	return string(data)
}

func TestJobFlood(t *testing.T) {
	dir := jobFolder(t, strings.Replace(floodJob, "%ELEV%", valley(), 1), false)
	code, out, errs := femgo(t, "job", dir)
	if code != 0 {
		t.Fatalf("%d %q %q", code, out, errs)
	}
	list := jobEvents(t, out)
	last := list[len(list)-1]
	if last["event"] != "done" {
		t.Fatalf("the last event: %v", last)
	}
	var files []string
	for _, f := range last["files"].([]any) {
		files = append(files, f.(string))
	}
	for _, want := range []string{resultFile, "geo/flood/manifest.json", "geo/flood_max/manifest.json"} {
		if !slices.Contains(files, want) {
			t.Fatalf("%s is not in %v", want, files)
		}
	}
	var res floodResult
	data, _ := os.ReadFile(filepath.Join(dir, jobOut, resultFile))
	if err := json.Unmarshal(data, &res); err != nil {
		t.Fatal(err)
	}
	if len(res.Probes) != 1 || res.Probes[0].Name != "inlet" || res.Probes[0].MaxDepth <= 0 || res.Probes[0].Arrival < 0 || len(res.Probes[0].Depth) != len(res.Times) {
		t.Fatalf("probes %+v", res.Probes)
	}
	if len(res.Times) != 4 || res.MaxDepth <= 0 || res.FloodedCells == 0 || res.Balance.Inflow < 8000 || res.Balance.Left <= 0 {
		t.Fatalf("result %+v", res)
	}
	var m hydro.GeoManifest
	data, _ = os.ReadFile(filepath.Join(dir, jobOut, "geo/flood/manifest.json"))
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	if m.Format != "osi4iot-geo" || len(m.Times) != 4 || m.Times[1] != "2026-12-22T10:10:00Z" || len(m.Files) != 1 ||
		m.Ranges["depth"][1] <= 0 || m.Variables[1].Kind != "vector" || m.Issued != "2026-12-22T10:00:00Z" {
		t.Fatalf("manifest %+v", m)
	}
	// the Parquet file: a row group a time, a column a component, the cells in rows
	path := filepath.Join(dir, jobOut, "geo/flood", m.Path, m.Files[0].Name)
	pf, err := file.OpenParquetFile(path, false)
	if err != nil {
		t.Fatal(err)
	}
	defer pf.Close()
	if pf.NumRowGroups() != 4 || pf.NumRows() != 4*240 {
		t.Fatalf("%d row groups, %d rows", pf.NumRowGroups(), pf.NumRows())
	}
	reader, err := pqarrow.NewFileReader(pf, pqarrow.ArrowReadProperties{}, memory.DefaultAllocator)
	if err != nil {
		t.Fatal(err)
	}
	table, err := reader.ReadTable(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer table.Release()
	if table.Schema().Field(1).Name != "velocity.u" {
		t.Fatalf("schema %v", table.Schema())
	}
	var peaks hydro.GeoManifest
	data, _ = os.ReadFile(filepath.Join(dir, jobOut, "geo/flood_max/manifest.json"))
	if err := json.Unmarshal(data, &peaks); err != nil {
		t.Fatal(err)
	}
	if len(peaks.Times) != 1 || peaks.Ranges["arrival"][1] > 0.5 || peaks.Ranges["max_depth"][1] != res.MaxDepth && float32(peaks.Ranges["max_depth"][1]) != float32(res.MaxDepth) {
		t.Fatalf("max %+v, result %+v", peaks, res)
	}
}

func TestJobFloodRefused(t *testing.T) {
	cases := map[string]string{
		"no geo":          `{"kind": "flood", "flood": {"nx": 1}}`,
		"a model too":     `{"kind": "flood", "model": {}, "flood": {"nx": 1}, "geo": {}}`,
		"geo elsewhere":   `{"kind": "solve", "model": {}, "geo": {}}`,
		"other grid":      strings.Replace(strings.Replace(floodJob, "%ELEV%", valley(), 1), `"dy": 10, "nx": 20`, `"dy": 10, "nx": 21`, 1),
		"too many states": strings.Replace(strings.Replace(floodJob, "%ELEV%", valley(), 1), `"outputEvery": 600`, `"outputEvery": 10`, 1),
	}
	for name, input := range cases {
		code, out, _ := femgo(t, "job", jobFolder(t, input, false))
		list := jobEvents(t, out)
		if code != 1 || list[len(list)-1]["model"] != true {
			t.Errorf("%s: %d %s", name, code, out)
		}
	}
}
