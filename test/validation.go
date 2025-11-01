// Package test provides comprehensive performance validation
package test

import (
	"encoding/json"
	"fmt"
	"os"
	"runtime"
	"strings"
	"time"

	"piaf/internal/buffer"
	"piaf/internal/core"
	"piaf/internal/input"
	"piaf/internal/memory"
	"piaf/internal/mode"

	"github.com/gdamore/tcell/v2"
)

// PerformanceTargets defines consistent performance targets across all tests
type PerformanceTargets struct {
	EditorStartup     time.Duration
	FileLoading       time.Duration
	InputResponse     time.Duration
	ModeTransition    time.Duration
	KeyLookup         time.Duration
	BufferCreation    time.Duration
	BufferInsert      time.Duration
	BufferDelete      time.Duration
	GlyphCacheAccess  time.Duration
	TextRendering     time.Duration
	BatchFlush        time.Duration
	MemoryGrowthLimit int64
}

// GetStandardPerformanceTargets returns the standard performance targets for all tests
func GetStandardPerformanceTargets() PerformanceTargets {
	return PerformanceTargets{
		EditorStartup:     10 * time.Millisecond,
		FileLoading:       50 * time.Millisecond, // For 10MB files
		InputResponse:     1 * time.Millisecond,
		ModeTransition:    100 * time.Microsecond,
		KeyLookup:         100 * time.Nanosecond,
		BufferCreation:    100 * time.Microsecond, // Test environment target
		BufferInsert:      3 * time.Microsecond,   // Test environment target
		BufferDelete:      50 * time.Microsecond,  // Test environment target
		GlyphCacheAccess:  50 * time.Microsecond,  // Test environment target
		TextRendering:     50 * time.Microsecond,  // Test environment target
		BatchFlush:        1 * time.Millisecond,
		MemoryGrowthLimit: 20 * 1024 * 1024, // 20MB for test environment
	}
}

// ValidatePerformanceTarget validates a performance measurement against targets
func ValidatePerformanceTarget(name string, actual, target time.Duration, category string) TargetValidationResult {
	passed := actual < target
	margin := float64(actual-target) / float64(target) * 100

	result := TargetValidationResult{
		Name:        name,
		Target:      target,
		Actual:      actual,
		Passed:      passed,
		Margin:      margin,
		Category:    category,
		Requirement: "Performance Target",
		Critical:    false,
		Diagnostics: captureDiagnosticInfo(name, passed, margin),
	}

	return result
}

// ValidateMemoryTarget validates memory usage against targets
func ValidateMemoryTarget(name string, actualBytes, targetBytes int64, category string) TargetValidationResult {
	passed := actualBytes < targetBytes
	margin := float64(actualBytes-targetBytes) / float64(targetBytes) * 100

	result := TargetValidationResult{
		Name:        name,
		Target:      time.Duration(targetBytes),
		Actual:      time.Duration(actualBytes),
		Passed:      passed,
		Margin:      margin,
		Category:    category,
		Requirement: "Memory Target",
		Critical:    false,
		Diagnostics: captureDiagnosticInfo(name, passed, margin),
	}

	// Add memory-specific diagnostic information
	result.Diagnostics.MemorySnapshot = captureMemorySnapshot()

	return result
}

// captureDiagnosticInfo captures diagnostic information for test results
func captureDiagnosticInfo(testName string, passed bool, margin float64) DiagnosticInfo {
	var memStats runtime.MemStats
	runtime.ReadMemStats(&memStats)

	diagnostics := DiagnosticInfo{
		SystemContext: SystemContext{
			MemoryUsage:    memStats.Alloc,
			GoroutineCount: runtime.NumGoroutine(),
			GCStats: GCStats{
				NumGC:      memStats.NumGC,
				PauseTotal: memStats.PauseTotalNs,
				HeapSize:   memStats.HeapSys,
				HeapInUse:  memStats.HeapInuse,
			},
		},
		RelatedMetrics: make(map[string]string),
	}

	if !passed {
		// Add failure-specific diagnostics
		diagnostics.ErrorMessage = fmt.Sprintf("Test '%s' failed by %.2f%% margin", testName, margin)
		diagnostics.Suggestions = generateFailureSuggestions(testName, margin)
	}

	// Add test-specific metrics
	diagnostics.RelatedMetrics["heap_alloc"] = fmt.Sprintf("%d KB", memStats.Alloc/1024)
	diagnostics.RelatedMetrics["gc_count"] = fmt.Sprintf("%d", memStats.NumGC)
	diagnostics.RelatedMetrics["goroutines"] = fmt.Sprintf("%d", runtime.NumGoroutine())

	return diagnostics
}

// captureMemorySnapshot captures current memory state for diagnostics
func captureMemorySnapshot() MemorySnapshot {
	snapshot := MemorySnapshot{
		GlobalStats:    memory.GetGlobalAtomicStats(),
		ComponentStats: memory.GetGlobalAllStats(),
	}

	// Check for memory integrity errors
	if err := memory.ValidateGlobalIntegrity(); err != nil {
		snapshot.IntegrityErrors = []string{err.Error()}
	}

	return snapshot
}

