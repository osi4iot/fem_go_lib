package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/klauspost/compress/zstd"

	"github.com/osi4iot/fem_go_lib/results"
)

// jobEvents are the events that femgo job wrote, in order.
func jobEvents(t *testing.T, out string) []map[string]any {
	t.Helper()
	var list []map[string]any
	for line := range strings.SplitSeq(strings.TrimSpace(out), "\n") {
		var e map[string]any
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			t.Fatalf("a line that is not an event: %q", line)
		}
		list = append(list, e)
	}
	return list
}

func jobFolder(t *testing.T, input string, compressed bool) string {
	t.Helper()
	dir := t.TempDir()
	name, data := jobInput, []byte(input)
	if compressed {
		z, err := zstd.NewWriter(nil)
		if err != nil {
			t.Fatal(err)
		}
		name, data = jobInputZstd, z.EncodeAll(data, nil)
	}
	if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestJobViewer(t *testing.T) {
	dir := jobFolder(t, `{"kind": "viewer", "model": `+cantilever+`}`, true)
	// what a job wrote before is replaced
	if err := os.MkdirAll(filepath.Join(dir, jobOut), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, jobOut, "old.txt"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, errs := femgo(t, "job", dir)
	if code != 0 {
		t.Fatalf("%d %q %q", code, out, errs)
	}
	list := jobEvents(t, out)
	last := list[len(list)-1]
	if last["event"] != "done" || last["set"] == "" {
		t.Fatalf("the last event: %v", last)
	}
	if list[0]["event"] != "log" {
		t.Errorf("the progress is not told: %v", list[0])
	}
	var files []string
	for _, f := range last["files"].([]any) {
		files = append(files, f.(string))
	}
	for _, want := range []string{modelFile, results.FemManifest, zipFile, resultFile} {
		if !slices.Contains(files, want) {
			t.Errorf("%s is not among the files %v", want, files)
		}
	}
	if slices.Contains(files, "old.txt") {
		t.Error("the files of before stayed")
	}
	set := last["set"].(string)
	if !slices.ContainsFunc(files, func(f string) bool { return strings.HasPrefix(f, set+"/") && strings.HasSuffix(f, ".parquet") }) {
		t.Errorf("no Parquet file of the set %s in %v", set, files)
	}
	for _, f := range files {
		if _, err := os.Stat(filepath.Join(dir, jobOut, filepath.FromSlash(f))); err != nil {
			t.Error(err)
		}
	}
}

func TestJobSolve(t *testing.T) {
	dir := jobFolder(t, `{"kind": "solve", "model": `+cantilever+`, "maxMemoryMB": 100}`, false)
	code, out, errs := femgo(t, "job", dir)
	if code != 0 {
		t.Fatalf("%d %q %q", code, out, errs)
	}
	list := jobEvents(t, out)
	last := list[len(list)-1]
	if last["event"] != "done" || last["set"] != nil {
		t.Fatalf("the last event: %v", last)
	}
	if files := last["files"].([]any); len(files) != 1 || files[0] != resultFile {
		t.Fatalf("files %v", files)
	}
	data, err := os.ReadFile(filepath.Join(dir, jobOut, resultFile))
	if err != nil {
		t.Fatal(err)
	}
	var r struct {
		Modes []any `json:"modes"`
	}
	if err := json.Unmarshal(data, &r); err != nil || len(r.Modes) != 3 {
		t.Fatalf("%v: %d modes in %.200s", err, len(r.Modes), data)
	}
}

func TestJobFails(t *testing.T) {
	for _, c := range []struct {
		name, input string
		code        int
		model       bool
		message     string
	}{
		{"kind", `{"kind": "draw", "model": {}}`, 1, true, "kind must be one of viewer, solve"},
		{"no model", `{"kind": "solve"}`, 1, true, "has no model"},
		{"viewer options", `{"kind": "solve", "model": ` + cantilever + `, "viewer": {}}`, 1, true, "viewer is for the kind viewer"},
		{"wrong model", `{"kind": "solve", "model": {"problem": "structural"}}`, 1, true, "elemType"},
		{"not JSON", `{"kind": `, 1, true, "the input of the job"},
	} {
		t.Run(c.name, func(t *testing.T) {
			code, out, _ := femgo(t, "job", jobFolder(t, c.input, false))
			if code != c.code {
				t.Fatalf("status %d, want %d: %s", code, c.code, out)
			}
			list := jobEvents(t, out)
			last := list[len(list)-1]
			if last["event"] != "failed" || last["model"] != c.model || !strings.Contains(last["error"].(string), c.message) {
				t.Fatalf("the last event: %v", last)
			}
		})
	}
	// no input: not the model's fault
	code, out, _ := femgo(t, "job", t.TempDir())
	if list := jobEvents(t, out); code != 2 || list[0]["model"] != false || !strings.Contains(list[0]["error"].(string), "has neither") {
		t.Fatalf("%d %s", code, out)
	}
}
