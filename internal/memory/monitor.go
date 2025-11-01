// Package memory provides memory pressure monitoring and buffer eviction
package memory

import (
	"context"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
)

// MemoryPressureLevel represents the current memory pressure level
type MemoryPressureLevel int

const (
	PressureLow MemoryPressureLevel = iota
	PressureMedium
	PressureHigh
	PressureCritical
)

// String returns the string representation of the pressure level
func (mpl MemoryPressureLevel) String() string {
	switch mpl {
	case PressureLow:
		return "Low"
	case PressureMedium:
		return "Medium"
	case PressureHigh:
		return "High"
	case PressureCritical:
		return "Critical"
	default:
		return "Unknown"
	}
}

// MemoryThresholds defines memory usage thresholds for pressure levels
type MemoryThresholds struct {
	MediumPressurePercent   float64 // Percentage of available memory
	HighPressurePercent     float64
	CriticalPressurePercent float64
	MaxHeapSize             uint64 // Maximum heap size in bytes
}

// DefaultThresholds returns sensible default memory thresholds
func DefaultThresholds() MemoryThresholds {
	return MemoryThresholds{
		MediumPressurePercent:   70.0,
		HighPressurePercent:     85.0,
		CriticalPressurePercent: 95.0,
		MaxHeapSize:             2 * 1024 * 1024 * 1024, // 2GB default max heap
	}
}

// MemoryStats contains detailed memory usage statistics
type MemoryStats struct {
	HeapAlloc     uint64  // Current heap allocation
	HeapSys       uint64  // Heap system memory
	HeapInuse     uint64  // Heap in-use memory
	HeapReleased  uint64  // Heap released to OS
	StackInuse    uint64  // Stack memory in use
	StackSys      uint64  // Stack system memory
	GCCPUFraction float64 // GC CPU usage fraction
	NumGC         uint32  // Number of GC cycles
	PauseTotalNs  uint64  // Total GC pause time
	LastGC        time.Time
	PressureLevel MemoryPressureLevel
	PressureScore float64 // 0.0 to 1.0 pressure score
}

// EvictionCallback is called when memory pressure requires buffer eviction
type EvictionCallback func(pressureLevel MemoryPressureLevel) error

// PressureCallback is called when memory pressure level changes
type PressureCallback func(oldLevel, newLevel MemoryPressureLevel, stats MemoryStats)

// MemoryMonitor monitors memory usage and triggers eviction when needed
type MemoryMonitor struct {
	thresholds        MemoryThresholds
	evictionCallbacks []EvictionCallback
	pressureCallbacks []PressureCallback

	currentLevel int32 // atomic MemoryPressureLevel
	monitoring   int32 // atomic bool
	stopCh       chan struct{}

	// Statistics
	lastStats  MemoryStats
	statsMutex sync.RWMutex

	// Configuration
	monitorInterval   time.Duration
	gcTriggerInterval time.Duration

	// Eviction tracking
	lastEviction  time.Time
	evictionCount int64
	evictionMutex sync.Mutex
}

// NewMemoryMonitor creates a new memory monitor with default settings
func NewMemoryMonitor() *MemoryMonitor {
	return &MemoryMonitor{
		thresholds:        DefaultThresholds(),
		evictionCallbacks: make([]EvictionCallback, 0),
		pressureCallbacks: make([]PressureCallback, 0),
		stopCh:            make(chan struct{}),
		monitorInterval:   100 * time.Millisecond, // Check every 100ms
		gcTriggerInterval: 5 * time.Second,        // Trigger GC every 5s under pressure
	}
}

// Start begins memory monitoring in a background goroutine
func (mm *MemoryMonitor) Start(ctx context.Context) {
	if !atomic.CompareAndSwapInt32(&mm.monitoring, 0, 1) {
		return // Already monitoring
	}

	go mm.monitorLoop(ctx)
}

// Stop stops memory monitoring
func (mm *MemoryMonitor) Stop() {
	if atomic.CompareAndSwapInt32(&mm.monitoring, 1, 0) {
		close(mm.stopCh)
	}
}