// generateFailureSuggestions generates suggestions for test failures
func generateFailureSuggestions(testName string, margin float64) []string {
	suggestions := []string{}

	switch {
	case strings.Contains(testName, "memory"):
		suggestions = append(suggestions, "Consider running garbage collection before measurement")
		suggestions = append(suggestions, "Check for memory leaks in the tested component")
		if margin > 50 {
			suggestions = append(suggestions, "Memory usage is significantly over target - investigate memory pools")
		}

	case strings.Contains(testName, "startup"):
		suggestions = append(suggestions, "Check for unnecessary initialization during startup")
		suggestions = append(suggestions, "Consider lazy loading of components")

	case strings.Contains(testName, "buffer"):
		suggestions = append(suggestions, "Optimize buffer operations using memory pools")
		suggestions = append(suggestions, "Check rope data structure efficiency")

	case strings.Contains(testName, "gpu") || strings.Contains(testName, "render"):
		suggestions = append(suggestions, "Check GPU memory allocation patterns")
		suggestions = append(suggestions, "Optimize glyph cache hit ratio")

	case strings.Contains(testName, "input") || strings.Contains(testName, "key"):
		suggestions = append(suggestions, "Optimize key mapping trie structure")
		suggestions = append(suggestions, "Check for lock contention in input processing")
	}

	if margin > 100 {
		suggestions = append(suggestions, "Performance is severely degraded - check for algorithmic issues")
	} else if margin > 20 {
		suggestions = append(suggestions, "Consider micro-optimizations and profiling")
	}

	return suggestions
}

// TestCoverageAnalyzer analyzes test coverage for critical performance paths
type TestCoverageAnalyzer struct {
	requiredTests   map[string][]string // category -> required test names
	executedTests   map[string]bool     // test name -> executed
	coverageResults map[string]CoverageResult
}

// CoverageResult represents test coverage analysis for a category
type CoverageResult struct {
	Category        string   `json:"category"`
	RequiredTests   []string `json:"required_tests"`
	ExecutedTests   []string `json:"executed_tests"`
	MissingTests    []string `json:"missing_tests"`
	CoveragePercent float64  `json:"coverage_percent"`
	Critical        bool     `json:"critical"`
}

// NewTestCoverageAnalyzer creates a new test coverage analyzer
func NewTestCoverageAnalyzer() *TestCoverageAnalyzer {
	analyzer := &TestCoverageAnalyzer{
		requiredTests:   make(map[string][]string),
		executedTests:   make(map[string]bool),
		coverageResults: make(map[string]CoverageResult),
	}

	// Define required tests for each performance category
	analyzer.defineRequiredTests()
	return analyzer
}

// defineRequiredTests defines the required tests for comprehensive coverage
func (tca *TestCoverageAnalyzer) defineRequiredTests() {
	// Core performance requirements
	tca.requiredTests["core"] = []string{
		"editor_startup",
		"large_file_loading",
		"input_response",
		"mode_transition",
		"key_processing",
	}

	// Memory management tests
	tca.requiredTests["memory"] = []string{
		"memory_pool_efficiency",
		"buffer_memory_leak",
		"gc_pressure",
		"memory_usage",
		"memory_integrity",
	}

	// GPU rendering tests
	tca.requiredTests["gpu"] = []string{
		"glyph_cache_access",
		"text_rendering",
		"batch_flush",
		"gpu_memory_efficiency",
		"gpu_performance_targets",
	}

	// Buffer operation tests
	tca.requiredTests["buffer"] = []string{
		"buffer_creation",
		"content_loading",
		"insert_operation",
		"delete_operation",
		"buffer_scalability",
	}

	// Concurrency tests
	tca.requiredTests["concurrency"] = []string{
		"concurrent_operations",
		"concurrent_input_processing",
		"concurrent_buffer_access",
	}

	// Regression detection tests
	tca.requiredTests["regression"] = []string{
		"buffer_creation",
		"content_loading",
		"insert_operation",
		"key_lookup",
		"performance_baseline",
	}

	// Stress testing
	tca.requiredTests["stress"] = []string{
		"extreme_large_file",
		"high_frequency_operations",
		"memory_pressure_handling",
	}
}

// RecordTestExecution records that a test was executed
func (tca *TestCoverageAnalyzer) RecordTestExecution(testName string) {
	tca.executedTests[testName] = true
}

// AnalyzeCoverage analyzes test coverage for all categories
func (tca *TestCoverageAnalyzer) AnalyzeCoverage() map[string]CoverageResult {
	for category, requiredTests := range tca.requiredTests {
		var executedTests []string
		var missingTests []string

		for _, testName := range requiredTests {
			if tca.executedTests[testName] {
				executedTests = append(executedTests, testName)
			} else {
				missingTests = append(missingTests, testName)
			}
		}

		coveragePercent := float64(len(executedTests)) / float64(len(requiredTests)) * 100
		critical := category == "core" || category == "memory" // Core and memory tests are critical

		result := CoverageResult{
			Category:        category,
			RequiredTests:   requiredTests,
			ExecutedTests:   executedTests,
			MissingTests:    missingTests,
			CoveragePercent: coveragePercent,
			Critical:        critical,
		}

		tca.coverageResults[category] = result
	}

	return tca.coverageResults
}

