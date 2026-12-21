package main

import (
	"syscall"
	"unsafe"
)

// peakMemory is the most physical memory, in bytes, that the process has taken (its peak working set); 0 if it is
// not known.
func peakMemory() int64 {
	var c struct { // PROCESS_MEMORY_COUNTERS
		cb, pageFaultCount                                       uint32
		peakWorkingSet, workingSet, quotaPeakPaged, quotaPaged   uintptr
		quotaPeakNonPaged, quotaNonPaged, pagefile, peakPagefile uintptr
	}
	c.cb = uint32(unsafe.Sizeof(c))
	process, _ := syscall.GetCurrentProcess()
	k := syscall.NewLazyDLL("kernel32.dll").NewProc("K32GetProcessMemoryInfo")
	if k.Find() != nil {
		return 0
	}
	if ok, _, _ := k.Call(uintptr(process), uintptr(unsafe.Pointer(&c)), uintptr(c.cb)); ok == 0 {
		return 0
	}
	return int64(c.peakWorkingSet)
}

// availableMemory is the physical memory, in bytes, that programs may still take; 0 if it is not known.
func availableMemory() int64 {
	var s struct { // MEMORYSTATUSEX
		length, load                                                                          uint32
		totalPhys, availPhys, totalPage, availPage, totalVirtual, availVirtual, availExtended uint64
	}
	s.length = uint32(unsafe.Sizeof(s))
	if ok, _, _ := syscall.NewLazyDLL("kernel32.dll").NewProc("GlobalMemoryStatusEx").Call(uintptr(unsafe.Pointer(&s))); ok == 0 {
		return 0
	}
	return int64(s.availPhys)
}
