package main

import (
	"syscall"
	"unsafe"
)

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
