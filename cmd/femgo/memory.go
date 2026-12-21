package main

import (
	"fmt"
	"io"
	"os"
	"runtime"
	"runtime/debug"
)

// unknownMemoryMB is the limit of the matrices where the memory of the computer cannot be known.
const unknownMemoryMB = 4096

// memoryShare is the part of the memory available that the matrices and the elements may take when no limit is given.
const memoryShare = 0.8

// peakText tells the most memory that the process has taken so far, " with at most N MB of memory", or nothing when it
// is not known.
func peakText() string {
	if b := peakMemory(); b > 0 {
		return fmt.Sprintf(", with at most %d MB of memory", b>>20)
	}
	return ""
}

// limitMemory gives the limit of the matrices when none was given (0): 80 % of the memory that the computer has available
// now, so that a model too large is refused instead of blocking it. It writes in log what there is to calculate with.
func (c *common) limitMemory(log io.Writer) {
	free := availableMemory()
	most := "the limit given"
	if c.maxMemoryMB <= 0 {
		c.maxMemoryMB, most = unknownMemoryMB, "what is available is not known"
		if free > 0 {
			c.maxMemoryMB, most = max(1, int(memoryShare*float64(free)/(1<<20))), "80 %"
		}
	}
	// the garbage of Go is collected sooner as its memory nears the limit (unless GOMEMLIMIT is set)
	if os.Getenv("GOMEMLIMIT") == "" {
		debug.SetMemoryLimit(int64(c.maxMemoryMB) << 20)
	}
	if log == nil || c.quiet {
		return
	}
	if free > 0 {
		fmt.Fprintf(log, "Available memory: %d MB; the matrices and the elements may take up to %d MB (%s)\n", free>>20, c.maxMemoryMB, most)
	} else {
		fmt.Fprintf(log, "Memory: the matrices and the elements may take up to %d MB (%s)\n", c.maxMemoryMB, most)
	}
	fmt.Fprintf(log, "Available CPUs: %d\n", runtime.GOMAXPROCS(0))
}