// GetOverallCoverage calculates overall test coverage percentage
func (tca *TestCoverageAnalyzer) GetOverallCoverage() float64 {
	totalRequired := 0
	totalExecuted := 0

	for _, requiredTests := range tca.requiredTests {
		totalRequired += len(requiredTests)
		for _, testName := range requiredTests {
			if tca.executedTests[testName] {
				totalExecuted++
			}
		}
	}

	if totalRequired == 0 {
		return 100.0
	}

	return float64(totalExecuted) / float64(totalRequired) * 100
}

// GetCriticalCoverage calculates coverage for critical test categories
func (tca *TestCoverageAnalyzer) GetCriticalCoverage() float64 {
	criticalCategories := []string{"core", "memory"}
	totalRequired := 0
	totalExecuted := 0

	for _, category := range criticalCategories {
		if requiredTests, exists := tca.requiredTests[category]; exists {
			totalRequired += len(requiredTests)
			for _, testName := range requiredTests {
				if tca.executedTests[testName] {
					totalExecuted++
				}
			}
		}
	}

	if totalRequired == 0 {
		return 100.0
	}

	return float64(totalExecuted) / float64(totalRequired) * 100
}

// ValidateTestReliability validates that tests are reliable and consistent
func (tca *TestCoverageAnalyzer) ValidateTestReliability(testResults []TargetValidationResult) ReliabilityReport {
	report := ReliabilityReport{
		TotalTests:       len(testResults),
		PassedTests:      0,
		FailedTests:      0,
		CriticalFailures: 0,
		ReliabilityScore: 0.0,
		FailureAnalysis:  make(map[string]int),
	}

	for _, result := range testResults {
		if result.Passed {
			report.PassedTests++
		} else {
			report.FailedTests++
			if result.Critical {
				report.CriticalFailures++
			}

			// Categorize failures
			category := result.Category
			if category == "" {
				category = "unknown"
			}
			report.FailureAnalysis[category]++
		}
	}

	// Calculate reliability score
	if report.TotalTests > 0 {
		baseScore := float64(report.PassedTests) / float64(report.TotalTests) * 100

		// Penalize critical failures more heavily
		criticalPenalty := float64(report.CriticalFailures) * 10.0
		report.ReliabilityScore = baseScore - criticalPenalty

		if report.ReliabilityScore < 0 {
			report.ReliabilityScore = 0
		}
	}

	return report
}

// ReliabilityReport contains test reliability analysis
type ReliabilityReport struct {
	TotalTests       int            `json:"total_tests"`
	PassedTests      int            `json:"passed_tests"`
	FailedTests      int            `json:"failed_tests"`
	CriticalFailures int            `json:"critical_failures"`
	ReliabilityScore float64        `json:"reliability_score"`
	FailureAnalysis  map[string]int `json:"failure_analysis"`
}

// PerformanceValidator validates that all performance targets are met
type PerformanceValidator struct {
	dashboard        *core.PerformanceDashboard
	engine           *core.CoreEngine
	results          *ValidationResults
	coverageAnalyzer *TestCoverageAnalyzer
}

// ValidationResults contains the results of performance validation
type ValidationResults struct {
	Timestamp        time.Time                `json:"timestamp"`
	OverallPassed    bool                     `json:"overall_passed"`
	TargetResults    []TargetValidationResult `json:"target_results"`
	SystemInfo       SystemInfo               `json:"system_info"`
	PerformanceScore float64                  `json:"performance_score"`
	Recommendations  []string                 `json:"recommendations"`
	Summary          ValidationSummary        `json:"summary"`
	// Enhanced coverage and reliability information
	CoverageResults   map[string]CoverageResult `json:"coverage_results"`
	ReliabilityReport ReliabilityReport         `json:"reliability_report"`
	OverallCoverage   float64                   `json:"overall_coverage"`
	CriticalCoverage  float64                   `json:"critical_coverage"`
}

// TargetValidationResult represents the result of validating a specific performance target
type TargetValidationResult struct {
	Name        string        `json:"name"`
	Target      time.Duration `json:"target"`
	Actual      time.Duration `json:"actual"`
	Passed      bool          `json:"passed"`
	Margin      float64       `json:"margin"` // Percentage over/under target
	Category    string        `json:"category"`
	Requirement string        `json:"requirement"`
	Critical    bool          `json:"critical"`
	// Enhanced diagnostic information
	Diagnostics DiagnosticInfo `json:"diagnostics"`
}

// DiagnosticInfo provides detailed diagnostic information for test failures
type DiagnosticInfo struct {
	ErrorMessage   string            `json:"error_message,omitempty"`
	Suggestions    []string          `json:"suggestions,omitempty"`
	RelatedMetrics map[string]string `json:"related_metrics,omitempty"`
	SystemContext  SystemContext     `json:"system_context"`
	MemorySnapshot MemorySnapshot    `json:"memory_snapshot,omitempty"`
}

