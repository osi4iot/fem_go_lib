package fem

import (
	"math"
	"testing"
)

// The faces a pressure can load: the shells of a box with their normals out of it, the free faces of a brick of solids
// seen from outside, and those of a selector
func TestPressureFaces(t *testing.T) {
	model := func(mesh map[string]any, section map[string]any) map[string]any {
		return map[string]any{"problem": "structural", "mesh": mesh,
			"materials":  map[string]any{"c": map[string]any{"E": 3e10, "nu": 0.2}},
			"sections":   map[string]any{"s": section},
			"properties": []any{map[string]any{"elements": "all", "material": "c", "section": "s"}},
			"supports":   []any{map[string]any{"nodes": map[string]any{"z": 0.0}, "fix": "fixed"}}}
	}
	box := model(map[string]any{"box": map[string]any{"lx": 4.0, "ly": 2.0, "lz": 3.0, "cell": 1.0}}, map[string]any{"t": 0.1})
	faces, err := PressureFaces(box, nil)
	if err != nil {
		t.Fatal(err)
	}
	area := 0.0
	for _, f := range faces {
		if !f.Shell || len(f.Nodes) != 3 {
			t.Fatalf("%+v", f)
		}
		if vec3(f.Centroid).sub(vec3{2, 1, 1.5}).dot(vec3(f.Normal)) <= 0 || math.Abs(vec3(f.Normal).norm()-1) > 1e-9 {
			t.Fatalf("face %d looks into the box: %+v", f.Element, f)
		}
		area += f.Area
	}
	near(t, "area of the box", area, 2*(8+12+6), 1e-9)
	if top, err := PressureFaces(box, "top"); err != nil || len(top) != 16 {
		t.Fatal(err, len(top))
	}

	brick := model(map[string]any{"brick": map[string]any{"lx": 2.0, "ly": 2.0, "lz": 1.0, "nx": 2.0, "ny": 2.0, "nz": 1.0, "elemType": "HEXA8"}}, map[string]any{})
	faces, err = PressureFaces(brick, nil)
	if err != nil {
		t.Fatal(err)
	}
	area = 0
	for _, f := range faces {
		if f.Shell || vec3(f.Centroid).sub(vec3{1, 1, 0.5}).dot(vec3(f.Normal)) <= 0 {
			t.Fatalf("%+v", f)
		}
		area += f.Area
	}
	near(t, "area of the brick", area, 2*(4+2+2), 1e-9)

	if _, err := PressureFaces(map[string]any{"problem": "structural", "mesh": map[string]any{"rect": map[string]any{"lx": 1.0, "ly": 1.0}}}, nil); err == nil {
		t.Fatal("a 2D model")
	}
}
