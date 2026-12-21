//go:build !linux && !windows

package main

import (
	"os/exec"
	"regexp"
	"strconv"
	"syscall"
)

// peakMemory is the most physical memory, in bytes, that the process has taken; 0 if it is not known. macOS gives it in
// bytes.
func peakMemory() int64 {
	var u syscall.Rusage
	if syscall.Getrusage(syscall.RUSAGE_SELF, &u) != nil {
		return 0
	}
	return int64(u.Maxrss)
}

// availableMemory is the memory, in bytes, that programs may still take on macOS, from vm_stat: the pages free and those
// that the system gives back (inactive, speculative); 0 if it is not known.
func availableMemory() int64 {
	out, err := exec.Command("vm_stat").Output()
	if err != nil {
		return 0
	}
	return vmStat(string(out))
}

func vmStat(text string) int64 {
	number := func(pattern string) int64 {
		m := regexp.MustCompile(pattern).FindStringSubmatch(text)
		if m == nil {
			return 0
		}
		v, _ := strconv.ParseInt(m[1], 10, 64)
		return v
	}
	page := number(`page size of (\d+) bytes`)
	return page * (number(`Pages free:\s+(\d+)`) + number(`Pages inactive:\s+(\d+)`) + number(`Pages speculative:\s+(\d+)`))
}
