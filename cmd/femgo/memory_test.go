package main

import (
	"bytes"
	"strings"
	"testing"
)

// Without a limit the matrices and the elements may take 80 % of the memory available; one given stays.
func TestLimitMemory(t *testing.T) {
	free := availableMemory() >> 20
	if free < 100 {
		t.Fatalf("%d MB available", free)
	}
	var log bytes.Buffer
	c := common{}
	c.limitMemory(&log)
	if share := float64(c.maxMemoryMB) / float64(free); share < 0.6 || share > 1 || !strings.Contains(log.String(), "Available memory: ") || !strings.Contains(log.String(), "Available CPUs: ") {
		t.Errorf("%d of %d MB: %s", c.maxMemoryMB, free, log.String())
	}
	c = common{maxMemoryMB: 300}
	if c.limitMemory(&log); c.maxMemoryMB != 300 {
		t.Errorf("the limit given is now %d", c.maxMemoryMB)
	}
}