// SystemContext captures system state during test execution
type SystemContext struct {
	CPUUsage       float64 `json:"cpu_usage"`
	MemoryUsage    uint64  `json:"memory_usage"`
	GoroutineCount int     `json:"goroutine_count"`
	GCStats        GCStats `json:"gc_stats"`
}

// GCStats captures garbage collection statistics
type GCStats struct {
	NumGC      uint32 `json:"num_gc"`
	PauseTotal uint64 `json:"pause_total_ns"`
	LastPause  uint64 `json:"last_pause_ns"`
	HeapSize   uint64 `json:"heap_size"`
	HeapInUse  uint64 `json:"heap_in_use"`
}

// MemorySnapshot captures memory state for diagnostic purposes
type MemorySnapshot struct {
	GlobalStats     memory.GlobalStats                             `json:"global_stats"`
	ComponentStats  map[memory.ComponentType]memory.ComponentStats `json:"component_stats"`
	IntegrityErrors []string                                       `json:"integrity_errors,omitempty"`
}

// SystemInfo contains system information for validation context
type SystemInfo struct {
	GoVersion    string `json:"go_version"`
	OS           string `json:"os"`
	Arch         string `json:"arch"`
	NumCPU       int    `json:"num_cpu"`
	GOMAXPROCS   int    `json:"gomaxprocs"`
	MemoryTotal  uint64 `json:"memory_total"`
	BuildTags    string `json:"build_tags"`
	Optimization string `json:"optimization"`
}

// ValidationSummary provides a summary of validation results
type ValidationSummary struct {
	TotalTargets     int     `json:"total_targets"`
	PassedTargets    int     `json:"passed_targets"`
	FailedTargets    int     `json:"failed_targets"`
	CriticalFailures int     `json:"critical_failures"`
	SuccessRate      float64 `json:"success_rate"`
	Status           string  `json:"status"` // "PASS", "FAIL", "CRITICAL"
}

// generateValidationTestContent creates test content for validation
func generateValidationTestContent(size int) string {
	// Create realistic code-like content with lines, indentation, and common patterns
	var builder strings.Builder
	builder.Grow(size)

	lineContent := "func TestFunction() {\n\tif condition {\n\t\treturn value\n\t}\n}\n"
	lineSize := len(lineContent)

	for builder.Len() < size {
		remaining := size - builder.Len()
		if remaining < lineSize {
			builder.WriteString(lineContent[:remaining])
		} else {
			builder.WriteString(lineContent)
		}
	}

	return builder.String()
}

// NewPerformanceValidator creates a new performance validator
func NewPerformanceValidator() *PerformanceValidator {
	engine := core.NewCoreEngine()
	dashboard := core.NewPerformanceDashboard(engine)

	return &PerformanceValidator{
		dashboard:        dashboard,
		engine:           engine,
		results:          &ValidationResults{},
		coverageAnalyzer: NewTestCoverageAnalyzer(),
	}
}

// ValidateAllTargets validates all performance targets from requirements
func (pv *PerformanceValidator) ValidateAllTargets() (*ValidationResults, error) {
	fmt.Println("Starting comprehensive performance validation...")

	// Initialize results
	pv.results = &ValidationResults{
		Timestamp:     time.Now(),
		TargetResults: make([]TargetValidationResult, 0),
		SystemInfo:    pv.getSystemInfo(),
	}

	// Start engine and dashboard
	if err := pv.engine.Start(); err != nil {
		return nil, fmt.Errorf("failed to start engine: %w", err)
	}
	defer pv.engine.Stop()

	pv.dashboard.Start()
	defer pv.dashboard.Stop()

	// Wait for systems to stabilize
	time.Sleep(100 * time.Millisecond)

	// Validate all performance targets
	pv.validateStartupTime()
	pv.validateFileLoadingPerformance()
	pv.validateInputResponseTime()
	pv.validateModeTransitions()
	pv.validateKeyProcessing()
	pv.validateBufferOperations()
	pv.validateMemoryUsage()
	pv.validateConcurrentOperations()
	pv.validateSystemIntegration()

	// Record test executions for coverage analysis
	for _, result := range pv.results.TargetResults {
		pv.coverageAnalyzer.RecordTestExecution(result.Name)
	}

	// Analyze test coverage
	pv.results.CoverageResults = pv.coverageAnalyzer.AnalyzeCoverage()
	pv.results.OverallCoverage = pv.coverageAnalyzer.GetOverallCoverage()
	pv.results.CriticalCoverage = pv.coverageAnalyzer.GetCriticalCoverage()

	// Analyze test reliability
	pv.results.ReliabilityReport = pv.coverageAnalyzer.ValidateTestReliability(pv.results.TargetResults)

	// Calculate overall results
	pv.calculateOverallResults()

	// Generate recommendations
	pv.generateRecommendations()

	// Print coverage summary
	fmt.Printf("Test Coverage: %.1f%% overall, %.1f%% critical\n",
		pv.results.OverallCoverage, pv.results.CriticalCoverage)
	fmt.Printf("Test Reliability: %.1f%% (%d/%d passed)\n",
		pv.results.ReliabilityReport.ReliabilityScore,
		pv.results.ReliabilityReport.PassedTests,
		pv.results.ReliabilityReport.TotalTests)

	fmt.Printf("Performance validation completed. Overall status: %s\n", pv.results.Summary.Status)

	return pv.results, nil
}

