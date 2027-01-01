// Package femmodel prepares the FEM models that OSI4IOT keeps in a digital twin (docs/modelos_fem.md there): it reads the
// file they come from (the JSON of fem, or what the problemtype of GiD writes), parts it into the mesh and the data, which
// is the small part that people see and change, and gives the drawing, the summary and the problems of the model.
package femmodel

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/osi4iot/fem_go_lib/fem"
	"github.com/osi4iot/fem_go_lib/gidmodel"
)

// The programs a model may come from.
const (
	JSON = "json"
	GiD  = "gid"
)

// Limits of what is read.
type Limits struct {
	MaxBytes    int64 // of the file, and of each one inside a .zip once decompressed
	MaxElements int
	MaxMemoryMB int // to compare the estimate of the model with
}

// SourceError is a file that has no model that can be read.
// TooLarge: with more memory it may be read.
type SourceError struct {
	Message  string
	TooLarge bool
}

func (e *SourceError) Error() string { return e.Message }

func refuse(format string, a ...any) error { return &SourceError{Message: fmt.Sprintf(format, a...)} }

// Problem is something wrong (level error: the model cannot be calculated) or doubtful (warning) in a model.
type Problem struct {
	Level   string `json:"level"`
	Path    string `json:"path,omitempty"`
	Message string `json:"message"`
}

// Summary is that of the model with where it comes from.
type Summary struct {
	*fem.ModelSummary
	Origin string `json:"origin"`
	// Unmeshed: it is a geometry without a mesh yet, which cannot be calculated
	Unmeshed bool `json:"unmeshed,omitempty"`
	// of a model meshed again or of a corrected file: what came of its data
	Kept *Kept `json:"kept,omitempty"`
	// the values that a calculation may change
	Parameters map[string]*fem.Parameter `json:"parameters,omitempty"`
}

// Prepared is a model ready to be kept.
type Prepared struct {
	Origin   string
	Meshing  *Meshing // of a geometry: how it was meshed, with its references brought up to date
	Mesh     []byte   // the keys of its mesh, as JSON
	Data     []byte   // the other ones
	View     []byte   // fem.ModelView
	Summary  Summary
	Problems []Problem
	Valid    bool
	// MeshChanged: PrepareData gave the mesh other groups
	MeshChanged bool
}

// Hash names a content.
func Hash(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:16])
}

// Read reads the model of a file: a .json, or a .zip with one or with <project>.dat and <project>-tree.xml of GiD.
func Read(file string, limits Limits) (model map[string]any, origin string, warnings []string, err error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, "", nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, "", nil, err
	}
	if info.Size() > limits.MaxBytes {
		return nil, "", nil, limits.file(file)
	}
	head := make([]byte, 4)
	n, _ := io.ReadFull(f, head)
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, "", nil, err
	}
	if !bytes.Equal(head[:n], []byte("PK\x03\x04")) {
		model, err = readJSON(f, limits)
		return model, JSON, nil, err
	}
	z, err := zip.NewReader(f, info.Size())
	if err != nil {
		return nil, "", nil, refuse("the file is not a valid zip: %v", err)
	}
	return readZip(z, limits)
}

func readZip(z *zip.Reader, limits Limits) (map[string]any, string, []string, error) {
	trees, meshes, models := map[string]*zip.File{}, map[string]*zip.File{}, []*zip.File{}
	for _, f := range z.File {
		name := strings.ReplaceAll(f.Name, "\\", "/")
		if f.FileInfo().IsDir() || strings.HasPrefix(name, "__MACOSX/") || strings.HasPrefix(path.Base(name), ".") {
			continue
		}
		switch {
		case strings.HasSuffix(name, "-tree.xml"):
			trees[strings.TrimSuffix(name, "-tree.xml")] = f
		case strings.HasSuffix(name, ".dat"):
			meshes[strings.TrimSuffix(name, ".dat")] = f
		case strings.HasSuffix(strings.ToLower(name), ".json"):
			models = append(models, f)
		}
	}
	var projects []string
	for base := range trees {
		if meshes[base] != nil {
			projects = append(projects, base)
		}
	}
	slices.Sort(projects)
	switch {
	case len(projects) > 1:
		return nil, "", nil, refuse("the zip has several projects of GiD (%s): it must have one", strings.Join(projects, ", "))
	case len(projects) == 1:
		return readGiD(meshes[projects[0]], trees[projects[0]], limits)
	case len(models) == 1:
		r, err := open(models[0], limits)
		if err != nil {
			return nil, "", nil, err
		}
		defer r.Close()
		model, err := readJSON(r, limits)
		return model, JSON, nil, err
	case len(meshes) > 0 || len(trees) > 0:
		return nil, "", nil, refuse("a project of GiD needs its two files, <project>.dat and <project>-tree.xml, which the problemtype femgo writes when it calculates (Calculate, or Calculation > Write files)")
	}
	return nil, "", nil, refuse("the zip has neither a project of GiD (<project>.dat and <project>-tree.xml) nor one .json with a model")
}

