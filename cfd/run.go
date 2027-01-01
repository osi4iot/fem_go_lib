package cfd

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Options of a calculation
type Options struct {
	// runs a tool of OpenFOAM in the folder of a case, its output in log (nil: `openfoam <tool> <args>`, the wrapper of
	// the images of OpenCFD, which sets its environment)
	Command func(ctx context.Context, dir string, log io.Writer, tool string, args ...string) error
	// how many cases at a time, or the processes of a transient one, which go one after the other (0: the CPUs)
	Threads int
	Log     io.Writer
	// where the folders of the cases are made (none: a temporary folder); they are removed when done, unless Keep
	Work string
	Keep bool
	// the folder of the cases already calculated (case_<ddd>.bin), where the new ones are written too
	Cache string
	// told when a case is done: its file in Cache
	OnCase func(file string, done, total int)
	// the memory of all the cases calculated at a time, MB (0: not limited). The mesh of the first direction tells how
	// many fit, up to Threads
	MemoryMB int
	// told at once of what the result will warn of the mesh and the memory: a case takes hours
	Warn func(text string)
	// told the share of the calculation that is done (0 to 1, of the directions not in the cache), as it advances
	OnProgress func(share float64)
	// that of a direction, set by Run
	onCaseShare func(share float64)
}

// meshShare is the part of the time of a direction that its mesh takes, about
const meshShare = 0.1

// CasesAtATime is how many directions fit in a memory, by the cells of the mesh of one of them; 0: not even that one.
func CasesAtATime(memoryMB, cells int) int {
	if CaseMB(cells) > memoryMB {
		return 0
	}
	// (the mesh of another direction may have some more)
	return max(1, memoryMB/CaseMB(cells*11/10))
}

// CaseMB is about the memory of a case of so many cells: some 2 kB a cell (measured with
// 1.58 M cells: 2.9 GB simpleFoam and 2.4 GB snappyHexMesh, one after the other)
func CaseMB(cells int) int { return cells*2/1000 + 200 }

// CaseInfo is how the case of a direction went
type CaseInfo struct {
	Direction float64 `json:"direction"`
	Cells     int     `json:"cells"`
	// the mesher stopped refining at the most cells (MaxCells): there are cells larger than those asked for
	Full bool `json:"full,omitempty"`
	// of a transient case, its steps and whether it calculated all of them
	Iterations int  `json:"iterations"`
	Converged  bool `json:"converged"`
	// the initial residual of p at the last iteration
	Residual float64 `json:"residual"`
	// of a steady case that did not converge, the iterations whose mean it gives (0: it gives the last one)
	Averaged int `json:"averaged,omitempty"`
	// how much the mean Cp still moves, between the two halves of the average, and how much the Cp of the single iterations
	// swings in it: 95 % of the points less than that. nil when it is not known
	CpChange *float64 `json:"cpChange,omitempty"`
	CpSwing  *float64 `json:"cpSwing,omitempty"`
	// of a transient case, with 1 m/s at 10 m: its time step and the time of its average (s; a wind of 20 m/s takes them
	// 20 times faster), and the largest Courant number of a step, its mean and its peak
	Step        float64 `json:"step,omitempty"`
	AverageTime float64 `json:"averageTime,omitempty"`
	Courant     float64 `json:"courant,omitempty"`
	CourantPeak float64 `json:"courantPeak,omitempty"`
	Seconds     float64 `json:"seconds"`
	// from the cache
	Cached bool `json:"cached"`
	// the points of the grid inside the buildings, or where there was no value
	Missing int `json:"missing"`
}

// caseData is a case: u and v towards the east and the north, and the turbulent kinetic energy k, at each height and
// cell, with 1 m/s at 10 m (k is nil in a case of the first version, which had only the wind)
type caseData struct {
	Info     CaseInfo      `json:"info"`
	Hash     string        `json:"hash"`
	Nx       int           `json:"nx"`
	Ny       int           `json:"ny"`
	H        int           `json:"heights"`
	Pressure *pressureHead `json:"pressure,omitempty"`
	u, v, k  [][]float32
	// the Cp of the points of the pressures, and the points (pointBlock)
	cp, points []float32
	// of a transient case, the rms of the Cp of each point, its largest and its least (Pressure.Peaks)
	rms, high, low []float32
	// and its evolution (Pressure.Frames)
	frames []float32
}

