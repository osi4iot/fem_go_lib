package femmodel

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/osi4iot/fem_go_lib/fem"
)

// Models from other places: FEM_MODELS is a folder with <name>/model.json, as the examples of the platform leave them
// (digital_twin_examples/examples_fem/out). Each one is prepared, and what is kept of it is the same model.
func TestPrepareExamples(t *testing.T) {
	files, _ := filepath.Glob(filepath.Join(os.Getenv("FEM_MODELS"), "*", "model.json"))
	if os.Getenv("FEM_MODELS") == "" || len(files) == 0 {
		t.Skip("no FEM_MODELS")
	}
	for _, file := range files {
		t.Run(filepath.Base(filepath.Dir(file)), func(t *testing.T) {
			t.Parallel()
			model, origin, _, err := Read(file, limits)
			if err != nil {
				t.Fatal(err)
			}
			p, err := Prepare(model, origin, nil, limits)
			if err != nil {
				t.Fatal(err)
			}
			if !p.Valid {
				t.Errorf("%+v", p.Problems)
			}
			for _, d := range p.Problems {
				t.Log("DOUBT", d.Path, d.Message)
			}
			whole, err := Join(p.Mesh, p.Data)
			if err != nil {
				t.Fatal(err)
			}
			var again map[string]any
			if err := json.Unmarshal(whole, &again); err != nil {
				t.Fatal(err)
			}
			if model["mesh"] == nil && !reflect.DeepEqual(model, again) {
				t.Error("what is kept is not the same model")
			}
			var v fem.ModelView
			if err := json.Unmarshal(p.View, &v); err != nil || v.Points == "" {
				t.Error("no drawing", err)
			}
			kinds := []string{}
			for _, s := range v.Symbols {
				kinds = append(kinds, s.Kind+":"+s.Case)
			}
			keys := []string{}
			for k := range model {
				if !fem.IsMesh(k) {
					keys = append(keys, k)
				}
			}
			t.Log(p.Summary.Elements, "elements, data", len(p.Data)>>10, "kB, view", len(p.View)>>10, "kB", p.Summary.NoEstimate, strings.Join(kinds, " "), "|", strings.Join(keys, " "))
			if len(p.Data) > 200<<10 {
				for k, x := range model {
					if b, _ := json.Marshal(x); !fem.IsMesh(k) && len(b) > 50<<10 {
						t.Log("LARGE", k, len(b)>>10, "kB")
					}
				}
			}
		})
	}
}
