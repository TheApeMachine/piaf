// Package core provides performance monitoring dashboard
package core

import (
	"encoding/json"
	"fmt"
	"os"
	"runtime"
	"sort"
	"time"

	"piaf/internal/memory"
)

// PerformanceDashboard provides real-time performance monitoring and reporting
type PerformanceDashboard struct {
	engine     *CoreEngine
	startTime  time.Time
	metrics    *DashboardMetrics
	thresholds *PerformanceThresholds
	alerts     []PerformanceAlert
	enabled    bool
	updateRate time.Duration
}

// DashboardMetrics contains comprehensive performance metrics
type DashboardMetrics struct {
	// Core Performance
	StartupTime      time.Duration `json:"startup_time"`
	InputLatency     time.Duration `json:"input_latency"`
	RenderLatency    time.Duration `json:"render_latency"`
	ModeTransitions  int64         `json:"mode_transitions"`
	BufferOperations int64         `json:"buffer_operations"`

	// Memory Metrics
	HeapAlloc   uint64 `json:"heap_alloc"`
	HeapSys     uint64 `json:"heap_sys"`
	HeapObjects uint64 `json:"heap_objects"`
	GCCycles    uint32 `json:"gc_cycles"`
	GCPauseAvg  uint64 `json:"gc_pause_avg"`
	GCPauseMax  uint64 `json:"gc_pause_max"`

	// System Metrics
	Goroutines    int     `json:"goroutines"`
	CPUUsage      float64 `json:"cpu_usage"`
	MemoryUsage   uint64  `json:"memory_usage"`
	UptimeSeconds float64 `json:"uptime_seconds"`

	// Performance Scores
	OverallScore float64 `json:"overall_score"`
	SpeedScore   float64 `json:"speed_score"`
	MemoryScore  float64 `json:"memory_score"`

	// Pool Statistics
	PoolStats map[string]interface{} `json:"pool_stats"`

	// File Operation Metrics
	FileLoadTimes []time.Duration `json:"file_load_times"`
	FileSaveTimes []time.Duration `json:"file_save_times"`

	// Regression Detection
	Regressions []RegressionAlert `json:"regressions"`

	// Timestamp
	LastUpdated time.Time `json:"last_updated"`
}

// PerformanceThresholds defines performance targets and warning levels
type PerformanceThresholds struct {
	// Core Performance Targets (from requirements)
	StartupTimeTarget    time.Duration `json:"startup_time_target"`
	FileLoadTimeTarget   time.Duration `json:"file_load_time_target"`
	InputResponseTarget  time.Duration `json:"input_response_target"`
	ModeTransitionTarget time.Duration `json:"mode_transition_target"`
	KeyLookupTarget      time.Duration `json:"key_lookup_target"`

	// Memory Thresholds
	MaxHeapSize   uint64 `json:"max_heap_size"`
	MaxGCPause    uint64 `json:"max_gc_pause"`
	MaxGoroutines int    `json:"max_goroutines"`

	// Warning Levels (percentage over target)
	WarningLevel  float64 `json:"warning_level"`
	CriticalLevel float64 `json:"critical_level"`
}

// PerformanceAlert represents a performance issue
type PerformanceAlert struct {
	Timestamp  time.Time `json:"timestamp"`
	Level      string    `json:"level"` // "info", "warning", "critical"
	Category   string    `json:"category"`
	Message    string    `json:"message"`
	Value      float64   `json:"value"`
	Threshold  float64   `json:"threshold"`
	Suggestion string    `json:"suggestion"`
}

// RegressionAlert represents a performance regression
type RegressionAlert struct {
	Metric        string        `json:"metric"`
	CurrentValue  time.Duration `json:"current_value"`
	BaselineValue time.Duration `json:"baseline_value"`
	RegressionPct float64       `json:"regression_pct"`
	Severity      string        `json:"severity"`
}

// NewPerformanceDashboard creates a new performance dashboard
func NewPerformanceDashboard(engine *CoreEngine) *PerformanceDashboard {
	return &PerformanceDashboard{
		engine:     engine,
		startTime:  time.Now(),
		metrics:    &DashboardMetrics{},
		thresholds: getDefaultThresholds(),
		alerts:     make([]PerformanceAlert, 0),
		enabled:    true,
		updateRate: 100 * time.Millisecond,
	}
}

