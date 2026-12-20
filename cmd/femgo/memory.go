package main

import (
	"fmt"
	"io"
	"runtime"
)

// unknownMemoryMB is the limit of the matrices where the memory of the computer cannot be known.
const unknownMemoryMB = 4096

// memoryShare is the part of the memory available that the matrices may take when no limit is given.
const memoryShare = 0.8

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
	if log == nil || c.quiet {
		return
	}
	if free > 0 {
		fmt.Fprintf(log, "Available memory: %d MB; the matrices may take up to %d MB (%s)\n", free>>20, c.maxMemoryMB, most)
	} else {
		fmt.Fprintf(log, "Memory: the matrices may take up to %d MB (%s)\n", c.maxMemoryMB, most)
	}
	fmt.Fprintf(log, "Available CPUs: %d\n", runtime.GOMAXPROCS(0))
}
