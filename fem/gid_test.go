package fem

import (
	"slices"
	"testing"
)

// The forces along a bar at points equally spaced: between its stations, and at a jump the side of the nearer end.
func TestGiDResample(t *testing.T) {
	x := []float64{0, 1, 2, 2, 4}
	v := []float64{0, 10, 20, 50, 70}
	if got, want := gidResample(x, v, 5), []float64{0, 10, 20, 60, 70}; !slices.Equal(got, want) {
		t.Errorf("%v, want %v", got, want)
	}
	// the jump past the middle: towards the end, the value after it
	if got, want := gidResample([]float64{0, 3, 3, 4}, []float64{1, 1, 5, 5}, 5), []float64{1, 1, 1, 5, 5}; !slices.Equal(got, want) {
		t.Errorf("%v, want %v", got, want)
	}
}
