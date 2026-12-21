// femgo solves a finite element model written in the format of fem/FORMAT.md and writes its results as a set of
// Parquet files with its manifest.json (the format 3 of OSI4IOT), which the 3D viewer of OSI4IOT loads.
//
//	femgo run [options] model.json      solve the model and write its results
//	femgo check [options] model.json    validate the model and estimate its size, without solving it
//	femgo gid [options] folder/project  calculate what the problemtype femgo of GiD wrote (gid/femgo.gid)
//	femgo version
//
// The exit status is 0 when it went well, 1 when the model is wrong or could not be solved, and 2 for a wrong command.
package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"strings"
	"time"

	"github.com/osi4iot/fem_go_lib/fem"
	"github.com/osi4iot/fem_go_lib/results"
)

const usage = `femgo solves finite element models (github.com/osi4iot/fem_go_lib).

Usage:
  femgo run [options] model.json      solve the model and write its results
  femgo check [options] model.json    validate the model and estimate its size, without solving it
  femgo gid [options] folder/project  calculate what the problemtype femgo of GiD wrote (gid/femgo.gid)
  femgo job [options] folder          calculate a job of the service fem_runner of OSI4IOT (its input in the folder)
  femgo version

Run "femgo run -h", "femgo check -h", "femgo gid -h" or "femgo job -h" for their options.
`

// The files that run writes in its folder, besides the folder of the set.
const (
	modelFile  = results.GidModel // the 3D model of the mesh (glTF), the one the results are drawn on
	resultFile = "result.json"    // the whole result of fem.Solve: summary, reactions, extremes…
	zipFile    = results.FemResultsZipFile
)

// errModel is a model that is wrong or has no solution: exit status 1.
type errModel struct{ error }

func (e errModel) Unwrap() error { return e.error }

func main() {
	if os.Getenv("GOGC") == "" {
		// a collection when the heap grows by a half, not when it doubles: a large model peaks some 20 % lower, in the same time
		debug.SetGCPercent(50)
	}
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	var err error
	switch args[0] {
	case "run":
		err = runCommand(args[1:], stdout, stderr)
	case "check":
		err = checkCommand(args[1:], stdout, stderr)
	case "gid":
		err = gidCommand(args[1:], stdout, stderr)
	case "job":
		err = jobCommand(args[1:], stdout, stderr)
	case "version":
		fmt.Fprintln(stdout, "femgo", version())
		fmt.Fprintln(stdout, "solvers:", fem.Solvers())
		return 0
	case "-h", "-help", "--help", "help":
		fmt.Fprint(stdout, usage)
		return 0
	default:
		fmt.Fprintf(stderr, "femgo: unknown command %q\n\n%s", args[0], usage)
		return 2
	}
	var model errModel
	switch {
	case err == nil:
		return 0
	case errors.Is(err, flag.ErrHelp):
		return 0
	case errors.As(err, &model):
		fmt.Fprintln(stderr, "femgo:", model.error)
		return 1
	default:
		fmt.Fprintln(stderr, "femgo:", err)
		return 2
	}
}

// buildVersion is set by the builds of the releases (-ldflags "-X main.buildVersion=v0.7.1").
var buildVersion string

// version is that of the release, or of the module when it was built from a tag (go install …@v0.3.0), and otherwise
// its commit.
func version() string {
	if buildVersion != "" {
		return buildVersion
	}
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "unknown"
	}
	if v := info.Main.Version; v != "" && v != "(devel)" {
		return v
	}
	for _, s := range info.Settings {
		if s.Key == "vcs.revision" && len(s.Value) >= 12 {
			return "devel " + s.Value[:12]
		}
	}
	return "devel"
}

// common are the options of both commands.
type common struct {
	maxMemoryMB, maxValues int
	quiet                  bool
	log                    io.Writer // the progress of the calculation, unless quiet
}

func (c *common) flags(f *flag.FlagSet) {
	f.IntVar(&c.maxMemoryMB, "max-memory", 0, "the most memory, in MB, that the matrices and the elements of the model may take (0: 80 % of the memory available)")
	f.IntVar(&c.maxValues, "max-values", 50_000_000, "the most numbers that the result may have")
	f.BoolVar(&c.quiet, "quiet", false, "do not write the progress of the calculation nor its summary")
}

func (c *common) options() fem.Options {
	o := fem.Options{MaxMemoryMB: c.maxMemoryMB, MaxValues: c.maxValues}
	if !c.quiet {
		o.Log = c.log
	}
	return o
}

