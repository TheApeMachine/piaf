// Package test provides performance monitoring and reporting utilities
package test

import (
	"encoding/json"
	"fmt"
	"os"
	"runtime"
	"sort"
	"time"
)

// PerformanceReport represents a comprehensive performance test report
type PerformanceReport struct {
	Timestamp   time.Time             `json:"timestamp"`
	GoVersion   string                `json:"go_version"`
	OS          string                `json:"os"`
	Arch        string                `json:"arch"`
	NumCPU      int                   `json:"num_cpu"`
	TestResults []TestResult          `json:"test_results"`
	Benchmarks  []BenchmarkResult     `json:"benchmarks"`
	MemoryStats MemoryAnalysis        `json:"memory_stats"`
	Regressions []RegressionDetection `json:"regressions"`
	Summary     PerformanceSummary    `json:"summary"`
}

// TestResult represents the result of a performance test
type TestResult struct {
	Name        string        `json:"name"`
	Duration    time.Duration `json:"duration"`
	Passed      bool          `json:"passed"`
	Target      time.Duration `json:"target"`
	Margin      float64       `json:"margin"` // Percentage over/under target
	Category    string        `json:"category"`
	Description string        `json:"description"`
}

// BenchmarkResult represents benchmark execution results
type BenchmarkResult struct {
	Name        string        `json:"name"`
	Iterations  int           `json:"iterations"`
	NsPerOp     int64         `json:"ns_per_op"`
	BytesPerOp  int64         `json:"bytes_per_op"`
	AllocsPerOp int64         `json:"allocs_per_op"`
	MBPerSec    float64       `json:"mb_per_sec"`
	Duration    time.Duration `json:"duration"`
	Category    string        `json:"category"`
}

// MemoryAnalysis provides detailed memory usage analysis
type MemoryAnalysis struct {
	InitialHeap    uint64  `json:"initial_heap"`
	FinalHeap      uint64  `json:"final_heap"`
	MaxHeap        uint64  `json:"max_heap"`
	TotalAllocs    uint64  `json:"total_allocs"`
	GCCycles       uint32  `json:"gc_cycles"`
	GCPauseTotal   uint64  `json:"gc_pause_total"`
	GCPauseAvg     uint64  `json:"gc_pause_avg"`
	LeakDetected   bool    `json:"leak_detected"`
	LeakSize       int64   `json:"leak_size"`
	PoolEfficiency float64 `json:"pool_efficiency"`
}

// RegressionDetection tracks performance regressions
type RegressionDetection struct {
	TestName      string        `json:"test_name"`
	CurrentValue  time.Duration `json:"current_value"`
	BaselineValue time.Duration `json:"baseline_value"`
	RegressionPct float64       `json:"regression_pct"`
	IsRegression  bool          `json:"is_regression"`
	Severity      string        `json:"severity"` // "minor", "major", "critical"
}

// PerformanceSummary provides overall performance assessment
type PerformanceSummary struct {
	TotalTests      int     `json:"total_tests"`
	PassedTests     int     `json:"passed_tests"`
	FailedTests     int     `json:"failed_tests"`
	TotalBenchmarks int     `json:"total_benchmarks"`
	OverallScore    float64 `json:"overall_score"` // 0-100 performance score
	MemoryScore     float64 `json:"memory_score"`
	SpeedScore      float64 `json:"speed_score"`
	RegressionCount int     `json:"regression_count"`
	CriticalIssues  int     `json:"critical_issues"`
	Recommendation  string  `json:"recommendation"`
}

// PerformanceMonitor tracks and analyzes performance metrics
type PerformanceMonitor struct {
	startTime   time.Time
	testResults []TestResult
	benchmarks  []BenchmarkResult
	memoryStats MemoryAnalysis
	regressions []RegressionDetection
	baselines   map[string]time.Duration
}

// NewPerformanceMonitor creates a new performance monitor
func NewPerformanceMonitor() *PerformanceMonitor {
	return &PerformanceMonitor{
		startTime:   time.Now(),
		testResults: make([]TestResult, 0),
		benchmarks:  make([]BenchmarkResult, 0),
		regressions: make([]RegressionDetection, 0),
		baselines:   loadBaselines(),
	}
}

