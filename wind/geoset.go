package wind

import (
	"fmt"
	"math"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/osi4iot/fem_go_lib/geoset"
)

// VariableName is the name of the wind at a height in the geo set: wind_10m, wind_2_5m
func VariableName(h float64) string {
	return "wind_" + strings.ReplaceAll(strconv.FormatFloat(h, 'f', -1, 64), ".", "_") + "m"
}

// CheckGeo checks the geo set of a model before it is calculated: it must fit the model and the limits of a set
func CheckGeo(g *geoset.Geo, m *Model) error {
	if err := g.Check(m.Nx, m.Ny, m.Dx); err != nil {
		return err
	}
	if values := 2 * len(m.Heights) * len(m.Times) * m.Nx * m.Ny; values > geoset.MaxValues {
		return fmt.Errorf("%d times of %d heights on %d cells are %d values: a geo set has at most %d (fewer times or heights)", len(m.Times), len(m.Heights), m.Nx*m.Ny, values, geoset.MaxValues)
	}
	for k := 1; k < len(m.Times); k++ {
		if math.Round(m.Times[k].T) <= math.Round(m.Times[k-1].T) {
			return fmt.Errorf("the times of a geo set are whole seconds apart at least")
		}
	}
	return nil
}

// WriteGeoSet writes the wind of a result as a geo set in dir/<name>/: a vector wind_<h>m (u, v: towards the east and
// the north) for each height
func WriteGeoSet(dir string, g *geoset.Geo, r *Result) (*geoset.Manifest, error) {
	set := &geoset.Set{Name: g.Name}
	for _, t := range r.Times {
		text, err := g.TimeText(t)
		if err != nil {
			return nil, err
		}
		set.Times = append(set.Times, text)
	}
	for hk, h := range r.Heights {
		name := VariableName(h)
		set.Variables = append(set.Variables, geoset.Variable{Name: name, Units: "m/s", Kind: "vector", Components: []string{"u", "v"}})
		set.Columns = append(set.Columns, name+".u", name+".v")
		u, v := make([][]float32, len(r.Times)), make([][]float32, len(r.Times))
		for t := range r.Times {
			u[t], v[t] = r.U[t][hk], r.V[t][hk]
		}
		set.Values = append(set.Values, u, v)
	}
	return set.Write(filepath.Join(dir, g.Name), g)
}
