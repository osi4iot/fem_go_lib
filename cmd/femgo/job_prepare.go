package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/osi4iot/fem_go_lib/femmodel"
)

// A job prepare makes a FEM model of OSI4IOT (package femmodel) of the file it comes from: a CAD file, meshed with Gmsh (the
// tool gmsh, or that of FEMGO_GMSH, must be there), a scene, or a model too large for the service pipelines. With modelFiles
// it keeps the data of that earlier model; without a file, it checks and draws that model.

type jobPrepare struct {
	Source   string          `json:"source,omitempty"` // the file, in the folder of the job
	Meshing  json.RawMessage `json:"meshing,omitempty"`
	KeepFile bool            `json:"keepFile,omitempty"`
	Origin   string          `json:"origin,omitempty"` // of a model without a file
}

// what a model takes while it is prepared: see fem_model.go of pipelines, in OSI4IOT
const (
	prepareBytesPerElement = 6 << 10
	prepareBytesPerByte    = 32
	maxPrepareElements     = 5_000_000
)

func (p *jobPrepare) check(files *jobModelFiles) error {
	if p.Source == "" && files == nil {
		return errModel{errors.New("the input of the job: a job prepare has prepare.source, modelFiles or both")}
	}
	if p.Source != "" && (p.Source != filepath.Base(p.Source) || !filepath.IsLocal(p.Source)) {
		return errModel{fmt.Errorf("the input of the job: %q is not a file of its folder", p.Source)}
	}
	return nil
}

func runPrepare(ctx context.Context, dir, out string, spec *jobSpec, maxMemoryMB int, log io.Writer) error {
	memory := int64(maxMemoryMB) << 20
	limits := femmodel.Limits{MaxBytes: min(maxJobInput, memory/prepareBytesPerByte), MaxElements: int(min(maxPrepareElements, memory/prepareBytesPerElement)), MaxMemoryMB: maxMemoryMB}
	var mesh, data string
	if f := spec.ModelFiles; f != nil {
		mesh, data = filepath.Join(dir, f.Mesh), filepath.Join(dir, f.Data)
	}
	p, err := prepared(ctx, dir, spec.Prepare, mesh, data, limits, log)
	if ctx.Err() != nil {
		return fmt.Errorf("the preparation was stopped: %w", context.Cause(ctx))
	}
	result, refused := femmodel.Refused(err)
	if err != nil && !refused {
		return err
	}
	if err == nil {
		result = p.Result()
		for name, content := range map[string][]byte{"mesh.json.gz": p.Mesh, "data.json.gz": p.Data, "view.json.gz": p.View} {
			if err := writeGzip(filepath.Join(out, name), content); err != nil {
				return err
			}
		}
	}
	text, err := json.Marshal(result)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(out, resultFile), text, 0o644)
}

func prepared(ctx context.Context, dir string, spec *jobPrepare, mesh, data string, limits femmodel.Limits, log io.Writer) (p *femmodel.Prepared, err error) {
	defer func() {
		if x := recover(); x != nil {
			err = &femmodel.SourceError{Message: fmt.Sprintf("the model could not be read: %v", x)}
		}
	}()
	if spec.Source == "" {
		text, err := femmodel.JoinFiles(mesh, data, maxJobInput)
		if err != nil {
			return nil, err
		}
		var model map[string]any
		if err := json.Unmarshal(text, &model); err != nil {
			return nil, &femmodel.SourceError{Message: "the data are not those of a FEM model: " + err.Error()}
		}
		return femmodel.Prepare(model, spec.Origin, nil, limits)
	}
	meshing, err := femmodel.ReadMeshing(spec.Meshing)
	if err != nil {
		return nil, err
	}
	gmsh := os.Getenv("FEMGO_GMSH")
	if gmsh == "" {
		gmsh, _ = exec.LookPath("gmsh")
	}
	return femmodel.PrepareSource(ctx, &femmodel.Source{File: filepath.Join(dir, spec.Source), Meshing: meshing, Mesh: mesh, Data: data,
		KeepFile: spec.KeepFile, Gmsh: gmsh, Dir: dir, Log: log, Limits: limits})
}

func writeGzip(file string, content []byte) error {
	var b bytes.Buffer
	w := gzip.NewWriter(&b)
	if _, err := w.Write(content); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return os.WriteFile(file, b.Bytes(), 0o644)
}
