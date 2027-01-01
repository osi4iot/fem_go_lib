package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"time"

	"github.com/klauspost/compress/zstd"

	"github.com/osi4iot/fem_go_lib/fem"
)

// The jobs of a study (parametric, reduced): see job.go. Each model solved leaves its checkpoint in points/, which a
// later attempt restores instead of solving it again.

var checkpointName = regexp.MustCompile(`^([0-9]{6})\.ckpt$`)

// the most a checkpoint may take, decompressed
const maxCheckpoint = 4 << 30

func checkpointFile(i int) string { return fmt.Sprintf("%06d.ckpt", i) }

// runStudy solves the models of a study that are not in points/ yet and writes its results in out/. It returns the
// folder of the set.
func runStudy(ctx context.Context, dir string, spec *jobSpec, opt fem.Options, partialEvery time.Duration, e *events) (string, error) {
	var run *fem.StudyRun
	var err error
	if spec.Kind == "parametric" {
		run, err = fem.NewParametricRun(spec.Study, spec.Points, spec.Viewer)
	} else {
		run, err = fem.NewReducedRun(spec.Cases, spec.Viewer)
	}
	if err != nil {
		return "", errModel{err}
	}
	points := filepath.Join(dir, jobPoints)
	if err := os.MkdirAll(points, 0o755); err != nil {
		return "", err
	}
	if err := os.RemoveAll(filepath.Join(dir, jobPartial)); err != nil {
		return "", err
	}
	restore(run, points, e)

	enc, err := zstd.NewWriter(nil, zstd.WithEncoderLevel(zstd.SpeedDefault))
	if err != nil {
		return "", err
	}
	defer enc.Close()
	partials := partialPolicy{on: spec.Partials, every: partialEvery, last: time.Now()}
	for i := range run.Len() {
		if run.Has(i) {
			continue
		}
		checkpoint, err := run.Solve(ctx, i, opt)
		if err != nil {
			return "", stopped(ctx, err)
		}
		name := checkpointFile(i)
		if err := writeAtomic(filepath.Join(points, name), enc.EncodeAll(checkpoint, nil)); err != nil {
			return "", err
		}
		event := map[string]any{"event": "point", "index": i, "file": jobPoints + "/" + name, "done": run.Done(), "total": run.Len()}
		problem := run.Problem(i)
		if problem != "" {
			event["problem"] = problem
		}
		e.send(event)
		if problem == "" && partials.due(run) {
			if err := writePartial(dir, run, e); err != nil {
				return "", err
			}
		}
	}

	out := filepath.Join(dir, jobOut)
	if spec.Kind == "parametric" {
		x, err := run.Parametric()
		if err != nil {
			return "", stopped(ctx, err)
		}
		set, err := write(out, &fem.ViewerExport{GLB: x.GLB, Results: x.Results, Layout: x.Layout})
		if err != nil {
			return "", err
		}
		if err := writeReport(out, run.Report()); err != nil {
			return "", err
		}
		return set, writeJSON(filepath.Join(out, "points.json"), x.Points)
	}
	x, err := run.Reduced(ctx)
	if err != nil {
		return "", stopped(ctx, err)
	}
	set, err := write(out, &fem.ViewerExport{GLB: x.GLB, Results: x.Results, Layout: x.Layout})
	if err != nil {
		return "", err
	}
	return set, writeJSON(filepath.Join(out, "rom.json"), x.ROM)
}

// restore takes the checkpoints of an earlier attempt. One that is not of this study, or cannot be read, is removed:
// its model is solved again.
func restore(run *fem.StudyRun, points string, e *events) {
	entries, err := os.ReadDir(points)
	if err != nil || len(entries) == 0 {
		return
	}
	dec, err := zstd.NewReader(nil, zstd.WithDecoderMaxMemory(maxCheckpoint))
	if err != nil {
		return
	}
	defer dec.Close()
	refused := 0
	for _, entry := range entries {
		path := filepath.Join(points, entry.Name())
		m := checkpointName.FindStringSubmatch(entry.Name())
		if m == nil {
			os.RemoveAll(path)
			continue
		}
		i, _ := strconv.Atoi(m[1])
		err := func() error {
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			plain, err := dec.DecodeAll(data, nil)
			if err != nil {
				return err
			}
			return run.Restore(i, plain)
		}()
		if err != nil {
			refused++
			e.send(map[string]any{"event": "log", "text": fmt.Sprintf("the checkpoint %s is not taken (%v): its model is solved again", entry.Name(), err)})
			os.Remove(path)
		}
	}
	e.send(map[string]any{"event": "restored", "done": run.Done(), "total": run.Len(), "refused": refused})
}

// partialPolicy says when the points done so far are written: when those that converged double, every apart at least, and not after the last one (the whole set comes then). The sets written add up to less than the last one.
type partialPolicy struct {
	on      bool
	every   time.Duration
	written int // the points that had converged in the last one
	last    time.Time
}

func (p *partialPolicy) due(run *fem.StudyRun) bool {
	if !p.on || run.Done() == run.Len() {
		return false
	}
	converged := run.Converged()
	if converged < 2*p.written || converged == 0 || time.Since(p.last) < p.every {
		return false
	}
	p.written, p.last = converged, time.Now()
	return true
}

// writePartial writes the points done so far in partial/<points that converged>/.
func writePartial(dir string, run *fem.StudyRun, e *events) error {
	x, err := run.Parametric()
	if err != nil {
		return err
	}
	name := fmt.Sprintf("%06d", run.Converged())
	folder := filepath.Join(dir, jobPartial, name)
	if err := os.RemoveAll(folder); err != nil {
		return err
	}
	if err := os.MkdirAll(folder, 0o755); err != nil {
		return err
	}
	set, err := write(folder, &fem.ViewerExport{GLB: x.GLB, Results: x.Results, Layout: x.Layout})
	if err != nil {
		return err
	}
	if err := writeJSON(filepath.Join(folder, "points.json"), x.Points); err != nil {
		return err
	}
	files, err := listFiles(folder)
	if err != nil {
		return err
	}
	// done: the points in it, those that converged
	e.send(map[string]any{"event": "partial", "folder": jobPartial + "/" + name, "files": files, "set": set, "done": run.Converged(), "total": run.Len()})
	return nil
}

func writeJSON(path string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

// writeAtomic writes a file whole or not at all: who reads the folder never finds half of it.
func writeAtomic(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}
