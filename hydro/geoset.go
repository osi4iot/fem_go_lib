package hydro

import (
	"fmt"
	"math"
	"path/filepath"

	"github.com/osi4iot/fem_go_lib/geoset"
)

// The results of a flood as two geo sets of OSI4IOT (package geoset): <name>, the depth and the velocity at the times
// kept, and <name>_max, the greatest depth and speed and the arrival of the water (hours from the start), at the last
// time.
type (
	Geo         = geoset.Geo
	GeoGrid     = geoset.Grid
	GeoVariable = geoset.Variable
	GeoFile     = geoset.File
	GeoManifest = geoset.Manifest
)

const (
	GeoMaxValues = geoset.MaxValues
	GeoMaxCells  = geoset.MaxCells
	GeoMaxSide   = geoset.MaxSide
	// the shortest time between two states kept: the times of a set are whole seconds
	GeoMinEvery = 60.0
)

// CheckGeo checks the geo sets of a model before it is simulated: they must fit the model and the limits of a set.
func CheckGeo(g *Geo, m *Model) error {
	if err := g.Check(m.Nx, m.Ny, m.Dx); err != nil {
		return err
	}
	if m.OutputEvery < GeoMinEvery {
		return fmt.Errorf("the states of a geo set are kept every %g s at least", GeoMinEvery)
	}
	times := int(math.Ceil(m.Duration/m.OutputEvery-1e-9)) + 1
	if values := 3 * times * m.Nx * m.Ny; values > GeoMaxValues {
		return fmt.Errorf("%d states of %d cells are %d values: a geo set has at most %d (keep fewer states)", times, m.Nx*m.Ny, values, GeoMaxValues)
	}
	return nil
}

// WriteGeoSets writes the two sets of a result in dir/<name>/ and dir/<name>_max/: manifest.json and set_<version>/
// with its Parquet files.
func WriteGeoSets(dir string, g *Geo, r *Result) ([]*GeoManifest, error) {
	times := make([]string, len(r.Times))
	for k, t := range r.Times {
		text, err := g.TimeText(t)
		if err != nil {
			return nil, err
		}
		times[k] = text
	}
	arrival := make([]float32, len(r.Arrival))
	for k, a := range r.Arrival {
		arrival[k] = a / 3600
	}
	sets := []*geoset.Set{
		{Name: g.Name, Times: times,
			Variables: []GeoVariable{{Name: "depth", Units: "m", Kind: "scalar"}, {Name: "velocity", Units: "m/s", Kind: "vector", Components: []string{"u", "v"}}},
			Columns:   []string{"depth", "velocity.u", "velocity.v"},
			Values:    [][][]float32{r.Depth, r.VelocityU, r.VelocityV}},
		{Name: g.Name + "_max", Times: times[len(times)-1:],
			Variables: []GeoVariable{{Name: "max_depth", Units: "m", Kind: "scalar"}, {Name: "max_speed", Units: "m/s", Kind: "scalar"}, {Name: "arrival", Units: "h", Kind: "scalar"}},
			Columns:   []string{"max_depth", "max_speed", "arrival"},
			Values:    [][][]float32{{r.MaxDepth}, {r.MaxSpeed}, {arrival}}},
	}
	var out []*GeoManifest
	for _, s := range sets {
		m, err := s.Write(filepath.Join(dir, s.Name), g)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, nil
}
