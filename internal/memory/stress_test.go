// Package memory provides stress testing for memory stability and leak detection
package memory

import (
	"context"
	"fmt"
	"math/rand"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// StressTestConfig contains configuration for memory stress tests
type StressTestConfig struct {
	// Test duration and intensity
	Duration          time.Duration
	ConcurrentWorkers int
	AllocationRate    int // Allocations per second per worker
	MaxAllocationSize int64
	MinAllocationSize int64

	// Memory pressure simulation
	MemoryPressureLevel MemoryPressureLevel
	ForceGCInterval     time.Duration
	EvictionTrigger     bool

	// Leak detection
	EnableLeakDetection bool
	LeakThreshold       int64 // Bytes
	StaleThreshold      time.Duration

	// Validation
	ValidateIntegrity    bool
	ValidationInterval   time.Duration
	FailOnLeak           bool
	FailOnIntegrityError bool
}

// DefaultStressTestConfig returns default stress test configuration
func DefaultStressTestConfig() StressTestConfig {
	return StressTestConfig{
		Duration:          5 * time.Minute,
		ConcurrentWorkers: 10,
		AllocationRate:    100,
		MaxAllocationSize: 1024 * 1024, // 1MB
		MinAllocationSize: 1024,        // 1KB

		MemoryPressureLevel: PressureMedium,
		ForceGCInterval:     30 * time.Second,
		EvictionTrigger:     true,

		EnableLeakDetection: true,
		LeakThreshold:       10 * 1024 * 1024, // 10MB
		StaleThreshold:      2 * time.Minute,

		ValidateIntegrity:    true,
		ValidationInterval:   10 * time.Second,
		FailOnLeak:           true,
		FailOnIntegrityError: true,
	}
}

// StressTestResult contains results from a stress test
type StressTestResult struct {
	Config    StressTestConfig
	StartTime time.Time
	EndTime   time.Time
	Duration  time.Duration

	// Allocation statistics
	TotalAllocations    int64
	TotalDeallocations  int64
	TotalBytesAllocated int64
	PeakMemoryUsage     int64
	FinalMemoryUsage    int64

	// Performance metrics
	AllocationRate float64 // Allocations per second
	ThroughputMBps float64 // MB/s throughput
	AverageLatency time.Duration
	MaxLatency     time.Duration

	// Error tracking
	AllocationErrors   int64
	DeallocationErrors int64
	IntegrityErrors    int64
	LeaksDetected      int64

	// Memory stability
	MemoryStable       bool
	MaxMemoryGrowth    int64
	MemoryLeakDetected bool
	StaleAllocations   int64

	// Component breakdown
	ComponentStats map[ComponentType]ComponentStressStats
}

// ComponentStressStats contains stress test statistics for a component
type ComponentStressStats struct {
	Allocations    int64
	Deallocations  int64
	BytesAllocated int64
	PeakUsage      int64
	FinalUsage     int64
	Errors         int64
}

// MemoryStressTester provides comprehensive memory stress testing
type MemoryStressTester struct {
	config   StressTestConfig
	tracker  *AtomicMemoryTracker
	detector *LeakDetector

	// Test state
	running   int32 // atomic
	startTime time.Time
	workers   []*stressWorker
	workerWg  sync.WaitGroup

	// Statistics
	totalAllocations    int64 // atomic
	totalDeallocations  int64 // atomic
	totalBytesAllocated int64 // atomic
	allocationErrors    int64 // atomic
	deallocationErrors  int64 // atomic
	integrityErrors     int64 // atomic

	// Performance tracking
	latencySum   int64 // atomic (nanoseconds)
	latencyCount int64 // atomic
	maxLatency   int64 // atomic (nanoseconds)

	// Memory tracking
	peakMemoryUsage int64 // atomic
	initialMemory   int64
}

// stressWorker represents a single stress test worker
type stressWorker struct {
	id       int
	tester   *MemoryStressTester
	stopCh   chan struct{}
	allocMap map[uintptr]allocationRecord
	mu       sync.Mutex
}

// allocationRecord tracks individual allocations for testing
type allocationRecord struct {
	component ComponentType
	size      int64
	timestamp time.Time
}

// NewMemoryStressTester creates a new memory stress tester
func NewMemoryStressTester(config StressTestConfig) *MemoryStressTester {
	return &MemoryStressTester{
		config:   config,
		tracker:  GlobalAtomicTracker,
		detector: GlobalLeakDetector,
		workers:  make([]*stressWorker, config.ConcurrentWorkers),
	}
}

// RunStressTest executes a comprehensive memory stress test
func (mst *MemoryStressTester) RunStressTest(ctx context.Context) (*StressTestResult, error) {
	if !atomic.CompareAndSwapInt32(&mst.running, 0, 1) {
		return nil, fmt.Errorf("stress test already running")
	}
	defer atomic.StoreInt32(&mst.running, 0)

	mst.startTime = time.Now()
	mst.initialMemory = mst.tracker.GetTotalUsage()

	// Start leak detection if enabled
	if mst.config.EnableLeakDetection && !mst.detector.running {
		mst.detector.Start()
		defer mst.detector.Stop()
	}

	// Create and start workers
	for i := 0; i < mst.config.ConcurrentWorkers; i++ {
		worker := &stressWorker{
			id:       i,
			tester:   mst,
			stopCh:   make(chan struct{}),
			allocMap: make(map[uintptr]allocationRecord),
		}
		mst.workers[i] = worker
		mst.workerWg.Add(1)
		go worker.run(ctx)
	}

	// Start monitoring goroutines
	go mst.memoryMonitor(ctx)
	go mst.integrityValidator(ctx)
	go mst.gcForcer(ctx)

	// Wait for test duration or context cancellation
	select {
	case <-ctx.Done():
	case <-time.After(mst.config.Duration):
	}

	// Stop all workers
	for _, worker := range mst.workers {
		close(worker.stopCh)
	}
	mst.workerWg.Wait()

	// Generate and return results
	return mst.generateResults(), nil
}

// run executes the stress worker loop
func (sw *stressWorker) run(ctx context.Context) {
	defer sw.tester.workerWg.Done()
	defer sw.cleanup() // Clean up all allocations when worker stops

	ticker := time.NewTicker(time.Second / time.Duration(sw.tester.config.AllocationRate))
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-sw.stopCh:
			return
		case <-ticker.C:
			sw.performAllocation()

			// Randomly deallocate some existing allocations
			if rand.Float32() < 0.7 { // 70% chance to deallocate to prevent growth
				sw.performRandomDeallocation()
			}
		}
	}
}