// the files of the cases: the first version has u and v of each height, the second u, v and k, the third u, v and k
// and then, with pressures, the Cp of their points and the points, and in a transient case the rms, the largest and the
// least Cp of each, and their evolution
var (
	caseMagic   = []byte("OSI4CFD3")
	caseMagicV2 = []byte("OSI4CFD2")
	caseMagicV1 = []byte("OSI4CFD1")
)

// CaseFile is the name of the file of a direction in the cache
func CaseFile(direction float64) string { return fmt.Sprintf("case_%05.1f.bin", direction) }

func (c *caseData) write(path string) error {
	head, err := json.Marshal(c)
	if err != nil {
		return err
	}
	var b bytes.Buffer
	b.Write(caseMagic)
	binary.Write(&b, binary.LittleEndian, uint32(len(head)))
	b.Write(head)
	for h := range c.H {
		binary.Write(&b, binary.LittleEndian, c.u[h])
		binary.Write(&b, binary.LittleEndian, c.v[h])
		binary.Write(&b, binary.LittleEndian, c.k[h])
	}
	if c.Pressure != nil {
		binary.Write(&b, binary.LittleEndian, c.cp)
		binary.Write(&b, binary.LittleEndian, c.points)
		if c.Pressure.Peaks {
			binary.Write(&b, binary.LittleEndian, c.rms)
			binary.Write(&b, binary.LittleEndian, c.high)
			binary.Write(&b, binary.LittleEndian, c.low)
		}
		if c.Pressure.Frames > 0 {
			binary.Write(&b, binary.LittleEndian, c.frames)
		}
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b.Bytes(), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// readCase reads a case of the cache: nil when it is not there or is of other cases
func readCase(path, hash string, cells, heights int) *caseData {
	data, err := os.ReadFile(path)
	if err != nil || len(data) < 12 || !bytes.Equal(data[:8], caseMagic) && !bytes.Equal(data[:8], caseMagicV2) && !bytes.Equal(data[:8], caseMagicV1) {
		return nil
	}
	withK := !bytes.Equal(data[:8], caseMagicV1)
	n := int(binary.LittleEndian.Uint32(data[8:12]))
	if 12+n > len(data) {
		return nil
	}
	var c caseData
	if json.Unmarshal(data[12:12+n], &c) != nil || c.Hash != hash || c.Nx*c.Ny != cells || c.H != heights {
		return nil
	}
	rest := bytes.NewReader(data[12+n:])
	c.u, c.v = make([][]float32, heights), make([][]float32, heights)
	if withK {
		c.k = make([][]float32, heights)
	}
	for h := range heights {
		c.u[h], c.v[h] = make([]float32, cells), make([]float32, cells)
		if binary.Read(rest, binary.LittleEndian, c.u[h]) != nil || binary.Read(rest, binary.LittleEndian, c.v[h]) != nil {
			return nil
		}
		if withK {
			c.k[h] = make([]float32, cells)
			if binary.Read(rest, binary.LittleEndian, c.k[h]) != nil {
				return nil
			}
		}
	}
	return &c
}

func openfoam(ctx context.Context, dir string, log io.Writer, tool string, args ...string) error {
	cmd := exec.CommandContext(ctx, "openfoam", append([]string{tool}, args...)...)
	cmd.Dir, cmd.Stdout, cmd.Stderr = dir, log, log
	cmd.WaitDelay = 10 * time.Second
	return cmd.Run()
}

type logf struct {
	mu sync.Mutex
	w  io.Writer
}

func (l *logf) printf(format string, a ...any) {
	if l.w == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	fmt.Fprintf(l.w, format+"\n", a...)
}

// meshSteps is the tools that make the mesh of a case: those of a calculation and those of MakeMesh are the same, one
// process each, so that they give the same mesh
func meshSteps() [][]string {
	return [][]string{{"blockMesh"}, {"surfaceFeatureExtract"}, {"snappyHexMesh", "-overwrite"}, {"checkMesh", "-constant"}}
}

// meshFull says whether the mesher stopped at the most cells, which it only tells in its log. It discards the cells inside
// the buildings afterwards, so the mesh may have many less.
func meshFull(dir string, cells, most int) bool {
	data, _ := os.ReadFile(filepath.Join(dir, "log.snappyHexMesh"))
	return bytes.Contains(data, []byte("since reached limit")) || cells > most*95/100
}

// killed says whether a tool was killed from outside, as the kernel does when there is no memory left (the wrapper of
// OpenFOAM is a shell: 128 + 9)
func killed(err error) bool {
	var e *exec.ExitError
	return errors.As(err, &e) && (e.ExitCode() == 137 || strings.Contains(e.Error(), "signal: killed"))
}

// diverged says whether a tool stopped by a floating point exception (128 + 8)
func diverged(err error) bool {
	var e *exec.ExitError
	return errors.As(err, &e) && (e.ExitCode() == 136 || strings.Contains(e.Error(), "signal: floating point"))
}

const lessMemory = "larger cells on the buildings (cellSize), a smaller area or more memory"

// toolError is the error of a tool of OpenFOAM
func toolError(direction float64, tool, log string, err error, memoryMB int) error {
	if killed(err) {
		has := ""
		if memoryMB > 0 {
			has = fmt.Sprintf(" of %d MB", memoryMB)
		}
		return fmt.Errorf("direction %g°: %s was killed, most likely because the memory%s ran out: %s", direction, tool, has, lessMemory)
	}
	if diverged(err) {
		data, _ := os.ReadFile(log)
		return fmt.Errorf("direction %g°: %s stopped at the step %d by a number that is not valid (a division by zero or an overflow): the calculation diverged", direction, tool, len(lesTime.FindAllIndex(data, -1)))
	}
	return fmt.Errorf("direction %g°: %s failed: %v%s", direction, tool, err, tail(log))
}

// runCase calculates the case of a direction in its folder. meshed is told the cells of its mesh
func runCase(ctx context.Context, dir string, c *Cases, direction float64, opt Options, log *logf, meshed func(cells int, full bool)) (*caseData, error) {
	begin := time.Now()
	d, err := writeCase(dir, c, direction)
	if err != nil {
		return nil, err
	}
	log.printf("direction %g°: background %d × %d × %d cells of %.2f m, %d levels down to %.2f m", direction, d.n[0], d.n[1], d.n[2], d.h0, d.levels, c.CellSize)
	command := opt.Command
	if command == nil {
		command = openfoam
	}
	var plan lesPlan
	steps := append(meshSteps(), []string{"simpleFoam"})
	processes := max(1, opt.Threads)
	if c.les() {
		s := buildingsIn(c, newFrame(c.Grid, direction))
		plan = newLESPlan(c, d, s)
		if err := writeLES(dir, c, d, s, processes); err != nil {
			return nil, err
		}
		steps = append(steps[:len(steps)-1], lesSteps(processes)...)
	}
	points, spacing := pressurePoints(c)
	cells, full := 0, false
	for _, step := range steps {
		if c.les() && isSolver(step[0]) {
			if err := startLES(ctx, dir, command, step, plan, direction, opt); err != nil {
				return nil, err
			}
			// a few steps tell the Courant number, and so the time step
			if plan, err = tryStep(ctx, dir, command, step, plan, len(points), direction, opt, log); err != nil {
				return nil, err
			}
			log.printf("direction %g°: transient, %d steps of %.3g s, the average from the step %d, %d processes", direction, plan.end, plan.dt, plan.start, processes)
		}
		name := filepath.Join(dir, "log."+step[0])
		f, err := os.Create(name)
		if err != nil {
			return nil, err
		}
		var out io.Writer = f
		if isSolver(step[0]) {
			total, what := c.Iterations, "iterations"
			if c.les() {
				total, what = plan.end, "steps"
			}
			out = &solverProgress{w: f, steps: total, begin: time.Now(), tell: func(done int, left time.Duration) {
				log.printf("direction %g°: %d %% of the %s, about %.0f min left", direction, done, what, math.Ceil(left.Minutes()))
			}, each: func(n int) {
				if opt.onCaseShare != nil {
					opt.onCaseShare(meshShare + (1-meshShare)*float64(n)/float64(total))
				}
			}}
		}
		err = command(ctx, dir, out, step[0], step[1:]...)
		f.Close()
		if err != nil && step[0] != "checkMesh" {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, toolError(direction, step[0], name, err, opt.MemoryMB)
		}
		if step[0] == "checkMesh" {
			cells = meshCells(name)
			full = meshFull(dir, cells, c.MaxCells)
			// a transient case with coarse cells is not worth its hours
			if full && c.les() {
				return nil, fmt.Errorf("direction %g°: the mesh reaches the most cells (%d of %d): raise maxCells, or cellSize", direction, cells, c.MaxCells)
			}
			if need := CaseMB(cells); opt.MemoryMB > 0 && need > opt.MemoryMB {
				return nil, fmt.Errorf("direction %g°: the mesh has %d cells and needs about %d MB, and the cases may take %d MB: %s", direction, cells, need, opt.MemoryMB, lessMemory)
			}
			if meshed != nil {
				meshed(cells, full)
			}
		}
	}
	info := CaseInfo{Direction: direction, Cells: cells, Full: full}
	info.Iterations, info.Converged, info.Residual = solverRun(filepath.Join(dir, "log.simpleFoam"))
	if c.les() {
		solver := "log.pimpleFoam"
		if processes > 1 {
			solver = "log.mpirun"
		}
		info.Iterations, info.Converged, info.Residual = lesRun(filepath.Join(dir, solver), plan)
		if !info.Converged {
			return nil, fmt.Errorf("direction %g°: the transient case stopped at the step %d of %d", direction, info.Iterations, plan.end)
		}
		info.Step, info.AverageTime = plan.dt, float64(plan.end-plan.start)*plan.dt
		co, peak := courant(filepath.Join(dir, solver), plan.start)
		info.Courant, info.CourantPeak = math.Round(100*co)/100, math.Round(100*peak)/100
	}
	mean := newAveraging(c.Iterations)
	if !c.les() && !info.Converged && info.Iterations >= mean.end() {
		info.Averaged = 2 * mean.every
	}
	u, v, k, missing, err := readSamples(dir, c, newFrame(c.Grid, direction), d.ground, info.Averaged > 0)
	if err != nil {
		return nil, fmt.Errorf("direction %g°: %w", direction, err)
	}
	cd := &caseData{Info: info, Nx: c.Grid.Nx, Ny: c.Grid.Ny, H: len(c.Heights), u: u, v: v, k: k}
	if len(points) > 0 {
		f := newFrame(c.Grid, direction)
		at := facetSamplePoints(c, f, d, points)
		var cp []float32
		var lost int
		var series *cpSeries
		if c.les() {
			if series, err = readCpSeries(dir, len(points)); err == nil {
				cp, lost, info.CpChange, info.CpSwing = series.mean, series.missing, series.change, series.swing()
				cd.rms, cd.high, cd.low = series.rms, series.high, series.low
				log.printf("direction %g°: %d samples of the pressures; the reference upstream swings %.3f of Cp (rms)", direction, series.samples, series.referenceRms)
			}
		} else if info.Averaged > 0 {
			cp, lost, info.CpChange, err = meanPressures(dir, at, mean)
			info.CpSwing = cpSwing(dir, at, mean)
		} else {
			cp, lost, err = readPressures(dir, at)
		}
		if err != nil {
			return nil, fmt.Errorf("direction %g°: %w", direction, err)
		}
		cd.cp, cd.points = cp, pointBlock(points, c.Grid.X0, c.Grid.Y0)
		cd.Pressure = &pressureHead{Points: len(points), Buildings: c.Pressures.Buildings, CRS: c.Pressures.CRS, X0: c.Grid.X0,
			Y0: c.Grid.Y0, Spacing: spacing, Directions: c.Directions, Missing: lost, Method: c.Method, Peaks: series != nil, AverageTime: info.AverageTime}
		if series != nil {
			cd.frames = series.frames
			cd.Pressure.Frames, cd.Pressure.FrameTime = len(series.frames)/len(points), series.frameTime
		}
	}
	info.Missing, info.Seconds = missing, time.Since(begin).Seconds()
	cd.Info = info
	return cd, nil
}

func isSolver(tool string) bool {
	return tool == "simpleFoam" || tool == "mpirun" || tool == "pimpleFoam"
}

// tryStep runs a few steps of a transient case, which leave nothing, and gives its times with the step for a Courant number
// about 1, written in its controlDict
func tryStep(ctx context.Context, dir string, command func(context.Context, string, io.Writer, string, ...string) error, step []string,
	plan lesPlan, points int, direction float64, opt Options, log *logf) (lesPlan, error) {
	name := filepath.Join(dir, "log.trial")
	f, err := os.Create(name)
	if err != nil {
		return plan, err
	}
	begin := time.Now()
	err = command(ctx, dir, f, step[0], step[1:]...)
	each := time.Since(begin).Hours() / lesTrial
	f.Close()
	if err != nil {
		if ctx.Err() != nil {
			return plan, ctx.Err()
		}
		return plan, toolError(direction, step[0], name, err, opt.MemoryMB)
	}
	co, _ := courant(name, lesTrialFrom)
	log.printf("direction %g°: with steps of %.3g s the largest Courant number is %.2f", direction, plan.dt, co)
	plan = plan.scaled(stepFactor(co))
	log.printf("direction %g°: its %d steps will take about %.1f hours", direction, plan.end, each*float64(plan.end))
	return plan, writeFile(dir, "system/controlDict", "dictionary", plan.control(points))
}

// tail is the last lines of a log, for an error
func tail(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) > 12 {
		lines = lines[len(lines)-12:]
	}
	return ":\n" + strings.Join(lines, "\n")
}

var (
	cellsLine     = regexp.MustCompile(`(?m)^\s*cells:\s+(\d+)`)
	timeLine      = regexp.MustCompile(`(?m)^Time = (\d+)`)
	convergedLine = regexp.MustCompile(`SIMPLE solution converged in (\d+) iterations`)
	pResidual     = regexp.MustCompile(`Solving for p, Initial residual = ([0-9.eE+-]+)`)
)

func meshCells(path string) int {
	data, _ := os.ReadFile(path)
	if m := cellsLine.FindSubmatch(data); m != nil {
		n, _ := strconv.Atoi(string(m[1]))
		return n
	}
	return 0
}

func solverRun(path string) (iterations int, converged bool, residual float64) {
	data, _ := os.ReadFile(path)
	if all := timeLine.FindAllSubmatch(data, -1); len(all) > 0 {
		iterations, _ = strconv.Atoi(string(all[len(all)-1][1]))
	}
	if m := convergedLine.FindSubmatch(data); m != nil {
		converged = true
		iterations, _ = strconv.Atoi(string(m[1]))
	}
	if all := pResidual.FindAllSubmatch(data, -1); len(all) > 0 {
		residual, _ = strconv.ParseFloat(string(all[len(all)-1][1]), 64)
	}
	return
}

// readSamples reads the wind and k at the points of the grid (the last time of postProcessing/gridSample: grid_k_U.xy,
// x y z k Ux Uy Uz; with mean, of gridMean: grid_kMean_UMean.xy; of a transient case grid_UMean_UPrime2Mean.xy, x y z, the mean wind and xx xy xz yy yz zz of its
// fluctuation, whose k is half their trace), the wind turned back to the east and the north; NaN where there is none
func readSamples(dir string, c *Cases, f frame, gr *ground, mean bool) (u, v, k [][]float32, missing int, err error) {
	function, name, columns := "gridSample", "grid_k_U.xy", 7
	switch {
	case c.les():
		name, columns = "grid_UMean_UPrime2Mean.xy", 12
	case mean:
		function, name = "gridMean", "grid_kMean_UMean.xy"
	}
	base := filepath.Join(dir, "postProcessing", function)
	entries, err := os.ReadDir(base)
	if err != nil {
		return nil, nil, nil, 0, errors.New("simpleFoam wrote no samples")
	}
	var times []float64
	for _, e := range entries {
		if t, err := strconv.ParseFloat(e.Name(), 64); err == nil {
			times = append(times, t)
		}
	}
	if len(times) == 0 {
		return nil, nil, nil, 0, errors.New("simpleFoam wrote no samples")
	}
	sort.Float64s(times)
	last := filepath.Join(base, strconv.FormatFloat(times[len(times)-1], 'f', -1, 64), name)
	file, err := os.Open(last)
	if err != nil {
		return nil, nil, nil, 0, errors.New("simpleFoam wrote no samples of k and U")
	}
	defer file.Close()
	// the samples keep the order of the points, without those it did not find (inside a building, outside the mesh)
	type sample struct {
		p, w [3]float64
		k    float64
	}
	var found []sample
	s := bufio.NewScanner(file)
	s.Buffer(make([]byte, 1<<16), 1<<20)
	for s.Scan() {
		fields := strings.Fields(s.Text())
		if len(fields) < columns || strings.HasPrefix(fields[0], "#") {
			continue
		}
		var x [12]float64
		ok := true
		for j := range columns {
			if x[j], err = strconv.ParseFloat(fields[j], 64); err != nil {
				ok = false
				break
			}
		}
		if ok && c.les() {
			found = append(found, sample{[3]float64{x[0], x[1], x[2]}, [3]float64{x[3], x[4], x[5]}, (x[6] + x[9] + x[11]) / 2})
		} else if ok {
			found = append(found, sample{[3]float64{x[0], x[1], x[2]}, [3]float64{x[4], x[5], x[6]}, x[3]})
		}
	}
	if err := s.Err(); err != nil {
		return nil, nil, nil, 0, err
	}
	cells := c.Grid.Nx * c.Grid.Ny
	u, v, k = make([][]float32, len(c.Heights)), make([][]float32, len(c.Heights)), make([][]float32, len(c.Heights))
	for h := range c.Heights {
		u[h], v[h], k[h] = make([]float32, cells), make([]float32, cells), make([]float32, cells)
	}
	nan := float32(math.NaN())
	// the coordinates are written with some 6 digits: 1 cm apart is the same point
	same := func(a vec, b [3]float64) bool {
		for k := range 3 {
			if math.Abs(a[k]-b[k]) > 0.01+1e-5*math.Abs(a[k]) {
				return false
			}
		}
		return true
	}
	next := 0
	for j, p := range samplePoints(c, f, gr) {
		h, cell := j/cells, j%cells
		if next < len(found) && same(p, found[next].p) {
			e, n := f.back(found[next].w[0], found[next].w[1])
			u[h][cell], v[h][cell], k[h][cell] = float32(e), float32(n), float32(found[next].k)
			next++
			// a case in parallel gives twice the points between two processes
			for next < len(found) && same(p, found[next].p) {
				next++
			}
			continue
		}
		u[h][cell], v[h][cell], k[h][cell] = nan, nan, nan
		missing++
	}
	if next < len(found) {
		return nil, nil, nil, 0, fmt.Errorf("%d samples are not points of the grid", len(found)-next)
	}
	return u, v, k, missing, nil
}

// Run calculates the cases of the directions that are not in the cache, and combines them for the times of the model
func Run(ctx context.Context, m *Model, opt Options) (*Result, error) {
	c := &m.Cases
	c.Defaults()
	if err := m.Check(); err != nil {
		return nil, err
	}
	log := &logf{w: opt.Log}
	hash := c.Hash()
	directions, asked := c.DirectionsList(), m.asked()
	cells := c.Grid.Nx * c.Grid.Ny
	cases := make([]*caseData, len(directions))
	var todo []int
	for _, k := range asked {
		d := directions[k]
		if opt.Cache != "" {
			if cd := readCase(filepath.Join(opt.Cache, CaseFile(d)), hash, cells, len(c.Heights)); cd != nil {
				cd.Info.Cached = true
				cases[k] = cd
				continue
			}
		}
		todo = append(todo, k)
	}
	memoryText := "" // the warning of the memory
	log.printf("%d directions: %d from the cache, %d to calculate", len(asked), len(asked)-len(todo), len(todo))
	if len(todo) > 0 {
		work := opt.Work
		if work == "" {
			tmp, err := os.MkdirTemp("", "cfd-")
			if err != nil {
				return nil, err
			}
			work = tmp
			if !opt.Keep {
				defer os.RemoveAll(tmp)
			}
		}
		if opt.Cache != "" {
			if err := os.MkdirAll(opt.Cache, 0o755); err != nil {
				return nil, err
			}
		}
		threads := opt.Threads
		if threads <= 0 {
			threads = runtime.NumCPU()
		}
		ctx, cancel := context.WithCancelCause(ctx)
		defer cancel(nil)
		var mu sync.Mutex
		done := len(asked) - len(todo)
		jobs := make(chan int)
		var wg sync.WaitGroup
		// the transient cases go one at a time, each with all the processes
		atATime := min(threads, len(todo))
		opt.Threads = threads
		if c.les() {
			atATime = 1
		}
		warn := func(text string) {
			log.printf("%s", text)
			if opt.Warn != nil {
				opt.Warn(text)
			}
		}
		// the share done of each direction, and that of all of them told each time it is one hundredth more
		shares, told := map[int]float64{}, 0
		advance := func(k int, share float64) {
			if opt.OnProgress == nil {
				return
			}
			mu.Lock()
			defer mu.Unlock()
			shares[k] = max(shares[k], min(share, 1))
			sum := 0.0
			for _, s := range shares {
				sum += s
			}
			if n := int(100 * sum / float64(len(todo))); n > told {
				told = n
				opt.OnProgress(float64(n) / 100)
			}
		}
		var worker func()
		// with a limit of memory a single case starts, and the others when its mesh tells how many fit
		var first, fullOnce sync.Once
		meshed := func(d float64) func(cells int, full bool) {
			return func(cells int, full bool) {
				if full {
					fullOnce.Do(func() { warn(fullText([]float64{d}, c)) })
				}
				if opt.MemoryMB > 0 {
					first.Do(func() {
						n := max(1, min(atATime, CasesAtATime(opt.MemoryMB, cells)))
						if n < atATime {
							memoryText = fmt.Sprintf("the memory of the cases, %d MB, only allows %d directions at a time (some %d MB each); the CPUs would do %d: with more memory it ends sooner",
								opt.MemoryMB, n, CaseMB(cells), atATime)
							warn(memoryText)
						}
						for range n - 1 {
							wg.Add(1)
							go worker()
						}
					})
				}
			}
		}
		worker = func() {
			defer wg.Done()
			for k := range jobs {
				d := directions[k]
				dir := filepath.Join(work, fmt.Sprintf("dir_%05.1f", d))
				opt := opt
				opt.onCaseShare = func(share float64) { advance(k, share) }
				cd, err := runCase(ctx, dir, c, d, opt, log, meshed(d))
				if err != nil {
					cancel(err)
					continue
				}
				cd.Hash = hash
				if !opt.Keep {
					os.RemoveAll(dir)
				}
				mu.Lock()
				cases[k] = cd
				done++
				n := done
				mu.Unlock()
				change := ""
				if cd.Info.CpChange != nil {
					change = fmt.Sprintf(", the mean Cp of the last %d moves %.3f", cd.Info.Averaged, *cd.Info.CpChange)
				}
				advance(k, 1)
				log.printf("direction %g°: %d cells, %d iterations%s%s, %.0f s", d, cd.Info.Cells, cd.Info.Iterations,
					map[bool]string{true: " (converged)", false: ""}[cd.Info.Converged], change, cd.Info.Seconds)
				if opt.Cache != "" {
					file := filepath.Join(opt.Cache, CaseFile(d))
					if err := cd.write(file); err != nil {
						cancel(err)
						continue
					}
					if opt.OnCase != nil {
						opt.OnCase(file, n, len(asked))
					}
				}
			}
		}
		begin := atATime
		if opt.MemoryMB > 0 {
			begin = 1
		}
		for range begin {
			wg.Add(1)
			go worker()
		}
	send:
		for _, k := range todo {
			select {
			case jobs <- k:
			case <-ctx.Done():
				break send
			}
		}
		close(jobs)
		wg.Wait()
		if err := context.Cause(ctx); err != nil {
			return nil, err
		}
	}
	r := compose(m, directions, cases)
	if memoryText != "" {
		r.Warnings = append(r.Warnings, memoryText)
	}
	if m.Comfort != nil {
		var warnings []string
		r.Comfort, warnings = comfort(m, directions, cases)
		r.Warnings = append(r.Warnings, warnings...)
		if c.les() {
			r.Warnings = append(r.Warnings, "the comfort takes the gusts of the transient cases, which are not validated near the ground: too strong in the wind tunnel tests")
		}
	}
	return r, nil
}
