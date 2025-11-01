// Package memory provides atomic memory tracking for leak detection and monitoring
package memory

import (
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
)

// ComponentType represents different memory component types
type ComponentType string

const (
	ComponentGPU    ComponentType = "gpu"
	ComponentBuffer ComponentType = "buffer"
	ComponentCache  ComponentType = "cache"
	ComponentInput  ComponentType = "input"
	ComponentRender ComponentType = "render"
	ComponentCore   ComponentType = "core"
)

// AllocationInfo contains detailed information about a memory allocation
type AllocationInfo struct {
	Size        int64
	Timestamp   time.Time
	StackTrace  string
	Component   ComponentType
	Description string
}

// MemoryUsage represents atomic memory usage counters
type MemoryUsage struct {
	allocated    int64 // atomic
	deallocated  int64 // atomic
	peak         int64 // atomic
	allocCount   int64 // atomic
	deallocCount int64 // atomic
}

// GetAllocated returns current allocated memory atomically
func (mu *MemoryUsage) GetAllocated() int64 {
	return atomic.LoadInt64(&mu.allocated)
}

// GetDeallocated returns current deallocated memory atomically
func (mu *MemoryUsage) GetDeallocated() int64 {
	return atomic.LoadInt64(&mu.deallocated)
}

// GetCurrent returns current memory usage (allocated - deallocated)
func (mu *MemoryUsage) GetCurrent() int64 {
	allocated := atomic.LoadInt64(&mu.allocated)
	deallocated := atomic.LoadInt64(&mu.deallocated)
	return allocated - deallocated
}

// GetPeak returns peak memory usage atomically
func (mu *MemoryUsage) GetPeak() int64 {
	return atomic.LoadInt64(&mu.peak)
}

// GetAllocCount returns allocation count atomically
func (mu *MemoryUsage) GetAllocCount() int64 {
	return atomic.LoadInt64(&mu.allocCount)
}

// GetDeallocCount returns deallocation count atomically
func (mu *MemoryUsage) GetDeallocCount() int64 {
	return atomic.LoadInt64(&mu.deallocCount)
}

// AtomicMemoryTracker provides centralized atomic memory tracking
type AtomicMemoryTracker struct {
	// Per-component usage tracking
	componentUsage map[ComponentType]*MemoryUsage
	mu             sync.RWMutex

	// Global usage tracking
	globalUsage MemoryUsage

	// Allocation tracking for leak detection
	allocations map[uintptr]*AllocationInfo
	allocMutex  sync.RWMutex

	// Configuration
	trackAllocations bool
	maxAllocations   int
	stackDepth       int

	// Statistics
	startTime      time.Time
	overflowCount  int64
	underflowCount int64
}

// NewAtomicMemoryTracker creates a new atomic memory tracker
func NewAtomicMemoryTracker() *AtomicMemoryTracker {
	tracker := &AtomicMemoryTracker{
		componentUsage:   make(map[ComponentType]*MemoryUsage),
		allocations:      make(map[uintptr]*AllocationInfo),
		trackAllocations: true,
		maxAllocations:   100000, // Track up to 100k allocations
		stackDepth:       10,     // Capture 10 stack frames
		startTime:        time.Now(),
	}

	// Initialize component usage trackers
	components := []ComponentType{
		ComponentGPU, ComponentBuffer, ComponentCache,
		ComponentInput, ComponentRender, ComponentCore,
	}

	for _, component := range components {
		tracker.componentUsage[component] = &MemoryUsage{}
	}

	return tracker
}