// getDefaultThresholds returns default performance thresholds based on requirements
func getDefaultThresholds() *PerformanceThresholds {
	return &PerformanceThresholds{
		StartupTimeTarget:    10 * time.Millisecond,  // Requirement 1.1
		FileLoadTimeTarget:   5 * time.Millisecond,   // Requirement 1.2
		InputResponseTarget:  1 * time.Millisecond,   // Requirement 1.3
		ModeTransitionTarget: 100 * time.Microsecond, // Requirement 2.2, 2.3
		KeyLookupTarget:      100 * time.Microsecond, // Requirement 3.1
		MaxHeapSize:          512 * 1024 * 1024,      // 512MB
		MaxGCPause:           10 * 1000 * 1000,       // 10ms in nanoseconds
		MaxGoroutines:        100,
		WarningLevel:         25.0, // 25% over target
		CriticalLevel:        50.0, // 50% over target
	}
}

// Start begins performance monitoring
func (pd *PerformanceDashboard) Start() {
	if !pd.enabled {
		return
	}

	go pd.monitoringLoop()
}

// Stop stops performance monitoring
func (pd *PerformanceDashboard) Stop() {
	pd.enabled = false
}

// monitoringLoop runs the continuous monitoring process
func (pd *PerformanceDashboard) monitoringLoop() {
	ticker := time.NewTicker(pd.updateRate)
	defer ticker.Stop()

	for pd.enabled {
		<-ticker.C
		pd.updateMetrics()
		pd.checkThresholds()
	}
}

// updateMetrics updates all performance metrics
func (pd *PerformanceDashboard) updateMetrics() {
	// Get engine metrics
	engineMetrics := pd.engine.GetPerformanceMetrics()

	// Get runtime statistics
	var memStats runtime.MemStats
	runtime.ReadMemStats(&memStats)

	// Update core metrics
	pd.metrics.StartupTime = engineMetrics.StartupTime
	pd.metrics.InputLatency = engineMetrics.InputLatency
	pd.metrics.RenderLatency = engineMetrics.RenderLatency
	pd.metrics.ModeTransitions = engineMetrics.ModeTransitions
	pd.metrics.BufferOperations = engineMetrics.BufferOperations

	// Update memory metrics
	pd.metrics.HeapAlloc = memStats.HeapAlloc
	pd.metrics.HeapSys = memStats.HeapSys
	pd.metrics.HeapObjects = memStats.HeapObjects
	pd.metrics.GCCycles = memStats.NumGC

	// Calculate GC pause statistics
	if len(memStats.PauseNs) > 0 {
		var totalPause, maxPause uint64
		count := 0
		for i := 0; i < len(memStats.PauseNs) && i < 256; i++ {
			if memStats.PauseNs[i] > 0 {
				totalPause += memStats.PauseNs[i]
				if memStats.PauseNs[i] > maxPause {
					maxPause = memStats.PauseNs[i]
				}
				count++
			}
		}
		if count > 0 {
			pd.metrics.GCPauseAvg = totalPause / uint64(count)
			pd.metrics.GCPauseMax = maxPause
		}
	}

	// Update system metrics
	pd.metrics.Goroutines = runtime.NumGoroutine()
	pd.metrics.MemoryUsage = memStats.Alloc
	pd.metrics.UptimeSeconds = time.Since(pd.startTime).Seconds()

	// Update pool statistics
	pd.metrics.PoolStats = memory.GetGlobalStats()

	// Calculate performance scores
	pd.calculatePerformanceScores()

	// Update timestamp
	pd.metrics.LastUpdated = time.Now()
}

// calculatePerformanceScores calculates overall performance scores
func (pd *PerformanceDashboard) calculatePerformanceScores() {
	// Speed score based on latency metrics
	speedScore := 100.0

	if pd.metrics.InputLatency > pd.thresholds.InputResponseTarget {
		penalty := float64(pd.metrics.InputLatency-pd.thresholds.InputResponseTarget) / float64(pd.thresholds.InputResponseTarget) * 100
		speedScore -= penalty
	}

	if pd.metrics.RenderLatency > pd.thresholds.InputResponseTarget {
		penalty := float64(pd.metrics.RenderLatency-pd.thresholds.InputResponseTarget) / float64(pd.thresholds.InputResponseTarget) * 100
		speedScore -= penalty
	}

	if speedScore < 0 {
		speedScore = 0
	}
	pd.metrics.SpeedScore = speedScore

	// Memory score based on heap usage and GC performance
	memoryScore := 100.0

	if pd.metrics.HeapAlloc > pd.thresholds.MaxHeapSize {
		penalty := float64(pd.metrics.HeapAlloc-pd.thresholds.MaxHeapSize) / float64(pd.thresholds.MaxHeapSize) * 100
		memoryScore -= penalty
	}

	if pd.metrics.GCPauseMax > pd.thresholds.MaxGCPause {
		penalty := float64(pd.metrics.GCPauseMax-pd.thresholds.MaxGCPause) / float64(pd.thresholds.MaxGCPause) * 100
		memoryScore -= penalty
	}

	if memoryScore < 0 {
		memoryScore = 0
	}
	pd.metrics.MemoryScore = memoryScore

	// Overall score is weighted average
	pd.metrics.OverallScore = (speedScore*0.6 + memoryScore*0.4)
}