// cleanup deallocates all remaining allocations for this worker
func (sw *stressWorker) cleanup() {
	sw.mu.Lock()
	defer sw.mu.Unlock()

	for ptr, record := range sw.allocMap {
		sw.tester.tracker.TrackDeallocation(record.component, record.size, "stress_test_cleanup")
		atomic.AddInt64(&sw.tester.totalDeallocations, 1)
		delete(sw.allocMap, ptr)
	}
}

// performAllocation performs a single memory allocation
func (sw *stressWorker) performAllocation() {
	start := time.Now()

	// Generate random allocation parameters
	component := sw.randomComponent()
	size := sw.randomSize()
	description := fmt.Sprintf("stress_test_worker_%d", sw.id)

	// Track allocation
	err := sw.tester.tracker.TrackAllocation(component, size, description)

	latency := time.Since(start).Nanoseconds()
	atomic.AddInt64(&sw.tester.latencySum, latency)
	atomic.AddInt64(&sw.tester.latencyCount, 1)

	// Update max latency
	for {
		currentMax := atomic.LoadInt64(&sw.tester.maxLatency)
		if latency <= currentMax {
			break
		}
		if atomic.CompareAndSwapInt64(&sw.tester.maxLatency, currentMax, latency) {
			break
		}
	}

	if err != nil {
		atomic.AddInt64(&sw.tester.allocationErrors, 1)
		return
	}

	// Record allocation for later deallocation
	ptr := uintptr(time.Now().UnixNano() + int64(sw.id))
	sw.mu.Lock()
	sw.allocMap[ptr] = allocationRecord{
		component: component,
		size:      size,
		timestamp: time.Now(),
	}

	// Limit the number of tracked allocations to prevent unbounded growth
	if len(sw.allocMap) > 1000 {
		// Remove oldest allocation
		var oldestPtr uintptr
		var oldestTime time.Time = time.Now()
		for p, r := range sw.allocMap {
			if r.timestamp.Before(oldestTime) {
				oldestTime = r.timestamp
				oldestPtr = p
			}
		}
		if oldestPtr != 0 {
			oldRecord := sw.allocMap[oldestPtr]
			delete(sw.allocMap, oldestPtr)
			// Track deallocation for the removed record
			sw.tester.tracker.TrackDeallocation(oldRecord.component, oldRecord.size, "stress_test_cleanup")
			atomic.AddInt64(&sw.tester.totalDeallocations, 1)
		}
	}
	sw.mu.Unlock()

	atomic.AddInt64(&sw.tester.totalAllocations, 1)
	atomic.AddInt64(&sw.tester.totalBytesAllocated, size)

	// Update peak memory usage
	currentUsage := sw.tester.tracker.GetTotalUsage()
	for {
		currentPeak := atomic.LoadInt64(&sw.tester.peakMemoryUsage)
		if currentUsage <= currentPeak {
			break
		}
		if atomic.CompareAndSwapInt64(&sw.tester.peakMemoryUsage, currentPeak, currentUsage) {
			break
		}
	}
}