// TrackAllocation tracks a memory allocation atomically
func (amt *AtomicMemoryTracker) TrackAllocation(component ComponentType, size int64, description string) error {
	if size < 0 {
		return fmt.Errorf("invalid allocation size: %d", size)
	}

	// Update component usage atomically
	amt.mu.RLock()
	usage, exists := amt.componentUsage[component]
	amt.mu.RUnlock()

	if !exists {
		return fmt.Errorf("unknown component type: %s", component)
	}

	// Check for potential overflow before allocation
	currentAllocated := atomic.LoadInt64(&usage.allocated)
	if currentAllocated > 0 && size > (1<<63-1)-currentAllocated {
		atomic.AddInt64(&amt.overflowCount, 1)
		return fmt.Errorf("allocation would cause overflow for component %s", component)
	}

	// Perform atomic updates
	newAllocated := atomic.AddInt64(&usage.allocated, size)
	atomic.AddInt64(&usage.allocCount, 1)

	// Update peak usage if necessary
	for {
		currentPeak := atomic.LoadInt64(&usage.peak)
		if newAllocated <= currentPeak {
			break
		}
		if atomic.CompareAndSwapInt64(&usage.peak, currentPeak, newAllocated) {
			break
		}
	}

	// Update global usage
	globalAllocated := atomic.AddInt64(&amt.globalUsage.allocated, size)
	atomic.AddInt64(&amt.globalUsage.allocCount, 1)

	// Update global peak
	for {
		currentGlobalPeak := atomic.LoadInt64(&amt.globalUsage.peak)
		if globalAllocated <= currentGlobalPeak {
			break
		}
		if atomic.CompareAndSwapInt64(&amt.globalUsage.peak, currentGlobalPeak, globalAllocated) {
			break
		}
	}

	// Track individual allocation if enabled
	if amt.trackAllocations {
		amt.trackIndividualAllocation(component, size, description)
	}

	return nil
}

// TrackDeallocation tracks a memory deallocation atomically
func (amt *AtomicMemoryTracker) TrackDeallocation(component ComponentType, size int64, description string) error {
	if size < 0 {
		return fmt.Errorf("invalid deallocation size: %d", size)
	}

	// Update component usage atomically
	amt.mu.RLock()
	usage, exists := amt.componentUsage[component]
	amt.mu.RUnlock()

	if !exists {
		return fmt.Errorf("unknown component type: %s", component)
	}

	// Check for potential underflow before deallocation
	currentDeallocated := atomic.LoadInt64(&usage.deallocated)
	if currentDeallocated > 0 && size > (1<<63-1)-currentDeallocated {
		atomic.AddInt64(&amt.underflowCount, 1)
		return fmt.Errorf("deallocation would cause overflow for component %s", component)
	}

	// Perform atomic updates
	atomic.AddInt64(&usage.deallocated, size)
	atomic.AddInt64(&usage.deallocCount, 1)

	// Update global usage
	atomic.AddInt64(&amt.globalUsage.deallocated, size)
	atomic.AddInt64(&amt.globalUsage.deallocCount, 1)

	return nil
}

// trackIndividualAllocation tracks individual allocations for leak detection
func (amt *AtomicMemoryTracker) trackIndividualAllocation(component ComponentType, size int64, description string) {
	if len(amt.allocations) >= amt.maxAllocations {
		return // Skip tracking if we've hit the limit
	}

	// Get stack trace
	stackTrace := amt.captureStackTrace()

	// Generate a unique pointer for this allocation
	ptr := uintptr(time.Now().UnixNano())

	allocation := &AllocationInfo{
		Size:        size,
		Timestamp:   time.Now(),
		StackTrace:  stackTrace,
		Component:   component,
		Description: description,
	}

	amt.allocMutex.Lock()
	amt.allocations[ptr] = allocation
	amt.allocMutex.Unlock()
}

// captureStackTrace captures the current stack trace
func (amt *AtomicMemoryTracker) captureStackTrace() string {
	buf := make([]byte, 4096)
	n := runtime.Stack(buf, false)
	return string(buf[:n])
}

// GetUsage returns memory usage for a specific component
func (amt *AtomicMemoryTracker) GetUsage(component ComponentType) (int64, error) {
	amt.mu.RLock()
	usage, exists := amt.componentUsage[component]
	amt.mu.RUnlock()

	if !exists {
		return 0, fmt.Errorf("unknown component type: %s", component)
	}

	return usage.GetCurrent(), nil
}

// GetTotalUsage returns total memory usage across all components
func (amt *AtomicMemoryTracker) GetTotalUsage() int64 {
	return amt.globalUsage.GetCurrent()
}

// GetComponentStats returns detailed statistics for a component
func (amt *AtomicMemoryTracker) GetComponentStats(component ComponentType) (ComponentStats, error) {
	amt.mu.RLock()
	usage, exists := amt.componentUsage[component]
	amt.mu.RUnlock()

	if !exists {
		return ComponentStats{}, fmt.Errorf("unknown component type: %s", component)
	}

	return ComponentStats{
		Component:         component,
		CurrentUsage:      usage.GetCurrent(),
		TotalAllocated:    usage.GetAllocated(),
		TotalDeallocated:  usage.GetDeallocated(),
		PeakUsage:         usage.GetPeak(),
		AllocationCount:   usage.GetAllocCount(),
		DeallocationCount: usage.GetDeallocCount(),
	}, nil
}

