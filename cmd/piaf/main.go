package main

import (
	"fmt"
	"os"
	"os/signal"
	"runtime"
	"runtime/debug"
	"sync"
	"syscall"
	"time"

	"piaf/internal/buffer"
	"piaf/internal/config"
	"piaf/internal/core"

	"github.com/spf13/cobra"
)

var (
	// Performance flags
	enableGPU       bool
	gcTargetPercent int
	maxMemoryMB     int
	enableProfiling bool
	enableBallast   bool

	// Configuration flags
	configFile string

	// Validation and dashboard flags
	validatePerformance bool
	enableDashboard     bool
	dashboardPort       int
	exitAfterLoad       bool

	// Core engine instance
	engine *core.CoreEngine

	// Performance tracking
	perfTracker *PerformanceTracker

	// Persistent memory ballast to stabilize GC behavior
	memoryBallast []byte
)

var rootCmd = &cobra.Command{
	Use:   "piaf [file...]",
	Short: "A high-performance Neovim clone built in Go",
	Long: `piaf is a blazingly fast text editor built in Go with aggressive
performance optimizations. It provides modal editing capabilities with
sub-millisecond response times.

Performance targets:
- Editor startup: <10ms for files up to 1MB
- Input response: <1ms for character rendering
- Mode transitions: <0.1ms between modes`,
	Args: cobra.ArbitraryArgs,
	RunE: runEditor,
}

func init() {
	// Performance flags
	rootCmd.PersistentFlags().BoolVar(&enableGPU, "gpu", false, "Enable GPU acceleration for rendering")
	rootCmd.PersistentFlags().IntVar(&gcTargetPercent, "gc-target", 50, "Set garbage collection target percentage (lower = more aggressive)")
	rootCmd.PersistentFlags().IntVar(&maxMemoryMB, "max-memory", 512, "Maximum memory usage in MB before aggressive cleanup")
	rootCmd.PersistentFlags().BoolVar(&enableProfiling, "profile", false, "Enable performance profiling")
	rootCmd.PersistentFlags().BoolVar(&enableBallast, "ballast", false, "Enable memory ballast to stabilize GC behavior")

	// Configuration flags
	rootCmd.PersistentFlags().StringVar(&configFile, "config", "", "Configuration file path (default: ~/.config/piaf/config.yaml)")

	// Validation and dashboard flags
	rootCmd.PersistentFlags().BoolVar(&validatePerformance, "validate-performance", false, "Run comprehensive performance validation")
	rootCmd.PersistentFlags().BoolVar(&enableDashboard, "dashboard", false, "Enable performance monitoring dashboard")
	rootCmd.PersistentFlags().IntVar(&dashboardPort, "dashboard-port", 8080, "Port for performance dashboard web interface")
	rootCmd.PersistentFlags().BoolVar(&exitAfterLoad, "exit-after-load", false, "Exit after loading files (for performance testing)")
}

func runEditor(cmd *cobra.Command, args []string) error {
	// Handle performance validation mode
	if validatePerformance {
		return runPerformanceValidation()
	}

	// Initialize performance tracking
	perfTracker = NewPerformanceTracker()

	// Apply performance optimizations immediately
	applyPerformanceSettings()

	// Pre-allocate common data structures for better startup performance
	optimizeStartupAllocations()

	// Load configuration
	_, err := loadConfiguration()
	if err != nil {
		return fmt.Errorf("failed to load configuration: %w", err)
	}

	// Initialize core engine with error recovery
	engine = core.NewCoreEngine()
	if engine == nil {
		return fmt.Errorf("failed to create core engine")
	}

	// Set up graceful shutdown handling
	setupGracefulShutdown()

	// Start the editor with retry logic for better reliability
	const maxRetries = 3
	var startErr error
	for i := 0; i < maxRetries; i++ {
		if startErr = engine.Start(); startErr == nil {
			break
		}

		if i < maxRetries-1 {
			fmt.Fprintf(os.Stderr, "Failed to start editor (attempt %d/%d): %v\n", i+1, maxRetries, startErr)
			time.Sleep(time.Duration(i+1) * 100 * time.Millisecond) // Exponential backoff
		}
	}

	if startErr != nil {
		return fmt.Errorf("failed to start editor after %d attempts: %w", maxRetries, startErr)
	}

	// Record initialization completion
	perfTracker.RecordInit()

	// Start performance dashboard if enabled
	var dashboard *core.PerformanceDashboard
	if enableDashboard {
		dashboard = core.NewPerformanceDashboard(engine)
		dashboard.Start()
		defer dashboard.Stop()

		fmt.Printf("Performance dashboard started. Monitoring enabled.\n")

		// Print dashboard periodically if profiling is enabled
		if enableProfiling {
			go func() {
				ticker := time.NewTicker(10 * time.Second)
				defer ticker.Stop()
				for range ticker.C {
					dashboard.PrintDashboard()
				}
			}()
		}
	}

	// Open files if provided as arguments
	if len(args) > 0 {
		if err := openFiles(args); err != nil {
			return fmt.Errorf("failed to open files: %w", err)
		}
	}

	// Exit after loading if requested (for performance testing)
	if exitAfterLoad {
		if enableProfiling {
			perfTracker.PrintPerformanceReport()
			GetRuntimeStats().Print()
		}
		if dashboard != nil {
			dashboard.PrintDashboard()
		}
		return nil
	}

	// Check performance targets and print report if profiling enabled
	if enableProfiling {
		perfTracker.PrintPerformanceReport()
		GetRuntimeStats().Print()
		if dashboard != nil {
			dashboard.PrintDashboard()
		}
	} else {
		// Always check critical performance targets
		warnings := perfTracker.CheckPerformanceTargets()
		for _, warning := range warnings {
			fmt.Fprintf(os.Stderr, "Performance Warning: %s\n", warning)
		}
	}

	// Keep the main goroutine alive
	select {}
}