func newFlags(name, args string, stderr io.Writer) *flag.FlagSet {
	f := flag.NewFlagSet(name, flag.ContinueOnError)
	f.SetOutput(stderr)
	f.Usage = func() {
		fmt.Fprintf(stderr, "Usage: femgo %s [options] %s\n\nOptions:\n", name, args)
		f.PrintDefaults()
	}
	return f
}

// readModel reads and validates a model.
func readModel(path string) (*fem.Model, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	m, err := fem.ParseJSON(data)
	if err != nil {
		return nil, errModel{err}
	}
	return m, nil
}

func oneFile(f *flag.FlagSet, args []string) (string, error) {
	if err := f.Parse(args); err != nil {
		return "", err
	}
	if f.NArg() != 1 {
		f.Usage()
		return "", errors.New("one model file is needed")
	}
	return f.Arg(0), nil
}

func checkCommand(args []string, stdout, stderr io.Writer) error {
	var c common
	var asJSON bool
	f := newFlags("check", "model.json", stderr)
	c.flags(f)
	f.BoolVar(&asJSON, "json", false, "write the answer as JSON: {valid, errors, estimate}")
	path, err := oneFile(f, args)
	if err != nil {
		return err
	}
	answer := struct {
		Valid    bool             `json:"valid"`
		Errors   []fem.FieldError `json:"errors"`
		Estimate *fem.Estimate    `json:"estimate,omitempty"`
		Note     string           `json:"note,omitempty"`
	}{Errors: []fem.FieldError{}}
	m, err := readModel(path)
	var invalid *fem.ValidationError
	switch {
	case errors.As(err, &invalid):
		answer.Errors = invalid.Errors
	case err != nil:
		return err
	default:
		answer.Valid = true
		c.limitMemory(nil)
		if answer.Estimate, err = fem.EstimateModel(m, c.options()); err != nil {
			var solve *fem.SolveError
			if !errors.As(err, &solve) {
				return errModel{err}
			}
			answer.Note = err.Error()
		}
	}
	if asJSON {
		e := json.NewEncoder(stdout)
		e.SetIndent("", "  ")
		if err := e.Encode(answer); err != nil {
			return err
		}
	} else {
		for _, e := range answer.Errors {
			fmt.Fprintf(stdout, "%s: %s\n", e.Path, e.Message)
		}
		if answer.Valid {
			fmt.Fprintln(stdout, "The model is valid.")
		}
		if e := answer.Estimate; e != nil {
			fmt.Fprintf(stdout, "%d equations, profile %d: about %.3g MB, %.3g MB of them of the elements (the limit is %d MB), %.3g operations a factorisation by the skyline.\n",
				e.Equations, e.Profile, e.MemoryMB, e.ElementsMB, e.LimitMB, e.Operations)
			if e.Solver == "MUMPS" {
				fmt.Fprintf(stdout, "Factorised by MUMPS, with %d values kept of each matrix: %.3g MB of matrices and elements, and the rest a guess of the factors (run tells what they need, and refuses them if they do not fit).\n", e.Entries, e.MatricesMB)
			}
		}
		if answer.Note != "" {
			fmt.Fprintln(stdout, answer.Note)
		}
	}
	if !answer.Valid {
		return errModel{fmt.Errorf("the model has %d mistakes", len(answer.Errors))}
	}
	if e := answer.Estimate; e != nil && !e.Fits() {
		return errModel{fmt.Errorf("the model needs about %.0f MB and the limit is %d MB: a coarser mesh is needed, or a larger -max-memory", e.MatricesMB, e.LimitMB)}
	}
	return nil
}

