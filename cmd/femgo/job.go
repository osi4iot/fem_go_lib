package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"maps"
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
	"github.com/osi4iot/fem_go_lib/femmodel"
)

// femgo job calculates a job of the service fem_runner of OSI4IOT (docs/fem_runner.md there): the folder has the input,
// input.json or input.json.zst,
//
//	{"kind": "viewer" | "solve", "model": {…}, "viewer": {…options of the export…}, "maxMemoryMB": 4096, "maxValues": 0}
//	{"kind": "viewer", "modelFiles": {"mesh": "mesh.json.gz", "data": "data.json.gz"}, "viewer": {…}}   a model kept in two files
//	{"kind": "viewer", "modelFiles": {…}, "parameters": {"wind_speed": 25}}   with values of its parameters (fem.Parameter); also with model
//	{"kind": "parametric", "study": {…}, "modelFiles": {…}, "parameters": {…}}   a model with parameters: its points are those of the study
//	{"kind": "parametric", "study": {…}, "points": [{parameters, model, label}…], "viewer": {…}, "partials": true}
//	{"kind": "reduced", "cases": [{parameters, model, label}…], "viewer": {…}}
//	{"kind": "flood", "flood": {…hydro.Model…}, "geo": {…geoset.Geo: the name, grid and start of its geo sets…}}
//	{"kind": "wind", "wind": {…wind.Model…}, "geo": {…geoset.Geo…}}
//	{"kind": "cfd_wind", "cfd": {…cfd.Model…}, "geo": {…geoset.Geo…}}
//	{"kind": "prepare", "prepare": {"source": "part.step", "meshing": {…femmodel.Meshing…}}, "modelFiles": {…an earlier model…}}
//
// and the results are written in its folder out/, which is emptied first (with -key it only tells the key of the cases
// of a job cfd_wind, {"event": "key", "key": "…"}, and calculates nothing):
//   - viewer: model.glb, manifest.json, the folder of the set with its Parquet files, results.zip and result.json, as
//     femgo run writes them;
//   - solve: result.json, the whole result of fem.Solve;
//   - parametric: as viewer, without result.json, and points.json (what each point gave: fem.ParametricPoint);
//   - viewer, solve and parametric: report.json too, the greatest values in the model and in each group (fem.Report);
//   - reduced: as viewer, without result.json, and rom.json (fem.ReducedModel, what turns parameters into coefficients);
//   - flood: result.json (the times, the balance of the volumes and a summary: job_flood.go) and the two geo sets of
//     OSI4IOT, geo/<name>/ and geo/<name>_max/ (hydro.WriteGeoSets);
//   - wind: result.json (the times, the wind of the probes, the greatest speed and speed-up: job_wind.go) and the geo
//     set geo/<name>/, a vector wind_<h>m at each height (wind.WriteGeoSet);
//   - cfd_wind: result.json (the cases of the directions, the wind of the probes: job_cfd.go) and the geo set
//     geo/<name>/ as wind. Its cases are calculated with OpenFOAM (the tool openfoam must be there), but for those
//     already in the folder cache/ of the job; each new one is written there and told by an event "case". With
//     cfd.mesh, {"direction": 270}, it only makes the mesh of that direction, the same as that of its calculation:
//     mesh.bin (cfd.ReadMesh) and result.json (what it is), without a geo set: of geo only the name is needed;
//   - prepare: a FEM model made of its file (job_prepare.go): mesh.json.gz, data.json.gz, view.json.gz and result.json
//     (femmodel.Result). A file without a model that can be read is not a failure: result.json says it.
//
// The models of a study (parametric, reduced) are solved one by one, and each leaves its checkpoint in points/ (a file
// a model, points/000017.ckpt): a job that starts again with the checkpoints of an earlier attempt in that folder does
// not solve those models again. With partials, a parametric model also writes the points done so far, as a whole set
// of results, in partial/<points done>/, each time the points that converged double (and a minute apart at least).
//
// What happens is told on the standard output, one JSON object a line, for the runner that started it:
//
//	{"event": "log", "text": "…"}                         a line of the progress of the calculation
//	{"event": "restored", "done": 12, "total": 40, "refused": 0}           checkpoints of an earlier attempt
//	{"event": "point", "index": 12, "file": "points/000012.ckpt", "done": 13, "total": 40, "problem": "…"}
//	{"event": "case", "file": "cache/case_090.0.bin", "done": 4, "total": 12}   a case of cfd_wind done
//	{"event": "progress", "percent": 37}   the share done of a cfd_wind, each hundredth
//	{"event": "partial", "folder": "partial/000016", "files": [...], "set": "…", "done": 16, "total": 40}  done: those in it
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
	jobPoints    = "points"
	jobPartial   = "partial"
	maxJobInput  = 1 << 30 // what the input may have, uncompressed
)

