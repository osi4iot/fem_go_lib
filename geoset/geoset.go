// Package geoset writes the geo sets of OSI4IOT ("osi4iot-geo" 1, docs/mapas.md §7.1 there; as its pipelines write
// them, geo/set.go): a manifest.json and the Parquet files of its times, a float32 column a variable (or component of
// a vector) and a row group a time, the cells row by row from the south. The simulations of fem_go_lib that give
// fields on a terrain (hydro, wind) leave their results so, for the Map panel of OSI4IOT.
package geoset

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

// Geo is where the sets of a simulation are and from when: the name of the set (letters, digits, _ and -, at most 36:
// a simulation may add a suffix of 4), the grid with its box and corners in longitude and latitude (who made the model
// knows where its cells are), the time of its start (RFC 3339), its source and attribution.
type Geo struct {
	// the name of the set: letters, digits, _ and -, at most 36 (its _max has 4 more)
	Name string `json:"name"`
	// the grid, as in the manifest: {crs, origin, dx, dy, nx, ny}, and its box and corners
	Grid    Grid          `json:"grid"`
	Bounds  [4]float64    `json:"bounds"`
	Corners [4][2]float64 `json:"corners"`
	// the time of the start of the simulation (RFC 3339)
	Start       string `json:"start"`
	Source      string `json:"source,omitempty"`
	Attribution string `json:"attribution,omitempty"`
}

// Grid is the grid of a geo set
type Grid struct {
	CRS    string     `json:"crs"`
	Origin [2]float64 `json:"origin"`
	Dx     float64    `json:"dx"`
	Dy     float64    `json:"dy"`
	Nx     int        `json:"nx"`
	Ny     int        `json:"ny"`
}

// Variable is a variable of a geo set
type Variable struct {
	Name       string   `json:"name"`
	Units      string   `json:"units,omitempty"`
	Kind       string   `json:"kind"`
	Components []string `json:"components,omitempty"`
}

// File is a file of a geo set
type File struct {
	Times [2]int `json:"times"`
	Name  string `json:"file"`
	Bytes int64  `json:"bytes"`
}

// Manifest is the manifest.json of a geo set
type Manifest struct {
	Format      string                `json:"format"`
	Version     int                   `json:"version"`
	Name        string                `json:"name"`
	Source      string                `json:"source,omitempty"`
	Issued      string                `json:"issued,omitempty"`
	Attribution string                `json:"attribution,omitempty"`
	Grid        Grid                  `json:"grid"`
	Bounds      [4]float64            `json:"bounds"`
	Corners     [4][2]float64         `json:"corners"`
	Times       []string              `json:"times"`
	Variables   []Variable            `json:"variables"`
	Path        string                `json:"path"`
	Files       []File                `json:"files"`
	Ranges      map[string][2]float64 `json:"ranges"`
}

const (
	// the most values of a geo set, and of a file of it (one row group a time)
	MaxValues  = 50_000_000
	fileValues = 4_000_000
	// the most cells of its grid, and on a side
	MaxCells = 1_000_000
	MaxSide  = 4000
)

var (
	nameOf = regexp.MustCompile(`^[A-Za-z0-9_-]{1,36}$`)
	crsOf  = regexp.MustCompile(`^EPSG:(4326|258(2[89]|3[0-8])|32[67](0[1-9]|[1-5][0-9]|60))$`)
)

// Check checks what a set needs of its geo and of its grid: its name, CRS, cells and start
func (g *Geo) Check(nx, ny int, dx float64) error {
	if !nameOf.MatchString(g.Name) {
		return errors.New("the name of the geo set has letters, digits, _ and -, at most 36")
	}
	if !crsOf.MatchString(g.Grid.CRS) {
		return errors.New("the CRS of the grid is EPSG:4326 or a UTM zone (EPSG:326zz, 327zz, 258zz)")
	}
	if g.Grid.Nx != nx || g.Grid.Ny != ny {
		return fmt.Errorf("the grid of the geo set has %d × %d cells, and the model %d × %d", g.Grid.Nx, g.Grid.Ny, nx, ny)
	}
	if g.Grid.CRS != "EPSG:4326" && (math.Abs(g.Grid.Dx-dx) > 1e-6*dx || math.Abs(g.Grid.Dy-dx) > 1e-6*dx) {
		return fmt.Errorf("the cells of the geo set are %g × %g m, and those of the model %g m", g.Grid.Dx, g.Grid.Dy, dx)
	}
	if nx > MaxSide || ny > MaxSide || nx*ny > MaxCells {
		return fmt.Errorf("a geo set has at most %d cells, %d a side", MaxCells, MaxSide)
	}
	if _, err := time.Parse(time.RFC3339, g.Start); err != nil {
		return errors.New("the start of the simulation is a time (RFC 3339)")
	}
	if len(g.Source) > 200 || len(g.Attribution) > 500 {
		return errors.New("the source or the attribution of the geo set is too long")
	}
	return nil
}

