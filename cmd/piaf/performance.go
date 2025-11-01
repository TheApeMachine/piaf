package main

import (
	"fmt"
	"runtime"
	"time"
)

// PerformanceTracker tracks various performance metrics
type PerformanceTracker struct {
	startTime      time.Time
	initTime       time.Duration
	fileLoadTimes  []time.Duration
	memoryBaseline uint64
}

// NewPerformanceTracker creates a new performance tracker
func NewPerformanceTracker() *PerformanceTracker {
	return &PerformanceTracker{
		startTime:     time.Now(),
		fileLoadTimes: make([]time.Duration, 0),
	}
}

// RecordInit records the initialization completion time
func (pt *PerformanceTracker) RecordInit() {
	pt.initTime = time.Since(pt.startTime)
	pt.memoryBaseline = getMemoryUsage()
}

// RecordFileLoad records a file loading time
func (pt *PerformanceTracker) RecordFileLoad(duration time.Duration) {
	pt.fileLoadTimes = append(pt.fileLoadTimes, duration)
}

// CheckPerformanceTargets validates that performance targets are met
func (pt *PerformanceTracker) CheckPerformanceTargets() []string {
	var warnings []string

	// Check startup time target (<10ms)
	if pt.initTime > 10*time.Millisecond {
		warnings = append(warnings, fmt.Sprintf("Startup time %v exceeds 10ms target", pt.initTime))
	}

	// Check file load times (<5ms for files up to 10MB)
	for i, loadTime := range pt.fileLoadTimes {
		if loadTime > 5*time.Millisecond {
			warnings = append(warnings, fmt.Sprintf("File %d load time %v exceeds 5ms target", i, loadTime))
		}
	}

	// Check memory usage
	currentMemory := getMemoryUsage()
	if currentMemory > pt.memoryBaseline*2 {
		warnings = append(warnings, fmt.Sprintf("Memory usage doubled from %d to %d bytes", pt.memoryBaseline, currentMemory))
	}

	return warnings
}

// PrintPerformanceReport prints a detailed performance report
func (pt *PerformanceTracker) PrintPerformanceReport() {
	fmt.Println("\n=== Performance Report ===")
	fmt.Printf("Startup Time: %v (target: <10ms)\n", pt.initTime)

	if len(pt.fileLoadTimes) > 0 {
		fmt.Printf("File Load Times:\n")
		for i, loadTime := range pt.fileLoadTimes {
			status := "✓"
			if loadTime > 5*time.Millisecond {
				status = "⚠"
			}
			fmt.Printf("  File %d: %v %s\n", i+1, loadTime, status)
		}
	}

	currentMemory := getMemoryUsage()
	fmt.Printf("Memory Usage: %d KB (baseline: %d KB)\n",
		currentMemory/1024, pt.memoryBaseline/1024)

	// Check targets
	warnings := pt.CheckPerformanceTargets()
	if len(warnings) == 0 {
		fmt.Println("✓ All performance targets met")
	} else {
		fmt.Println("⚠ Performance warnings:")
		for _, warning := range warnings {
			fmt.Printf("  - %s\n", warning)
		}
	}

	fmt.Println("========================")
}

// GetRuntimeStats returns current runtime statistics
func GetRuntimeStats() RuntimeStats {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)

	return RuntimeStats{
		Goroutines:  runtime.NumGoroutine(),
		HeapAlloc:   m.HeapAlloc,
		HeapSys:     m.HeapSys,
		HeapObjects: m.HeapObjects,
		GCCycles:    m.NumGC,
		LastGCTime:  time.Unix(0, int64(m.LastGC)),
		CPUCount:    runtime.NumCPU(),
		GOMAXPROCS:  runtime.GOMAXPROCS(0),
	}
}

// RuntimeStats contains runtime performance statistics
type RuntimeStats struct {
	Goroutines  int
	HeapAlloc   uint64
	HeapSys     uint64
	HeapObjects uint64
	GCCycles    uint32
	LastGCTime  time.Time
	CPUCount    int
	GOMAXPROCS  int
}

// PrintRuntimeStats prints current runtime statistics
func (rs RuntimeStats) Print() {
	fmt.Println("\n=== Runtime Statistics ===")
	fmt.Printf("Goroutines: %d\n", rs.Goroutines)
	fmt.Printf("Heap Allocated: %d KB\n", rs.HeapAlloc/1024)
	fmt.Printf("Heap System: %d KB\n", rs.HeapSys/1024)
	fmt.Printf("Heap Objects: %d\n", rs.HeapObjects)
	fmt.Printf("GC Cycles: %d\n", rs.GCCycles)
	if !rs.LastGCTime.IsZero() {
		fmt.Printf("Last GC: %v ago\n", time.Since(rs.LastGCTime))
	}
	fmt.Printf("CPU Count: %d\n", rs.CPUCount)
	fmt.Printf("GOMAXPROCS: %d\n", rs.GOMAXPROCS)
	fmt.Println("=========================")
}
