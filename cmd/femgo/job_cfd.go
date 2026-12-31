package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"runtime"

	"github.com/osi4iot/fem_go_lib/cfd"
	"github.com/osi4iot/fem_go_lib/geoset"
)

// jobCache is the folder of a job cfd_wind with the cases already calculated (case_<ddd.d>.bin), which the runner
// fills before and where the new ones are written, each told by an event "case"
const jobCache = "cache"

// cfdResult is result.json of a job cfd_wind: the cases, the wind at the probes and the greatest speed (the cells are
// in the geo set)
type cfdResult struct {
	Hash     string            `json:"hash"`
	Start    string            `json:"start"`
	Times    []float64         `json:"times"`
	Heights  []float64         `json:"heights"`
	Cases    []cfd.CaseInfo    `json:"cases"`
	Probes   []cfd.ProbeResult `json:"probes"`
	MaxSpeed []float64         `json:"maxSpeed"`
	Warnings []string          `json:"warnings"`
	Sets     []string          `json:"sets"`
	// a job of comfort: the criteria, the share of the area in each class and the probes
	Comfort *cfd.ComfortResult `json:"comfort,omitempty"`
}

// meshFile is the mesh of a job cfd_wind with cfd.mesh (cfd.ReadMesh), whose result.json is a cfdMeshResult: it has no
// geo set and calculates nothing
const meshFile = "mesh.bin"

type cfdMeshResult struct {
	Mesh cfd.MeshInfo `json:"mesh"`
	// the memory that the cases of a job may take, and how many directions like this one it calculates at a time
	JobMemoryMB int      `json:"jobMemoryMB"`
	AtATime     int      `json:"atATime"`
	Warnings    []string `json:"warnings"`
}

// runCfdMesh makes the mesh of a direction of the cases, to draw it
func runCfdMesh(ctx context.Context, dir, out string, m *cfd.Model, maxMemoryMB int, log io.Writer) ([]string, error) {
	if err := m.Check(); err != nil {
		return nil, errModel{fmt.Errorf("the wind around the buildings: %w", err)}
	}
	work := filepath.Join(dir, "cases")
	mesh, err := cfd.MakeMesh(ctx, m, cfd.Options{Log: log, Work: work, MemoryMB: maxMemoryMB})
	os.RemoveAll(work)
	if err != nil {
		return nil, stopped(ctx, err)
	}
	res := cfdMeshResult{Mesh: mesh.MeshInfo, JobMemoryMB: maxMemoryMB, AtATime: min(runtime.GOMAXPROCS(0), cfd.CasesAtATime(maxMemoryMB, mesh.Cells)), Warnings: []string{}}
	if m.Cases.Method == cfd.MethodLES {
		res.AtATime = min(1, res.AtATime)
	}
	if res.AtATime == 0 {
		res.Warnings = append(res.Warnings, fmt.Sprintf("a direction needs about %d MB, and the job may take %d MB: it would not be calculated", mesh.MemoryMB, maxMemoryMB))
	}
	if mesh.Full {
		res.Warnings = append(res.Warnings, fmt.Sprintf("the mesh has %d cells and the most asked for are %d: the mesher may have stopped before reaching cells of %g m on all the buildings", mesh.Cells, m.Cases.MaxCells, m.Cases.CellSize))
	}
	f, err := os.Create(filepath.Join(out, meshFile))
	if err != nil {
		return nil, err
	}
	if err := mesh.Write(f); err != nil {
		f.Close()
		return nil, err
	}
	if err := f.Close(); err != nil {
		return nil, err
	}
	data, err := json.Marshal(res)
	if err != nil {
		return nil, err
	}
	return res.Warnings, os.WriteFile(filepath.Join(out, resultFile), data, 0o644)
}

// cfdKey is the key of the cases of a job cfd_wind: their hash
func cfdKey(dir string) (string, error) {
	spec, err := readJob(dir)
	if err != nil {
		return "", err
	}
	if spec.Kind != "cfd_wind" {
		return "", errModel{fmt.Errorf("a job %s has no cases of OpenFOAM", spec.Kind)}
	}
	var m cfd.Model
	if err := json.Unmarshal(spec.Cfd, &m); err != nil {
		return "", errModel{fmt.Errorf("the wind around the buildings: %w", err)}
	}
	m.Cases.Defaults()
	return m.Cases.Hash(), nil
}

// runCfd calculates the wind around buildings of a job: the cases not in its cache, as many at a time as CPUs (and
// memory) the job has, and their mix for the times, or with the climate of the site the comfort of the pedestrians
func runCfd(ctx context.Context, dir, out string, spec *jobSpec, maxMemoryMB int, log io.Writer, e *events) ([]string, error) {
	var m cfd.Model
	if err := json.Unmarshal(spec.Cfd, &m); err != nil {
		return nil, errModel{fmt.Errorf("the wind around the buildings: %w", err)}
	}
	if m.Mesh != nil {
		m.Cases.Defaults()
		return runCfdMesh(ctx, dir, out, &m, maxMemoryMB, log)
	}
	var g geoset.Geo
	if err := json.Unmarshal(spec.Geo, &g); err != nil {
		return nil, errModel{fmt.Errorf("the geo set of the wind: %w", err)}
	}
	m.Cases.Defaults()
	if err := m.Check(); err != nil {
		return nil, errModel{fmt.Errorf("the wind around the buildings: %w", err)}
	}
	if err := cfd.CheckGeo(&g, &m); err != nil {
		return nil, errModel{fmt.Errorf("the geo set of the wind: %w", err)}
	}
	cache := filepath.Join(dir, jobCache)
	r, err := cfd.Run(ctx, &m, cfd.Options{
		// GOMAXPROCS keeps to the CPUs of the container
		Threads: runtime.GOMAXPROCS(0), MemoryMB: maxMemoryMB, Log: log, Work: filepath.Join(dir, "cases"), Cache: cache,
		OnCase: func(file string, done, total int) {
			e.send(map[string]any{"event": "case", "file": jobCache + "/" + filepath.Base(file), "done": done, "total": total})
		},
		OnProgress: func(share float64) { e.send(map[string]any{"event": "progress", "percent": math.Round(100 * share)}) },
		Warn:       func(text string) { e.send(map[string]any{"event": "warning", "text": text}) },
	})
	os.RemoveAll(filepath.Join(dir, "cases"))
	if err != nil {
		return nil, stopped(ctx, err)
	}
	write := func() (*geoset.Manifest, error) { return cfd.WriteGeoSet(filepath.Join(out, "geo"), &g, r) }
	if r.Comfort != nil {
		write = func() (*geoset.Manifest, error) { return cfd.WriteComfortSet(filepath.Join(out, "geo"), &g, r.Comfort) }
	}
	manifest, err := write()
	if err != nil {
		return nil, err
	}
	res := cfdResult{Hash: m.Cases.Hash(), Start: g.Start, Times: r.Times, Heights: r.Heights, Cases: r.Cases, Probes: r.Probes,
		MaxSpeed: r.MaxSpeed, Warnings: r.Warnings, Sets: []string{manifest.Name}, Comfort: r.Comfort}
	if res.Warnings == nil {
		res.Warnings = []string{}
	}
	if res.Times == nil {
		res.Times = []float64{}
	}
	if res.Probes == nil {
		res.Probes = []cfd.ProbeResult{}
	}
	data, err := json.Marshal(res)
	if err != nil {
		return nil, err
	}
	return res.Warnings, os.WriteFile(filepath.Join(out, resultFile), data, 0o644)
}