// checkThresholds checks all metrics against thresholds and generates alerts
func (pd *PerformanceDashboard) checkThresholds() {
	now := time.Now()

	// Check startup time
	if pd.metrics.StartupTime > pd.thresholds.StartupTimeTarget {
		pd.addAlert(PerformanceAlert{
			Timestamp:  now,
			Level:      pd.getAlertLevel(pd.metrics.StartupTime, pd.thresholds.StartupTimeTarget),
			Category:   "startup",
			Message:    fmt.Sprintf("Startup time %v exceeds target %v", pd.metrics.StartupTime, pd.thresholds.StartupTimeTarget),
			Value:      float64(pd.metrics.StartupTime.Nanoseconds()),
			Threshold:  float64(pd.thresholds.StartupTimeTarget.Nanoseconds()),
			Suggestion: "Consider optimizing initialization sequence or enabling lazy loading",
		})
	}

	// Check input latency
	if pd.metrics.InputLatency > pd.thresholds.InputResponseTarget {
		pd.addAlert(PerformanceAlert{
			Timestamp:  now,
			Level:      pd.getAlertLevel(pd.metrics.InputLatency, pd.thresholds.InputResponseTarget),
			Category:   "input",
			Message:    fmt.Sprintf("Input latency %v exceeds target %v", pd.metrics.InputLatency, pd.thresholds.InputResponseTarget),
			Value:      float64(pd.metrics.InputLatency.Nanoseconds()),
			Threshold:  float64(pd.thresholds.InputResponseTarget.Nanoseconds()),
			Suggestion: "Check for blocking operations in input processing pipeline",
		})
	}

	// Check memory usage
	if pd.metrics.HeapAlloc > pd.thresholds.MaxHeapSize {
		pd.addAlert(PerformanceAlert{
			Timestamp:  now,
			Level:      "warning",
			Category:   "memory",
			Message:    fmt.Sprintf("Heap usage %d MB exceeds threshold %d MB", pd.metrics.HeapAlloc/(1024*1024), pd.thresholds.MaxHeapSize/(1024*1024)),
			Value:      float64(pd.metrics.HeapAlloc),
			Threshold:  float64(pd.thresholds.MaxHeapSize),
			Suggestion: "Consider enabling buffer eviction or reducing memory pool sizes",
		})
	}

	// Check GC pause times
	if pd.metrics.GCPauseMax > pd.thresholds.MaxGCPause {
		pd.addAlert(PerformanceAlert{
			Timestamp:  now,
			Level:      "warning",
			Category:   "gc",
			Message:    fmt.Sprintf("Max GC pause %d ms exceeds threshold %d ms", pd.metrics.GCPauseMax/(1000*1000), pd.thresholds.MaxGCPause/(1000*1000)),
			Value:      float64(pd.metrics.GCPauseMax),
			Threshold:  float64(pd.thresholds.MaxGCPause),
			Suggestion: "Consider adjusting GC target percentage or reducing allocation rate",
		})
	}

	// Check goroutine count
	if pd.metrics.Goroutines > pd.thresholds.MaxGoroutines {
		pd.addAlert(PerformanceAlert{
			Timestamp:  now,
			Level:      "warning",
			Category:   "goroutines",
			Message:    fmt.Sprintf("Goroutine count %d exceeds threshold %d", pd.metrics.Goroutines, pd.thresholds.MaxGoroutines),
			Value:      float64(pd.metrics.Goroutines),
			Threshold:  float64(pd.thresholds.MaxGoroutines),
			Suggestion: "Check for goroutine leaks or excessive concurrent operations",
		})
	}
}