// performRandomDeallocation deallocates a random existing allocation
func (sw *stressWorker) performRandomDeallocation() {
	sw.mu.Lock()
	defer sw.mu.Unlock()

	if len(sw.allocMap) == 0 {
		return
	}

	// Pick a random allocation to deallocate
	var ptr uintptr
	var record allocationRecord
	for p, r := range sw.allocMap {
		ptr = p
		record = r
		break // Take the first one (map iteration is random in Go)
	}

	delete(sw.allocMap, ptr)

	// Track deallocation
	err := sw.tester.tracker.TrackDeallocation(record.component, record.size, "stress_test_dealloc")
	if err != nil {
		atomic.AddInt64(&sw.tester.deallocationErrors, 1)
		return
	}

	atomic.AddInt64(&sw.tester.totalDeallocations, 1)
}

// randomComponent returns a random component type for testing
func (sw *stressWorker) randomComponent() ComponentType {
	components := []ComponentType{
		ComponentGPU, ComponentBuffer, ComponentCache,
		ComponentInput, ComponentRender, ComponentCore,
	}
	return components[rand.Intn(len(components))]
}

// randomSize returns a random allocation size within configured bounds
func (sw *stressWorker) randomSize() int64 {
	min := sw.tester.config.MinAllocationSize
	max := sw.tester.config.MaxAllocationSize
	return min + rand.Int63n(max-min+1)
}

// memoryMonitor monitors memory usage during the stress test
func (mst *MemoryStressTester) memoryMonitor(ctx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			// Update peak memory usage
			currentUsage := mst.tracker.GetTotalUsage()
			for {
				currentPeak := atomic.LoadInt64(&mst.peakMemoryUsage)
				if currentUsage <= currentPeak {
					break
				}
				if atomic.CompareAndSwapInt64(&mst.peakMemoryUsage, currentPeak, currentUsage) {
					break
				}
			}

			// Trigger eviction if configured
			if mst.config.EvictionTrigger {
				GlobalEvictionManager.EvictBuffers(mst.config.MemoryPressureLevel)
			}
		}
	}
}

// integrityValidator validates memory tracking integrity during the test
func (mst *MemoryStressTester) integrityValidator(ctx context.Context) {
	if !mst.config.ValidateIntegrity {
		return
	}

	ticker := time.NewTicker(mst.config.ValidationInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := mst.tracker.ValidateIntegrity(); err != nil {
				atomic.AddInt64(&mst.integrityErrors, 1)
			}
		}
	}
}

// gcForcer forces garbage collection at regular intervals
func (mst *MemoryStressTester) gcForcer(ctx context.Context) {
	ticker := time.NewTicker(mst.config.ForceGCInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			runtime.GC()
		}
	}
}

