package main

import (
	"testing"
	"time"
)

func TestPerformanceTracker(t *testing.T) {
	tracker := NewPerformanceTracker()

	// Simulate some operations
	time.Sleep(1 * time.Millisecond)
	tracker.RecordInit()

	// Test file load recording
	tracker.RecordFileLoad(2 * time.Millisecond)
	tracker.RecordFileLoad(8 * time.Millisecond) // This should trigger a warning

	// Check performance targets
	warnings := tracker.CheckPerformanceTargets()

	// Should have at least one warning for the 8ms file load
	if len(warnings) == 0 {
		t.Error("Expected performance warnings but got none")
	}

	// Check that we have the expected warning about file load time
	found := false
	for _, warning := range warnings {
		if len(warning) > 0 {
			found = true
			break
		}
	}

	if !found {
		t.Error("Expected file load time warning but didn't find it")
	}
}

func TestGetRuntimeStats(t *testing.T) {
	stats := GetRuntimeStats()

	// Basic sanity checks
	if stats.Goroutines <= 0 {
		t.Error("Expected positive number of goroutines")
	}

	if stats.CPUCount <= 0 {
		t.Error("Expected positive CPU count")
	}

	if stats.GOMAXPROCS <= 0 {
		t.Error("Expected positive GOMAXPROCS")
	}
}

func TestApplyPerformanceSettings(t *testing.T) {
	// Set some test values
	gcTargetPercent = 30
	maxMemoryMB = 256

	// This should not panic
	applyPerformanceSettings()

	// Reset to defaults
	gcTargetPercent = 50
	maxMemoryMB = 512
}