// monitorLoop runs the main monitoring loop
func (mm *MemoryMonitor) monitorLoop(ctx context.Context) {
	ticker := time.NewTicker(mm.monitorInterval)
	defer ticker.Stop()

	gcTicker := time.NewTicker(mm.gcTriggerInterval)
	defer gcTicker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-mm.stopCh:
			return
		case <-ticker.C:
			mm.checkMemoryPressure()
		case <-gcTicker.C:
			mm.handleGCTrigger()
		}
	}
}

// checkMemoryPressure checks current memory usage and updates pressure level
func (mm *MemoryMonitor) checkMemoryPressure() {
	var memStats runtime.MemStats
	runtime.ReadMemStats(&memStats)

	// Calculate pressure score based on heap usage
	heapPressure := float64(memStats.HeapInuse) / float64(mm.thresholds.MaxHeapSize)

	// Factor in GC pressure
	gcPressure := memStats.GCCPUFraction

	// Combined pressure score (weighted average)
	pressureScore := (heapPressure * 0.7) + (gcPressure * 0.3)

	// Determine pressure level
	var newLevel MemoryPressureLevel
	switch {
	case pressureScore >= mm.thresholds.CriticalPressurePercent/100.0:
		newLevel = PressureCritical
	case pressureScore >= mm.thresholds.HighPressurePercent/100.0:
		newLevel = PressureHigh
	case pressureScore >= mm.thresholds.MediumPressurePercent/100.0:
		newLevel = PressureMedium
	default:
		newLevel = PressureLow
	}

	// Update statistics
	stats := MemoryStats{
		HeapAlloc:     memStats.HeapAlloc,
		HeapSys:       memStats.HeapSys,
		HeapInuse:     memStats.HeapInuse,
		HeapReleased:  memStats.HeapReleased,
		StackInuse:    memStats.StackInuse,
		StackSys:      memStats.StackSys,
		GCCPUFraction: memStats.GCCPUFraction,
		NumGC:         memStats.NumGC,
		PauseTotalNs:  memStats.PauseTotalNs,
		LastGC:        time.Unix(0, int64(memStats.LastGC)),
		PressureLevel: newLevel,
		PressureScore: pressureScore,
	}

	mm.statsMutex.Lock()
	oldLevel := MemoryPressureLevel(atomic.LoadInt32(&mm.currentLevel))
	mm.lastStats = stats
	mm.statsMutex.Unlock()

	// Update current level atomically
	atomic.StoreInt32(&mm.currentLevel, int32(newLevel))

	// Trigger callbacks if level changed
	if oldLevel != newLevel {
		mm.notifyPressureChange(oldLevel, newLevel, stats)
	}

	// Trigger eviction if pressure is high
	if newLevel >= PressureHigh {
		mm.triggerEviction(newLevel)
	}
}

// handleGCTrigger handles periodic GC triggering under memory pressure
func (mm *MemoryMonitor) handleGCTrigger() {
	currentLevel := MemoryPressureLevel(atomic.LoadInt32(&mm.currentLevel))

	if currentLevel >= PressureMedium {
		// Force GC under memory pressure
		runtime.GC()

		// Also trigger pool cleanup
		mm.cleanupPools()
	}
}

// triggerEviction triggers buffer eviction based on memory pressure
func (mm *MemoryMonitor) triggerEviction(level MemoryPressureLevel) {
	mm.evictionMutex.Lock()
	defer mm.evictionMutex.Unlock()

	// Rate limit evictions to prevent thrashing
	now := time.Now()
	if now.Sub(mm.lastEviction) < time.Second {
		return
	}

	mm.lastEviction = now
	atomic.AddInt64(&mm.evictionCount, 1)

	// Call eviction callbacks
	for _, callback := range mm.evictionCallbacks {
		if err := callback(level); err != nil {
			// Log error but continue with other callbacks
			continue
		}
	}
}