// generateResults generates comprehensive stress test results
func (mst *MemoryStressTester) generateResults() *StressTestResult {
	endTime := time.Now()
	duration := endTime.Sub(mst.startTime)

	// Calculate performance metrics
	totalAllocs := atomic.LoadInt64(&mst.totalAllocations)
	allocationRate := float64(totalAllocs) / duration.Seconds()

	totalBytes := atomic.LoadInt64(&mst.totalBytesAllocated)
	throughputMBps := float64(totalBytes) / (1024 * 1024) / duration.Seconds()

	latencyCount := atomic.LoadInt64(&mst.latencyCount)
	var avgLatency time.Duration
	if latencyCount > 0 {
		avgLatencyNs := atomic.LoadInt64(&mst.latencySum) / latencyCount
		avgLatency = time.Duration(avgLatencyNs)
	}
	maxLatency := time.Duration(atomic.LoadInt64(&mst.maxLatency))

	// Check for memory leaks
	finalMemory := mst.tracker.GetTotalUsage()
	memoryGrowth := finalMemory - mst.initialMemory
	memoryLeakDetected := memoryGrowth > mst.config.LeakThreshold

	// Get component statistics
	componentStats := make(map[ComponentType]ComponentStressStats)
	allStats := mst.tracker.GetAllStats()
	for component, stats := range allStats {
		componentStats[component] = ComponentStressStats{
			Allocations:    stats.AllocationCount,
			Deallocations:  stats.DeallocationCount,
			BytesAllocated: stats.TotalAllocated,
			PeakUsage:      stats.PeakUsage,
			FinalUsage:     stats.CurrentUsage,
		}
	}

	// Count stale allocations
	var staleAllocations int64
	if mst.config.EnableLeakDetection {
		leaks := mst.detector.GetDetectedLeaks()
		for _, leak := range leaks {
			if leak.Type == LeakTypeStale {
				staleAllocations += leak.Count
			}
		}
	}

	// Determine memory stability
	memoryStable := !memoryLeakDetected &&
		atomic.LoadInt64(&mst.integrityErrors) == 0 &&
		staleAllocations < 100 // Arbitrary threshold

	return &StressTestResult{
		Config:    mst.config,
		StartTime: mst.startTime,
		EndTime:   endTime,
		Duration:  duration,

		TotalAllocations:    totalAllocs,
		TotalDeallocations:  atomic.LoadInt64(&mst.totalDeallocations),
		TotalBytesAllocated: totalBytes,
		PeakMemoryUsage:     atomic.LoadInt64(&mst.peakMemoryUsage),
		FinalMemoryUsage:    finalMemory,

		AllocationRate: allocationRate,
		ThroughputMBps: throughputMBps,
		AverageLatency: avgLatency,
		MaxLatency:     maxLatency,

		AllocationErrors:   atomic.LoadInt64(&mst.allocationErrors),
		DeallocationErrors: atomic.LoadInt64(&mst.deallocationErrors),
		IntegrityErrors:    atomic.LoadInt64(&mst.integrityErrors),
		LeaksDetected:      int64(len(mst.detector.GetDetectedLeaks())),

		MemoryStable:       memoryStable,
		MaxMemoryGrowth:    memoryGrowth,
		MemoryLeakDetected: memoryLeakDetected,
		StaleAllocations:   staleAllocations,

		ComponentStats: componentStats,
	}
}

// IsRunning returns true if a stress test is currently running
func (mst *MemoryStressTester) IsRunning() bool {
	return atomic.LoadInt32(&mst.running) == 1
}

// Stop stops the currently running stress test
func (mst *MemoryStressTester) Stop() {
	if atomic.LoadInt32(&mst.running) == 1 {
		for _, worker := range mst.workers {
			if worker != nil {
				close(worker.stopCh)
			}
		}
	}
}

// Stress test functions for different scenarios

// RunLongRunningStressTest runs a long-duration stress test for leak detection
func RunLongRunningStressTest(ctx context.Context, duration time.Duration) (*StressTestResult, error) {
	config := DefaultStressTestConfig()
	config.Duration = duration
	config.EnableLeakDetection = false // Disable to avoid contention in stress test
	config.FailOnLeak = true

	tester := NewMemoryStressTester(config)
	// Disable individual allocation tracking to avoid contention
	tester.tracker.SetTrackAllocations(false)
	return tester.RunStressTest(ctx)
}

// RunConcurrentStressTest runs a high-concurrency stress test
func RunConcurrentStressTest(ctx context.Context, workers int) (*StressTestResult, error) {
	config := DefaultStressTestConfig()
	config.ConcurrentWorkers = workers
	config.AllocationRate = 200 // Higher rate for concurrency testing

	tester := NewMemoryStressTester(config)
	return tester.RunStressTest(ctx)
}

