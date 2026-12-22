package hydro

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/apache/arrow/go/v14/arrow"
	"github.com/apache/arrow/go/v14/arrow/array"
	"github.com/apache/arrow/go/v14/arrow/memory"
	"github.com/apache/arrow/go/v14/parquet"
	"github.com/apache/arrow/go/v14/parquet/compress"
	"github.com/apache/arrow/go/v14/parquet/pqarrow"
)

// The results of a flood as two geo sets of OSI4IOT ("osi4iot-geo" 1, docs/mapas.md §7.1 there; written as its
// pipelines do, geo/set.go): <name>, the depth and the velocity at the times kept, and <name>_max, the greatest depth
// and speed and the arrival of the water (hours from the start), at the last time. The grid, its box and corners in
// longitude and latitude come in Geo: who made the model knows where its cells are.
type Geo struct {
	// the name of the set: letters, digits, _ and -, at most 36 (its _max has 4 more)
	Name string `json:"name"`
	// the grid, as in the manifest: {crs, origin, dx, dy, nx, ny}, and its box and corners
	Grid    GeoGrid       `json:"grid"`
	Bounds  [4]float64    `json:"bounds"`
	Corners [4][2]float64 `json:"corners"`
	// the time of the start of the simulation (RFC 3339)
	Start       string `json:"start"`
	Source      string `json:"source,omitempty"`
	Attribution string `json:"attribution,omitempty"`
}

// GeoGrid is the grid of a geo set
type GeoGrid struct {
	CRS    string     `json:"crs"`
	Origin [2]float64 `json:"origin"`
	Dx     float64    `json:"dx"`
	Dy     float64    `json:"dy"`
	Nx     int        `json:"nx"`
	Ny     int        `json:"ny"`
}

// GeoVariable is a variable of a geo set
type GeoVariable struct {
	Name       string   `json:"name"`
	Units      string   `json:"units,omitempty"`
	Kind       string   `json:"kind"`
	Components []string `json:"components,omitempty"`
}

// GeoFile is a file of a geo set
type GeoFile struct {
	Times [2]int `json:"times"`
	Name  string `json:"file"`
	Bytes int64  `json:"bytes"`
}

// GeoManifest is the manifest.json of a geo set
type GeoManifest struct {
	Format      string                `json:"format"`
	Version     int                   `json:"version"`
	Name        string                `json:"name"`
	Source      string                `json:"source,omitempty"`
	Issued      string                `json:"issued,omitempty"`
	Attribution string                `json:"attribution,omitempty"`
	Grid        GeoGrid               `json:"grid"`
	Bounds      [4]float64            `json:"bounds"`
	Corners     [4][2]float64         `json:"corners"`
	Times       []string              `json:"times"`
	Variables   []GeoVariable         `json:"variables"`
	Path        string                `json:"path"`
	Files       []GeoFile             `json:"files"`
	Ranges      map[string][2]float64 `json:"ranges"`
}

const (
	// the most values of a geo set, and of a file of it (one row group a time)
	GeoMaxValues  = 50_000_000
	geoFileValues = 4_000_000
	// the most cells of its grid, and on a side
	GeoMaxCells = 1_000_000
	GeoMaxSide  = 4000
	// the shortest time between two states kept: the times of a set are whole seconds
	GeoMinEvery = 60.0
)

var (
	geoName = regexp.MustCompile(`^[A-Za-z0-9_-]{1,36}$`)
	geoCRS  = regexp.MustCompile(`^EPSG:(4326|258(2[89]|3[0-8])|32[67](0[1-9]|[1-5][0-9]|60))$`)
)