func runCommand(args []string, stdout, stderr io.Writer) error {
	c := common{log: stdout}
	var out, viewer string
	var timeout time.Duration
	var force, gid bool
	f := newFlags("run", "model.json", stderr)
	c.flags(f)
	f.StringVar(&out, "o", "", "the folder of the results (by default <model>_results, beside the model)")
	f.BoolVar(&force, "force", false, "replace the results that femgo wrote before in that folder")
	f.StringVar(&viewer, "viewer", "", "a JSON file with the options of the export to the viewer (fem/FORMAT.md §11: diagrams, animation…)")
	f.DurationVar(&timeout, "timeout", 0, "stop the calculation after this time (as 30m or 2h; 0: no limit)")
	f.BoolVar(&gid, "gid", false, "write also the mesh and the results for the postprocess of GiD (<model>.post.msh and <model>.post.res)")
	path, err := oneFile(f, args)
	if err != nil {
		return err
	}
	if out == "" {
		out = strings.TrimSuffix(path, filepath.Ext(path)) + "_results"
	}
	var options any
	if viewer != "" {
		data, err := os.ReadFile(viewer)
		if err != nil {
			return err
		}
		if err := json.Unmarshal(data, &options); err != nil {
			return fmt.Errorf("%s: %w", viewer, err)
		}
	}
	m, err := readModel(path)
	if err != nil {
		return err
	}
	if err := prepareFolder(out, force); err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	begin := time.Now()
	c.limitMemory(c.log)
	opts := c.options()
	opts.LoadSteps = gid // each load step of a nonlinear static analysis, a step of the postprocess of GiD
	export, err := fem.ExportViewer(ctx, m, opts, options)
	if err != nil {
		return errModel{err}
	}
	set, err := write(out, export)
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Solved in %s%s. Results in %s: %s, %s/, %s, %s and %s.\n", fem.Seconds(time.Since(begin).Seconds()), peakText(), out,
		results.FemManifest, set, modelFile, zipFile, resultFile)
	if gid {
		names, err := writeGiD(out, strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)), m, export.Result, numbers{})
		if err != nil {
			return fmt.Errorf("the files of GiD could not be written: %w", err)
		}
		fmt.Fprintf(stdout, "For GiD: %s and %s.\n", names[0], names[1])
	}
	if c.quiet {
		if export.Result != nil {
			for _, w := range export.Result.Warnings {
				fmt.Fprintln(stdout, "Warning:", w)
			}
		}
	} else {
		report(stdout, export.Result, numbers{})
	}
	return nil
}

// writeGiD leaves in dir the mesh and the results of the model for the postprocess of GiD.
// writeGiD writes the files of the postprocess of GiD, the nodes and elements numbered as num gives them (none: from 1).
func writeGiD(dir, name string, m *fem.Model, r *fem.Result, num numbers) ([2]string, error) {
	names := [2]string{name + ".post.msh", name + ".post.res"}
	var files [2]*os.File
	for i, n := range names {
		f, err := os.Create(filepath.Join(dir, n))
		if err != nil {
			return names, err
		}
		defer f.Close()
		files[i] = f
	}
	if err := fem.WriteGiDWith(m, r, files[0], files[1], fem.GiDOptions{Nodes: num.nodes, Elements: num.elements, Every: num.every, Without: num.without}); err != nil {
		return names, err
	}
	for _, f := range files {
		if err := f.Close(); err != nil {
			return names, err
		}
	}
	return names, nil
}

// prepareFolder makes the folder of the results. One that is not empty is used only with force, and only when femgo
// wrote it (it has a manifest.json); then it is emptied.
func prepareFolder(dir string, force bool) error {
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return os.MkdirAll(dir, 0o755)
	}
	if err != nil {
		return err
	}
	if len(entries) == 0 {
		return nil
	}
	if !force {
		return fmt.Errorf("%s is not empty: choose another folder with -o, or replace its results with -force", dir)
	}
	if _, err := os.Stat(filepath.Join(dir, results.FemManifest)); err != nil {
		return fmt.Errorf("%s was not written by femgo (it has no %s): it is not emptied", dir, results.FemManifest)
	}
	for _, e := range entries {
		if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
			return err
		}
	}
	return nil
}

// write leaves in dir the 3D model, the set of results with its manifest, the .zip of both and the whole result.
func write(dir string, export *fem.ViewerExport) (string, error) {
	glb, err := base64.StdEncoding.DecodeString(export.GLB)
	if err != nil {
		return "", err
	}
	// written first, so that the .zip takes it too
	if err := os.WriteFile(filepath.Join(dir, modelFile), glb, 0o644); err != nil {
		return "", err
	}
	data, err := json.Marshal(export.Results)
	if err != nil {
		return "", err
	}
	set, err := results.WriteFemResultsSet(data, zipFile, dir)
	if err != nil {
		return "", fmt.Errorf("the results could not be written as Parquet: %w", err)
	}
	if export.Result != nil {
		data, err := json.Marshal(export.Result)
		if err != nil {
			return "", err
		}
		if err := os.WriteFile(filepath.Join(dir, resultFile), data, 0o644); err != nil {
			return "", err
		}
	}
	return set, nil
}
