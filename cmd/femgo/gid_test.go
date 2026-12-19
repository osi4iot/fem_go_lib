package main

import (
	"bytes"
	"fmt"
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
	// installed from the zip of a release, the femgo in its folder exec goes before that of the PATH
	if runtime.GOARCH == "amd64" || runtime.GOARCH == "arm64" {
		installed := filepath.Join(dir, "installed", "femgo.gid")
		if err := os.CopyFS(installed, os.DirFS("../../gid/femgo.gid")); err != nil {
			t.Fatal(err)
		}
		name := "femgo-" + runtime.GOOS + "-" + runtime.GOARCH
		if runtime.GOOS == "windows" {
			name = "femgo-windows-amd64.exe"
		}
		bundled := filepath.Join(installed, "exec", name)
		os.RemoveAll(filepath.Dir(bundled))
		if err := os.Mkdir(filepath.Dir(bundled), 0o755); err != nil {
			t.Fatal(err)
		}
		// without the permission to run, as an unzip may leave it
		if err := os.WriteFile(bundled, []byte("#!/bin/sh\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		other := filepath.Join(dir, "other.gid", "portal")
		if err := os.Mkdir(filepath.Dir(other), 0o755); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(tclsh, "testdata/gid_mock.tcl", installed, treeFile, other+".dat")
		cmd.Env = append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		if program, _ := os.ReadFile(other + ".femgo-path"); string(program) != bundled {
			t.Errorf("installed program %q, want %q", program, bundled)
		}
	}
	var stdout, stderr bytes.Buffer
	if code := run([]string{"gid", base}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d: %s%s", code, stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), "Finished in") {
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
	// the nodes and the elements keep their numbers of GiD, in the postprocess and in the summary
	msh, _ := os.ReadFile(base + ".post.msh")
	for _, line := range []string{"\n20 4 0 0\n", "\n11 5 7 1\n", "\n13 20 9 1\n"} {
		if !strings.Contains(string(msh), line) {
			t.Errorf("no %q in the mesh:\n%s", line, msh)
		}
	}
	summary, _ := os.ReadFile(base + ".summary")
	if strings.Contains(stdout.String(), "Summary") || strings.Contains(stdout.String(), " 0.000 s") || strings.Contains(stdout.String(), " 0 MB") {
		t.Errorf("the log has the summary, or times or sizes of 0:\n%s", stdout.String())
	}
	if !strings.Contains(string(res), "\n20 ") || !strings.Contains(string(summary), "at node 7") {
		t.Errorf("the results or the summary do not use the numbers of GiD:\n%s", summary)
	}
}

// femgo.win.bat as GiD runs it on Windows: with its own interpreter of .bat files, whose command tcl runs the rest of
// the file with the arguments in rargv. Here the Tcl of the file runs with tclsh, a femgo that is a script, in a folder
// with spaces and accents.
func TestGiDWindowsBatch(t *testing.T) {
	tclsh, err := exec.LookPath("tclsh")
	if err != nil || runtime.GOOS == "windows" {
		t.Skip("no tclsh, or Windows (the femgo here is a shell script)")
	}
	bat, err := os.ReadFile("../../gid/femgo.gid/femgo.win.bat")
	if err != nil {
		t.Fatal(err)
	}
	text := strings.ReplaceAll(string(bat), "\r\n", "\n")
	at := strings.Index(text, "\ntcl\n")
	if at < 0 || !strings.Contains(string(bat), "\r\n") {
		t.Fatalf("no line tcl, or not CRLF")
	}
	for _, line := range strings.Split(text[:at], "\n") {
		if l := strings.ToLower(strings.TrimSpace(line)); l != "@echo off" && !strings.HasPrefix(l, "rem ") {
			t.Errorf("a line before tcl that the interpreter of GiD would run: %q", line)
		}
	}
	dir := t.TempDir()
	project := filepath.Join(dir, "Proyecto ñandú.gid")
	if err := os.Mkdir(project, 0o755); err != nil {
		t.Fatal(err)
	}
	base := filepath.Join(project, "prueba 1")
	femgo := filepath.Join(dir, "femgo dir", "femgo")
	os.Mkdir(filepath.Dir(femgo), 0o755)
	script := "#!/bin/sh\necho \"args: $1|$2\"\necho \"a warning\" >&2\nexit 0\n"
	if err := os.WriteFile(femgo, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	runBat := func() (string, string, error) {
		file := filepath.Join(dir, "bat.tcl")
		head := fmt.Sprintf("set ::rargv [list femgo.win.bat {%s} {%s} {%s} gid.exe]\n", "prueba 1", project, dir)
		if err := os.WriteFile(file, []byte(head+text[at+len("\ntcl\n"):]), 0o644); err != nil {
			t.Fatal(err)
		}
		err := exec.Command(tclsh, file).Run()
		log, _ := os.ReadFile(base + ".log")
		errText, _ := os.ReadFile(base + ".err")
		return string(log), string(errText), err
	}
	// without the path of femgo
	if _, e, err := runBat(); err == nil || !strings.Contains(e, ".femgo-path is missing") {
		t.Errorf("no femgo-path: %v, %q", err, e)
	}
	os.WriteFile(base+".femgo-path", []byte(femgo), 0o644)
	os.WriteFile(base+".post.res", []byte("old"), 0o644)
	log, e, err := runBat()
	if err != nil {
		t.Fatal(err, e)
	}
	if !strings.Contains(log, "femgo: "+femgo) || !strings.Contains(log, "args: gid|"+base+"\n") || e != "a warning\n" {
		t.Errorf("log %q, err %q", log, e)
	}
	if _, err := os.Stat(base + ".post.res"); err == nil {
		t.Error("the old results were not deleted")
	}
	// a program that is not there
	os.WriteFile(base+".femgo-path", []byte(femgo+"-not"), 0o644)
	if _, e, err := runBat(); err == nil || !strings.Contains(e, "does not exist") {
		t.Errorf("no program: %v, %q", err, e)
	}
}
