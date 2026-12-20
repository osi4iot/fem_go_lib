package gidmodel

import (
	"bytes"
	"os"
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