// TimeText is a time of a set: the start and some seconds, in whole seconds
func (g *Geo) TimeText(seconds float64) (string, error) {
	start, err := time.Parse(time.RFC3339, g.Start)
	if err != nil {
		return "", err
	}
	return start.Add(time.Duration(math.Round(seconds)) * time.Second).UTC().Format(time.RFC3339), nil
}

// Set is a geo set to write: its name, times (RFC 3339), variables, and the values of each column (those of the
// variables in order, a vector's u and v as <name>.u and <name>.v) at each time, a value a cell (NaN: none)
type Set struct {
	Name      string
	Times     []string
	Variables []Variable
	Columns   []string
	Values    [][][]float32 // [column][time][cell]
}

func (s *Set) version(g *Geo) string {
	h := sha256.New()
	write := func(text string) { _, _ = io.WriteString(h, text); _, _ = h.Write([]byte{0}) }
	write(s.Name)
	write(g.Source)
	write(g.Attribution)
	write(fmt.Sprint(g.Grid))
	for _, t := range s.Times {
		write(t)
	}
	for _, v := range s.Variables {
		write(fmt.Sprint(v))
	}
	buf := make([]byte, 4)
	for _, column := range s.Values {
		for _, cells := range column {
			for _, x := range cells {
				binary.LittleEndian.PutUint32(buf, math.Float32bits(x))
				_, _ = h.Write(buf)
			}
		}
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// Write writes the set in dir (its manifest.json and set_<version>/)
func (s *Set) Write(dir string, g *Geo) (*Manifest, error) {
	if len(s.Times) == 0 {
		return nil, errors.New("a geo set has a time at least")
	}
	for k := 1; k < len(s.Times); k++ {
		if s.Times[k] <= s.Times[k-1] {
			return nil, fmt.Errorf("the times of the geo set go forward, in whole seconds: %s after %s", s.Times[k], s.Times[k-1])
		}
	}
	if len(s.Columns) != len(s.Values) {
		return nil, errors.New("a geo set has the values of each of its columns")
	}
	m := &Manifest{Format: "osi4iot-geo", Version: 1, Name: s.Name, Source: g.Source, Issued: g.Start,
		Attribution: g.Attribution, Grid: g.Grid, Bounds: g.Bounds, Corners: g.Corners, Times: s.Times,
		Variables: s.Variables, Path: "set_" + s.version(g), Ranges: map[string][2]float64{}}
	for c, column := range s.Values {
		lo, hi := math.Inf(1), math.Inf(-1)
		for _, cells := range column {
			for _, x := range cells {
				if v := float64(x); !math.IsNaN(v) {
					lo, hi = math.Min(lo, v), math.Max(hi, v)
				}
			}
		}
		if lo <= hi {
			m.Ranges[s.Columns[c]] = [2]float64{lo, hi}
		}
	}
	folder := filepath.Join(dir, m.Path)
	if err := os.MkdirAll(folder, 0o755); err != nil {
		return nil, err
	}
	cells := g.Grid.Nx * g.Grid.Ny
	perFile := max(1, fileValues/(cells*len(s.Columns)))
	for first := 0; first < len(s.Times); first += perFile {
		last := min(first+perFile, len(s.Times)) - 1
		name := fmt.Sprintf("steps_%04d-%04d.parquet", first, last)
		size, err := s.writeSteps(filepath.Join(folder, name), cells, first, last)
		if err != nil {
			return nil, err
		}
		m.Files = append(m.Files, File{Times: [2]int{first, last}, Name: name, Bytes: size})
	}
	data, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	return m, os.WriteFile(filepath.Join(dir, "manifest.json"), data, 0o644)
}

// writeSteps writes the times first..last, a row group each, a float32 column a variable (null: no value).
func (s *Set) writeSteps(path string, cells, first, last int) (int64, error) {
	fields := make([]arrow.Field, len(s.Columns))
	for k, c := range s.Columns {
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
		for k := range s.Columns {
			col := b.Field(k).(*array.Float32Builder)
			values := s.Values[k][t]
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