// GetAllStats returns statistics for all components
func (amt *AtomicMemoryTracker) GetAllStats() map[ComponentType]ComponentStats {
	stats := make(map[ComponentType]ComponentStats)

	amt.mu.RLock()
	for component, usage := range amt.componentUsage {
		stats[component] = ComponentStats{
			Component:         component,
			CurrentUsage:      usage.GetCurrent(),
			TotalAllocated:    usage.GetAllocated(),
			TotalDeallocated:  usage.GetDeallocated(),
			PeakUsage:         usage.GetPeak(),
			AllocationCount:   usage.GetAllocCount(),
			DeallocationCount: usage.GetDeallocCount(),
		}
	}
	amt.mu.RUnlock()

	return stats
}

// GetGlobalStats returns global memory statistics
func (amt *AtomicMemoryTracker) GetGlobalStats() GlobalStats {
	return GlobalStats{
		CurrentUsage:       amt.globalUsage.GetCurrent(),
		TotalAllocated:     amt.globalUsage.GetAllocated(),
		TotalDeallocated:   amt.globalUsage.GetDeallocated(),
		PeakUsage:          amt.globalUsage.GetPeak(),
		AllocationCount:    amt.globalUsage.GetAllocCount(),
		DeallocationCount:  amt.globalUsage.GetDeallocCount(),
		OverflowCount:      atomic.LoadInt64(&amt.overflowCount),
		UnderflowCount:     atomic.LoadInt64(&amt.underflowCount),
		TrackedAllocations: len(amt.allocations),
		UptimeSeconds:      time.Since(amt.startTime).Seconds(),
	}
}

// ResetCounters resets memory counters for a specific component
func (amt *AtomicMemoryTracker) ResetCounters(component ComponentType) error {
	amt.mu.RLock()
	usage, exists := amt.componentUsage[component]
	amt.mu.RUnlock()

	if !exists {
		return fmt.Errorf("unknown component type: %s", component)
	}

	atomic.StoreInt64(&usage.allocated, 0)
	atomic.StoreInt64(&usage.deallocated, 0)
	atomic.StoreInt64(&usage.peak, 0)
	atomic.StoreInt64(&usage.allocCount, 0)
	atomic.StoreInt64(&usage.deallocCount, 0)

	return nil
}

// ResetAllCounters resets all memory counters
func (amt *AtomicMemoryTracker) ResetAllCounters() {
	amt.mu.RLock()
	for _, usage := range amt.componentUsage {
		atomic.StoreInt64(&usage.allocated, 0)
		atomic.StoreInt64(&usage.deallocated, 0)
		atomic.StoreInt64(&usage.peak, 0)
		atomic.StoreInt64(&usage.allocCount, 0)
		atomic.StoreInt64(&usage.deallocCount, 0)
	}
	amt.mu.RUnlock()

	// Reset global counters
	atomic.StoreInt64(&amt.globalUsage.allocated, 0)
	atomic.StoreInt64(&amt.globalUsage.deallocated, 0)
	atomic.StoreInt64(&amt.globalUsage.peak, 0)
	atomic.StoreInt64(&amt.globalUsage.allocCount, 0)
	atomic.StoreInt64(&amt.globalUsage.deallocCount, 0)

	// Reset error counters
	atomic.StoreInt64(&amt.overflowCount, 0)
	atomic.StoreInt64(&amt.underflowCount, 0)

	// Clear allocation tracking
	amt.allocMutex.Lock()
	amt.allocations = make(map[uintptr]*AllocationInfo)
	amt.allocMutex.Unlock()

	amt.startTime = time.Now()
}