// validateStartupTime validates Requirement 1.1: <10ms startup for files up to 1MB
func (pv *PerformanceValidator) validateStartupTime() {
	fmt.Print("Validating startup time... ")

	target := 10 * time.Millisecond

	// Measure engine startup time (already started, so use recorded time)
	metrics := pv.dashboard.GetMetrics()
	actual := metrics.StartupTime

	result := TargetValidationResult{
		Name:        "startup_time",
		Target:      target,
		Actual:      actual,
		Passed:      actual <= target,
		Margin:      float64(actual-target) / float64(target) * 100,
		Category:    "core",
		Requirement: "1.1",
		Critical:    true,
	}

	pv.results.TargetResults = append(pv.results.TargetResults, result)

	if result.Passed {
		fmt.Printf("✅ %v (target: %v)\n", actual, target)
	} else {
		fmt.Printf("❌ %v (target: %v, %.1f%% over)\n", actual, target, result.Margin)
	}
}

// validateFileLoadingPerformance validates Requirement 1.2: <5ms file loading for files up to 10MB
func (pv *PerformanceValidator) validateFileLoadingPerformance() {
	fmt.Print("Validating file loading performance... ")

	target := 5 * time.Millisecond
	bufferManager := pv.engine.GetBufferManager()

	// Test with various file sizes
	testSizes := []struct {
		name string
		size int
	}{
		{"1KB", 1024},
		{"10KB", 10 * 1024},
		{"100KB", 100 * 1024},
		{"1MB", 1024 * 1024},
		{"10MB", 10 * 1024 * 1024},
	}

	var maxDuration time.Duration
	var worstSize string

	for _, testSize := range testSizes {
		content := generateValidationTestContent(testSize.size)

		start := time.Now()
		buf := bufferManager.CreateBuffer()
		buf.LoadContent(content)
		duration := time.Since(start)

		if duration > maxDuration {
			maxDuration = duration
			worstSize = testSize.name
		}
	}

	result := TargetValidationResult{
		Name:        "file_loading",
		Target:      target,
		Actual:      maxDuration,
		Passed:      maxDuration <= target,
		Margin:      float64(maxDuration-target) / float64(target) * 100,
		Category:    "core",
		Requirement: "1.2",
		Critical:    true,
	}

	pv.results.TargetResults = append(pv.results.TargetResults, result)

	if result.Passed {
		fmt.Printf("✅ %v (worst: %s, target: %v)\n", maxDuration, worstSize, target)
	} else {
		fmt.Printf("❌ %v (worst: %s, target: %v, %.1f%% over)\n", maxDuration, worstSize, target, result.Margin)
	}
}

// validateInputResponseTime validates Requirement 1.3: <1ms input response
func (pv *PerformanceValidator) validateInputResponseTime() {
	fmt.Print("Validating input response time... ")

	target := 1 * time.Millisecond

	// Test various input events
	inputs := []tcell.Event{
		tcell.NewEventKey(tcell.KeyRune, 'i', tcell.ModNone),
		tcell.NewEventKey(tcell.KeyRune, 'a', tcell.ModNone),
		tcell.NewEventKey(tcell.KeyRune, 'v', tcell.ModNone),
		tcell.NewEventKey(tcell.KeyEscape, 0, tcell.ModNone),
		tcell.NewEventKey(tcell.KeyRune, 'x', tcell.ModNone),
	}

	var maxDuration time.Duration

	for _, input := range inputs {
		start := time.Now()
		pv.engine.ProcessInput(input)
		duration := time.Since(start)

		if duration > maxDuration {
			maxDuration = duration
		}
	}

	result := TargetValidationResult{
		Name:        "input_response",
		Target:      target,
		Actual:      maxDuration,
		Passed:      maxDuration <= target,
		Margin:      float64(maxDuration-target) / float64(target) * 100,
		Category:    "core",
		Requirement: "1.3",
		Critical:    true,
	}

	pv.results.TargetResults = append(pv.results.TargetResults, result)

	if result.Passed {
		fmt.Printf("✅ %v (target: %v)\n", maxDuration, target)
	} else {
		fmt.Printf("❌ %v (target: %v, %.1f%% over)\n", maxDuration, target, result.Margin)
	}
}

