package femmodel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"strings"

	"github.com/osi4iot/fem_go_lib/fem"
)

// Origins of the models that are meshed here.
const (
	Scene = "scene"
	CAD   = "cad"
)

// ErrNeedsGmsh is a CAD file where there is no Gmsh to mesh it.
var ErrNeedsGmsh = errors.New("a CAD file is meshed with Gmsh, which is not here")

// Source is a file to make a model of, and what is kept of an earlier one.
type Source struct {
	File    string
	Meshing *Meshing // of a geometry; nil: as the platform chooses
	// Mesh and Data are the files of the earlier model of which this one is another mesh or a corrected file; "" none.
	Mesh string
	Data string
	// KeepFile takes the data of the file, if it has them (GiD, JSON), and not those of the earlier model.
	KeepFile bool
	// Geometry leaves a CAD file without a mesh: it is drawn, and its data can be given.
	Geometry bool
	Gmsh     string    // the program; "" none
	Dir      string    // for the temporary files; "" that of the system
	Log      io.Writer // may be nil
	Limits   Limits
}

// PrepareSource makes the model of a file.
func PrepareSource(ctx context.Context, s *Source) (*Prepared, error) {
	meshing := s.Meshing
	if meshing == nil {
		meshing = &Meshing{}
	}
	var model map[string]any
	var origin string
	var warnings []string
	var err error
	switch ext := strings.ToLower(filepath.Ext(s.File)); {
	case IsCAD(s.File):
		if s.Gmsh == "" {
			return nil, ErrNeedsGmsh
		}
		if meshing.CAD == nil {
			meshing.CAD = &CADMeshing{}
		}
		meshing.Scene = nil
		if err := s.Limits.file(s.File); err != nil {
			return nil, err
		}
		origin = CAD
		model, warnings, err = meshCAD(ctx, s.File, meshing.CAD, s)
	case ext == ".glb":
		if meshing.Scene == nil {
			meshing.Scene = &fem.SceneOptions{}
		}
		meshing.CAD = nil
		if err := s.Limits.file(s.File); err != nil {
			return nil, err
		}
		origin = Scene
		model, warnings, err = meshScene(s.File, meshing.Scene)
	default:
		meshing = nil
		model, origin, warnings, err = Read(s.File, s.Limits)
	}
	if err != nil {
		return nil, err
	}
	var kept *Kept
	if s.Mesh != "" && s.Data != "" && !(s.KeepFile && meshing == nil) {
		// (the mesh of a generator, made: its sets are names too)
		if model, err = fem.PlainModel(model); err != nil {
			return nil, meshProblem(err)
		}
		if kept, err = s.keep(model, meshing != nil); err != nil {
			return nil, err
		}
	}
	p, err := Prepare(model, origin, warnings, s.Limits)
	if err != nil {
		return nil, err
	}
	p.Meshing, p.Summary.Kept = meshing, kept
	return p, nil
}

// PrepareData prepares the data that somebody changed over the mesh of an earlier model (their files, as JoinFiles reads
// them), and gives that mesh, if it comes from a CAD file, the groups that meshing names now: it is not made again.
func PrepareData(mesh, data string, meshing *Meshing, origin string, maxBytes int64, limits Limits) (*Prepared, error) {
	text, err := JoinFiles(mesh, data, maxBytes)
	if err != nil {
		return nil, err
	}
	var model map[string]any
	if err := json.Unmarshal(text, &model); err != nil {
		return nil, refuse("the data are not those of a FEM model: %v", err)
	}
	var warnings []string
	var other *Problem
	changed := false
	if g := geometryIn(model); g != nil && g.From == CAD {
		told := g.Groups != nil
		if meshing != nil && meshing.CAD != nil {
			if warnings, changed, err = regroup(model, g, meshing.CAD); err != nil {
				return nil, err
			}
		}
		again := false
		if told { // (one meshed before does not say which parts have elements)
			if again, other, err = reassign(model, g); err != nil {
				return nil, err
			}
		}
		if changed = changed || again; changed {
			if model, err = plain(model); err != nil {
				return nil, err
			}
		}
	}
	p, err := Prepare(model, origin, warnings, limits)
	if err != nil {
		return nil, err
	}
	if meshing != nil && meshing.CAD != nil {
		p.Meshing = meshing
	}
	if p.MeshChanged = changed; other != nil {
		p.Problems, p.Valid = append([]Problem{*other}, p.Problems...), false
	}
	return p, nil
}