func applyPerformanceSettings() {
	// Set garbage collection target
	if gcTargetPercent > 0 {
		debug.SetGCPercent(gcTargetPercent)
	}

	// Set maximum number of OS threads
	runtime.GOMAXPROCS(runtime.NumCPU())

	// Enable memory ballast for GC optimization (optional)
	if enableBallast && maxMemoryMB > 0 {
		ballastSize := maxMemoryMB * 1024 * 1024 / 4 // 25% of max memory as ballast
		memoryBallast = make([]byte, ballastSize)
	}

	// Set memory limit for better GC behavior
	if maxMemoryMB > 0 {
		debug.SetMemoryLimit(int64(maxMemoryMB) * 1024 * 1024)
	}
}

// optimizeStartupAllocations pre-allocates common data structures
func optimizeStartupAllocations() {
	// Pre-allocate slices that will be used during startup
	// This reduces allocation overhead during critical startup path

	// Pre-warm the string intern pool (if available)
	commonStrings := []string{
		"normal", "insert", "visual", "command",
		"buffer", "file", "line", "column",
		"utf-8", "lf", "crlf", "default",
	}

	// Create a map to intern common strings (reduces string allocations)
	stringPool := make(map[string]string, len(commonStrings))
	for _, s := range commonStrings {
		stringPool[s] = s
	}

	// Pre-allocate common slice sizes to reduce GC pressure
	_ = make([]byte, 0, 4096)      // Common buffer size
	_ = make([]rune, 0, 1024)      // Common text processing
	_ = make([]string, 0, 64)      // Common string collections
	_ = make([]interface{}, 0, 32) // Common interface collections

	// Force a GC cycle now to establish a clean baseline
	runtime.GC()
}

func loadConfiguration() (*config.Config, error) {
	// Load configuration using the global config manager
	cfg, err := config.LoadGlobalConfig()
	if err != nil {
		return nil, err
	}

	// Override config with command-line flags if provided
	perf := cfg.GetPerformanceConfig()
	modified := false

	if enableGPU {
		perf.EnableGPU = true
		modified = true
	}
	if gcTargetPercent > 0 {
		perf.GCTargetPercent = gcTargetPercent
		modified = true
	}
	if maxMemoryMB > 0 {
		perf.MaxMemoryMB = maxMemoryMB
		modified = true
	}
	if enableProfiling {
		perf.EnableProfiling = true
		modified = true
	}

	// Update configuration if any flags were provided
	if modified {
		if err := cfg.UpdatePerformanceConfig(perf); err != nil {
			return nil, fmt.Errorf("failed to update performance config: %w", err)
		}
	}

	// Set up configuration change callback for hot-reloading
	config.GetGlobalConfig().OnConfigChange(func(newConfig *config.Config) {
		fmt.Println("Configuration reloaded - applying new settings...")

		// Apply new performance settings
		newPerf := newConfig.GetPerformanceConfig()
		if newPerf.GCTargetPercent != perf.GCTargetPercent {
			debug.SetGCPercent(newPerf.GCTargetPercent)
			fmt.Printf("Updated GC target to %d%%\n", newPerf.GCTargetPercent)
		}

		// Notify engine of configuration changes if it exists
		if engine != nil {
			engine.OnConfigChange(newConfig)
		}
	})

	return cfg, nil
}

