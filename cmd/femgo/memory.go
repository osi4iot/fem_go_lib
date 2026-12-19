package main

import (
	"fmt"
	"io"
)

// unknownMemoryMB is the limit of the matrices where the memory of the computer cannot be known.
const unknownMemoryMB = 4096

// memoryShare is the part of the memory available that the matrices may take when no limit is given.
const memoryShare = 0.8

// limitMemory gives the limit of the matrices when none was given (0): 80 % of the memory that the computer has available
// now, so that a model too large is refused instead of blocking it.
func (c *common) limitMemory(log io.Writer) {
	if c.maxMemoryMB > 0 {
		return
	}
	free := availableMemory()
	if free <= 0 {
		c.maxMemoryMB = unknownMemoryMB
		return
	}
	c.maxMemoryMB = max(1, int(memoryShare*float64(free)/(1<<20)))
	if log != nil && !c.quiet {
		fmt.Fprintf(log, "Memory: up to %d MB for the matrices, 80 %% of the %d MB available.\n", c.maxMemoryMB, free>>20)
	}
}