// RecordTestResult records a performance test result
func (pm *PerformanceMonitor) RecordTestResult(name string, duration time.Duration, target time.Duration, passed bool, category string) {
	margin := float64(duration-target) / float64(target) * 100

	result := TestResult{
		Name:        name,
		Duration:    duration,
		Passed:      passed,
		Target:      target,
		Margin:      margin,
		Category:    category,
		Description: fmt.Sprintf("Target: %v, Actual: %v", target, duration),
	}

	pm.testResults = append(pm.testResults, result)

	// Check for regression
	if baseline, exists := pm.baselines[name]; exists {
		regressionPct := float64(duration-baseline) / float64(baseline) * 100
		isRegression := regressionPct > 10.0 // 10% threshold

		severity := "minor"
		if regressionPct > 50.0 {
			severity = "critical"
		} else if regressionPct > 25.0 {
			severity = "major"
		}

		regression := RegressionDetection{
			TestName:      name,
			CurrentValue:  duration,
			BaselineValue: baseline,
			RegressionPct: regressionPct,
			IsRegression:  isRegression,
			Severity:      severity,
		}

		pm.regressions = append(pm.regressions, regression)
	}
}

// RecordBenchmarkResult records a benchmark result
func (pm *PerformanceMonitor) RecordBenchmarkResult(name string, iterations int, nsPerOp int64, bytesPerOp int64, allocsPerOp int64, category string) {
	duration := time.Duration(nsPerOp) * time.Nanosecond
	var mbPerSec float64
	if bytesPerOp > 0 && nsPerOp > 0 {
		mbPerSec = float64(bytesPerOp) / float64(nsPerOp) * 1000.0 // MB/s
	}

	result := BenchmarkResult{
		Name:        name,
		Iterations:  iterations,
		NsPerOp:     nsPerOp,
		BytesPerOp:  bytesPerOp,
		AllocsPerOp: allocsPerOp,
		MBPerSec:    mbPerSec,
		Duration:    duration,
		Category:    category,
	}

	pm.benchmarks = append(pm.benchmarks, result)
}

// AnalyzeMemory performs comprehensive memory analysis
func (pm *PerformanceMonitor) AnalyzeMemory(initialStats, finalStats runtime.MemStats) {
	// Calculate GC pause average
	var gcPauseAvg uint64
	if finalStats.NumGC > initialStats.NumGC {
		gcCycles := finalStats.NumGC - initialStats.NumGC
		totalPause := finalStats.PauseTotalNs - initialStats.PauseTotalNs
		gcPauseAvg = totalPause / uint64(gcCycles)
	}

	// Detect memory leaks (simple heuristic)
	heapGrowth := int64(finalStats.HeapAlloc) - int64(initialStats.HeapAlloc)
	leakDetected := heapGrowth > 50*1024*1024 // 50MB threshold

	// Calculate pool efficiency (placeholder - would need actual pool stats)
	poolEfficiency := 0.85 // Default assumption

	pm.memoryStats = MemoryAnalysis{
		InitialHeap:    initialStats.HeapAlloc,
		FinalHeap:      finalStats.HeapAlloc,
		MaxHeap:        finalStats.HeapSys,
		TotalAllocs:    finalStats.TotalAlloc - initialStats.TotalAlloc,
		GCCycles:       finalStats.NumGC - initialStats.NumGC,
		GCPauseTotal:   finalStats.PauseTotalNs - initialStats.PauseTotalNs,
		GCPauseAvg:     gcPauseAvg,
		LeakDetected:   leakDetected,
		LeakSize:       heapGrowth,
		PoolEfficiency: poolEfficiency,
	}
}

// GenerateReport creates a comprehensive performance report
func (pm *PerformanceMonitor) GenerateReport() PerformanceReport {
	summary := pm.calculateSummary()

	return PerformanceReport{
		Timestamp:   time.Now(),
		GoVersion:   runtime.Version(),
		OS:          runtime.GOOS,
		Arch:        runtime.GOARCH,
		NumCPU:      runtime.NumCPU(),
		TestResults: pm.testResults,
		Benchmarks:  pm.benchmarks,
		MemoryStats: pm.memoryStats,
		Regressions: pm.regressions,
		Summary:     summary,
	}
}