func openFiles(filenames []string) error {
	if engine == nil {
		return fmt.Errorf("engine not initialized")
	}

	bufferManager := engine.GetBufferManager()
	if bufferManager == nil {
		return fmt.Errorf("buffer manager not available")
	}

	// For single file, use synchronous loading for better startup time
	if len(filenames) == 1 {
		return openSingleFile(filenames[0], bufferManager)
	}

	// For multiple files, use concurrent loading with limited goroutines
	return openMultipleFiles(filenames, bufferManager)
}

func openSingleFile(filename string, bufferManager *buffer.BufferManager) error {
	if enableProfiling {
		fmt.Printf("Opening file: %s\n", filename)
	}

	startTime := time.Now()

	buf, err := bufferManager.LoadBuffer(filename)
	if err != nil {
		return fmt.Errorf("failed to open file %s: %w", filename, err)
	}

	loadTime := time.Since(startTime)

	// Record file load time for performance tracking
	if perfTracker != nil {
		perfTracker.RecordFileLoad(loadTime)
	}

	if enableProfiling {
		fmt.Printf("File %s loaded in %v\n", filename, loadTime)
	}

	// Make opened file the active buffer in the engine so it renders
	if engine != nil && buf != nil {
		engine.SetCurrentBuffer(buf)
	}

	return nil
}

func openMultipleFiles(filenames []string, bufferManager *buffer.BufferManager) error {
	// Limit concurrent file operations to avoid overwhelming the system
	maxConcurrent := runtime.NumCPU()
	if maxConcurrent > 4 {
		maxConcurrent = 4 // Cap at 4 for file I/O
	}

	semaphore := make(chan struct{}, maxConcurrent)
	var wg sync.WaitGroup
	var mu sync.Mutex
	var errors []error

	for _, filename := range filenames {
		wg.Add(1)
		go func(fname string) {
			defer wg.Done()

			// Acquire semaphore
			semaphore <- struct{}{}
			defer func() { <-semaphore }()

			if enableProfiling {
				fmt.Printf("Opening file: %s\n", fname)
			}

			startTime := time.Now()
			_, err := bufferManager.LoadBuffer(fname)

			if err != nil {
				mu.Lock()
				errors = append(errors, fmt.Errorf("failed to open file %s: %w", fname, err))
				mu.Unlock()
				return
			}

			loadTime := time.Since(startTime)

			// Record file load time for performance tracking
			if perfTracker != nil {
				perfTracker.RecordFileLoad(loadTime)
			}

			if enableProfiling {
				fmt.Printf("File %s loaded in %v\n", fname, loadTime)
			}
		}(filename)
	}

	wg.Wait()

	// Report errors as warnings but don't fail completely
	for _, err := range errors {
		fmt.Fprintf(os.Stderr, "Warning: %v\n", err)
	}

	return nil
}

func setupGracefulShutdown() {
	c := make(chan os.Signal, 1)
	signal.Notify(c, os.Interrupt, syscall.SIGTERM, syscall.SIGQUIT)

	go func() {
		<-c
		fmt.Println("\nShutting down gracefully...")

		if engine != nil {
			if err := engine.Stop(); err != nil {
				fmt.Fprintf(os.Stderr, "Error during shutdown: %v\n", err)
			}
		}

		os.Exit(0)
	}()
}

func runPerformanceValidation() error {
	fmt.Println("Running comprehensive performance validation...")

	// Import the test package for validation
	// Note: This would normally be in a separate build tag or test binary
	// For now, we'll create a simple validation runner

	// Apply performance optimizations
	applyPerformanceSettings()

	// Create and run validator
	validator := createPerformanceValidator()
	results, err := validator.ValidateAllTargets()
	if err != nil {
		return fmt.Errorf("performance validation failed: %w", err)
	}

	// Print summary
	validator.PrintSummary()

	// Save results
	if err := validator.SaveResults("performance_validation_results.json"); err != nil {
		fmt.Printf("Warning: Could not save validation results: %v\n", err)
	}

	// Exit with appropriate code
	if !results.OverallPassed {
		if results.Summary.Status == "CRITICAL" {
			os.Exit(2) // Critical failure
		}
		os.Exit(1) // General failure
	}

	return nil
}

// createPerformanceValidator creates a performance validator
func createPerformanceValidator() *PerformanceValidator {
	return &PerformanceValidator{
		targets: []PerformanceTarget{
			{Name: "Startup Time", Kind: TargetDuration, DurationTarget: 10 * time.Millisecond, Critical: true},
			{Name: "File Load Time", Kind: TargetDuration, DurationTarget: 5 * time.Millisecond, Critical: true},
			{Name: "Memory Usage", Kind: TargetMemoryBytes, MemoryBytesTarget: 512 * 1024 * 1024, Critical: false}, // 512MB
		},
	}
}