// getAlertLevel determines alert level based on how much a value exceeds threshold
func (pd *PerformanceDashboard) getAlertLevel(actual, target time.Duration) string {
	ratio := float64(actual) / float64(target)
	excess := (ratio - 1.0) * 100

	if excess > pd.thresholds.CriticalLevel {
		return "critical"
	} else if excess > pd.thresholds.WarningLevel {
		return "warning"
	}
	return "info"
}

// addAlert adds a new alert, maintaining a maximum number of recent alerts
func (pd *PerformanceDashboard) addAlert(alert PerformanceAlert) {
	pd.alerts = append(pd.alerts, alert)

	// Keep only the last 100 alerts
	if len(pd.alerts) > 100 {
		pd.alerts = pd.alerts[len(pd.alerts)-100:]
	}
}

// GetMetrics returns current performance metrics
func (pd *PerformanceDashboard) GetMetrics() *DashboardMetrics {
	return pd.metrics
}

// GetAlerts returns current performance alerts
func (pd *PerformanceDashboard) GetAlerts() []PerformanceAlert {
	return pd.alerts
}

// GetRecentAlerts returns alerts from the last specified duration
func (pd *PerformanceDashboard) GetRecentAlerts(duration time.Duration) []PerformanceAlert {
	cutoff := time.Now().Add(-duration)
	var recent []PerformanceAlert

	for _, alert := range pd.alerts {
		if alert.Timestamp.After(cutoff) {
			recent = append(recent, alert)
		}
	}

	return recent
}

// PrintDashboard prints a human-readable performance dashboard
func (pd *PerformanceDashboard) PrintDashboard() {
	fmt.Println("=== piaf PERFORMANCE DASHBOARD ===")
	fmt.Printf("Uptime: %.1f seconds\n", pd.metrics.UptimeSeconds)
	fmt.Printf("Last Updated: %s\n", pd.metrics.LastUpdated.Format("15:04:05"))
	fmt.Println()

	// Performance Scores
	fmt.Printf("Performance Scores:\n")
	fmt.Printf("  Overall: %.1f/100 %s\n", pd.metrics.OverallScore, pd.getScoreIndicator(pd.metrics.OverallScore))
	fmt.Printf("  Speed:   %.1f/100 %s\n", pd.metrics.SpeedScore, pd.getScoreIndicator(pd.metrics.SpeedScore))
	fmt.Printf("  Memory:  %.1f/100 %s\n", pd.metrics.MemoryScore, pd.getScoreIndicator(pd.metrics.MemoryScore))
	fmt.Println()

	// Core Performance Metrics
	fmt.Printf("Core Performance:\n")
	fmt.Printf("  Startup Time:     %v %s\n", pd.metrics.StartupTime, pd.getTargetIndicator(pd.metrics.StartupTime, pd.thresholds.StartupTimeTarget))
	fmt.Printf("  Input Latency:    %v %s\n", pd.metrics.InputLatency, pd.getTargetIndicator(pd.metrics.InputLatency, pd.thresholds.InputResponseTarget))
	fmt.Printf("  Render Latency:   %v %s\n", pd.metrics.RenderLatency, pd.getTargetIndicator(pd.metrics.RenderLatency, pd.thresholds.InputResponseTarget))
	fmt.Printf("  Mode Transitions: %d\n", pd.metrics.ModeTransitions)
	fmt.Printf("  Buffer Ops:       %d\n", pd.metrics.BufferOperations)
	fmt.Println()

	// Memory Metrics
	fmt.Printf("Memory Usage:\n")
	fmt.Printf("  Heap Allocated:   %d KB\n", pd.metrics.HeapAlloc/1024)
	fmt.Printf("  Heap System:      %d KB\n", pd.metrics.HeapSys/1024)
	fmt.Printf("  Heap Objects:     %d\n", pd.metrics.HeapObjects)
	fmt.Printf("  GC Cycles:        %d\n", pd.metrics.GCCycles)
	fmt.Printf("  GC Pause Avg:     %d μs\n", pd.metrics.GCPauseAvg/1000)
	fmt.Printf("  GC Pause Max:     %d μs\n", pd.metrics.GCPauseMax/1000)
	fmt.Println()

	// System Metrics
	fmt.Printf("System Resources:\n")
	fmt.Printf("  Goroutines:       %d %s\n", pd.metrics.Goroutines, pd.getGoroutineIndicator())
	fmt.Printf("  CPU Cores:        %d\n", runtime.NumCPU())
	fmt.Printf("  GOMAXPROCS:       %d\n", runtime.GOMAXPROCS(0))
	fmt.Println()

	// Recent Alerts
	recentAlerts := pd.GetRecentAlerts(5 * time.Minute)
	if len(recentAlerts) > 0 {
		fmt.Printf("Recent Alerts (last 5 minutes):\n")

		// Sort by timestamp, most recent first
		sort.Slice(recentAlerts, func(i, j int) bool {
			return recentAlerts[i].Timestamp.After(recentAlerts[j].Timestamp)
		})

		for i, alert := range recentAlerts {
			if i >= 5 { // Show only last 5 alerts
				break
			}
			fmt.Printf("  [%s] %s: %s\n",
				alert.Level,
				alert.Timestamp.Format("15:04:05"),
				alert.Message)
		}
		fmt.Println()
	}

	// Pool Statistics
	if len(pd.metrics.PoolStats) > 0 {
		fmt.Printf("Memory Pool Efficiency:\n")
		pd.printPoolStats()
		fmt.Println()
	}

	fmt.Println("========================================")
}

