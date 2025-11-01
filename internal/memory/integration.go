// Package memory provides integration utilities for memory optimization across subsystems
package memory

import (
	"context"
	"runtime"
	"sync"
	"time"
)

// SystemOptimizer coordinates memory optimization across all subsystems
type SystemOptimizer struct {
	monitor         *MemoryMonitor
	evictionManager *BufferEvictionManager

	// Subsystem callbacks
	bufferOptimizer func() error
	inputOptimizer  func() error
	renderOptimizer func() error

	// Configuration
	optimizationInterval time.Duration
	aggressiveThreshold  MemoryPressureLevel

	// State
	running bool
	mu      sync.Mutex
}

// NewSystemOptimizer creates a new system-wide memory optimizer
func NewSystemOptimizer() *SystemOptimizer {
	return &SystemOptimizer{
		monitor:              GlobalMonitor,
		evictionManager:      GlobalEvictionManager,
		optimizationInterval: 30 * time.Second,
		aggressiveThreshold:  PressureHigh,
	}
}

// RegisterBufferOptimizer registers a buffer subsystem optimizer
func (so *SystemOptimizer) RegisterBufferOptimizer(optimizer func() error) {
	so.bufferOptimizer = optimizer
}

// RegisterInputOptimizer registers an input subsystem optimizer
func (so *SystemOptimizer) RegisterInputOptimizer(optimizer func() error) {
	so.inputOptimizer = optimizer
}

// RegisterRenderOptimizer registers a render subsystem optimizer
func (so *SystemOptimizer) RegisterRenderOptimizer(optimizer func() error) {
	so.renderOptimizer = optimizer
}

// Start begins system-wide memory optimization
func (so *SystemOptimizer) Start(ctx context.Context) {
	so.mu.Lock()
	defer so.mu.Unlock()

	if so.running {
		return
	}

	so.running = true

	// Start global memory monitoring
	StartGlobalMonitoring(ctx)

	// Initialize global eviction
	InitializeGlobalEviction()

	// Start optimization loop
	go so.optimizationLoop(ctx)
}

// Stop stops system-wide memory optimization
func (so *SystemOptimizer) Stop() {
	so.mu.Lock()
	defer so.mu.Unlock()

	if !so.running {
		return
	}

	so.running = false
	StopGlobalMonitoring()
}

// optimizationLoop runs periodic memory optimization
func (so *SystemOptimizer) optimizationLoop(ctx context.Context) {
	ticker := time.NewTicker(so.optimizationInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			so.performOptimization()
		}
	}
}

// performOptimization performs comprehensive memory optimization
func (so *SystemOptimizer) performOptimization() {
	pressureLevel := GetGlobalPressureLevel()

	// Always perform basic optimization
	so.basicOptimization()

	// Perform aggressive optimization under pressure
	if pressureLevel >= so.aggressiveThreshold {
		so.aggressiveOptimization()
	}
}

// basicOptimization performs routine memory optimization
func (so *SystemOptimizer) basicOptimization() {
	// Clean up global pools periodically
	if shouldCleanPools() {
		cleanupGlobalPools()
	}

	// Reset allocators if they're getting large
	resetAllocatorsIfNeeded()

	// Trigger minor GC if needed
	if shouldTriggerGC() {
		runtime.GC()
	}
}

// aggressiveOptimization performs intensive memory optimization under pressure
func (so *SystemOptimizer) aggressiveOptimization() {
	// Force eviction of buffers
	GlobalEvictionManager.EvictBuffers(GetGlobalPressureLevel())

	// Optimize all subsystems
	if so.bufferOptimizer != nil {
		so.bufferOptimizer()
	}
	if so.inputOptimizer != nil {
		so.inputOptimizer()
	}
	if so.renderOptimizer != nil {
		so.renderOptimizer()
	}

	// Force comprehensive cleanup
	forceComprehensiveCleanup()
}

// shouldCleanPools determines if pools should be cleaned
func shouldCleanPools() bool {
	stats := GetGlobalStats()

	// Clean pools if they're getting large or memory pressure is medium+
	pressureLevel := GetGlobalPressureLevel()
	return pressureLevel >= PressureMedium || poolsAreLarge(stats)
}

// poolsAreLarge checks if global pools are consuming too much memory
func poolsAreLarge(stats map[string]interface{}) bool {
	// Simple heuristic: if any pool has more than 1000 objects, consider it large
	if bytePoolStats, ok := stats["byte_pool"].([]PoolStats); ok {
		for _, stat := range bytePoolStats {
			if stat.CurrentSize > 1000 {
				return true
			}
		}
	}
	return false
}