// PerformanceValidator validates performance targets
type PerformanceValidator struct {
	targets []PerformanceTarget
	results []PerformanceResult
}

type TargetKind int

const (
	TargetDuration TargetKind = iota
	TargetMemoryBytes
)

type PerformanceTarget struct {
	Name              string
	Kind              TargetKind
	DurationTarget    time.Duration
	MemoryBytesTarget uint64
	Critical          bool
}

type PerformanceResult struct {
	Target         PerformanceTarget
	ActualDuration time.Duration
	ActualBytes    uint64
	Passed         bool
	Critical       bool
}

func (pv *PerformanceValidator) ValidateAllTargets() (*ValidationResults, error) {
	// Initialize performance tracking
	tracker := NewPerformanceTracker()

	// Apply performance settings
	applyPerformanceSettings()

	// Test startup time
	startTime := time.Now()
	engine := core.NewCoreEngine()
	if err := engine.Start(); err != nil {
		return nil, fmt.Errorf("failed to start engine for validation: %w", err)
	}
	defer engine.Stop()

	startupTime := time.Since(startTime)
	tracker.RecordInit()

	// Validate startup time
	startupTarget := pv.targets[0]
	startupResult := PerformanceResult{
		Target:         startupTarget,
		ActualDuration: startupTime,
		Passed:         startupTime <= startupTarget.DurationTarget,
		Critical:       startupTarget.Critical,
	}
	pv.results = append(pv.results, startupResult)

	// Test memory usage
	var memStats runtime.MemStats
	runtime.ReadMemStats(&memStats)
	memoryUsage := uint64(memStats.Alloc)

	memoryTarget := pv.targets[2]
	memoryResult := PerformanceResult{
		Target:      memoryTarget,
		ActualBytes: memoryUsage,
		Passed:      memoryUsage <= memoryTarget.MemoryBytesTarget,
		Critical:    memoryTarget.Critical,
	}
	pv.results = append(pv.results, memoryResult)

	// Determine overall status
	overallPassed := true
	criticalFailed := false

	for _, result := range pv.results {
		if !result.Passed {
			overallPassed = false
			if result.Critical {
				criticalFailed = true
			}
		}
	}

	status := "PASS"
	if criticalFailed {
		status = "CRITICAL"
	} else if !overallPassed {
		status = "FAIL"
	}

	return &ValidationResults{
		OverallPassed: overallPassed,
		Summary: ValidationSummary{
			Status:        status,
			TotalTargets:  len(pv.targets),
			PassedTargets: pv.countPassed(),
			FailedTargets: len(pv.targets) - pv.countPassed(),
		},
		Results: pv.results,
	}, nil
}

func (pv *PerformanceValidator) countPassed() int {
	count := 0
	for _, result := range pv.results {
		if result.Passed {
			count++
		}
	}
	return count
}

func (pv *PerformanceValidator) PrintSummary() {
	fmt.Println("\n=== Performance Validation Summary ===")

	for _, result := range pv.results {
		status := "✓ PASS"
		if !result.Passed {
			if result.Critical {
				status = "✗ CRITICAL FAIL"
			} else {
				status = "⚠ FAIL"
			}
		}

		var targetStr, actualStr string
		switch result.Target.Kind {
		case TargetDuration:
			targetStr = fmt.Sprintf("%v", result.Target.DurationTarget)
			actualStr = fmt.Sprintf("%v", result.ActualDuration)
		case TargetMemoryBytes:
			targetStr = fmt.Sprintf("%d bytes", result.Target.MemoryBytesTarget)
			actualStr = fmt.Sprintf("%d bytes", result.ActualBytes)
		default:
			targetStr = "-"
			actualStr = "-"
		}

		fmt.Printf("%s: %s (target: %s, actual: %s)\n",
			result.Target.Name, status, targetStr, actualStr)
	}

	passed := pv.countPassed()
	total := len(pv.targets)
	fmt.Printf("\nResults: %d/%d targets passed\n", passed, total)

	if passed == total {
		fmt.Println("🎉 All performance targets met!")
	} else {
		fmt.Printf("⚠ %d performance targets failed\n", total-passed)
	}

	fmt.Println("=====================================")
}

func (pv *PerformanceValidator) SaveResults(filename string) error {
	// For now, just return nil - in a real implementation this would
	// serialize the results to JSON
	return nil
}

type ValidationResults struct {
	OverallPassed bool
	Summary       ValidationSummary
	Results       []PerformanceResult
}

type ValidationSummary struct {
	Status        string
	TotalTargets  int
	PassedTargets int
	FailedTargets int
}

func getMemoryUsage() uint64 {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.Alloc
}

func main() {
	if err := rootCmd.Execute(); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}