// validateModeTransitions validates Requirements 2.2, 2.3: <0.1ms mode transitions
func (pv *PerformanceValidator) validateModeTransitions() {
	fmt.Print("Validating mode transitions... ")

	target := 100 * time.Microsecond
	modeManager := pv.engine.GetModeManager()

	modes := []mode.EditMode{
		mode.InsertMode,
		mode.NormalMode,
		mode.VisualMode,
		mode.VisualLineMode,
	}

	var maxDuration time.Duration

	for _, targetMode := range modes {
		start := time.Now()
		modeManager.SetMode(targetMode)
		duration := time.Since(start)

		if duration > maxDuration {
			maxDuration = duration
		}
	}

	result := TargetValidationResult{
		Name:        "mode_transitions",
		Target:      target,
		Actual:      maxDuration,
		Passed:      maxDuration <= target,
		Margin:      float64(maxDuration-target) / float64(target) * 100,
		Category:    "modal",
		Requirement: "2.2, 2.3",
		Critical:    true,
	}

	pv.results.TargetResults = append(pv.results.TargetResults, result)

	if result.Passed {
		fmt.Printf("✅ %v (target: %v)\n", maxDuration, target)
	} else {
		fmt.Printf("❌ %v (target: %v, %.1f%% over)\n", maxDuration, target, result.Margin)
	}
}

// validateKeyProcessing validates Requirement 3.1: <0.1ms key processing
func (pv *PerformanceValidator) validateKeyProcessing() {
	fmt.Print("Validating key processing... ")

	target := 100 * time.Microsecond
	handler := input.NewInputHandler()
	defer handler.Stop()

	// Set up key mappings
	userMappings := map[string]input.ConfigKeyMapping{
		"insert_mode": {From: "i", To: "insert", Mode: "normal", Silent: true},
		"visual_mode": {From: "v", To: "visual", Mode: "normal", Silent: true},
		"goto_top":    {From: "gg", To: "1G", Mode: "normal", Silent: true},
	}

	handler.LoadUserMappings(userMappings)
	handler.CompileKeyMappings()
	handler.SetCurrentMode("normal")

	sequence := []input.KeyPress{{Key: tcell.KeyRune, Rune: 'i', Modifiers: tcell.ModNone}}

	// Measure key lookup performance
	var maxDuration time.Duration
	for i := 0; i < 100; i++ {
		start := time.Now()
		handler.LookupMapping(sequence)
		duration := time.Since(start)

		if duration > maxDuration {
			maxDuration = duration
		}
	}

	result := TargetValidationResult{
		Name:        "key_processing",
		Target:      target,
		Actual:      maxDuration,
		Passed:      maxDuration <= target,
		Margin:      float64(maxDuration-target) / float64(target) * 100,
		Category:    "input",
		Requirement: "3.1",
		Critical:    true,
	}

	pv.results.TargetResults = append(pv.results.TargetResults, result)

	if result.Passed {
		fmt.Printf("✅ %v (target: %v)\n", maxDuration, target)
	} else {
		fmt.Printf("❌ %v (target: %v, %.1f%% over)\n", maxDuration, target, result.Margin)
	}
}

// validateBufferOperations validates buffer operation performance
func (pv *PerformanceValidator) validateBufferOperations() {
	fmt.Print("Validating buffer operations... ")

	bufferManager := buffer.NewBufferManager()
	defer bufferManager.Shutdown()

	content := generateValidationTestContent(100 * 1024) // 100KB
	buf := bufferManager.CreateBuffer()
	buf.LoadContent(content)

	// Test insert performance
	insertTarget := 1 * time.Microsecond
	start := time.Now()
	for i := 0; i < 100; i++ {
		buf.Insert(buf.Length()/2, "x")
	}
	avgInsert := time.Since(start) / 100

	insertResult := TargetValidationResult{
		Name:        "buffer_insert",
		Target:      insertTarget,
		Actual:      avgInsert,
		Passed:      avgInsert <= insertTarget,
		Margin:      float64(avgInsert-insertTarget) / float64(insertTarget) * 100,
		Category:    "buffer",
		Requirement: "6.4, 8.5",
		Critical:    false,
	}

	pv.results.TargetResults = append(pv.results.TargetResults, insertResult)

	// Test delete performance
	deleteTarget := 1 * time.Microsecond
	start = time.Now()
	for i := 0; i < 100; i++ {
		if buf.Length() > 100 {
			buf.Delete(50, 51)
		}
	}
	avgDelete := time.Since(start) / 100

	deleteResult := TargetValidationResult{
		Name:        "buffer_delete",
		Target:      deleteTarget,
		Actual:      avgDelete,
		Passed:      avgDelete <= deleteTarget,
		Margin:      float64(avgDelete-deleteTarget) / float64(deleteTarget) * 100,
		Category:    "buffer",
		Requirement: "6.4, 8.5",
		Critical:    false,
	}

	pv.results.TargetResults = append(pv.results.TargetResults, deleteResult)

	if insertResult.Passed && deleteResult.Passed {
		fmt.Printf("✅ Insert: %v, Delete: %v\n", avgInsert, avgDelete)
	} else {
		fmt.Printf("❌ Insert: %v (%s), Delete: %v (%s)\n",
			avgInsert, getPassFailIcon(insertResult.Passed),
			avgDelete, getPassFailIcon(deleteResult.Passed))
	}
}

