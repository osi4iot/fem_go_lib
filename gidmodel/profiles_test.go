package gidmodel

import (
	"bytes"
	"os"
	"strings"
	"testing"
)

// The catalogue that the lists of GiD show is that of the library.
func TestProfilesCopy(t *testing.T) {
	a, err := os.ReadFile("../fem/profiles.csv")
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile("../gid/femgo.gid/profiles.csv")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a, b) {
		t.Error("gid/femgo.gid/profiles.csv is not a copy of fem/profiles.csv: copy it again")
	}
}

// gid/femgo.gid/materials.txt is the list of the usual materials that GiD shows (UsualMaterialLabels).
func TestMaterialsList(t *testing.T) {
	want := strings.Join(UsualMaterialLabels(), "\n") + "\n"
	if os.Getenv("FEMGO_WRITE_MATERIALS") != "" {
		if err := os.WriteFile("../gid/femgo.gid/materials.txt", []byte(want), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := os.ReadFile("../gid/femgo.gid/materials.txt")
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Error("gid/femgo.gid/materials.txt is not the list of fem/materials.csv: FEMGO_WRITE_MATERIALS=1 go test ./gidmodel -run TestMaterialsList")
	}
	for _, l := range UsualMaterialLabels() {
		if strings.Contains(l, ",") || usualName(l) == l {
			t.Errorf("label %q", l)
		}
	}
}