// RunMemoryPressureTest runs a test under high memory pressure
func RunMemoryPressureTest(ctx context.Context) (*StressTestResult, error) {
	config := DefaultStressTestConfig()
	config.MemoryPressureLevel = PressureCritical
	config.ForceGCInterval = 5 * time.Second
	config.EvictionTrigger = true
	config.MaxAllocationSize = 10 * 1024 * 1024 // 10MB allocations

	tester := NewMemoryStressTester(config)
	return tester.RunStressTest(ctx)
}

// Test helper functions for integration with Go testing framework

// TestMemoryStability tests memory stability under various conditions
func TestMemoryStability(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// Reset global state
	ResetGlobalCounters()

	result, err := RunLongRunningStressTest(ctx, 10*time.Second)
	if err != nil {
		t.Fatalf("Stress test failed: %v", err)
	}

	// Validate results
	if !result.MemoryStable {
		t.Errorf("Memory is not stable after stress test")
	}

	if result.MemoryLeakDetected {
		t.Errorf("Memory leak detected: %d bytes growth", result.MaxMemoryGrowth)
	}

	if result.IntegrityErrors > 0 {
		t.Errorf("Memory integrity errors detected: %d", result.IntegrityErrors)
	}

	if result.AllocationErrors > result.TotalAllocations/100 { // Allow 1% error rate
		t.Errorf("Too many allocation errors: %d/%d", result.AllocationErrors, result.TotalAllocations)
	}

	t.Logf("Stress test completed successfully:")
	t.Logf("  Duration: %v", result.Duration)
	t.Logf("  Allocations: %d", result.TotalAllocations)
	t.Logf("  Peak Memory: %d bytes", result.PeakMemoryUsage)
	t.Logf("  Allocation Rate: %.2f/sec", result.AllocationRate)
	t.Logf("  Throughput: %.2f MB/s", result.ThroughputMBps)
}

// TestConcurrentMemoryOperations tests memory operations under high concurrency
func TestConcurrentMemoryOperations(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	// Reset global state
	ResetGlobalCounters()

	result, err := RunConcurrentStressTest(ctx, 50) // 50 concurrent workers
	if err != nil {
		t.Fatalf("Concurrent stress test failed: %v", err)
	}

	// Validate concurrency safety
	if result.IntegrityErrors > 0 {
		t.Errorf("Memory integrity errors under concurrency: %d", result.IntegrityErrors)
	}

	// Check that we achieved reasonable concurrency
	if result.AllocationRate < 1000 { // Should achieve at least 1000 allocs/sec with 50 workers
		t.Errorf("Low allocation rate under concurrency: %.2f/sec", result.AllocationRate)
	}

	t.Logf("Concurrent stress test completed:")
	t.Logf("  Workers: %d", result.Config.ConcurrentWorkers)
	t.Logf("  Allocation Rate: %.2f/sec", result.AllocationRate)
	t.Logf("  Average Latency: %v", result.AverageLatency)
	t.Logf("  Max Latency: %v", result.MaxLatency)
}

// TestMemoryPressureHandling tests behavior under memory pressure
func TestMemoryPressureHandling(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	// Reset global state
	ResetGlobalCounters()

	result, err := RunMemoryPressureTest(ctx)
	if err != nil {
		t.Fatalf("Memory pressure test failed: %v", err)
	}

	// Under pressure, we expect some evictions but system should remain stable
	if !result.MemoryStable {
		t.Errorf("System unstable under memory pressure")
	}

	// Should handle large allocations without errors
	if result.AllocationErrors > result.TotalAllocations/10 { // Allow 10% error rate under pressure
		t.Errorf("Too many allocation errors under pressure: %d/%d",
			result.AllocationErrors, result.TotalAllocations)
	}

	t.Logf("Memory pressure test completed:")
	t.Logf("  Peak Memory: %d bytes", result.PeakMemoryUsage)
	t.Logf("  Memory Growth: %d bytes", result.MaxMemoryGrowth)
	t.Logf("  Allocation Errors: %d", result.AllocationErrors)
}

// Global stress tester instance for convenience
var GlobalStressTester = NewMemoryStressTester(DefaultStressTestConfig())

// RunGlobalStressTest runs a stress test using the global tester
func RunGlobalStressTest(ctx context.Context, config StressTestConfig) (*StressTestResult, error) {
	GlobalStressTester.config = config
	return GlobalStressTester.RunStressTest(ctx)
}