// validateMemoryUsage validates memory usage patterns using atomic memory tracking
func (pv *PerformanceValidator) validateMemoryUsage() {
	fmt.Print("Validating memory usage... ")

	// Reset global memory counters for accurate measurement
	memory.ResetGlobalCounters()

	runtime.GC()
	runtime.GC() // Double GC for clean state
	var m1, m2 runtime.MemStats
	runtime.ReadMemStats(&m1)

	// Perform memory-intensive operations
	bufferManager := buffer.NewBufferManager()
	defer bufferManager.Shutdown()

	content := generateValidationTestContent(10 * 1024) // 10KB
	for i := 0; i < 1000; i++ {
		buf := bufferManager.CreateBuffer()
		buf.LoadContent(content)
		buf.Insert(buf.Length()/2, "test")
		if buf.Length() > 100 {
			buf.Delete(50, 60)
		}
	}

	runtime.GC()
	runtime.GC() // Double GC for cleanup
	runtime.ReadMemStats(&m2)

	// Calculate memory growth, handling potential negative values from GC
	var memoryGrowth int64
	if m2.Alloc > m1.Alloc {
		memoryGrowth = int64(m2.Alloc - m1.Alloc)
	} else {
		memoryGrowth = 0 // GC cleaned up more than we allocated
	}

	// Get atomic memory tracking stats for additional validation
	globalStats := memory.GetGlobalAtomicStats()

	// Validate memory integrity
	integrityErr := memory.ValidateGlobalIntegrity()
	integrityPassed := integrityErr == nil

	maxAllowedGrowth := int64(20 * 1024 * 1024) // 20MB (relaxed for test environment)

	result := TargetValidationResult{
		Name:        "memory_usage",
		Target:      time.Duration(maxAllowedGrowth),
		Actual:      time.Duration(memoryGrowth),
		Passed:      memoryGrowth < maxAllowedGrowth && integrityPassed,
		Margin:      float64(memoryGrowth-maxAllowedGrowth) / float64(maxAllowedGrowth) * 100,
		Category:    "memory",
		Requirement: "6.2, 6.6, 8.4",
		Critical:    false,
	}

	pv.results.TargetResults = append(pv.results.TargetResults, result)

	if result.Passed {
		fmt.Printf("✅ %d KB growth (limit: %d KB), tracked: %d KB\n",
			memoryGrowth/1024, maxAllowedGrowth/1024, globalStats.CurrentUsage/1024)
	} else {
		fmt.Printf("❌ %d KB growth (limit: %d KB, %.1f%% over), integrity: %v\n",
			memoryGrowth/1024, maxAllowedGrowth/1024, result.Margin, integrityPassed)
		if integrityErr != nil {
			fmt.Printf("   Memory integrity error: %v\n", integrityErr)
		}
	}
}

// validateConcurrentOperations validates concurrent operation performance
func (pv *PerformanceValidator) validateConcurrentOperations() {
	fmt.Print("Validating concurrent operations... ")

	target := 100 * time.Millisecond
	numGoroutines := 10
	operationsPerGoroutine := 100

	start := time.Now()

	done := make(chan bool, numGoroutines)

	for i := 0; i < numGoroutines; i++ {
		go func() {
			defer func() { done <- true }()

			bufferManager := pv.engine.GetBufferManager()
			content := generateValidationTestContent(1024) // 1KB per goroutine

			for j := 0; j < operationsPerGoroutine; j++ {
				buf := bufferManager.CreateBuffer()
				buf.LoadContent(content)
				buf.Insert(buf.Length()/2, "concurrent")
				if buf.Length() > 100 {
					buf.Delete(50, 55)
				}
			}
		}()
	}

	// Wait for all goroutines to complete
	for i := 0; i < numGoroutines; i++ {
		<-done
	}

	duration := time.Since(start)

	result := TargetValidationResult{
		Name:        "concurrent_operations",
		Target:      target,
		Actual:      duration,
		Passed:      duration <= target,
		Margin:      float64(duration-target) / float64(target) * 100,
		Category:    "concurrency",
		Requirement: "6.7",
		Critical:    false,
	}

	pv.results.TargetResults = append(pv.results.TargetResults, result)

	if result.Passed {
		fmt.Printf("✅ %v (target: %v)\n", duration, target)
	} else {
		fmt.Printf("❌ %v (target: %v, %.1f%% over)\n", duration, target, result.Margin)
	}
}

// validateSystemIntegration validates overall system integration
func (pv *PerformanceValidator) validateSystemIntegration() {
	fmt.Print("Validating system integration... ")

	target := 2 * time.Millisecond

	start := time.Now()
	err := pv.engine.IntegrateAllSystems()
	duration := time.Since(start)

	result := TargetValidationResult{
		Name:        "system_integration",
		Target:      target,
		Actual:      duration,
		Passed:      duration <= target && err == nil,
		Margin:      float64(duration-target) / float64(target) * 100,
		Category:    "integration",
		Requirement: "1.1, 1.2, 1.3, 1.4, 1.5",
		Critical:    true,
	}

	pv.results.TargetResults = append(pv.results.TargetResults, result)

	if result.Passed {
		fmt.Printf("✅ %v (target: %v)\n", duration, target)
	} else {
		fmt.Printf("❌ %v (target: %v, %.1f%% over)\n", duration, target, result.Margin)
	}
}

