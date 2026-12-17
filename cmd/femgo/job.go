package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/klauspost/compress/zstd"

	"github.com/osi4iot/fem_go_lib/fem"
)

// femgo job calculates a job of the service fem_runner of OSI4IOT (docs/fem_runner.md there): the folder has the input,
// input.json or input.json.zst,
//
//	{"kind": "viewer" | "solve", "model": {…}, "viewer": {…options of the export…}, "maxMemoryMB": 4096, "maxValues": 0}
//
// and the results are written in its folder out/, which is emptied first:
//   - viewer: model.glb, manifest.json, the folder of the set with its Parquet files, results.zip and result.json, as
//     femgo run writes them;
//   - solve: result.json, the whole result of fem.Solve.
//
// What happens is told on the standard output, one JSON object a line, for the runner that started it:
//
//	{"event": "log", "text": "…"}                         a line of the progress of the calculation
//	{"event": "done", "files": [...], "set": "…", "warnings": [...], "seconds": 1.2}
//	{"event": "failed", "error": "…", "model": true}      model: the model is wrong or has no solution
//
// A model that is wrong or has no solution ends with status 1, anything else that fails with 2: the runner tells them
// apart (the first is not tried again). SIGTERM and SIGINT stop the calculation.

// The input of a job.
const (
	jobInput     = "input.json"
	jobInputZstd = "input.json.zst"
	jobOut       = "out"
	maxJobInput  = 1 << 30 // what the input may have, uncompressed
)

// The kinds of job that femgo job calculates.
var jobKinds = []string{"viewer", "solve"}

type jobSpec struct {
	Kind        string          `json:"kind"`
	Model       json.RawMessage `json:"model"`
	Viewer      any             `json:"viewer,omitempty"`
	MaxMemoryMB int             `json:"maxMemoryMB,omitempty"`
	MaxValues   int             `json:"maxValues,omitempty"`
}

// events writes the events of a job, a line each, whatever goroutine tells them.
type events struct {
	mu  sync.Mutex
	out io.Writer
}

func (e *events) send(event map[string]any) {
	data, err := json.Marshal(event)
	if err != nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.out.Write(append(data, '\n'))
}

// logLines turns what fem.Options.Log is told into events, a line each.
type logLines struct {
	e       *events
	mu      sync.Mutex
	pending []byte
}

func (l *logLines) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.pending = append(l.pending, p...)
	for {
		i := slices.Index(l.pending, '\n')
		if i < 0 {
			break
		}
		if line := strings.TrimRight(string(l.pending[:i]), "\r"); line != "" {
			l.e.send(map[string]any{"event": "log", "text": line})
		}
		l.pending = l.pending[i+1:]
	}
	return len(p), nil
}

func (l *logLines) flush() {
	l.Write([]byte("\n"))
}

func jobCommand(args []string, stdout, stderr io.Writer) error {
	var maxMemoryMB int
	var timeout time.Duration
	f := newFlags("job", "folder", stderr)
	f.IntVar(&maxMemoryMB, "max-memory", 4096, "the most memory, in MB, that the matrices of the model may take (the input may ask for less)")
	f.DurationVar(&timeout, "timeout", 0, "stop the calculation after this time (as 30m or 2h; 0: no limit)")
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() != 1 {
		f.Usage()
		return errors.New("the folder of the job is needed")
	}
	dir := f.Arg(0)
	e := &events{out: stdout}
	err := runJob(dir, maxMemoryMB, timeout, e)
	if err != nil && !errors.Is(err, flag.ErrHelp) {
		var model errModel
		e.send(map[string]any{"event": "failed", "error": err.Error(), "model": errors.As(err, &model)})
	}
	return err
}