// The kinds of job that femgo job calculates.
var jobKinds = []string{"viewer", "solve", "parametric", "reduced", "flood", "wind", "cfd_wind", "prepare"}

type jobSpec struct {
	Kind        string          `json:"kind"`
	Model       json.RawMessage `json:"model"`
	ModelFiles  *jobModelFiles  `json:"modelFiles,omitempty"`
	Parameters  map[string]any  `json:"parameters,omitempty"`
	Study       any             `json:"study,omitempty"`
	Points      any             `json:"points,omitempty"`
	Cases       any             `json:"cases,omitempty"`
	Partials    bool            `json:"partials,omitempty"`
	Viewer      any             `json:"viewer,omitempty"`
	Flood       json.RawMessage `json:"flood,omitempty"`
	Wind        json.RawMessage `json:"wind,omitempty"`
	Cfd         json.RawMessage `json:"cfd,omitempty"`
	Geo         json.RawMessage `json:"geo,omitempty"`
	Prepare     *jobPrepare     `json:"prepare,omitempty"`
	MaxMemoryMB int             `json:"maxMemoryMB,omitempty"`
	MaxValues   int             `json:"maxValues,omitempty"`
}

// jobModelFiles are the files of a model in the folder of the job, instead of model: its mesh and its data apart, gzip of
// JSON (package femmodel).
type jobModelFiles struct {
	Mesh string `json:"mesh"`
	Data string `json:"data"`
}

// parse reads the model of a job, with the values of its parameters.
func (s *jobSpec) parse() (*fem.Model, error) {
	if len(s.Parameters) == 0 {
		return fem.ParseJSON(s.Model)
	}
	var model map[string]any
	if err := json.Unmarshal(s.Model, &model); err != nil {
		return nil, err
	}
	filled, _, err := fem.FillParameters(model, s.Parameters)
	if err != nil {
		return nil, err
	}
	return fem.Parse(filled)
}

// pointsOfModel makes the points of a study of a model with parameters: the model with the values of each one.
func (s *jobSpec) pointsOfModel() error {
	values, err := fem.Points(s.Study)
	if err != nil {
		return err
	}
	var model map[string]any
	if err := json.Unmarshal(s.Model, &model); err != nil {
		return err
	}
	points := make([]any, len(values))
	for i, given := range values {
		all, own := maps.Clone(s.Parameters), map[string]any{}
		if all == nil {
			all = map[string]any{}
		}
		for name, v := range given {
			all[name], own[name] = v, v
		}
		filled, _, err := fem.FillParameters(model, all)
		if err != nil {
			return err
		}
		points[i] = map[string]any{"parameters": own, "model": filled}
	}
	s.Points, s.Model, s.Parameters = points, nil, nil
	return nil
}

func (s *jobSpec) study() bool { return s.Kind == "parametric" || s.Kind == "reduced" }

