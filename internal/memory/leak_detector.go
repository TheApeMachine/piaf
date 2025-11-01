// Package memory provides memory leak detection and reporting capabilities
package memory

import (
	"fmt"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

// LeakType represents different types of memory leaks
type LeakType int

const (
	LeakTypeGrowing  LeakType = iota // Memory usage continuously growing
	LeakTypeStale                    // Allocations not freed for long time
	LeakTypePattern                  // Repeated allocation patterns
	LeakTypeFragment                 // Memory fragmentation
)

// String returns string representation of leak type
func (lt LeakType) String() string {
	switch lt {
	case LeakTypeGrowing:
		return "Growing"
	case LeakTypeStale:
		return "Stale"
	case LeakTypePattern:
		return "Pattern"
	case LeakTypeFragment:
		return "Fragment"
	default:
		return "Unknown"
	}
}

// MemoryLeak represents a detected memory leak
type MemoryLeak struct {
	ID          string
	Type        LeakType
	Component   ComponentType
	Size        int64
	Count       int64
	FirstSeen   time.Time
	LastSeen    time.Time
	StackTrace  string
	Description string
	Severity    LeakSeverity
	Pattern     string
}

// LeakSeverity represents the severity of a memory leak
type LeakSeverity int

const (
	SeverityLow LeakSeverity = iota
	SeverityMedium
	SeverityHigh
	SeverityCritical
)

// String returns string representation of leak severity
func (ls LeakSeverity) String() string {
	switch ls {
	case SeverityLow:
		return "Low"
	case SeverityMedium:
		return "Medium"
	case SeverityHigh:
		return "High"
	case SeverityCritical:
		return "Critical"
	default:
		return "Unknown"
	}
}

// LeakDetectionConfig contains configuration for leak detection
type LeakDetectionConfig struct {
	// Detection thresholds
	GrowthThreshold   float64       // Memory growth rate threshold (bytes/second)
	StaleThreshold    time.Duration // Time threshold for stale allocations
	PatternThreshold  int           // Number of similar allocations to consider a pattern
	FragmentThreshold float64       // Fragmentation percentage threshold

	// Detection intervals
	ScanInterval    time.Duration // How often to scan for leaks
	ReportInterval  time.Duration // How often to generate reports
	CleanupInterval time.Duration // How often to cleanup old data

	// Data retention
	MaxLeakHistory      int           // Maximum number of leaks to keep in history
	MaxAllocationAge    time.Duration // Maximum age of allocations to track
	MaxStackTraceLength int           // Maximum length of stack traces

	// Severity thresholds
	LowSeveritySize    int64 // Size threshold for low severity
	MediumSeveritySize int64 // Size threshold for medium severity
	HighSeveritySize   int64 // Size threshold for high severity
}

// DefaultLeakDetectionConfig returns default leak detection configuration
func DefaultLeakDetectionConfig() LeakDetectionConfig {
	return LeakDetectionConfig{
		GrowthThreshold:   1024 * 1024, // 1MB/second growth
		StaleThreshold:    5 * time.Minute,
		PatternThreshold:  10,
		FragmentThreshold: 0.3, // 30% fragmentation

		ScanInterval:    30 * time.Second,
		ReportInterval:  5 * time.Minute,
		CleanupInterval: 10 * time.Minute,

		MaxLeakHistory:      1000,
		MaxAllocationAge:    30 * time.Minute,
		MaxStackTraceLength: 2048,

		LowSeveritySize:    1024,             // 1KB
		MediumSeveritySize: 1024 * 1024,      // 1MB
		HighSeveritySize:   10 * 1024 * 1024, // 10MB
	}
}

// LeakDetector provides comprehensive memory leak detection
type LeakDetector struct {
	config  LeakDetectionConfig
	tracker *AtomicMemoryTracker

	// Leak tracking
	detectedLeaks map[string]*MemoryLeak
	leakHistory   []*MemoryLeak
	leakMutex     sync.RWMutex

	// Historical data for trend analysis
	usageHistory   []UsageSnapshot
	historyMutex   sync.RWMutex
	maxHistorySize int

	// Detection state
	running    bool
	stopCh     chan struct{}
	stateMutex sync.Mutex

	// Statistics
	totalScans     int64
	leaksDetected  int64
	falsePositives int64
	lastScanTime   time.Time
	lastReportTime time.Time
}

// UsageSnapshot represents a point-in-time memory usage snapshot
type UsageSnapshot struct {
	Timestamp       time.Time
	ComponentUsage  map[ComponentType]int64
	TotalUsage      int64
	AllocationCount int64
}

// NewLeakDetector creates a new memory leak detector
func NewLeakDetector(tracker *AtomicMemoryTracker) *LeakDetector {
	return &LeakDetector{
		config:         DefaultLeakDetectionConfig(),
		tracker:        tracker,
		detectedLeaks:  make(map[string]*MemoryLeak),
		leakHistory:    make([]*MemoryLeak, 0),
		usageHistory:   make([]UsageSnapshot, 0),
		maxHistorySize: 1000,
		stopCh:         nil,
	}
}

// Start begins leak detection monitoring
func (ld *LeakDetector) Start() {
	ld.stateMutex.Lock()
	defer ld.stateMutex.Unlock()

	if ld.running {
		return
	}

	// Reinitialize stop channel for a fresh run
	ld.stopCh = make(chan struct{})
	ld.running = true
	go ld.detectionLoop()
}

// Stop stops leak detection monitoring
func (ld *LeakDetector) Stop() {
	ld.stateMutex.Lock()
	defer ld.stateMutex.Unlock()

	if !ld.running {
		return
	}

	ld.running = false
	if ld.stopCh != nil {
		close(ld.stopCh)
		ld.stopCh = nil
	}
}

// detectionLoop runs the main leak detection loop
func (ld *LeakDetector) detectionLoop() {
	scanTicker := time.NewTicker(ld.config.ScanInterval)
	defer scanTicker.Stop()

	reportTicker := time.NewTicker(ld.config.ReportInterval)
	defer reportTicker.Stop()

	cleanupTicker := time.NewTicker(ld.config.CleanupInterval)
	defer cleanupTicker.Stop()

	for {
		select {
		case <-ld.stopCh:
			return
		case <-scanTicker.C:
			ld.performLeakScan()
		case <-reportTicker.C:
			ld.generateLeakReport()
		case <-cleanupTicker.C:
			ld.cleanupOldData()
		}
	}
}

// performLeakScan performs a comprehensive leak detection scan
func (ld *LeakDetector) performLeakScan() {
	ld.totalScans++
	ld.lastScanTime = time.Now()

	// Take usage snapshot
	snapshot := ld.takeUsageSnapshot()
	ld.addUsageSnapshot(snapshot)

	// Detect different types of leaks
	ld.detectGrowingLeaks()
	ld.detectStaleAllocations()
	ld.detectAllocationPatterns()
	ld.detectFragmentation()

	// Update leak statistics
	ld.updateLeakStatistics()
}

// takeUsageSnapshot captures current memory usage
func (ld *LeakDetector) takeUsageSnapshot() UsageSnapshot {
	allStats := ld.tracker.GetAllStats()
	globalStats := ld.tracker.GetGlobalStats()

	componentUsage := make(map[ComponentType]int64)
	for component, stats := range allStats {
		componentUsage[component] = stats.CurrentUsage
	}

	return UsageSnapshot{
		Timestamp:       time.Now(),
		ComponentUsage:  componentUsage,
		TotalUsage:      globalStats.CurrentUsage,
		AllocationCount: globalStats.AllocationCount,
	}
}

// addUsageSnapshot adds a usage snapshot to history
func (ld *LeakDetector) addUsageSnapshot(snapshot UsageSnapshot) {
	ld.historyMutex.Lock()
	defer ld.historyMutex.Unlock()

	ld.usageHistory = append(ld.usageHistory, snapshot)

	// Trim history if it gets too large
	if len(ld.usageHistory) > ld.maxHistorySize {
		ld.usageHistory = ld.usageHistory[1:]
	}
}

// detectGrowingLeaks detects continuously growing memory usage
func (ld *LeakDetector) detectGrowingLeaks() {
	ld.historyMutex.RLock()
	historyLen := len(ld.usageHistory)
	ld.historyMutex.RUnlock()

	if historyLen < 10 {
		return // Need at least 10 data points
	}

	// Analyze growth trends for each component
	allStats := ld.tracker.GetAllStats()
	for component := range allStats {
		if ld.isComponentGrowing(component) {
			ld.reportGrowingLeak(component)
		}
	}
}

// isComponentGrowing checks if a component's memory usage is continuously growing
func (ld *LeakDetector) isComponentGrowing(component ComponentType) bool {
	ld.historyMutex.RLock()
	defer ld.historyMutex.RUnlock()

	if len(ld.usageHistory) < 10 {
		return false
	}

	// Get recent usage data
	recentHistory := ld.usageHistory[len(ld.usageHistory)-10:]

	// Calculate growth rate
	startUsage := recentHistory[0].ComponentUsage[component]
	endUsage := recentHistory[len(recentHistory)-1].ComponentUsage[component]
	timeDiff := recentHistory[len(recentHistory)-1].Timestamp.Sub(recentHistory[0].Timestamp)

	if timeDiff.Seconds() == 0 {
		return false
	}

	growthRate := float64(endUsage-startUsage) / timeDiff.Seconds()

	// Check if growth rate exceeds threshold
	return growthRate > ld.config.GrowthThreshold
}

// reportGrowingLeak reports a growing memory leak
func (ld *LeakDetector) reportGrowingLeak(component ComponentType) {
	leakID := fmt.Sprintf("growing_%s_%d", component, time.Now().Unix())

	stats, _ := ld.tracker.GetComponentStats(component)

	leak := &MemoryLeak{
		ID:          leakID,
		Type:        LeakTypeGrowing,
		Component:   component,
		Size:        stats.CurrentUsage,
		Count:       1,
		FirstSeen:   time.Now(),
		LastSeen:    time.Now(),
		Description: fmt.Sprintf("Continuously growing memory usage in %s component", component),
		Severity:    ld.calculateSeverity(stats.CurrentUsage),
		Pattern:     "continuous_growth",
	}

	ld.addDetectedLeak(leak)
}

// detectStaleAllocations detects allocations that haven't been freed for a long time
func (ld *LeakDetector) detectStaleAllocations() {
	allocations := ld.tracker.GetTrackedAllocations()
	now := time.Now()

	staleAllocations := make(map[ComponentType][]*AllocationInfo)

	for _, allocation := range allocations {
		age := now.Sub(allocation.Timestamp)
		if age > ld.config.StaleThreshold {
			staleAllocations[allocation.Component] = append(
				staleAllocations[allocation.Component], allocation)
		}
	}

	// Report stale allocations by component
	for component, staleAllocs := range staleAllocations {
		if len(staleAllocs) > 0 {
			ld.reportStaleAllocations(component, staleAllocs)
		}
	}
}

// reportStaleAllocations reports stale allocations as potential leaks
func (ld *LeakDetector) reportStaleAllocations(component ComponentType, allocations []*AllocationInfo) {
	totalSize := int64(0)
	oldestTime := time.Now()

	for _, alloc := range allocations {
		totalSize += alloc.Size
		if alloc.Timestamp.Before(oldestTime) {
			oldestTime = alloc.Timestamp
		}
	}

	leakID := fmt.Sprintf("stale_%s_%d", component, time.Now().Unix())

	leak := &MemoryLeak{
		ID:        leakID,
		Type:      LeakTypeStale,
		Component: component,
		Size:      totalSize,
		Count:     int64(len(allocations)),
		FirstSeen: oldestTime,
		LastSeen:  time.Now(),
		Description: fmt.Sprintf("%d stale allocations in %s component (total: %d bytes)",
			len(allocations), component, totalSize),
		Severity: ld.calculateSeverity(totalSize),
		Pattern:  "stale_allocations",
	}

	// Add stack trace from the oldest allocation
	if len(allocations) > 0 {
		leak.StackTrace = allocations[0].StackTrace
	}

	ld.addDetectedLeak(leak)
}

// detectAllocationPatterns detects repeated allocation patterns that might indicate leaks
func (ld *LeakDetector) detectAllocationPatterns() {
	allocations := ld.tracker.GetTrackedAllocations()

	// Group allocations by stack trace pattern
	patterns := make(map[string][]*AllocationInfo)

	for _, allocation := range allocations {
		// Extract key parts of stack trace for pattern matching
		pattern := ld.extractStackPattern(allocation.StackTrace)
		patterns[pattern] = append(patterns[pattern], allocation)
	}

	// Look for patterns with many similar allocations
	for pattern, allocs := range patterns {
		if len(allocs) >= ld.config.PatternThreshold {
			ld.reportAllocationPattern(pattern, allocs)
		}
	}
}

// extractStackPattern extracts a pattern from a stack trace for grouping
func (ld *LeakDetector) extractStackPattern(stackTrace string) string {
	lines := strings.Split(stackTrace, "\n")

	// Take first few meaningful lines (skip runtime internals)
	var patternLines []string
	for _, line := range lines {
		if strings.Contains(line, "piaf/internal") {
			patternLines = append(patternLines, line)
			if len(patternLines) >= 3 {
				break
			}
		}
	}

	return strings.Join(patternLines, "|")
}

// reportAllocationPattern reports a repeated allocation pattern
func (ld *LeakDetector) reportAllocationPattern(pattern string, allocations []*AllocationInfo) {
	if len(allocations) == 0 {
		return
	}

	totalSize := int64(0)
	component := allocations[0].Component
	oldestTime := time.Now()

	for _, alloc := range allocations {
		totalSize += alloc.Size
		if alloc.Timestamp.Before(oldestTime) {
			oldestTime = alloc.Timestamp
		}
	}

	leakID := fmt.Sprintf("pattern_%s_%d", component, time.Now().Unix())

	leak := &MemoryLeak{
		ID:         leakID,
		Type:       LeakTypePattern,
		Component:  component,
		Size:       totalSize,
		Count:      int64(len(allocations)),
		FirstSeen:  oldestTime,
		LastSeen:   time.Now(),
		StackTrace: allocations[0].StackTrace,
		Description: fmt.Sprintf("Repeated allocation pattern: %d similar allocations (total: %d bytes)",
			len(allocations), totalSize),
		Severity: ld.calculateSeverity(totalSize),
		Pattern:  pattern,
	}

	ld.addDetectedLeak(leak)
}

// detectFragmentation detects memory fragmentation issues
func (ld *LeakDetector) detectFragmentation() {
	var memStats runtime.MemStats
	runtime.ReadMemStats(&memStats)

	// Calculate fragmentation ratio
	if memStats.HeapSys == 0 {
		return
	}

	fragmentation := float64(memStats.HeapSys-memStats.HeapInuse) / float64(memStats.HeapSys)

	if fragmentation > ld.config.FragmentThreshold {
		ld.reportFragmentation(fragmentation, &memStats)
	}
}

// reportFragmentation reports memory fragmentation as a potential issue
func (ld *LeakDetector) reportFragmentation(fragmentation float64, memStats *runtime.MemStats) {
	leakID := fmt.Sprintf("fragment_%d", time.Now().Unix())

	leak := &MemoryLeak{
		ID:        leakID,
		Type:      LeakTypeFragment,
		Component: ComponentCore,
		Size:      int64(memStats.HeapSys - memStats.HeapInuse),
		Count:     1,
		FirstSeen: time.Now(),
		LastSeen:  time.Now(),
		Description: fmt.Sprintf("High memory fragmentation: %.1f%% (unused: %d bytes)",
			fragmentation*100, memStats.HeapSys-memStats.HeapInuse),
		Severity: ld.calculateFragmentationSeverity(fragmentation),
		Pattern:  "fragmentation",
	}

	ld.addDetectedLeak(leak)
}

// calculateSeverity calculates leak severity based on size
func (ld *LeakDetector) calculateSeverity(size int64) LeakSeverity {
	switch {
	case size >= ld.config.HighSeveritySize:
		return SeverityCritical
	case size >= ld.config.MediumSeveritySize:
		return SeverityHigh
	case size >= ld.config.LowSeveritySize:
		return SeverityMedium
	default:
		return SeverityLow
	}
}

// calculateFragmentationSeverity calculates severity for fragmentation
func (ld *LeakDetector) calculateFragmentationSeverity(fragmentation float64) LeakSeverity {
	switch {
	case fragmentation >= 0.7:
		return SeverityCritical
	case fragmentation >= 0.5:
		return SeverityHigh
	case fragmentation >= 0.3:
		return SeverityMedium
	default:
		return SeverityLow
	}
}

// addDetectedLeak adds a detected leak to the tracking system
func (ld *LeakDetector) addDetectedLeak(leak *MemoryLeak) {
	ld.leakMutex.Lock()
	defer ld.leakMutex.Unlock()

	// Check if this leak already exists (update existing)
	if existingLeak, exists := ld.detectedLeaks[leak.ID]; exists {
		existingLeak.LastSeen = leak.LastSeen
		existingLeak.Count++
		return
	}

	// Add new leak
	ld.detectedLeaks[leak.ID] = leak
	ld.leakHistory = append(ld.leakHistory, leak)
	ld.leaksDetected++

	// Trim history if needed
	if len(ld.leakHistory) > ld.config.MaxLeakHistory {
		ld.leakHistory = ld.leakHistory[1:]
	}
}

// generateLeakReport generates a comprehensive leak report
func (ld *LeakDetector) generateLeakReport() {
	ld.lastReportTime = time.Now()

	// This would typically write to a log file or send to monitoring system
	// For now, we'll just update internal statistics
	ld.updateLeakStatistics()
}

// updateLeakStatistics updates internal leak detection statistics
func (ld *LeakDetector) updateLeakStatistics() {
	// This method can be extended to update various statistics
	// Currently it's a placeholder for future enhancements
}

// cleanupOldData cleans up old leak detection data
func (ld *LeakDetector) cleanupOldData() {
	now := time.Now()

	ld.leakMutex.Lock()
	// Remove old leaks from active tracking
	for id, leak := range ld.detectedLeaks {
		if now.Sub(leak.LastSeen) > ld.config.MaxAllocationAge {
			delete(ld.detectedLeaks, id)
		}
	}
	ld.leakMutex.Unlock()

	ld.historyMutex.Lock()
	// Trim old usage history
	cutoff := now.Add(-ld.config.MaxAllocationAge)
	newHistory := make([]UsageSnapshot, 0)
	for _, snapshot := range ld.usageHistory {
		if snapshot.Timestamp.After(cutoff) {
			newHistory = append(newHistory, snapshot)
		}
	}
	ld.usageHistory = newHistory
	ld.historyMutex.Unlock()
}

// GetDetectedLeaks returns all currently detected leaks
func (ld *LeakDetector) GetDetectedLeaks() []*MemoryLeak {
	ld.leakMutex.RLock()
	defer ld.leakMutex.RUnlock()

	leaks := make([]*MemoryLeak, 0, len(ld.detectedLeaks))
	for _, leak := range ld.detectedLeaks {
		leaks = append(leaks, leak)
	}

	// Sort by severity and size
	sort.Slice(leaks, func(i, j int) bool {
		if leaks[i].Severity != leaks[j].Severity {
			return leaks[i].Severity > leaks[j].Severity
		}
		return leaks[i].Size > leaks[j].Size
	})

	return leaks
}

// GetLeaksByComponent returns leaks for a specific component
func (ld *LeakDetector) GetLeaksByComponent(component ComponentType) []*MemoryLeak {
	allLeaks := ld.GetDetectedLeaks()
	componentLeaks := make([]*MemoryLeak, 0)

	for _, leak := range allLeaks {
		if leak.Component == component {
			componentLeaks = append(componentLeaks, leak)
		}
	}

	return componentLeaks
}

// GetLeaksBySeverity returns leaks of a specific severity
func (ld *LeakDetector) GetLeaksBySeverity(severity LeakSeverity) []*MemoryLeak {
	allLeaks := ld.GetDetectedLeaks()
	severityLeaks := make([]*MemoryLeak, 0)

	for _, leak := range allLeaks {
		if leak.Severity == severity {
			severityLeaks = append(severityLeaks, leak)
		}
	}

	return severityLeaks
}

// GetDetectionStats returns leak detection statistics
func (ld *LeakDetector) GetDetectionStats() DetectionStats {
	ld.leakMutex.RLock()
	activeLeaks := len(ld.detectedLeaks)
	totalLeaks := len(ld.leakHistory)
	ld.leakMutex.RUnlock()

	return DetectionStats{
		IsRunning:      ld.running,
		TotalScans:     ld.totalScans,
		LeaksDetected:  ld.leaksDetected,
		ActiveLeaks:    int64(activeLeaks),
		TotalLeaks:     int64(totalLeaks),
		FalsePositives: ld.falsePositives,
		LastScanTime:   ld.lastScanTime,
		LastReportTime: ld.lastReportTime,
	}
}

// DetectionStats contains leak detection statistics
type DetectionStats struct {
	IsRunning      bool
	TotalScans     int64
	LeaksDetected  int64
	ActiveLeaks    int64
	TotalLeaks     int64
	FalsePositives int64
	LastScanTime   time.Time
	LastReportTime time.Time
}

// SetConfig updates the leak detection configuration
func (ld *LeakDetector) SetConfig(config LeakDetectionConfig) {
	ld.config = config
}

// GetConfig returns the current leak detection configuration
func (ld *LeakDetector) GetConfig() LeakDetectionConfig {
	return ld.config
}

// ClearDetectedLeaks clears all detected leaks
func (ld *LeakDetector) ClearDetectedLeaks() {
	ld.leakMutex.Lock()
	defer ld.leakMutex.Unlock()

	ld.detectedLeaks = make(map[string]*MemoryLeak)
}

// ClearHistory clears all historical data
func (ld *LeakDetector) ClearHistory() {
	ld.leakMutex.Lock()
	ld.leakHistory = make([]*MemoryLeak, 0)
	ld.leakMutex.Unlock()

	ld.historyMutex.Lock()
	ld.usageHistory = make([]UsageSnapshot, 0)
	ld.historyMutex.Unlock()
}

// Global leak detector instance
var GlobalLeakDetector = NewLeakDetector(GlobalAtomicTracker)

// StartGlobalLeakDetection starts the global leak detector
func StartGlobalLeakDetection() {
	GlobalLeakDetector.Start()
}

// StopGlobalLeakDetection stops the global leak detector
func StopGlobalLeakDetection() {
	GlobalLeakDetector.Stop()
}

// GetGlobalDetectedLeaks returns all globally detected leaks
func GetGlobalDetectedLeaks() []*MemoryLeak {
	return GlobalLeakDetector.GetDetectedLeaks()
}

// GetGlobalLeaksByComponent returns global leaks for a component
func GetGlobalLeaksByComponent(component ComponentType) []*MemoryLeak {
	return GlobalLeakDetector.GetLeaksByComponent(component)
}

// GetGlobalDetectionStats returns global leak detection statistics
func GetGlobalDetectionStats() DetectionStats {
	return GlobalLeakDetector.GetDetectionStats()
}