// calculateSummary calculates overall performance summary
func (pm *PerformanceMonitor) calculateSummary() PerformanceSummary {
	totalTests := len(pm.testResults)
	passedTests := 0
	for _, result := range pm.testResults {
		if result.Passed {
			passedTests++
		}
	}
	failedTests := totalTests - passedTests

	// Calculate performance scores
	speedScore := pm.calculateSpeedScore()
	memoryScore := pm.calculateMemoryScore()
	overallScore := (speedScore + memoryScore) / 2.0

	// Count regressions by severity
	regressionCount := 0
	criticalIssues := 0
	for _, regression := range pm.regressions {
		if regression.IsRegression {
			regressionCount++
			if regression.Severity == "critical" {
				criticalIssues++
			}
		}
	}

	// Generate recommendation
	recommendation := pm.generateRecommendation(overallScore, criticalIssues, regressionCount)

	return PerformanceSummary{
		TotalTests:      totalTests,
		PassedTests:     passedTests,
		FailedTests:     failedTests,
		TotalBenchmarks: len(pm.benchmarks),
		OverallScore:    overallScore,
		MemoryScore:     memoryScore,
		SpeedScore:      speedScore,
		RegressionCount: regressionCount,
		CriticalIssues:  criticalIssues,
		Recommendation:  recommendation,
	}
}

// calculateSpeedScore calculates speed performance score (0-100)
func (pm *PerformanceMonitor) calculateSpeedScore() float64 {
	if len(pm.testResults) == 0 {
		return 100.0
	}

	totalMargin := 0.0
	for _, result := range pm.testResults {
		if result.Passed {
			// Negative margin is good (under target)
			totalMargin += result.Margin
		} else {
			// Failed tests get penalty
			totalMargin += 100.0
		}
	}

	avgMargin := totalMargin / float64(len(pm.testResults))

	// Convert margin to score (lower margin = higher score)
	score := 100.0 - avgMargin
	if score < 0 {
		score = 0
	}
	if score > 100 {
		score = 100
	}

	return score
}

// calculateMemoryScore calculates memory performance score (0-100)
func (pm *PerformanceMonitor) calculateMemoryScore() float64 {
	score := 100.0

	// Penalize memory leaks
	if pm.memoryStats.LeakDetected {
		leakPenalty := float64(pm.memoryStats.LeakSize) / (1024 * 1024) // MB
		score -= leakPenalty * 2                                        // 2 points per MB leaked
	}

	// Penalize excessive GC
	if pm.memoryStats.GCCycles > 100 {
		gcPenalty := float64(pm.memoryStats.GCCycles-100) * 0.1
		score -= gcPenalty
	}

	// Reward good pool efficiency
	poolBonus := pm.memoryStats.PoolEfficiency * 10
	score += poolBonus - 10 // Normalize so 100% efficiency = 0 bonus

	if score < 0 {
		score = 0
	}
	if score > 100 {
		score = 100
	}

	return score
}

// generateRecommendation generates performance improvement recommendations
func (pm *PerformanceMonitor) generateRecommendation(overallScore float64, criticalIssues int, regressionCount int) string {
	if criticalIssues > 0 {
		return "CRITICAL: Address critical performance regressions immediately"
	}

	if overallScore < 50 {
		return "POOR: Significant performance issues detected. Review algorithms and memory usage"
	}

	if overallScore < 70 {
		return "NEEDS IMPROVEMENT: Several performance issues found. Focus on optimization"
	}

	if regressionCount > 5 {
		return "REGRESSIONS DETECTED: Multiple performance regressions need attention"
	}

	if overallScore < 85 {
		return "GOOD: Minor optimizations could improve performance further"
	}

	return "EXCELLENT: Performance meets all targets with room to spare"
}

// SaveReport saves the performance report to a file
func (pm *PerformanceMonitor) SaveReport(filename string) error {
	report := pm.GenerateReport()

	data, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal report: %w", err)
	}

	err = os.WriteFile(filename, data, 0644)
	if err != nil {
		return fmt.Errorf("failed to write report file: %w", err)
	}

	return nil
}