type limited struct {
	io.Reader
	io.Closer
}

func open(f *zip.File, limits Limits) (io.ReadCloser, error) {
	tooLong := refuse("%s has more than %d MB once decompressed", f.Name, limits.MaxBytes>>20)
	if f.UncompressedSize64 > uint64(limits.MaxBytes) {
		return nil, tooLong
	}
	r, err := f.Open()
	if err != nil {
		return nil, refuse("%s: %v", f.Name, err)
	}
	return limited{io.LimitReader(r, limits.MaxBytes+1), r}, nil // (its directory may lie about its size)
}

func readGiD(mesh, tree *zip.File, limits Limits) (map[string]any, string, []string, error) {
	r, err := open(mesh, limits)
	if err != nil {
		return nil, "", nil, err
	}
	defer r.Close()
	m, err := gidmodel.ReadMesh(r)
	if err != nil {
		return nil, "", nil, refuse("%s: %v", path.Base(mesh.Name), err)
	}
	if err := limits.elements(len(m.Elements)); err != nil {
		return nil, "", nil, err
	}
	t, err := open(tree, limits)
	if err != nil {
		return nil, "", nil, err
	}
	defer t.Close()
	data, err := gidmodel.ReadTree(t)
	if err != nil {
		return nil, "", nil, refuse("%s: %v", path.Base(tree.Name), err)
	}
	model, _, warnings, err := gidmodel.Model(m, data)
	if err != nil {
		return nil, "", nil, refuse("the project of GiD: %v", err)
	}
	// (with the types of what is read from JSON)
	text, err := json.Marshal(model)
	if err != nil {
		return nil, "", nil, err
	}
	model, err = readJSON(bytes.NewReader(text), limits)
	return model, GiD, warnings, err
}

func (l Limits) elements(n int) error {
	if n > l.MaxElements {
		return &SourceError{Message: fmt.Sprintf("the model has %d elements: at most %d", n, l.MaxElements), TooLarge: true}
	}
	return nil
}

func readJSON(r io.Reader, limits Limits) (map[string]any, error) {
	d := json.NewDecoder(r)
	var model map[string]any
	if err := d.Decode(&model); err != nil {
		return nil, refuse("the file is not a FEM model: %v", err)
	}
	if d.More() {
		return nil, refuse("the file is not a FEM model: there are data after it")
	}
	// the input of a job of fem_runner has the model inside
	if inside, ok := model["model"].(map[string]any); ok && model["nodes"] == nil && model["mesh"] == nil {
		model = inside
	}
	if model["study"] != nil || model["points"] != nil || model["cases"] != nil && model["nodes"] == nil {
		return nil, refuse("the file is a study, with a model for each point: only a single model can be kept")
	}
	elements, _ := model["elements"].([]any)
	if err := limits.elements(len(elements)); err != nil {
		return nil, err
	}
	return model, nil
}

// Split parts a model into the keys of its mesh and the other ones.
func Split(model map[string]any) (mesh, data map[string]any) {
	mesh, data = map[string]any{}, map[string]any{}
	for key, v := range model {
		if fem.IsMesh(key) {
			mesh[key] = v
		} else {
			data[key] = v
		}
	}
	return mesh, data
}

// Join makes the model of a mesh and some data.
func Join(mesh, data []byte) ([]byte, error) {
	model := map[string]json.RawMessage{}
	for _, part := range [][]byte{mesh, data} {
		if err := json.Unmarshal(part, &model); err != nil {
			return nil, err
		}
	}
	return json.Marshal(model)
}

// JoinFiles makes the model of the files of its mesh and its data, gzip of JSON, as OSI4IOT keeps them.
func JoinFiles(mesh, data string, maxBytes int64) ([]byte, error) {
	var parts [2][]byte
	for i, file := range []string{mesh, data} {
		var err error
		if parts[i], err = readGzip(file, maxBytes); err != nil {
			return nil, fmt.Errorf("%s: %w", path.Base(file), err)
		}
	}
	return Join(parts[0], parts[1])
}

func readGzip(file string, maxBytes int64) ([]byte, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(z, maxBytes+1))
	if err == nil && int64(len(data)) > maxBytes {
		err = fmt.Errorf("it has more than %d MB once decompressed", maxBytes>>20)
	}
	return data, err
}