func runJob(dir string, maxMemoryMB int, timeout time.Duration, e *events) error {
	spec, err := readJob(dir)
	if err != nil {
		return err
	}
	m, err := fem.ParseJSON(spec.Model)
	if err != nil {
		return errModel{err}
	}
	out := filepath.Join(dir, jobOut)
	if err := os.RemoveAll(out); err != nil {
		return err
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	log := &logLines{e: e}
	defer log.flush()
	opt := fem.Options{MaxMemoryMB: maxMemoryMB, MaxValues: 50_000_000, Log: log}
	if spec.MaxMemoryMB > 0 && spec.MaxMemoryMB < maxMemoryMB {
		opt.MaxMemoryMB = spec.MaxMemoryMB
	}
	if spec.MaxValues > 0 {
		opt.MaxValues = spec.MaxValues
	}
	begin := time.Now()
	var set string
	var r *fem.Result
	switch spec.Kind {
	case "viewer":
		export, err := fem.ExportViewer(ctx, m, opt, spec.Viewer)
		if err != nil {
			return stopped(ctx, err)
		}
		if set, err = write(out, export); err != nil {
			return err
		}
		r = export.Result
	case "solve":
		if r, err = fem.Solve(ctx, m, opt); err != nil {
			return stopped(ctx, err)
		}
		data, err := json.Marshal(r)
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(out, resultFile), data, 0o644); err != nil {
			return err
		}
	}
	log.flush()
	files, err := listFiles(out)
	if err != nil {
		return err
	}
	warnings := []string{}
	if r != nil && r.Warnings != nil {
		warnings = r.Warnings
	}
	done := map[string]any{"event": "done", "files": files, "warnings": warnings, "seconds": time.Since(begin).Seconds()}
	if set != "" {
		done["set"] = set
	}
	e.send(done)
	return nil
}

// stopped is the error of a calculation: that of the model, unless it was stopped.
func stopped(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return fmt.Errorf("the calculation was stopped: %w", context.Cause(ctx))
	}
	return errModel{err}
}

// readJob reads the input of a job.
func readJob(dir string) (*jobSpec, error) {
	var data []byte
	plain, err := os.ReadFile(filepath.Join(dir, jobInput))
	switch {
	case err == nil:
		data = plain
	case errors.Is(err, fs.ErrNotExist):
		f, err := os.Open(filepath.Join(dir, jobInputZstd))
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("%s has neither %s nor %s", dir, jobInput, jobInputZstd)
		}
		if err != nil {
			return nil, err
		}
		defer f.Close()
		z, err := zstd.NewReader(f, zstd.WithDecoderMaxMemory(maxJobInput))
		if err != nil {
			return nil, err
		}
		defer z.Close()
		if data, err = io.ReadAll(io.LimitReader(z, maxJobInput+1)); err != nil {
			return nil, fmt.Errorf("%s: %w", jobInputZstd, err)
		}
	default:
		return nil, err
	}
	if len(data) > maxJobInput {
		return nil, errModel{fmt.Errorf("the input of the job has more than %d MB", maxJobInput>>20)}
	}
	var spec jobSpec
	if err := json.Unmarshal(data, &spec); err != nil {
		return nil, errModel{fmt.Errorf("the input of the job: %w", err)}
	}
	if !slices.Contains(jobKinds, spec.Kind) {
		return nil, errModel{fmt.Errorf("the input of the job: kind must be one of %s, not %q", strings.Join(jobKinds, ", "), spec.Kind)}
	}
	if len(spec.Model) == 0 || string(spec.Model) == "null" {
		return nil, errModel{errors.New("the input of the job has no model")}
	}
	if spec.Viewer != nil && spec.Kind != "viewer" {
		return nil, errModel{fmt.Errorf("the input of the job: viewer is for the kind viewer, not %s", spec.Kind)}
	}
	return &spec, nil
}

// listFiles are the files of the folder, with their paths in it (/ between folders), in order.
func listFiles(dir string) ([]string, error) {
	files := []string{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		files = append(files, filepath.ToSlash(rel))
		return err
	})
	slices.Sort(files)
	return files, err
}