// geometryIn is the geometry that a model comes from, nil if there is none.
func geometryIn(model map[string]any) *Geometry {
	if object(model["geometry"]) == nil {
		return nil
	}
	g := &Geometry{}
	text, err := json.Marshal(model["geometry"])
	if err != nil || json.Unmarshal(text, g) != nil {
		return nil
	}
	return g
}

func (l Limits) file(name string) error {
	info, err := os.Stat(name)
	if err == nil && info.Size() > l.MaxBytes {
		return &SourceError{Message: fmt.Sprintf("the file has %d MB: at most %d MB", info.Size()>>20, l.MaxBytes>>20), TooLarge: true}
	}
	return err
}

// earlier reads the files of the earlier model: its mesh and its data.
func (s *Source) earlier() (parts [2]map[string]any, err error) {
	for i, file := range []string{s.Mesh, s.Data} {
		text, err := readGzip(file, 4*max(s.Limits.MaxBytes, 1<<28))
		if err != nil {
			return parts, err
		}
		if err := json.Unmarshal(text, &parts[i]); err != nil {
			return parts, fmt.Errorf("the earlier model cannot be read: %w", err)
		}
	}
	return parts, nil
}

// dataFor are the data that the model of a geometry will have: those that are made for it or, if there is an earlier one,
// its own, as keep gives them.
func (s *Source) dataFor(g *probed) (map[string]any, error) {
	groups := map[string]any{}
	for name := range g.Groups {
		groups[name] = map[string]any{}
	}
	model := map[string]any{"groups": groups}
	maps.Copy(model, g.Made)
	model, err := plain(model)
	if err != nil || s.Mesh == "" || s.Data == "" {
		return model, err
	}
	_, err = s.keep(model, true)
	return model, err
}

// keep gives model the data of the earlier one.
func (s *Source) keep(model map[string]any, geometry bool) (*Kept, error) {
	parts, err := s.earlier()
	if err != nil {
		return nil, err
	}
	if !geometry && model["scene"] == nil {
		return keepData(model, parts[0], parts[1], nil), nil
	}
	made := object(object(parts[0]["geometry"])["made"])
	if made == nil {
		// the earlier one was not meshed here: nothing of its data is of a mesher
		made = map[string]any{}
	}
	return keepData(model, parts[0], parts[1], made), nil
}

// meshScene makes the model of a scene.
func meshScene(file string, opts *fem.SceneOptions) (map[string]any, []string, error) {
	glb, err := os.ReadFile(file)
	if err != nil {
		return nil, nil, err
	}
	m, err := fem.FromScene(glb, *opts)
	if err != nil {
		return nil, nil, refuse("the scene could not be meshed: %v", err)
	}
	if m.Report.Elements == 0 {
		return nil, nil, refuse("no object of the scene became a bar, a shell or a solid: %s", strings.Join(m.Report.Warnings, "; "))
	}
	if m.Model["analysis"] == nil {
		m.Model["analysis"] = map[string]any{"type": "static"}
	}
	_, made := Split(m.Model)
	delete(made, "scene")
	// (how it was meshed is kept with the version, and not in its data)
	delete(m.Model, "scene")
	m.Model["geometry"] = Geometry{From: Scene, Objects: m.Report.Objects, Missing: m.Report.Missing, Made: made}
	model, err := plain(m.Model)
	return model, m.Report.Warnings, err
}

// Result is what is told of a model that was prepared: the state of a version in OSI4IOT.
type Result struct {
	State    string    `json:"state"` // ready, invalid (it is seen, but cannot be calculated), geometry (it has no mesh yet) or failed
	Origin   string    `json:"origin,omitempty"`
	MeshHash string    `json:"meshHash,omitempty"`
	Summary  *Summary  `json:"summary,omitempty"`
	Problems []Problem `json:"problems,omitempty"`
	Meshing  *Meshing  `json:"meshing,omitempty"`
	Error    string    `json:"error,omitempty"`
	// of a failed one: with more memory it may be read
	TooLarge bool `json:"tooLarge,omitempty"`
}

// Result tells of p.
func (p *Prepared) Result() *Result {
	state := "ready"
	switch {
	case p.Summary.Unmeshed:
		state = "geometry"
	case !p.Valid:
		state = "invalid"
	}
	return &Result{State: state, Origin: p.Origin, MeshHash: Hash(p.Mesh), Summary: &p.Summary, Problems: p.Problems, Meshing: p.Meshing}
}

// Refused tells of a file that has no model that can be read; false when the error is not of the file.
func Refused(err error) (*Result, bool) {
	refused, ok := errors.AsType[*SourceError](err)
	if !ok {
		return nil, false
	}
	return &Result{State: "failed", Error: refused.Message, TooLarge: refused.TooLarge}, true
}