// Check checks the geo sets of a model before it is simulated: they must fit the model and the limits of a set.
func (g *Geo) Check(m *Model) error {
	if !geoName.MatchString(g.Name) {
		return errors.New("the name of the geo set has letters, digits, _ and -, at most 36")
	}
	if !geoCRS.MatchString(g.Grid.CRS) {
		return errors.New("the CRS of the grid is EPSG:4326 or a UTM zone (EPSG:326zz, 327zz, 258zz)")
	}
	if g.Grid.Nx != m.Nx || g.Grid.Ny != m.Ny {
		return fmt.Errorf("the grid of the geo set has %d × %d cells, and the model %d × %d", g.Grid.Nx, g.Grid.Ny, m.Nx, m.Ny)
	}
	if g.Grid.CRS != "EPSG:4326" && (math.Abs(g.Grid.Dx-m.Dx) > 1e-6*m.Dx || math.Abs(g.Grid.Dy-m.Dx) > 1e-6*m.Dx) {
		return fmt.Errorf("the cells of the geo set are %g × %g m, and those of the model %g m", g.Grid.Dx, g.Grid.Dy, m.Dx)
	}
	if m.Nx > GeoMaxSide || m.Ny > GeoMaxSide || m.Nx*m.Ny > GeoMaxCells {
		return fmt.Errorf("a geo set has at most %d cells, %d a side", GeoMaxCells, GeoMaxSide)
	}
	if _, err := time.Parse(time.RFC3339, g.Start); err != nil {
		return errors.New("the start of the simulation is a time (RFC 3339)")
	}
	if m.OutputEvery < GeoMinEvery {
		return fmt.Errorf("the states of a geo set are kept every %g s at least", GeoMinEvery)
	}
	times := int(math.Ceil(m.Duration/m.OutputEvery-1e-9)) + 1
	if values := 3 * times * m.Nx * m.Ny; values > GeoMaxValues {
		return fmt.Errorf("%d states of %d cells are %d values: a geo set has at most %d (keep fewer states)", times, m.Nx*m.Ny, values, GeoMaxValues)
	}
	if len(g.Source) > 200 || len(g.Attribution) > 500 {
		return errors.New("the source or the attribution of the geo set is too long")
	}
	return nil
}

