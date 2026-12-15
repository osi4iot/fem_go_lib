package fem

import (
	"context"
	"testing"
)

// The estimate is the size that Solve finds: a model that does not fit is refused by both.
func TestEstimateModel(t *testing.T) {
	m, err := ParseJSON([]byte(plate(40)))
	if err != nil {
		t.Fatal(err)
	}
	e, err := EstimateModel(m, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if e.Equations == 0 || e.Profile < e.Equations || e.MemoryMB <= 0 || e.Operations <= 0 || e.LimitMB != 512 || !e.Fits() {
		t.Fatalf("%+v", e)
	}
	small, err := EstimateModel(m, Options{MaxMemoryMB: 1})
	if err != nil {
		t.Fatal(err)
	}
	if small.Fits() != (e.MemoryMB <= 1) {
		t.Fatalf("%+v", small)
	}
	if _, err := Solve(context.Background(), m, Options{MaxMemoryMB: 1}); small.Fits() == (err != nil && TooLarge(err)) {
		t.Fatalf("estimate %+v, solve %v", small, err)
	}
}
