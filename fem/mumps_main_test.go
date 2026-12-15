//go:build mumps

package fem

import (
	"fmt"
	"os"
	"testing"
)

// MUMPS_MIN_WORK changes MumpsMinWork, so that the tests of the whole library run with MUMPS:
//
//	MUMPS_MIN_WORK=0 go test -tags mumps ./fem
func TestMain(m *testing.M) {
	if w := os.Getenv("MUMPS_MIN_WORK"); w != "" {
		if _, err := fmt.Sscan(w, &MumpsMinWork); err != nil {
			fmt.Fprintln(os.Stderr, "MUMPS_MIN_WORK:", err)
			os.Exit(2)
		}
	}
	os.Exit(m.Run())
}
