package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

// The problemtype of GiD (gid/femgo.gid/femgo.tcl), with GiD imitated in Tcl (testdata/gid_mock.tcl), writes the mesh,
// the tree and the program for a portal frame; femgo gid calculates it and leaves the files of the postprocess.
func TestGiDProblemtype(t *testing.T) {
	tclsh, err := exec.LookPath("tclsh")
	if err != nil {
		t.Skip("no tclsh")
	}
	dir := t.TempDir()
	spd, err := os.ReadFile("../../gid/femgo.gid/femgo.spd")
	if err != nil {
		t.Fatal(err)
	}
	tree := string(spd)
	// the groups of the conditions, as CustomLib leaves them in the tree
	for condition, group := range map[string]string{
		"bars":        `<group n="Frame" ov="line"><value n="material" v="Steel"/><value n="section" v="IPE 200"/></group>`,
		"supports":    `<group n="Base supports" ov="point"><value n="fix_ux" v="1"/><value n="fix_uy" v="1"/><value n="fix_uz" v="1"/><value n="fix_rx" v="1"/><value n="fix_ry" v="1"/><value n="fix_rz" v="1"/></group>`,
		"point_loads": `<group n="Top" ov="point"><value n="fx" v="1000"/></group>`,
	} {
		open := regexp.MustCompile(`<condition n="` + condition + `"[^>]*>`)
		at := open.FindStringIndex(tree)
		if at == nil {
			t.Fatalf("no condition %s in the spd", condition)
		}
		tree = tree[:at[1]] + group + tree[at[1]:]
	}
	treeFile := filepath.Join(dir, "tree.xml")
	if err := os.WriteFile(treeFile, []byte(tree), 0o644); err != nil {
		t.Fatal(err)
	}
	// a femgo in the PATH, which the problemtype finds
	bin := filepath.Join(dir, "bin")
	if err := os.Mkdir(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	exe := "femgo"
	if runtime.GOOS == "windows" {
		exe = "femgo.exe"
	}
	if err := os.WriteFile(filepath.Join(bin, exe), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	project := filepath.Join(dir, "my portal.gid")
	if err := os.Mkdir(project, 0o755); err != nil {
		t.Fatal(err)
	}
	base := filepath.Join(project, "portal")
	cmd := exec.Command(tclsh, "testdata/gid_mock.tcl", "../../gid/femgo.gid", treeFile, base+".dat")
	cmd.Env = append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	program, err := os.ReadFile(base + ".femgo-path")
	if err != nil {
		t.Fatal(err)
	}
	if string(program) != filepath.Join(bin, exe) {
		t.Errorf("program %q, want %q", program, filepath.Join(bin, exe))
	}
	var stdout, stderr bytes.Buffer
	if code := run([]string{"gid", base}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d: %s%s", code, stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), "Solved in") {
		t.Errorf("%s", stdout.String())
	}
	for _, f := range []string{".json", ".post.msh", ".post.res"} {
		if _, err := os.Stat(base + f); err != nil {
			t.Error(err)
		}
	}
	res, _ := os.ReadFile(base + ".post.res")
	if !strings.Contains(string(res), `Result "Beams//Z'_Moments" "Static"`) {
		t.Errorf("the results have no bending moments")
	}
}
