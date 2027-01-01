package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/osi4iot/fem_go_lib/femmodel"
)

func copyFile(t *testing.T, from, to string) {
	t.Helper()
	data, err := os.ReadFile(from)
	if err == nil {
		err = os.WriteFile(to, data, 0o600)
	}
	if err != nil {
		t.Fatal(err)
	}
}

func preparedIn(t *testing.T, dir string) (r femmodel.Result) {
	t.Helper()
	if code, out, errs := femgo(t, "job", dir); code != 0 {
		t.Fatalf("%d %q %q", code, out, errs)
	}
	text, err := os.ReadFile(filepath.Join(dir, "out", "result.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(text, &r); err != nil {
		t.Fatal(err)
	}
	return r
}

// A job prepare: a scene, then its model checked alone, meshed again with its data, and a file that is not a model
func TestJobPrepare(t *testing.T) {
	first := jobFolder(t, `{"kind": "prepare", "prepare": {"source": "tank.glb"}}`, false)
	copyFile(t, "../../fem/testdata/scene_tank_surfaces.glb", filepath.Join(first, "tank.glb"))
	r := preparedIn(t, first)
	if r.State != "invalid" || r.Origin != "scene" || r.MeshHash == "" || r.Meshing == nil || r.Meshing.Scene == nil || r.Summary.Elements == 0 {
		t.Fatalf("%+v", r)
	}
	for _, input := range []string{
		`{"kind": "prepare", "prepare": {"origin": "scene"}, "modelFiles": {"mesh": "mesh.json.gz", "data": "data.json.gz"}}`,
		`{"kind": "prepare", "prepare": {"source": "tank.glb", "meshing": {"scene": {"thicknesses": {"Base": 0.01, "Cubierta": 0.01, "Paredes": 0.01}}}}, "modelFiles": {"mesh": "mesh.json.gz", "data": "data.json.gz"}}`,
	} {
		again := jobFolder(t, input, false)
		for _, name := range []string{"mesh.json.gz", "data.json.gz"} {
			copyFile(t, filepath.Join(first, "out", name), filepath.Join(again, name))
		}
		copyFile(t, filepath.Join(first, "tank.glb"), filepath.Join(again, "tank.glb"))
		got := preparedIn(t, again)
		// (the thickness of a shell also sizes its triangles)
		if got.Origin != "scene" || got.Meshing == nil && got.Summary.Elements != r.Summary.Elements {
			t.Errorf("%s: %+v", input, got)
		}
		if meshed := got.Meshing != nil; meshed && (got.State != "ready" || got.Summary.Kept == nil || got.Summary.Kept.Missing != nil) || !meshed && got.MeshHash != r.MeshHash {
			t.Errorf("%s: %+v", input, got)
		}
	}
	wrong := jobFolder(t, `{"kind": "prepare", "prepare": {"source": "model.json"}}`, false)
	if err := os.WriteFile(filepath.Join(wrong, "model.json"), []byte("not a model"), 0o600); err != nil {
		t.Fatal(err)
	}
	if r := preparedIn(t, wrong); r.State != "failed" || !strings.Contains(r.Error, "not a FEM model") {
		t.Errorf("%+v", r)
	}
	for _, input := range []string{`{"kind": "prepare"}`, `{"kind": "prepare", "prepare": {"source": "../a.step"}}`, `{"kind": "viewer", "model": {}, "prepare": {}}`,
		`{"kind": "prepare", "prepare": {"source": "a.step"}, "model": {}}`} {
		if code, out, _ := femgo(t, "job", jobFolder(t, input, false)); code != 1 || !strings.Contains(out, `"failed"`) {
			t.Errorf("%s: %d %q", input, code, out)
		}
	}
}

func TestJobPrepareCAD(t *testing.T) {
	if _, err := exec.LookPath("gmsh"); err != nil && os.Getenv("FEMGO_GMSH") == "" {
		t.Skip("there is no gmsh (FEMGO_GMSH)")
	}
	dir := jobFolder(t, `{"kind": "prepare", "prepare": {"source": "plate.xao", "meshing": {"cad": {"size": 0.02}}}}`, false)
	copyFile(t, "../../femmodel/testdata/plate.xao", filepath.Join(dir, "plate.xao"))
	if r := preparedIn(t, dir); r.State != "ready" || r.Origin != "cad" || r.Meshing.CAD.Size != 0.02 {
		t.Errorf("%+v", r)
	}
	// only its geometry, which is not calculated, and then its mesh with the data it had
	drawn := jobFolder(t, `{"kind": "prepare", "prepare": {"source": "plate.xao", "geometry": true}}`, false)
	copyFile(t, "../../femmodel/testdata/plate.xao", filepath.Join(drawn, "plate.xao"))
	r := preparedIn(t, drawn)
	if r.State != "geometry" || !r.Summary.Unmeshed || r.MeshHash == "" {
		t.Fatalf("%+v", r)
	}
	meshed := jobFolder(t, `{"kind": "prepare", "prepare": {"source": "plate.xao", "meshing": {"cad": {"size": 0.02}}}, "modelFiles": {"mesh": "mesh.json.gz", "data": "data.json.gz"}}`, false)
	copyFile(t, "../../femmodel/testdata/plate.xao", filepath.Join(meshed, "plate.xao"))
	for _, name := range []string{"mesh.json.gz", "data.json.gz"} {
		copyFile(t, filepath.Join(drawn, "out", name), filepath.Join(meshed, name))
	}
	if r := preparedIn(t, meshed); r.State != "ready" || r.Summary.Unmeshed || r.Summary.Kept == nil || r.Summary.Kept.Missing != nil {
		t.Errorf("%+v", r)
	}
}
