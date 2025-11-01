// Package test provides test-specific configuration and utilities
package test

import "time"

// TestPerformanceTargets defines realistic performance targets for test environment
// These are more relaxed than production targets to account for test overhead
var TestPerformanceTargets = struct {
	StartupTime     time.Duration
	FileLoadTime    time.Duration
	LargeFileLoad   time.Duration
	InputResponse   time.Duration
	ModeTransition  time.Duration
	KeyLookup       time.Duration
	BufferCreation  time.Duration
	ContentLoading  time.Duration
	InsertOperation time.Duration
	DeleteOperation time.Duration
	SliceOperation  time.Duration
	ConcurrentOps   time.Duration
	HighFreqOps     time.Duration
	StressTest      time.Duration
}{
	StartupTime:     50 * time.Millisecond,  // Relaxed from 10ms
	FileLoadTime:    50 * time.Millisecond,  // Relaxed from 5ms
	LargeFileLoad:   100 * time.Millisecond, // For 10MB+ files
	InputResponse:   5 * time.Millisecond,   // Relaxed from 1ms
	ModeTransition:  1 * time.Millisecond,   // Relaxed from 0.1ms
	KeyLookup:       1 * time.Millisecond,   // Relaxed from 0.1ms
	BufferCreation:  10 * time.Microsecond,  // Relaxed baseline
	ContentLoading:  50 * time.Microsecond,  // Relaxed baseline
	InsertOperation: 10 * time.Microsecond,  // Relaxed baseline
	DeleteOperation: 100 * time.Microsecond, // Relaxed baseline
	SliceOperation:  5 * time.Microsecond,   // Relaxed baseline
	ConcurrentOps:   200 * time.Millisecond, // For concurrent operations
	HighFreqOps:     500 * time.Millisecond, // For high-frequency operations
	StressTest:      1 * time.Second,        // For stress testing
}

// IsTestEnvironment returns true if we're running in test mode
func IsTestEnvironment() bool {
	return true // Always true in test package
}