// Prepare makes what is kept of a model. The error is that of one whose mesh cannot be read.
func Prepare(model map[string]any, origin string, warnings []string, limits Limits) (*Prepared, error) {
	model, err := fem.PlainModel(model)
	if err != nil {
		return nil, meshProblem(err)
	}
	elements, _ := model["elements"].([]any)
	if err := limits.elements(len(elements)); err != nil {
		return nil, err
	}
	p := &Prepared{Origin: origin, Problems: []Problem{}}
	mesh, data := Split(model)
	if p.Mesh, err = json.Marshal(mesh); err != nil {
		return nil, err
	}
	if p.Data, err = json.Marshal(data); err != nil {
		return nil, err
	}
	// (what is seen is the model with the values by default; the data keep their parameters)
	parameters, _ := fem.ReadParameters(model)
	filled, used, bad := fem.FillParameters(model, nil)
	model = filled
	view, summary, problems, said, err := fem.ViewModel(model, fem.Options{MaxMemoryMB: limits.MaxMemoryMB})
	if err != nil {
		return nil, meshProblem(err)
	}
	if invalid, ok := errors.AsType[*fem.ValidationError](bad); ok {
		// (what the places without a value give is said already)
		given := map[string]bool{}
		for _, e := range invalid.Errors {
			given[e.Path] = true
		}
		problems = append(slices.Clone(invalid.Errors), slices.DeleteFunc(problems, func(e fem.FieldError) bool { return given[e.Path] })...)
	}
	p.Problems = append(p.Problems, notMeshed(model, together(problems))...)
	p.Valid = len(problems) == 0
	for _, name := range slices.Sorted(maps.Keys(parameters)) {
		if !slices.Contains(used, name) {
			p.Problems = append(p.Problems, Problem{"warning", "parameters." + name, "nothing in the data has it: write {{param." + name + "}} in place of a value"})
		}
	}
	for _, w := range append(slices.Clone(warnings), said...) {
		p.Problems = append(p.Problems, Problem{"warning", "", w})
	}
	unmeshed := object(model["geometry"])["unmeshed"] == true
	if unmeshed {
		// (there are no mesh to tell of, and no data missing yet)
		if g := geometryIn(model); g != nil {
			g.asGeometry(view, summary)
		}
		p.Problems = append(p.Problems, slices.DeleteFunc(doubts(model, summary), func(d Problem) bool { return d.Path == "loads" })...)
	} else {
		p.Problems = append(p.Problems, doubts(model, summary)...)
	}
	p.Problems = append(p.Problems, joints(model)...)
	if summary.Quality != nil && summary.Quality.Poor > 0 {
		p.Problems = append(p.Problems, Problem{"warning", "elements", fmt.Sprintf("%d elements have a poor shape (the worst, %.2g of 1): see them by quality", summary.Quality.Poor, summary.Quality.Min)})
	}
	p.Summary = Summary{ModelSummary: summary, Origin: origin, Parameters: parameters, Unmeshed: unmeshed}
	p.View, err = json.Marshal(view)
	return p, err
}

// notMeshed says why a group of the geometry is not in the mesh: its parts have no properties, or had none when it was made.
func notMeshed(model map[string]any, problems []Problem) []Problem {
	groups := object(object(model["geometry"])["groups"])
	for i := range problems {
		if m := noGroup.FindStringSubmatch(problems[i].Message); m != nil && has(groups, m[1]) {
			problems[i].Message = fmt.Sprintf("%s is of parts of the geometry that were not meshed: with Properties on them, mesh it again", m[1])
		}
	}
	return problems
}

var (
	noGroup     = regexp.MustCompile(`there is no set or group "([^"]+)"`)
	ofElement   = regexp.MustCompile(`^elements\[\d+\]$`)
	needsOfPart = regexp.MustCompile(`^the section (.+) needs (\w+)$`)
)

// together says once what is wrong with many elements, and at the section that lacks something.
func together(problems []fem.FieldError) []Problem {
	out := []Problem{}
	at, count := map[string]int{}, map[string]int{}
	for _, e := range problems {
		if ofElement.MatchString(e.Path) {
			if count[e.Message]++; count[e.Message] > 1 {
				continue
			}
			at[e.Message] = len(out)
		}
		out = append(out, Problem{"error", e.Path, e.Message})
	}
	for message, k := range at {
		if m := needsOfPart.FindStringSubmatch(message); m != nil {
			out[k].Path = "sections." + m[1] + "." + m[2]
		} else if n := count[message]; n > 1 {
			out[k].Message = fmt.Sprintf("%s (and %d elements more)", message, n-1)
		}
	}
	return out
}

func meshProblem(err error) error {
	if invalid, ok := errors.AsType[*fem.ValidationError](err); ok {
		return refuse("the mesh of the model cannot be read: %v", invalid)
	}
	return err
}