// geo: a job whose results are geo sets (flood, wind, cfd_wind)
func (s *jobSpec) geo() bool { return s.Kind == "flood" || s.Kind == "wind" || s.Kind == "cfd_wind" }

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
	var timeout, partialEvery time.Duration
	f := newFlags("job", "folder", stderr)
	f.IntVar(&maxMemoryMB, "max-memory", 4096, "the most memory, in MB, that the matrices and the elements of the model may take (the input may ask for less)")
	f.DurationVar(&timeout, "timeout", 0, "stop the calculation after this time (as 30m or 2h; 0: no limit)")
	f.DurationVar(&partialEvery, "partial-every", time.Minute, "a partial set of a parametric model, at most this often")
	key := f.Bool("key", false, "only tell the key of the cases of a job cfd_wind, {\"event\": \"key\", \"key\": \"…\"}: the runner brings its cache/ from it")
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() != 1 {
		f.Usage()
		return errors.New("the folder of the job is needed")
	}
	dir := f.Arg(0)
	e := &events{out: stdout}
	if *key {
		k, err := cfdKey(dir)
		if err != nil {
			var model errModel
			e.send(map[string]any{"event": "failed", "error": err.Error(), "model": errors.As(err, &model)})
			return err
		}
		e.send(map[string]any{"event": "key", "key": k})
		return nil
	}
	err := runJob(dir, maxMemoryMB, timeout, partialEvery, e)
	if err != nil && !errors.Is(err, flag.ErrHelp) {
		var model errModel
		e.send(map[string]any{"event": "failed", "error": err.Error(), "model": errors.As(err, &model)})
	}
	return err
}

