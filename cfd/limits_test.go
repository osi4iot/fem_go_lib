package cfd

import (
	"context"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"
)

// limitedFoam is fakeFoam with a mesh of so many cells, which tells how many cases were calculated at once
func limitedFoam(cells int, full bool, most *int) func(ctx context.Context, dir string, log io.Writer, tool string, args ...string) error {
	var mu sync.Mutex
	now := 0
	return func(ctx context.Context, dir string, log io.Writer, tool string, args ...string) error {
		switch tool {
		case "snappyHexMesh":
			if full {
				fmt.Fprintln(log, "No cells marked for refinement since reached limit 50000.")
			}
			return nil
		case "checkMesh":
			fmt.Fprintf(log, "    cells:            %d\n", cells)
			return nil
		case "simpleFoam":
			mu.Lock()
			now++
			*most = max(*most, now)
			mu.Unlock()
			time.Sleep(100 * time.Millisecond)
			defer func() { mu.Lock(); now--; mu.Unlock() }()
		}
		calls := 0
		return fakeFoam(&calls)(ctx, dir, log, tool, args...)
	}
}

// The cells far away are those of the geometry, whatever the limit above that of an ordinary case
func TestLimitDoesNotChooseTheMesh(t *testing.T) {
	c := testModel().Cases
	c.MaxCells = 0
	c.Defaults()
	if c.MaxCells != MaxCases {
		t.Errorf("the default: %d", c.MaxCells)
	}
	size := func(most int) float64 {
		c.MaxCells = most
		f := newFrame(c.Grid, 270)
		return newDomain(&c, f, buildingsIn(&c, f)).h0
	}
	if a, b := size(3_000_000), size(10_000_000); a != b {
		t.Errorf("%g and %g m", a, b)
	}
}

// As many cases at a time as the memory allows with the cells of the first mesh, and the warnings, at once and at the end
func TestRunMemory(t *testing.T) {
	const cells = 1_000_000 // 2200 MB, 2400 with a margin
	for memory, want := range map[int]int{0: 4, 20_000: 4, 5000: 2, 2300: 1} {
		most := 0
		var told []string
		r, err := Run(context.Background(), testModel(), Options{Command: limitedFoam(cells, false, &most), Threads: 4, MemoryMB: memory,
			Warn: func(text string) { told = append(told, text) }})
		if err != nil {
			t.Fatal(memory, err)
		}
		warned := strings.Contains(strings.Join(r.Warnings, "\n"), "at a time")
		if most > want || (memory > 0 && most < min(want, 2)) || warned != (want < 4) {
			t.Errorf("%d MB: %d at a time, not %d; %v", memory, most, want, r.Warnings)
		}
		// 1 000 000 cells are also more than the 50 000 of the model
		if !strings.Contains(strings.Join(told, "\n"), "reached the most cells") {
			t.Errorf("%d MB: not told: %v", memory, told)
		}
	}
	most := 0
	_, err := Run(context.Background(), testModel(), Options{Command: limitedFoam(cells, false, &most), Threads: 4, MemoryMB: 1500})
	if err == nil || !strings.Contains(err.Error(), "needs about 2200 MB") || most != 0 {
		t.Errorf("a case that does not fit: %v, %d calculated", err, most)
	}
}

// The mesher tells that it stopped only in its log: the mesh it leaves may be far from the limit
func TestRunFull(t *testing.T) {
	for _, full := range []bool{false, true} {
		most := 0
		cache := t.TempDir()
		for range 2 { // calculated, and from the cache
			r, err := Run(context.Background(), testModel(), Options{Command: limitedFoam(30_000, full, &most), Threads: 1, Cache: cache})
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.Contains(strings.Join(r.Warnings, "\n"), "(50000) before it was as fine as asked for (1 m on the buildings), from 0°, 90°, 180°, 270°"); got != full {
				t.Errorf("full %v: %v", full, r.Warnings)
			}
		}
	}
}

// A tool that the kernel kills for lack of memory is not an error of OpenFOAM
func TestRunKilled(t *testing.T) {
	for _, script := range []string{"kill -9 $$", "sh -c 'kill -9 $$'; exit $?"} {
		_, err := Run(context.Background(), testModel(), Options{Threads: 1, MemoryMB: 4000, Command: func(_ context.Context, _ string, _ io.Writer, tool string, _ ...string) error {
			if tool == "snappyHexMesh" {
				return exec.Command("sh", "-c", script).Run()
			}
			return nil
		}})
		if err == nil || !strings.Contains(err.Error(), "the memory of 4000 MB ran out") {
			t.Errorf("%s: %v", script, err)
		}
	}
}
