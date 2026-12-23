package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/osi4iot/fem_go_lib/geoset"
	"github.com/osi4iot/fem_go_lib/wind"
)

// windResult is result.json of a job wind: what the end message of the job tells, without the cells (those are in
// the geo set)
type windResult struct {
	Times      []float64          `json:"times"`
	Heights    []float64          `json:"heights"`
	Probes     []wind.ProbeResult `json:"probes"`
	MaxSpeed   []float64          `json:"maxSpeed"`
	MaxSpeedup []float64          `json:"maxSpeedup"`
	Nodes      int                `json:"nodes"`
	Iterations []int              `json:"iterations"`
	Warnings   []string           `json:"warnings"`
	// the geo set written, in geo/
	Sets []string `json:"sets"`
}

// windMemoryMB is about the memory of a calculation: the matrix (27 values a node) and the vectors of the solver and
// of the winds, and the results kept
func windMemoryMB(m *wind.Model) int {
	nodes := float64(m.Nx * m.Ny * (m.Layers + 1))
	results := float64(2*len(m.Heights)*len(m.Times)*m.Nx*m.Ny) * 4
	return int((nodes*(27*8+16*8)+results)/(1<<20)) + 1
}

// runWind adjusts the wind of a job and writes its results in out
func runWind(ctx context.Context, out string, spec *jobSpec, maxMemoryMB int, log io.Writer) ([]string, error) {
	var m wind.Model
	if err := json.Unmarshal(spec.Wind, &m); err != nil {
		return nil, errModel{fmt.Errorf("the wind: %w", err)}
	}
	var g geoset.Geo
	if err := json.Unmarshal(spec.Geo, &g); err != nil {
		return nil, errModel{fmt.Errorf("the geo set of the wind: %w", err)}
	}
	if err := m.Check(); err != nil {
		return nil, errModel{fmt.Errorf("the wind: %w", err)}
	}
	if err := wind.CheckGeo(&g, &m); err != nil {
		return nil, errModel{fmt.Errorf("the geo set of the wind: %w", err)}
	}
	if need := windMemoryMB(&m); need > maxMemoryMB {
		return nil, errModel{fmt.Errorf("the wind needs about %d MB, and the job may take %d MB: fewer cells, layers or times", need, maxMemoryMB)}
	}
	r, err := wind.Run(ctx, &m, wind.Options{Log: log})
	if err != nil {
		return nil, stopped(ctx, err)
	}
	manifest, err := wind.WriteGeoSet(filepath.Join(out, "geo"), &g, r)
	if err != nil {
		return nil, err
	}
	res := windResult{Times: r.Times, Heights: r.Heights, Probes: r.Probes, MaxSpeed: r.MaxSpeed, MaxSpeedup: r.MaxSpeedup,
		Nodes: r.Nodes, Iterations: r.Iterations, Warnings: r.Warnings, Sets: []string{manifest.Name}}
	if res.Warnings == nil {
		res.Warnings = []string{}
	}
	if res.Probes == nil {
		res.Probes = []wind.ProbeResult{}
	}
	data, err := json.Marshal(res)
	if err != nil {
		return nil, err
	}
	return res.Warnings, os.WriteFile(filepath.Join(out, resultFile), data, 0o644)
}