func runJob(dir string, maxMemoryMB int, timeout, partialEvery time.Duration, e *events) error {
	spec, err := readJob(dir)
	if err != nil {
		return err
	}
	var m *fem.Model
	if !spec.study() && !spec.geo() && spec.Kind != "prepare" {
		if m, err = spec.parse(); err != nil {
			return errModel{err}
		}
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
		if err := writeReport(out, m.Report(r)); err != nil {
			return err
		}
	case "parametric", "reduced":
		if set, err = runStudy(ctx, dir, spec, opt, partialEvery, e); err != nil {
			return err
		}
	case "flood":
		warnings, err := runFlood(ctx, out, spec, opt.MaxMemoryMB, log)
		if err != nil {
			return err
		}
		r = &fem.Result{Warnings: warnings}
	case "wind":
		warnings, err := runWind(ctx, out, spec, opt.MaxMemoryMB, log)
		if err != nil {
			return err
		}
		r = &fem.Result{Warnings: warnings}
	case "cfd_wind":
		warnings, err := runCfd(ctx, dir, out, spec, opt.MaxMemoryMB, log, e)
		if err != nil {
			return err
		}
		r = &fem.Result{Warnings: warnings}
	case "prepare":
		if err := runPrepare(ctx, dir, out, spec, opt.MaxMemoryMB, log); err != nil {
			return err
		}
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
		if err := writeReport(out, m.Report(r)); err != nil {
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

// reportFile is the report of a calculation (fem.Report): its greatest values, in the model and in each group.
const reportFile = "report.json"

func writeReport(out string, r *fem.Report) error {
	return writeJSON(filepath.Join(out, reportFile), r)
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
	if files := spec.ModelFiles; files != nil {
		if len(spec.Model) > 0 {
			return nil, errModel{errors.New("the input of the job has a model and the files of another")}
		}
		ofStudy := spec.Kind == "parametric" && spec.Points == nil
		if spec.study() && !ofStudy || spec.geo() {
			return nil, errModel{fmt.Errorf("the input of the job: modelFiles is for viewer, solve, prepare and a parametric study without points, not %s", spec.Kind)}
		}
		for _, name := range []string{files.Mesh, files.Data} {
			if name == "" || name != filepath.Base(name) || !filepath.IsLocal(name) {
				return nil, errModel{fmt.Errorf("the input of the job: %q is not a file of its folder", name)}
			}
		}
		if spec.Kind == "prepare" {
			// (the earlier model: job_prepare.go)
		} else if spec.Model, err = femmodel.JoinFiles(filepath.Join(dir, files.Mesh), filepath.Join(dir, files.Data), maxJobInput); err != nil {
			return nil, fmt.Errorf("the model of the job: %w", err)
		}
		if ofStudy {
			if spec.Study == nil {
				return nil, errModel{errors.New("the input of the job: a parametric model needs study")}
			}
			if err := spec.pointsOfModel(); err != nil {
				return nil, errModel{err}
			}
		}
	}
	if len(spec.Parameters) > 0 && spec.Kind != "viewer" && spec.Kind != "solve" {
		return nil, errModel{fmt.Errorf("the input of the job: parameters are of the model of a job viewer or solve, or of the files of a study, not %s", spec.Kind)}
	}
	flood, wind, cfdWind := spec.Kind == "flood", spec.Kind == "wind", spec.Kind == "cfd_wind"
	switch {
	case spec.Kind == "prepare":
		if spec.Prepare == nil {
			spec.Prepare = &jobPrepare{}
		}
		if len(spec.Model) > 0 || spec.Viewer != nil || spec.Study != nil || spec.Points != nil || spec.Cases != nil || len(spec.Flood)+len(spec.Wind)+len(spec.Cfd)+len(spec.Geo) > 0 {
			return nil, errModel{errors.New("the input of the job: a job prepare has only prepare and modelFiles")}
		}
		if err := spec.Prepare.check(spec.ModelFiles); err != nil {
			return nil, err
		}
	case spec.Prepare != nil:
		return nil, errModel{fmt.Errorf("the input of the job: prepare is for the kind prepare, not %s", spec.Kind)}
	case cfdWind && (len(spec.Model) > 0 || len(spec.Cfd) == 0 || len(spec.Geo) == 0 || len(spec.Flood) > 0 || len(spec.Wind) > 0):
		return nil, errModel{errors.New("the input of the job: a job cfd_wind has cfd (the model of the package cfd) and geo (its geo set), and no model")}
	case !cfdWind && len(spec.Cfd) > 0:
		return nil, errModel{fmt.Errorf("the input of the job: cfd is for the kind cfd_wind, not %s", spec.Kind)}
	case flood && (len(spec.Model) > 0 || len(spec.Flood) == 0 || len(spec.Geo) == 0 || len(spec.Wind) > 0):
		return nil, errModel{errors.New("the input of the job: a job flood has flood (the model of hydro) and geo (its geo sets), and no model")}
	case wind && (len(spec.Model) > 0 || len(spec.Wind) == 0 || len(spec.Geo) == 0 || len(spec.Flood) > 0):
		return nil, errModel{errors.New("the input of the job: a job wind has wind (the model of the package wind) and geo (its geo set), and no model")}
	case !flood && len(spec.Flood) > 0, !wind && len(spec.Wind) > 0, !spec.geo() && len(spec.Geo) > 0:
		return nil, errModel{fmt.Errorf("the input of the job: flood, wind and geo are for the kinds flood, wind and cfd_wind, not %s", spec.Kind)}
	case spec.geo() && (spec.Viewer != nil || spec.Study != nil || spec.Points != nil || spec.Cases != nil || spec.Partials):
		return nil, errModel{fmt.Errorf("the input of the job: a job %s has only %s and geo", spec.Kind, spec.Kind)}
	case spec.geo():
	case spec.study() && len(spec.Model) > 0:
		return nil, errModel{fmt.Errorf("the input of the job: a job %s has no model, but the model of each point", spec.Kind)}
	case spec.Kind == "parametric" && (spec.Study == nil || spec.Points == nil):
		return nil, errModel{errors.New("the input of the job: a parametric model needs study and points")}
	case spec.Kind == "reduced" && spec.Cases == nil:
		return nil, errModel{errors.New("the input of the job: a reduced model needs cases")}
	case !spec.study() && (len(spec.Model) == 0 || string(spec.Model) == "null"):
		return nil, errModel{errors.New("the input of the job has no model")}
	case spec.Viewer != nil && spec.Kind == "solve":
		return nil, errModel{fmt.Errorf("the input of the job: viewer is not for the kind %s", spec.Kind)}
	case !spec.study() && (spec.Study != nil || spec.Points != nil || spec.Cases != nil):
		return nil, errModel{fmt.Errorf("the input of the job: study, points and cases are for parametric and reduced models, not %s", spec.Kind)}
	case spec.Partials && spec.Kind != "parametric":
		return nil, errModel{fmt.Errorf("the input of the job: partials are for parametric models, not %s", spec.Kind)}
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
