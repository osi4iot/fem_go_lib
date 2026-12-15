package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/osi4iot/fem_go_lib/results"
)

// The cantilever of fem/FORMAT.md §2, with its modes.
const cantilever = `{
  "problem": "structural",
  "elemType": "FRAME2D",
  "nodes": [[0, 0], [1, 0], [2, 0]],
  "elements": [[0, 1], [1, 2]],
  "materials": { "steel": { "E": 210e9, "nu": 0.3, "rho": 7850 } },
  "sections": { "IPE200": { "A": 2.85e-3, "Iz": 1.94e-5 } },
  "properties": [{ "elements": "all", "material": "steel", "section": "IPE200" }],
  "sets": { "base": { "x": 0 }, "tip": 2 },
  "supports": [{ "nodes": "base", "fix": "fixed" }],
  "analysis": { "type": "modal", "modes": 3 }
}`

func femgo(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var out, errs bytes.Buffer
	code := run(args, &out, &errs)
	return code, out.String(), errs.String()
}

func writeModel(t *testing.T, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "cantilever.json")
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestRun(t *testing.T) {
	path := writeModel(t, cantilever)
	code, out, errs := femgo(t, "run", path)
	if code != 0 || !strings.Contains(out, "Solved in") {
		t.Fatalf("%d %q %q", code, out, errs)
	}
	dir := strings.TrimSuffix(path, ".json") + "_results"
	manifest, err := os.ReadFile(filepath.Join(dir, results.FemManifest))
	if err != nil {
		t.Fatal(err)
	}
	set := results.FemResultsPath(manifest)
	if set == "" {
		t.Fatalf("no set in %s", manifest)
	}
	parquet, _ := filepath.Glob(filepath.Join(dir, set, "*.parquet"))
	if len(parquet) == 0 {
		t.Fatal("no Parquet files")
	}
	for _, name := range []string{modelFile, zipFile, resultFile} {
		if info, err := os.Stat(filepath.Join(dir, name)); err != nil || info.Size() == 0 {
			t.Fatal(name, err)
		}
	}
	var result struct {
		Summary struct {
			Modes []struct {
				F float64 `json:"f"`
			} `json:"modes"`
		} `json:"summary"`
	}
	data, _ := os.ReadFile(filepath.Join(dir, resultFile))
	if err := json.Unmarshal(data, &result); err != nil || len(result.Summary.Modes) != 3 || result.Summary.Modes[0].F <= 0 {
		t.Fatalf("%v %s", err, data[:min(len(data), 300)])
	}
	// the folder is not overwritten without -force, and with it only when femgo wrote it
	if code, _, errs := femgo(t, "run", path); code != 2 || !strings.Contains(errs, "-force") {
		t.Fatalf("%d %q", code, errs)
	}
	if code, _, errs := femgo(t, "run", "-force", path); code != 0 {
		t.Fatalf("%d %q", code, errs)
	}
	other := t.TempDir()
	os.WriteFile(filepath.Join(other, "notes.txt"), []byte("x"), 0o644)
	if code, _, errs := femgo(t, "run", "-force", "-o", other, path); code != 2 || !strings.Contains(errs, "not written by femgo") {
		t.Fatalf("%d %q", code, errs)
	}
	if _, err := os.Stat(filepath.Join(other, "notes.txt")); err != nil {
		t.Fatal(err)
	}
}

func TestCheck(t *testing.T) {
	code, out, errs := femgo(t, "check", writeModel(t, cantilever))
	if code != 0 || !strings.Contains(out, "The model is valid.") || !strings.Contains(out, "equations") {
		t.Fatalf("%d %q %q", code, out, errs)
	}
	wrong := strings.Replace(cantilever, `"nu": 0.3`, `"nu": 0.7`, 1)
	code, out, _ = femgo(t, "check", "-json", writeModel(t, wrong))
	var answer struct {
		Valid  bool `json:"valid"`
		Errors []struct {
			Path string `json:"path"`
		} `json:"errors"`
	}
	if err := json.Unmarshal([]byte(out), &answer); err != nil || code != 1 || answer.Valid || len(answer.Errors) == 0 {
		t.Fatalf("%d %v %q", code, err, out)
	}
}

func TestUsage(t *testing.T) {
	if code, _, _ := femgo(t); code != 2 {
		t.Fatal(code)
	}
	if code, _, _ := femgo(t, "solve"); code != 2 {
		t.Fatal(code)
	}
	if code, _, _ := femgo(t, "run"); code != 2 {
		t.Fatal(code)
	}
	if code, out, _ := femgo(t, "version"); code != 0 || !strings.HasPrefix(out, "femgo ") {
		t.Fatal(code, out)
	}
	if code, _, _ := femgo(t, "run", filepath.Join(t.TempDir(), "none.json")); code != 2 {
		t.Fatal(code)
	}
}
