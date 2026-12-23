package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"

	"github.com/osi4iot/fem_go_lib/hydro"
)

// floodResult is result.json of a job flood: what the end message of the job tells, without the cells (those are in
// the geo sets)
type floodResult struct {
	Times    []float64     `json:"times"`
	Balance  hydro.Balance `json:"balance"`
	Steps    int           `json:"steps"`
	MinStep  float64       `json:"minStep"`
	MaxStep  float64       `json:"maxStep"`
	Warnings []string      `json:"warnings"`
	// the geo sets written, in geo/
	Sets []string `json:"sets"`
	// the greatest depth (m) and speed (m/s) anywhere, the cells and the area (m²) that the water reached (ArrivalDepth),
	// and the first arrival (s from the start; -1: none)
	MaxDepth     float64 `json:"maxDepth"`
	MaxSpeed     float64 `json:"maxSpeed"`
	FloodedCells int     `json:"floodedCells"`
	FloodedArea  float64 `json:"floodedArea"`
	FirstArrival float64 `json:"firstArrival"`
	// the seconds simulated
	Seconds float64 `json:"seconds"`
	// the water at the probes of the model
	Probes []hydro.ProbeResult `json:"probes"`
}

// floodMemoryMB is about the memory of a simulation: the grid, its faces, and the states kept (four floats a cell)
func floodMemoryMB(m *hydro.Model) int {
	cells := float64(m.Nx * m.Ny)
	times := math.Ceil(m.Duration/m.OutputEvery) + 1
	bytes := cells*(13*8+3*4) + times*cells*4*4
	return int(bytes/(1<<20)) + 1
}

// runFlood simulates the flood of a job and writes its results in out
func runFlood(ctx context.Context, out string, spec *jobSpec, maxMemoryMB int, log io.Writer) ([]string, error) {
	var m hydro.Model
	if err := json.Unmarshal(spec.Flood, &m); err != nil {
		return nil, errModel{fmt.Errorf("the flood: %w", err)}
	}
	var g hydro.Geo
	if err := json.Unmarshal(spec.Geo, &g); err != nil {
		return nil, errModel{fmt.Errorf("the geo sets of the flood: %w", err)}
	}
	if err := m.Check(); err != nil {
		return nil, errModel{fmt.Errorf("the flood: %w", err)}
	}
	if err := hydro.CheckGeo(&g, &m); err != nil {
		return nil, errModel{fmt.Errorf("the geo sets of the flood: %w", err)}
	}
	if need := floodMemoryMB(&m); need > maxMemoryMB {
		return nil, errModel{fmt.Errorf("the flood needs about %d MB, and the job may take %d MB: fewer cells or states", need, maxMemoryMB)}
	}
	fmt.Fprintf(log, "hydro: %d × %d cells of %g m, %g s simulated, a state every %g s\n", m.Nx, m.Ny, m.Dx, m.Duration, m.OutputEvery)
	r, err := hydro.Run(ctx, &m, hydro.Options{Log: log})
	if err != nil {
		return nil, stopped(ctx, err)
	}
	manifests, err := hydro.WriteGeoSets(filepath.Join(out, "geo"), &g, r)
	if err != nil {
		return nil, err
	}
	res := floodResult{Times: r.Times, Balance: r.Balance, Steps: r.Steps, MinStep: r.MinStep, MaxStep: r.MaxStep,
		Warnings: r.Warnings, FirstArrival: -1, Probes: hydro.ProbeResults(&m, r)}
	if res.Warnings == nil {
		res.Warnings = []string{}
	}
	for _, mf := range manifests {
		res.Sets = append(res.Sets, mf.Name)
	}
	for k, d := range r.MaxDepth {
		if !math.IsNaN(float64(d)) {
			res.MaxDepth = math.Max(res.MaxDepth, float64(d))
		}
		if s := float64(r.MaxSpeed[k]); !math.IsNaN(s) {
			res.MaxSpeed = math.Max(res.MaxSpeed, s)
		}
		if a := float64(r.Arrival[k]); !math.IsNaN(a) {
			res.FloodedCells++
			if res.FirstArrival < 0 || a < res.FirstArrival {
				res.FirstArrival = a
			}
		}
	}
	res.FloodedArea = float64(res.FloodedCells) * m.Dx * m.Dx
	res.Seconds = m.Duration
	data, err := json.Marshal(res)
	if err != nil {
		return nil, err
	}
	fmt.Fprintf(log, "hydro: done in %d steps; greatest depth %.2f m, %.0f m² reached; volume error %.2g%%\n", r.Steps, res.MaxDepth, res.FloodedArea, 100*r.Balance.Relative)
	return res.Warnings, os.WriteFile(filepath.Join(out, resultFile), data, 0o644)
}
