package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"github.com/osi4iot/fem_go_lib/fem"
	"github.com/osi4iot/fem_go_lib/gidmodel"
)

// gidCommand calculates what the problemtype femgo of GiD wrote: <project>.dat (the mesh and the groups) and
// <project>-tree.xml (its data). It leaves beside them <project>.json (the model), <project>.post.msh and
// <project>.post.res (the results for the postprocess of GiD), <project>.summary and, if the tree asks for it, <project>_results (the
// set of results of OSI4IOT).
func gidCommand(args []string, stdout, stderr io.Writer) error {
	c := common{log: stdout}
	var modelOnly bool
	f := newFlags("gid", "<project folder>/<project name>", stderr)
	c.flags(f)
	f.BoolVar(&modelOnly, "model", false, "only write <project>.json, the model, without solving it")
	base, err := oneFile(f, args)
	if err != nil {
		return err
	}
	base = strings.TrimSuffix(base, ".dat")
	mesh, tree, err := readGiD(base)
	if err != nil {
		return err
	}
	model, runOpts, warnings, err := gidmodel.Model(mesh, tree)
	if err != nil {
		return errModel{err}
	}
	for _, w := range warnings {
		fmt.Fprintln(stdout, "Warning:", w)
	}
	data, err := json.MarshalIndent(model, "", " ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(base+".json", data, 0o644); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Model: %s.json\n", filepath.Base(base))
	if modelOnly {
		return nil
	}
	m, err := fem.ParseJSON(data)
	if err != nil {
		return errModel{err}
	}
	if runOpts.MaxMemoryMB > 0 && !flagGiven(f, "max-memory") {
		c.maxMemoryMB = runOpts.MaxMemoryMB
	}
	c.limitMemory(stdout)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if runOpts.TimeoutMin > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(runOpts.TimeoutMin*float64(time.Minute)))
		defer cancel()
	}
	if !c.quiet {
		fmt.Fprint(stdout, "\nProgress of the calculation. On the left, the time since it started.\n\n")
	}
	begin := time.Now()
	var r *fem.Result
	opts := c.options()
	opts.LoadSteps = true // each load step of a nonlinear static analysis, a step of the postprocess
	if runOpts.ResultsSet {
		out := base + "_results"
		if err := os.RemoveAll(out); err != nil {
			return err
		}
		if err := os.MkdirAll(out, 0o755); err != nil {
			return err
		}
		export, err := fem.ExportViewer(ctx, m, opts, nil)
		if err != nil {
			return errModel{err}
		}
		if _, err := write(out, export); err != nil {
			return err
		}
		r = export.Result
		fmt.Fprintf(stdout, "Results for OSI4IOT: %s/%s\n", filepath.Base(out), zipFile)
	} else if r, err = fem.Solve(ctx, m, opts); err != nil {
		return errModel{err}
	}
	// the nodes and elements with their numbers in GiD
	num := numbers{nodes: runOpts.NodeIDs, elements: runOpts.ElementIDs, gid: true, every: runOpts.Every, without: runOpts.Without}
	if _, err := writeGiD(filepath.Dir(base), filepath.Base(base), m, r, num); err != nil {
		return fmt.Errorf("the files of GiD could not be written: %w", err)
	}
	fmt.Fprintf(stdout, "\nFinished in %s%s, with the results written: %s.post.res\n", fem.Seconds(time.Since(begin).Seconds()), peakText(),
		filepath.Base(base))
	for _, w := range r.Warnings {
		fmt.Fprintln(stdout, "Warning:", w)
	}
	// the summary goes to a file of its own, which the button Summary of the postprocess shows
	var summary bytes.Buffer
	report(&summary, r, num)
	if err := os.WriteFile(base+".summary", bytes.TrimLeft(summary.Bytes(), "\n"), 0o644); err != nil {
		return err
	}
	return nil
}

func readGiD(base string) (*gidmodel.Mesh, *gidmodel.Node, error) {
	f, err := os.Open(base + ".dat")
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	mesh, err := gidmodel.ReadMesh(f)
	if err != nil {
		return nil, nil, errModel{fmt.Errorf("%s.dat: %w", filepath.Base(base), err)}
	}
	t, err := os.Open(base + "-tree.xml")
	if err != nil {
		return nil, nil, err
	}
	defer t.Close()
	tree, err := gidmodel.ReadTree(t)
	if err != nil {
		return nil, nil, errModel{err}
	}
	return mesh, tree, nil
}

// flagGiven says whether the option was on the command line.
func flagGiven(f *flag.FlagSet, name string) bool {
	given := false
	f.Visit(func(fl *flag.Flag) { given = given || fl.Name == name })
	return given
}