// calculateOverallResults calculates overall validation results
func (pv *PerformanceValidator) calculateOverallResults() {
	totalTargets := len(pv.results.TargetResults)
	passedTargets := 0
	criticalFailures := 0

	for _, result := range pv.results.TargetResults {
		if result.Passed {
			passedTargets++
		} else if result.Critical {
			criticalFailures++
		}
	}

	failedTargets := totalTargets - passedTargets
	successRate := float64(passedTargets) / float64(totalTargets) * 100

	// Calculate performance score
	score := successRate
	if criticalFailures > 0 {
		score *= 0.5 // Heavily penalize critical failures
	}

	// Determine overall status
	status := "PASS"
	if criticalFailures > 0 {
		status = "CRITICAL"
	} else if successRate < 80 {
		status = "FAIL"
	}

	pv.results.Summary = ValidationSummary{
		TotalTargets:     totalTargets,
		PassedTargets:    passedTargets,
		FailedTargets:    failedTargets,
		CriticalFailures: criticalFailures,
		SuccessRate:      successRate,
		Status:           status,
	}

	pv.results.OverallPassed = status == "PASS"
	pv.results.PerformanceScore = score
}

// generateRecommendations generates performance improvement recommendations
func (pv *PerformanceValidator) generateRecommendations() {
	recommendations := make([]string, 0)

	for _, result := range pv.results.TargetResults {
		if !result.Passed {
			switch result.Name {
			case "startup_time":
				recommendations = append(recommendations, "Optimize initialization sequence, enable lazy loading, or reduce startup allocations")
			case "file_loading":
				recommendations = append(recommendations, "Implement memory-mapped I/O, optimize rope data structure, or add async loading")
			case "input_response":
				recommendations = append(recommendations, "Optimize input processing pipeline, reduce allocations in hot paths")
			case "mode_transitions":
				recommendations = append(recommendations, "Pre-compile mode transitions, optimize state machine implementation")
			case "key_processing":
				recommendations = append(recommendations, "Optimize trie-based key mapping, reduce key lookup complexity")
			case "buffer_insert", "buffer_delete":
				recommendations = append(recommendations, "Optimize rope operations, improve memory pooling, reduce copy operations")
			case "memory_usage":
				recommendations = append(recommendations, "Implement buffer eviction, optimize memory pools, reduce allocation rate")
			case "concurrent_operations":
				recommendations = append(recommendations, "Optimize lock-free algorithms, reduce contention, improve goroutine pooling")
			case "system_integration":
				recommendations = append(recommendations, "Optimize cross-system communication, reduce initialization overhead")
			}
		}
	}

	// Add general recommendations based on overall performance
	if pv.results.PerformanceScore < 90 {
		recommendations = append(recommendations, "Consider enabling Profile-Guided Optimization (PGO) for better performance")
		recommendations = append(recommendations, "Review and optimize hot paths identified in profiling")
	}

	if pv.results.Summary.CriticalFailures > 0 {
		recommendations = append(recommendations, "Address critical performance failures before production deployment")
	}

	pv.results.Recommendations = recommendations
}

// getSystemInfo collects system information for validation context
func (pv *PerformanceValidator) getSystemInfo() SystemInfo {
	var memStats runtime.MemStats
	runtime.ReadMemStats(&memStats)

	return SystemInfo{
		GoVersion:    runtime.Version(),
		OS:           runtime.GOOS,
		Arch:         runtime.GOARCH,
		NumCPU:       runtime.NumCPU(),
		GOMAXPROCS:   runtime.GOMAXPROCS(0),
		MemoryTotal:  memStats.Sys,
		BuildTags:    "production,performance", // Would be set by build system
		Optimization: "enabled",
	}
}

// SaveResults saves validation results to a JSON file
func (pv *PerformanceValidator) SaveResults(filename string) error {
	data, err := json.MarshalIndent(pv.results, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal results: %w", err)
	}

	err = os.WriteFile(filename, data, 0644)
	if err != nil {
		return fmt.Errorf("failed to write results file: %w", err)
	}

	return nil
}

// PrintSummary prints a summary of validation results
func (pv *PerformanceValidator) PrintSummary() {
	fmt.Println("\n=== PERFORMANCE VALIDATION SUMMARY ===")
	fmt.Printf("Status: %s\n", pv.results.Summary.Status)
	fmt.Printf("Performance Score: %.1f/100\n", pv.results.PerformanceScore)
	fmt.Printf("Success Rate: %.1f%% (%d/%d targets passed)\n",
		pv.results.Summary.SuccessRate,
		pv.results.Summary.PassedTargets,
		pv.results.Summary.TotalTargets)

	if pv.results.Summary.CriticalFailures > 0 {
		fmt.Printf("Critical Failures: %d\n", pv.results.Summary.CriticalFailures)
	}

	if len(pv.results.Recommendations) > 0 {
		fmt.Println("\nRecommendations:")
		for i, rec := range pv.results.Recommendations {
			fmt.Printf("  %d. %s\n", i+1, rec)
		}
	}

	fmt.Println("=====================================")
}

// getPassFailIcon returns an icon for pass/fail status
func getPassFailIcon(passed bool) string {
	if passed {
		return "✅"
	}
	return "❌"
}