// cleanupGlobalPools cleans up global memory pools
func cleanupGlobalPools() {
	// Recreate pools to free accumulated memory
	Global.BytePool = NewBytePool()
	Global.StringPool.Clear()
	Global.RunePool = NewSlicePool[rune](10000, 100)
	Global.IntPool = NewSlicePool[int](10000, 100)
	Global.Arena.Reset()
}

// resetAllocatorsIfNeeded resets allocators if they're consuming too much memory
func resetAllocatorsIfNeeded() {
	// Check allocator usage and reset if needed
	stackStats := GlobalStackAllocator.GetStats()
	if stackStats.CurrentAllocated > 1024*1024 { // 1MB threshold
		GlobalStackAllocator.Reset()
	}

	hotPathStats := GlobalHotPathAllocator.GetStats()
	if hotPathStats.CurrentAllocated > 512*1024 { // 512KB threshold
		GlobalHotPathAllocator.Reset()
	}
}

// shouldTriggerGC determines if GC should be triggered
func shouldTriggerGC() bool {
	var memStats runtime.MemStats
	runtime.ReadMemStats(&memStats)

	// Trigger GC if heap is growing rapidly or under memory pressure
	pressureLevel := GetGlobalPressureLevel()
	return pressureLevel >= PressureMedium || memStats.HeapInuse > memStats.HeapSys/2
}

// forceComprehensiveCleanup performs the most aggressive cleanup possible
func forceComprehensiveCleanup() {
	// Reset all allocators
	GlobalStackAllocator.Reset()
	GlobalMultiSizeAllocator.Reset()
	GlobalHotPathAllocator.Reset()

	// Clean all pools
	cleanupGlobalPools()

	// Force multiple GC cycles
	runtime.GC()
	runtime.GC()

	// Try to return memory to OS
	runtime.GC()
}

// OptimizationStats contains system optimization statistics
type OptimizationStats struct {
	IsRunning         bool
	OptimizationCount int64
	LastOptimization  time.Time
	MemoryPressure    MemoryPressureLevel
	GlobalPoolStats   map[string]interface{}
	AllocatorStats    map[string]AllocatorStats
	RuntimeMemStats   runtime.MemStats
}

// GetOptimizationStats returns current optimization statistics
func (so *SystemOptimizer) GetOptimizationStats() OptimizationStats {
	so.mu.Lock()
	defer so.mu.Unlock()

	var memStats runtime.MemStats
	runtime.ReadMemStats(&memStats)

	return OptimizationStats{
		IsRunning:       so.running,
		MemoryPressure:  GetGlobalPressureLevel(),
		GlobalPoolStats: GetGlobalStats(),
		AllocatorStats:  GetGlobalAllocatorStats(),
		RuntimeMemStats: memStats,
	}
}

// SetOptimizationInterval sets the interval between optimization cycles
func (so *SystemOptimizer) SetOptimizationInterval(interval time.Duration) {
	so.optimizationInterval = interval
}

// SetAggressiveThreshold sets the pressure level at which aggressive optimization begins
func (so *SystemOptimizer) SetAggressiveThreshold(threshold MemoryPressureLevel) {
	so.aggressiveThreshold = threshold
}

// ForceOptimization manually triggers a full optimization cycle
func (so *SystemOptimizer) ForceOptimization() {
	so.performOptimization()
}

// Global system optimizer instance
var GlobalOptimizer = NewSystemOptimizer()

// StartGlobalOptimization starts the global system optimizer
func StartGlobalOptimization(ctx context.Context) {
	GlobalOptimizer.Start(ctx)
}

// StopGlobalOptimization stops the global system optimizer
func StopGlobalOptimization() {
	GlobalOptimizer.Stop()
}

// RegisterGlobalBufferOptimizer registers a global buffer optimizer
func RegisterGlobalBufferOptimizer(optimizer func() error) {
	GlobalOptimizer.RegisterBufferOptimizer(optimizer)
}

// RegisterGlobalInputOptimizer registers a global input optimizer
func RegisterGlobalInputOptimizer(optimizer func() error) {
	GlobalOptimizer.RegisterInputOptimizer(optimizer)
}

// RegisterGlobalRenderOptimizer registers a global render optimizer
func RegisterGlobalRenderOptimizer(optimizer func() error) {
	GlobalOptimizer.RegisterRenderOptimizer(optimizer)
}

// GetGlobalOptimizationStats returns global optimization statistics
func GetGlobalOptimizationStats() OptimizationStats {
	return GlobalOptimizer.GetOptimizationStats()
}