// PrintSummary prints a human-readable performance summary
func (pm *PerformanceMonitor) PrintSummary() {
	report := pm.GenerateReport()

	fmt.Println("=== PERFORMANCE TEST SUMMARY ===")
	fmt.Printf("Timestamp: %s\n", report.Timestamp.Format(time.RFC3339))
	fmt.Printf("Go Version: %s\n", report.GoVersion)
	fmt.Printf("Platform: %s/%s (%d CPUs)\n", report.OS, report.Arch, report.NumCPU)
	fmt.Println()

	fmt.Printf("Tests: %d total, %d passed, %d failed\n",
		report.Summary.TotalTests,
		report.Summary.PassedTests,
		report.Summary.FailedTests)
	fmt.Printf("Benchmarks: %d total\n", report.Summary.TotalBenchmarks)
	fmt.Println()

	fmt.Printf("Performance Scores:\n")
	fmt.Printf("  Overall: %.1f/100\n", report.Summary.OverallScore)
	fmt.Printf("  Speed: %.1f/100\n", report.Summary.SpeedScore)
	fmt.Printf("  Memory: %.1f/100\n", report.Summary.MemoryScore)
	fmt.Println()

	if len(report.Regressions) > 0 {
		fmt.Printf("Regressions: %d detected (%d critical)\n",
			report.Summary.RegressionCount,
			report.Summary.CriticalIssues)

		// Show worst regressions
		sort.Slice(report.Regressions, func(i, j int) bool {
			return report.Regressions[i].RegressionPct > report.Regressions[j].RegressionPct
		})

		fmt.Println("  Worst regressions:")
		for i, reg := range report.Regressions {
			if i >= 5 || !reg.IsRegression {
				break
			}
			fmt.Printf("    %s: +%.1f%% (%s)\n", reg.TestName, reg.RegressionPct, reg.Severity)
		}
		fmt.Println()
	}

	fmt.Printf("Memory Analysis:\n")
	fmt.Printf("  Heap Growth: %d bytes\n", int64(report.MemoryStats.FinalHeap)-int64(report.MemoryStats.InitialHeap))
	fmt.Printf("  GC Cycles: %d\n", report.MemoryStats.GCCycles)
	fmt.Printf("  Avg GC Pause: %d ns\n", report.MemoryStats.GCPauseAvg)
	fmt.Printf("  Memory Leak: %t", report.MemoryStats.LeakDetected)
	if report.MemoryStats.LeakDetected {
		fmt.Printf(" (%d bytes)", report.MemoryStats.LeakSize)
	}
	fmt.Println()
	fmt.Println()

	fmt.Printf("RECOMMENDATION: %s\n", report.Summary.Recommendation)
	fmt.Println("=================================")
}

// loadBaselines loads performance baselines from file or returns defaults
func loadBaselines() map[string]time.Duration {
	// Default baselines based on requirements
	baselines := map[string]time.Duration{
		"buffer_creation":    500 * time.Nanosecond,
		"content_loading":    10 * time.Microsecond,
		"insert_operation":   1 * time.Microsecond,
		"delete_operation":   1 * time.Microsecond,
		"slice_operation":    500 * time.Nanosecond,
		"undo_operation":     2 * time.Microsecond,
		"redo_operation":     2 * time.Microsecond,
		"key_lookup":         100 * time.Nanosecond,
		"input_processing":   500 * time.Nanosecond,
		"mode_transition":    50 * time.Nanosecond,
		"engine_startup":     5 * time.Millisecond,
		"system_integration": 2 * time.Millisecond,
		"complete_workflow":  10 * time.Millisecond,
	}

	// Try to load from file (optional)
	if data, err := os.ReadFile("performance_baselines.json"); err == nil {
		var fileBaselines map[string]int64
		if json.Unmarshal(data, &fileBaselines) == nil {
			for name, ns := range fileBaselines {
				baselines[name] = time.Duration(ns) * time.Nanosecond
			}
		}
	}

	return baselines
}

// SaveBaselines saves current performance results as new baselines
func (pm *PerformanceMonitor) SaveBaselines(filename string) error {
	baselines := make(map[string]int64)

	for _, result := range pm.testResults {
		if result.Passed {
			baselines[result.Name] = int64(result.Duration)
		}
	}

	data, err := json.MarshalIndent(baselines, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal baselines: %w", err)
	}

	err = os.WriteFile(filename, data, 0644)
	if err != nil {
		return fmt.Errorf("failed to write baselines file: %w", err)
	}

	return nil
}
