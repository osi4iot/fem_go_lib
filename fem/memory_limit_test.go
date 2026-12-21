//go:build mumps

package fem

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"
)

// A model whose estimate is within the limit, but not what MUMPS asks for once it has ordered the matrix, is refused
// before it is factorised: also by an iteration, that would take the error for a tangent that cannot be factorised.
func TestMumpsMemoryLimit(t *testing.T) {
	for _, kind := range []string{`"type":"static"`, `"type":"modal","modes":2`, `"type":"static","geometry":"nonlinear"`} {
		model := fmt.Sprintf(`{"problem":"structural","mesh":{"brick":{"lx":1,"ly":1,"lz":4,"nx":5,"ny":5,"nz":20,"elemType":"TETRA10"}},
			"materials":{"m":{"E":2.1e11,"nu":0.3,"rho":7850}},"properties":[{"elements":"all","material":"m"}],
			"supports":[{"nodes":"bottom","fix":"fixed"}],"loads":[{"nodes":"top","fx":1e2}],"analysis":{%s,"solver":"mumps"}}`, kind)
		m, err := ParseJSON([]byte(model))
		if err != nil {
			t.Fatal(kind, err)
		}
		e, err := EstimateModel(m, Options{})
		if err != nil {
			t.Fatal(kind, err)
		}
		made := mumpsFactorisations
		_, err = Solve(context.Background(), m, Options{MaxMemoryMB: int(e.MemoryMB) + 5})
		if !TooLarge(err) || !strings.Contains(err.Error(), "for the factors of MUMPS") {
			t.Errorf("%s, estimate %.0f MB: %v", kind, e.MemoryMB, err)
		}
		if mumpsFactorisations != made {
			t.Errorf("%s: %d factorisations", kind, mumpsFactorisations-made)
		}
		var log bytes.Buffer
		if _, err = Solve(context.Background(), m, Options{MaxMemoryMB: 4000, Log: &log}); err != nil || !strings.Contains(log.String(), "MUMPS needs about") {
			t.Errorf("%s: %v\n%s", kind, err, log.String())
		}
	}
}

// In a shell the factors take far less than the estimate: it does not refuse the model, but the matrices alone do.
func TestMumpsMemoryOfAShell(t *testing.T) {
	m := mustParse(t, `{"problem":"structural","mesh":{"rect":{"lx":10,"ly":10,"nx":80,"ny":80,"elemType":"SHELL3D"}},
		"materials":{"m":{"E":2.1e11,"nu":0.3}},"sections":{"s":{"t":0.1}},"properties":[{"elements":"all","material":"m","section":"s"}],
		"supports":[{"nodes":"left","fix":"fixed"}],"loads":[{"elements":"all","p":-1000}],"analysis":{"type":"static","solver":"mumps"}}`)
	e, err := EstimateModel(m, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if matrices := e.MatricesMB - e.ElementsMB; e.ElementsMB <= 0 || matrices <= 0 || matrices > (e.MemoryMB-e.ElementsMB)/3 {
		t.Fatalf("matrices %.0f MB of %.0f, elements %.0f", e.MatricesMB, e.MemoryMB, e.ElementsMB)
	}
	limit := int(0.8 * e.MemoryMB)
	if within, err := EstimateModel(m, Options{MaxMemoryMB: limit}); err != nil || !within.Fits() {
		t.Errorf("limit %d MB, estimate %+v: %v", limit, within, err)
	}
	if r, err := Solve(context.Background(), m, Options{MaxMemoryMB: limit}); err != nil || r.Solver != "MUMPS" {
		t.Errorf("limit %d MB, estimate %.0f: %v", limit, e.MemoryMB, err)
	}
	made := mumpsAnalyses
	small := int(e.MatricesMB) - 1
	if _, err := Solve(context.Background(), m, Options{MaxMemoryMB: small}); !TooLarge(err) || mumpsAnalyses != made {
		t.Errorf("limit %d MB, below the matrices: %v, %d analyses", small, err, mumpsAnalyses-made)
	}
}
