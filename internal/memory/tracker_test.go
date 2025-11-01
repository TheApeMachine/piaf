package memory

import (
	"testing"
	"time"
)

func TestAtomicMemoryTracker(t *testing.T) {
	tracker := NewAtomicMemoryTracker()

	// Test basic allocation tracking
	err := tracker.TrackAllocation(ComponentGPU, 1024, "test allocation")
	if err != nil {
		t.Fatalf("Failed to track allocation: %v", err)
	}

	usage, err := tracker.GetUsage(ComponentGPU)
	if err != nil {
		t.Fatalf("Failed to get usage: %v", err)
	}

	if usage != 1024 {
		t.Errorf("Expected usage 1024, got %d", usage)
	}

	// Test deallocation
	err = tracker.TrackDeallocation(ComponentGPU, 512, "test deallocation")
	if err != nil {
		t.Fatalf("Failed to track deallocation: %v", err)
	}

	usage, err = tracker.GetUsage(ComponentGPU)
	if err != nil {
		t.Fatalf("Failed to get usage after deallocation: %v", err)
	}

	if usage != 512 {
		t.Errorf("Expected usage 512 after deallocation, got %d", usage)
	}

	// Test integrity validation
	err = tracker.ValidateIntegrity()
	if err != nil {
		t.Errorf("Integrity validation failed: %v", err)
	}

	// Test global stats
	globalStats := tracker.GetGlobalStats()
	if globalStats.CurrentUsage != 512 {
		t.Errorf("Expected global usage 512, got %d", globalStats.CurrentUsage)
	}

	if globalStats.AllocationCount != 1 {
		t.Errorf("Expected 1 allocation, got %d", globalStats.AllocationCount)
	}

	if globalStats.DeallocationCount != 1 {
		t.Errorf("Expected 1 deallocation, got %d", globalStats.DeallocationCount)
	}
}

func TestLeakDetector(t *testing.T) {
	tracker := NewAtomicMemoryTracker()
	detector := NewLeakDetector(tracker)

	// Configure for fast detection
	config := DefaultLeakDetectionConfig()
	config.ScanInterval = 100 * time.Millisecond
	config.StaleThreshold = 500 * time.Millisecond
	detector.SetConfig(config)

	// Start detection
	detector.Start()
	defer detector.Stop()

	// Create some allocations
	tracker.TrackAllocation(ComponentBuffer, 1024, "test1")
	tracker.TrackAllocation(ComponentBuffer, 2048, "test2")

	// Wait for detection scan
	time.Sleep(200 * time.Millisecond)

	// Check detection stats
	stats := detector.GetDetectionStats()
	if !stats.IsRunning {
		t.Error("Detector should be running")
	}

	if stats.TotalScans == 0 {
		t.Error("Expected at least one scan")
	}
}

func TestMemoryLeakDetection(t *testing.T) {
	// Reset global state
	ResetGlobalCounters()

	// Track some allocations without deallocations
	TrackGlobalAllocation(ComponentGPU, 1024*1024, "large allocation")
	TrackGlobalAllocation(ComponentBuffer, 512*1024, "medium allocation")

	// Validate integrity
	err := ValidateGlobalIntegrity()
	if err != nil {
		t.Errorf("Integrity validation failed: %v", err)
	}

	// Check total usage
	totalUsage := GetGlobalTotalUsage()
	expectedUsage := int64(1024*1024 + 512*1024)
	if totalUsage != expectedUsage {
		t.Errorf("Expected total usage %d, got %d", expectedUsage, totalUsage)
	}

	// Test component-specific usage
	gpuUsage, err := GetGlobalUsage(ComponentGPU)
	if err != nil {
		t.Fatalf("Failed to get GPU usage: %v", err)
	}

	if gpuUsage != 1024*1024 {
		t.Errorf("Expected GPU usage %d, got %d", 1024*1024, gpuUsage)
	}

	// Test deallocation
	TrackGlobalDeallocation(ComponentGPU, 1024*1024, "cleanup")

	gpuUsage, err = GetGlobalUsage(ComponentGPU)
	if err != nil {
		t.Fatalf("Failed to get GPU usage after deallocation: %v", err)
	}

	if gpuUsage != 0 {
		t.Errorf("Expected GPU usage 0 after deallocation, got %d", gpuUsage)
	}
}

func TestOverflowPrevention(t *testing.T) {
	tracker := NewAtomicMemoryTracker()

	// Test allocation overflow prevention
	maxInt64 := int64(1<<63 - 1)

	// First allocation should succeed
	err := tracker.TrackAllocation(ComponentGPU, maxInt64-1000, "large allocation")
	if err != nil {
		t.Fatalf("First large allocation should succeed: %v", err)
	}

	// Second allocation that would overflow should fail
	err = tracker.TrackAllocation(ComponentGPU, 1001, "overflow allocation")
	if err == nil {
		t.Error("Overflow allocation should have failed")
	}

	// Check that overflow was counted
	stats := tracker.GetGlobalStats()
	if stats.OverflowCount == 0 {
		t.Error("Expected overflow count > 0")
	}
}

func TestConcurrentAccess(t *testing.T) {
	tracker := NewAtomicMemoryTracker()

	// Test concurrent allocations
	const numGoroutines = 100
	const allocationsPerGoroutine = 100

	done := make(chan bool, numGoroutines)

	for i := 0; i < numGoroutines; i++ {
		go func(id int) {
			for j := 0; j < allocationsPerGoroutine; j++ {
				tracker.TrackAllocation(ComponentBuffer, 1024, "concurrent test")
				tracker.TrackDeallocation(ComponentBuffer, 1024, "concurrent test")
			}
			done <- true
		}(i)
	}

	// Wait for all goroutines to complete
	for i := 0; i < numGoroutines; i++ {
		<-done
	}

	// Validate final state
	err := tracker.ValidateIntegrity()
	if err != nil {
		t.Errorf("Integrity validation failed after concurrent access: %v", err)
	}

	// Check that all allocations were balanced by deallocations
	usage, err := tracker.GetUsage(ComponentBuffer)
	if err != nil {
		t.Fatalf("Failed to get buffer usage: %v", err)
	}

	if usage != 0 {
		t.Errorf("Expected final usage 0, got %d", usage)
	}

	// Check statistics
	stats := tracker.GetGlobalStats()
	expectedCount := int64(numGoroutines * allocationsPerGoroutine)

	if stats.AllocationCount != expectedCount {
		t.Errorf("Expected %d allocations, got %d", expectedCount, stats.AllocationCount)
	}

	if stats.DeallocationCount != expectedCount {
		t.Errorf("Expected %d deallocations, got %d", expectedCount, stats.DeallocationCount)
	}
}