// WriteGeoSets writes the two sets of a result in dir/<name>/ and dir/<name>_max/: manifest.json and set_<version>/
// with its Parquet files.
func WriteGeoSets(dir string, g *Geo, r *Result) ([]*GeoManifest, error) {
	start, err := time.Parse(time.RFC3339, g.Start)
	if err != nil {
		return nil, err
	}
	n := g.Grid.Nx * g.Grid.Ny
	times := make([]string, len(r.Times))
	for k, t := range r.Times {
		times[k] = start.Add(time.Duration(math.Round(t)) * time.Second).UTC().Format(time.RFC3339)
	}
	main := &geoSet{name: g.Name, times: times,
		variables: []GeoVariable{{Name: "depth", Units: "m", Kind: "scalar"}, {Name: "velocity", Units: "m/s", Kind: "vector", Components: []string{"u", "v"}}},
		columns:   []string{"depth", "velocity.u", "velocity.v"},
		values:    [][][]float32{r.Depth, r.VelocityU, r.VelocityV}}
	arrival := make([]float32, n)
	for k, a := range r.Arrival {
		arrival[k] = a / 3600
	}
	peaks := &geoSet{name: g.Name + "_max", times: times[len(times)-1:],
		variables: []GeoVariable{{Name: "max_depth", Units: "m", Kind: "scalar"}, {Name: "max_speed", Units: "m/s", Kind: "scalar"}, {Name: "arrival", Units: "h", Kind: "scalar"}},
		columns:   []string{"max_depth", "max_speed", "arrival"},
		values:    [][][]float32{{r.MaxDepth}, {r.MaxSpeed}, {arrival}}}
	var out []*GeoManifest
	for _, s := range []*geoSet{main, peaks} {
		m, err := s.write(filepath.Join(dir, s.name), g)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, nil
}

type geoSet struct {
	name      string
	times     []string
	variables []GeoVariable
	columns   []string
	// by column, by time, by cell
	values [][][]float32
}

func (s *geoSet) version(g *Geo) string {
	h := sha256.New()
	write := func(text string) { _, _ = io.WriteString(h, text); _, _ = h.Write([]byte{0}) }
	write(s.name)
	write(g.Source)
	write(g.Attribution)
	write(fmt.Sprint(g.Grid))
	for _, t := range s.times {
		write(t)
	}
	for _, v := range s.variables {
		write(fmt.Sprint(v))
	}
	buf := make([]byte, 4)
	for _, column := range s.values {
		for _, cells := range column {
			for _, x := range cells {
				binary.LittleEndian.PutUint32(buf, math.Float32bits(x))
				_, _ = h.Write(buf)
			}
		}
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

func (s *geoSet) write(dir string, g *Geo) (*GeoManifest, error) {
	m := &GeoManifest{Format: "osi4iot-geo", Version: 1, Name: s.name, Source: g.Source, Issued: g.Start,
		Attribution: g.Attribution, Grid: g.Grid, Bounds: g.Bounds, Corners: g.Corners, Times: s.times,
		Variables: s.variables, Path: "set_" + s.version(g), Ranges: map[string][2]float64{}}
	for c, column := range s.values {
		lo, hi := math.Inf(1), math.Inf(-1)
		for _, cells := range column {
			for _, x := range cells {
				if v := float64(x); !math.IsNaN(v) {
					lo, hi = math.Min(lo, v), math.Max(hi, v)
				}
			}
		}
		if lo <= hi {
			m.Ranges[s.columns[c]] = [2]float64{lo, hi}
		}
	}
	folder := filepath.Join(dir, m.Path)
	if err := os.MkdirAll(folder, 0o755); err != nil {
		return nil, err
	}
	cells := g.Grid.Nx * g.Grid.Ny
	perFile := max(1, geoFileValues/(cells*len(s.columns)))
	for first := 0; first < len(s.times); first += perFile {
		last := min(first+perFile, len(s.times)) - 1
		name := fmt.Sprintf("steps_%04d-%04d.parquet", first, last)
		size, err := s.writeSteps(filepath.Join(folder, name), cells, first, last)
		if err != nil {
			return nil, err
		}
		m.Files = append(m.Files, GeoFile{Times: [2]int{first, last}, Name: name, Bytes: size})
	}
	data, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	return m, os.WriteFile(filepath.Join(dir, "manifest.json"), data, 0o644)
}

// writeSteps writes the times first..last, a row group each, a float32 column a variable (null: no value).
func (s *geoSet) writeSteps(path string, cells, first, last int) (int64, error) {
	fields := make([]arrow.Field, len(s.columns))
	for k, c := range s.columns {
		fields[k] = arrow.Field{Name: c, Type: arrow.PrimitiveTypes.Float32, Nullable: true}
	}
	schema := arrow.NewSchema(fields, nil)
	f, err := os.Create(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	props := parquet.NewWriterProperties(
		parquet.WithCompression(compress.Codecs.Zstd),
		parquet.WithDictionaryDefault(false),
		parquet.WithDataPageSize(1<<20),
		parquet.WithMaxRowGroupLength(int64(cells)),
	)
	w, err := pqarrow.NewFileWriter(schema, struct{ io.Writer }{f}, props, pqarrow.DefaultWriterProps())
	if err != nil {
		return 0, err
	}
	for t := first; t <= last; t++ {
		b := array.NewRecordBuilder(memory.NewGoAllocator(), schema)
		for k := range s.columns {
			col := b.Field(k).(*array.Float32Builder)
			values := s.values[k][t]
			col.Reserve(len(values))
			for _, x := range values {
				if math.IsNaN(float64(x)) {
					col.AppendNull()
				} else {
					col.Append(x)
				}
			}
		}
		rec := b.NewRecord()
		err := w.Write(rec)
		rec.Release()
		b.Release()
		if err != nil {
			return 0, err
		}
	}
	if err := w.Close(); err != nil {
		return 0, err
	}
	if err := f.Close(); err != nil {
		return 0, err
	}
	info, err := os.Stat(path)
	if err != nil {
		return 0, err
	}
	return info.Size(), nil
}