// notifyPressureChange notifies callbacks of pressure level changes
func (mm *MemoryMonitor) notifyPressureChange(oldLevel, newLevel MemoryPressureLevel, stats MemoryStats) {
	for _, callback := range mm.pressureCallbacks {
		callback(oldLevel, newLevel, stats)
	}
}

// cleanupPools triggers cleanup of global memory pools
func (mm *MemoryMonitor) cleanupPools() {
	// Clear global pools to free memory
	Global.BytePool = NewBytePool()
	Global.StringPool.Clear()
	Global.RunePool = NewSlicePool[rune](10000, 100)
	Global.IntPool = NewSlicePool[int](10000, 100)
	Global.Arena.Reset()

	// Reset global allocators
	GlobalStackAllocator.Reset()
	GlobalMultiSizeAllocator.Reset()
	GlobalHotPathAllocator.Reset()
}

// AddEvictionCallback adds a callback for memory eviction events
func (mm *MemoryMonitor) AddEvictionCallback(callback EvictionCallback) {
	mm.evictionCallbacks = append(mm.evictionCallbacks, callback)
}

// AddPressureCallback adds a callback for pressure level changes
func (mm *MemoryMonitor) AddPressureCallback(callback PressureCallback) {
	mm.pressureCallbacks = append(mm.pressureCallbacks, callback)
}

// GetCurrentLevel returns the current memory pressure level
func (mm *MemoryMonitor) GetCurrentLevel() MemoryPressureLevel {
	return MemoryPressureLevel(atomic.LoadInt32(&mm.currentLevel))
}

// GetStats returns the latest memory statistics
func (mm *MemoryMonitor) GetStats() MemoryStats {
	mm.statsMutex.RLock()
	defer mm.statsMutex.RUnlock()
	return mm.lastStats
}

// GetEvictionCount returns the total number of evictions triggered
func (mm *MemoryMonitor) GetEvictionCount() int64 {
	return atomic.LoadInt64(&mm.evictionCount)
}

// SetThresholds updates the memory pressure thresholds
func (mm *MemoryMonitor) SetThresholds(thresholds MemoryThresholds) {
	mm.thresholds = thresholds
}

// GetThresholds returns the current memory pressure thresholds
func (mm *MemoryMonitor) GetThresholds() MemoryThresholds {
	return mm.thresholds
}

// ForceEviction manually triggers eviction at the specified pressure level
func (mm *MemoryMonitor) ForceEviction(level MemoryPressureLevel) {
	mm.triggerEviction(level)
}

// ForceGC manually triggers garbage collection and pool cleanup
func (mm *MemoryMonitor) ForceGC() {
	runtime.GC()
	mm.cleanupPools()
}

// IsMonitoring returns true if the monitor is currently running
func (mm *MemoryMonitor) IsMonitoring() bool {
	return atomic.LoadInt32(&mm.monitoring) == 1
}

// SetMonitorInterval sets the memory monitoring check interval
func (mm *MemoryMonitor) SetMonitorInterval(interval time.Duration) {
	mm.monitorInterval = interval
}

// SetGCTriggerInterval sets the GC trigger interval under pressure
func (mm *MemoryMonitor) SetGCTriggerInterval(interval time.Duration) {
	mm.gcTriggerInterval = interval
}

// Global memory monitor instance
var GlobalMonitor = NewMemoryMonitor()

// StartGlobalMonitoring starts the global memory monitor
func StartGlobalMonitoring(ctx context.Context) {
	GlobalMonitor.Start(ctx)
}

// StopGlobalMonitoring stops the global memory monitor
func StopGlobalMonitoring() {
	GlobalMonitor.Stop()
}

// GetGlobalMemoryStats returns global memory statistics
func GetGlobalMemoryStats() MemoryStats {
	return GlobalMonitor.GetStats()
}

// GetGlobalPressureLevel returns the current global memory pressure level
func GetGlobalPressureLevel() MemoryPressureLevel {
	return GlobalMonitor.GetCurrentLevel()
}