// ValidateIntegrity validates memory tracking integrity
func (amt *AtomicMemoryTracker) ValidateIntegrity() error {
	var errors []string

	// Check each component for negative usage
	amt.mu.RLock()
	for component, usage := range amt.componentUsage {
		current := usage.GetCurrent()
		if current < 0 {
			errors = append(errors, fmt.Sprintf("component %s has negative usage: %d", component, current))
		}

		allocated := usage.GetAllocated()
		deallocated := usage.GetDeallocated()
		if allocated < 0 {
			errors = append(errors, fmt.Sprintf("component %s has negative allocated: %d", component, allocated))
		}
		if deallocated < 0 {
			errors = append(errors, fmt.Sprintf("component %s has negative deallocated: %d", component, deallocated))
		}
	}
	amt.mu.RUnlock()

	// Check global usage
	globalCurrent := amt.globalUsage.GetCurrent()
	if globalCurrent < 0 {
		errors = append(errors, fmt.Sprintf("global usage is negative: %d", globalCurrent))
	}

	if len(errors) > 0 {
		return fmt.Errorf("integrity validation failed: %v", errors)
	}

	return nil
}

// ComponentStats contains statistics for a memory component
type ComponentStats struct {
	Component         ComponentType
	CurrentUsage      int64
	TotalAllocated    int64
	TotalDeallocated  int64
	PeakUsage         int64
	AllocationCount   int64
	DeallocationCount int64
}

// GlobalStats contains global memory statistics
type GlobalStats struct {
	CurrentUsage       int64
	TotalAllocated     int64
	TotalDeallocated   int64
	PeakUsage          int64
	AllocationCount    int64
	DeallocationCount  int64
	OverflowCount      int64
	UnderflowCount     int64
	TrackedAllocations int
	UptimeSeconds      float64
}

// SetTrackAllocations enables or disables individual allocation tracking
func (amt *AtomicMemoryTracker) SetTrackAllocations(track bool) {
	amt.trackAllocations = track
}

// SetMaxAllocations sets the maximum number of allocations to track
func (amt *AtomicMemoryTracker) SetMaxAllocations(max int) {
	amt.maxAllocations = max
}

// SetStackDepth sets the stack trace depth for allocation tracking
func (amt *AtomicMemoryTracker) SetStackDepth(depth int) {
	amt.stackDepth = depth
}

// GetTrackedAllocations returns all currently tracked allocations
func (amt *AtomicMemoryTracker) GetTrackedAllocations() map[uintptr]*AllocationInfo {
	amt.allocMutex.RLock()
	defer amt.allocMutex.RUnlock()

	// Return a copy to avoid race conditions
	allocations := make(map[uintptr]*AllocationInfo)
	for ptr, info := range amt.allocations {
		allocations[ptr] = info
	}
	return allocations
}

// Global atomic memory tracker instance
var GlobalAtomicTracker = NewAtomicMemoryTracker()

// TrackGlobalAllocation tracks a global memory allocation
func TrackGlobalAllocation(component ComponentType, size int64, description string) error {
	return GlobalAtomicTracker.TrackAllocation(component, size, description)
}

// TrackGlobalDeallocation tracks a global memory deallocation
func TrackGlobalDeallocation(component ComponentType, size int64, description string) error {
	return GlobalAtomicTracker.TrackDeallocation(component, size, description)
}

// GetGlobalUsage returns global memory usage for a component
func GetGlobalUsage(component ComponentType) (int64, error) {
	return GlobalAtomicTracker.GetUsage(component)
}

// GetGlobalTotalUsage returns total global memory usage
func GetGlobalTotalUsage() int64 {
	return GlobalAtomicTracker.GetTotalUsage()
}

// GetGlobalComponentStats returns global component statistics
func GetGlobalComponentStats(component ComponentType) (ComponentStats, error) {
	return GlobalAtomicTracker.GetComponentStats(component)
}

// GetGlobalAllStats returns all global component statistics
func GetGlobalAllStats() map[ComponentType]ComponentStats {
	return GlobalAtomicTracker.GetAllStats()
}

// GetGlobalAtomicStats returns global atomic memory statistics
func GetGlobalAtomicStats() GlobalStats {
	return GlobalAtomicTracker.GetGlobalStats()
}

// ValidateGlobalIntegrity validates global memory tracking integrity
func ValidateGlobalIntegrity() error {
	return GlobalAtomicTracker.ValidateIntegrity()
}

// ResetGlobalCounters resets all global memory counters
func ResetGlobalCounters() {
	GlobalAtomicTracker.ResetAllCounters()
}