// getScoreIndicator returns a visual indicator for performance scores
func (pd *PerformanceDashboard) getScoreIndicator(score float64) string {
	if score >= 90 {
		return "🟢"
	} else if score >= 70 {
		return "🟡"
	} else {
		return "🔴"
	}
}

// getTargetIndicator returns a visual indicator for target comparison
func (pd *PerformanceDashboard) getTargetIndicator(actual, target time.Duration) string {
	if actual <= target {
		return "✅"
	} else if actual <= target*2 {
		return "⚠️"
	} else {
		return "❌"
	}
}

// getGoroutineIndicator returns a visual indicator for goroutine count
func (pd *PerformanceDashboard) getGoroutineIndicator() string {
	if pd.metrics.Goroutines <= pd.thresholds.MaxGoroutines {
		return "✅"
	} else if pd.metrics.Goroutines <= pd.thresholds.MaxGoroutines*2 {
		return "⚠️"
	} else {
		return "❌"
	}
}

// printPoolStats prints memory pool statistics
func (pd *PerformanceDashboard) printPoolStats() {
	for poolName, stats := range pd.metrics.PoolStats {
		switch s := stats.(type) {
		case memory.PoolStats:
			if s.PoolHits+s.PoolMisses > 0 {
				hitRate := float64(s.PoolHits) / float64(s.PoolHits+s.PoolMisses) * 100
				fmt.Printf("  %s: %.1f%% hit rate (%d hits, %d misses)\n",
					poolName, hitRate, s.PoolHits, s.PoolMisses)
			}
		case []memory.PoolStats:
			if len(s) > 0 {
				totalHits := int64(0)
				totalMisses := int64(0)
				for _, poolStat := range s {
					totalHits += poolStat.PoolHits
					totalMisses += poolStat.PoolMisses
				}
				if totalHits+totalMisses > 0 {
					hitRate := float64(totalHits) / float64(totalHits+totalMisses) * 100
					fmt.Printf("  %s: %.1f%% hit rate (%d hits, %d misses)\n",
						poolName, hitRate, totalHits, totalMisses)
				}
			}
		}
	}
}

// SaveReport saves the current dashboard metrics to a JSON file
func (pd *PerformanceDashboard) SaveReport(filename string) error {
	data, err := json.MarshalIndent(pd.metrics, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal metrics: %w", err)
	}

	err = os.WriteFile(filename, data, 0644)
	if err != nil {
		return fmt.Errorf("failed to write report file: %w", err)
	}

	return nil
}

// SaveAlertsReport saves current alerts to a JSON file
func (pd *PerformanceDashboard) SaveAlertsReport(filename string) error {
	data, err := json.MarshalIndent(pd.alerts, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal alerts: %w", err)
	}

	err = os.WriteFile(filename, data, 0644)
	if err != nil {
		return fmt.Errorf("failed to write alerts file: %w", err)
	}

	return nil
}

// GetHealthStatus returns overall system health status
func (pd *PerformanceDashboard) GetHealthStatus() string {
	criticalAlerts := 0
	warningAlerts := 0

	recentAlerts := pd.GetRecentAlerts(5 * time.Minute)
	for _, alert := range recentAlerts {
		switch alert.Level {
		case "critical":
			criticalAlerts++
		case "warning":
			warningAlerts++
		}
	}

	if criticalAlerts > 0 {
		return "CRITICAL"
	} else if warningAlerts > 3 {
		return "WARNING"
	} else if pd.metrics.OverallScore < 70 {
		return "DEGRADED"
	} else {
		return "HEALTHY"
	}
}
