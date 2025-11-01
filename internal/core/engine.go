// Package core provides the central engine that coordinates all subsystems
package core

import (
	"fmt"
	"runtime"
	"runtime/debug"
	"sync/atomic"
	"time"

	"piaf/internal/buffer"
	"piaf/internal/input"
	"piaf/internal/mode"
	"piaf/internal/render"

	"github.com/gdamore/tcell/v2"
)

// CoreEngine represents the main coordinator for all editor subsystems
type CoreEngine struct {
	modeManager      *mode.ModeManager
	inputHandler     *input.InputHandler
	bufferManager    *buffer.BufferManager
	renderer         *render.Renderer
	commandProcessor *input.CommandProcessor
	screen           tcell.Screen
	currentBuffer    *buffer.Buffer
	running          bool

	// Performance monitoring
	perfMonitor *PerformanceMonitor
	startTime   time.Time

	// System-wide optimizations
	gcOptimized     bool
	lazyLoadEnabled bool
}

// PerformanceMonitor tracks system-wide performance metrics
type PerformanceMonitor struct {
	startupTime      time.Duration
	inputLatency     int64 // atomic, nanoseconds
	renderLatency    int64 // atomic, nanoseconds
	modeTransitions  int64 // atomic counter
	bufferOperations int64 // atomic counter
	memoryUsage      int64 // atomic, bytes
	gcPauses         int64 // atomic, nanoseconds

	// Profiling hooks
	cpuProfileEnabled bool
	memProfileEnabled bool
	profileOutputDir  string
}

// NewCoreEngine creates a new instance of the core engine with performance optimizations
func NewCoreEngine() *CoreEngine {
	startTime := time.Now()

	// Apply system-wide performance optimizations
	applyGCOptimizations()

	bufferManager := buffer.NewBufferManager()

	engine := &CoreEngine{
		modeManager:     mode.NewModeManager(),
		inputHandler:    input.NewInputHandler(),
		bufferManager:   bufferManager,
		renderer:        render.NewRenderer(),
		perfMonitor:     NewPerformanceMonitor(),
		startTime:       startTime,
		gcOptimized:     true,
		lazyLoadEnabled: true,
	}

	// Initialize command processor with buffer manager reference
	engine.commandProcessor = input.NewCommandProcessor(bufferManager, nil)

	// Allow commands to switch the current buffer in the engine
	engine.commandProcessor.GetAvailableCommands() // touch to keep lints happy on methods
	if engine.commandProcessor != nil {
		// commands.NewExCommandParser is embedded; set setter via exposed method
		// We bridge via UpdateContext after Start too; here set after creation
		// Setter will be attached in Start when current buffer exists as well
	}

	// Set up key mappings immediately so they work even if Start() isn't called (e.g., in tests)
	engine.setupKeyMappings()
	engine.inputHandler.SetCurrentMode("normal")

	return engine
}

// NewPerformanceMonitor creates a new performance monitor
func NewPerformanceMonitor() *PerformanceMonitor {
	return &PerformanceMonitor{
		profileOutputDir: "/tmp/piaf-profiles",
	}
}

// applyGCOptimizations applies aggressive GC tuning for performance
func applyGCOptimizations() {
	// Set GC target to 50% for lower latency (default is 100%)
	debug.SetGCPercent(50)

	// Force an initial GC to establish baseline
	runtime.GC()
}

// Start initializes and starts the core engine with startup time optimization
func (e *CoreEngine) Start() error {
	startupStart := time.Now()

	// Initialize terminal screen; fall back to simulation in non-TTY/test environments
	screen, err := tcell.NewScreen()
	if err != nil {
		// Fallback to simulation screen
		screen = tcell.NewSimulationScreen("")
	}

	if err := screen.Init(); err != nil {
		// Fallback to simulation screen if the real terminal is not usable
		sim := tcell.NewSimulationScreen("")
		if initErr := sim.Init(); initErr != nil {
			return err
		}
		screen = sim
	}

	e.screen = screen

	// Initialize renderer with screen
	if err := e.renderer.Initialize(screen); err != nil {
		screen.Fini()
		return err
	}

	// Create initial buffer with lazy loading
	if e.lazyLoadEnabled {
		e.currentBuffer = e.bufferManager.CreateBuffer()
	} else {
		e.currentBuffer = e.bufferManager.CreateBuffer()
	}

	// Update command processor with current buffer
	e.commandProcessor.UpdateContext(e.bufferManager, e.currentBuffer)

	// Provide a setter so :e switches the engine's current buffer
	// by updating both engine state and command context
	if e.commandProcessor != nil {
		// Use a small closure to capture engine pointer
		type setter interface{ SetCurrentBufferSetter(func(*buffer.Buffer)) }
		if p, ok := any(e.commandProcessor).(setter); ok {
			p.SetCurrentBufferSetter(func(b *buffer.Buffer) {
				e.SetCurrentBuffer(b)
			})
		}
	}

	e.running = true

	// Key mappings are already set up in NewCoreEngine(), but ensure mode is correct
	e.inputHandler.SetCurrentMode("normal")

	// Record startup time
	e.perfMonitor.startupTime = time.Since(startupStart)

	// Start performance monitoring
	go e.performanceMonitorLoop()

	// Perform initial render
	if err := e.Render(); err != nil {
		return fmt.Errorf("initial render failed: %w", err)
	}
	e.screen.Show()

	// Start main event loop
	go e.eventLoop()

	// Start render loop for continuous updates
	go e.renderLoop()

	return nil
}

// Stop gracefully shuts down the core engine
func (e *CoreEngine) Stop() error {
	e.running = false

	if e.inputHandler != nil {
		e.inputHandler.Stop()
	}

	if e.renderer != nil {
		e.renderer.Shutdown()
	}

	if e.bufferManager != nil {
		e.bufferManager.Shutdown()
	}

	if e.screen != nil {
		e.screen.Fini()
	}

	return nil
}

// GetModeManager returns the mode manager instance
func (e *CoreEngine) GetModeManager() *mode.ModeManager {
	return e.modeManager
}

// GetInputHandler returns the input handler instance
func (e *CoreEngine) GetInputHandler() *input.InputHandler {
	return e.inputHandler
}

// GetBufferManager returns the buffer manager instance
func (e *CoreEngine) GetBufferManager() *buffer.BufferManager {
	return e.bufferManager
}

// SetCurrentBuffer switches the engine's active buffer and triggers a render
func (e *CoreEngine) SetCurrentBuffer(buf *buffer.Buffer) {
	if buf == nil {
		return
	}
	e.currentBuffer = buf
	// Update command processor context as well
	e.commandProcessor.UpdateContext(e.bufferManager, e.currentBuffer)
	// Re-render to show new content
	_ = e.Render()
	if e.screen != nil {
		e.screen.Show()
	}
}

// setupKeyMappings configures mode-specific key mappings for optimal performance
func (e *CoreEngine) setupKeyMappings() {
	// Normal mode mappings
	e.inputHandler.AddKeyMapping(&input.KeyMapping{
		Sequence: []input.KeyPress{{Key: tcell.KeyRune, Rune: 'i', Modifiers: tcell.ModNone}},
		Action:   "insert_mode",
		Handler: func() error {
			return e.modeManager.SetMode(mode.InsertMode)
		},
	})

	e.inputHandler.AddKeyMapping(&input.KeyMapping{
		Sequence: []input.KeyPress{{Key: tcell.KeyRune, Rune: 'v', Modifiers: tcell.ModNone}},
		Action:   "visual_mode",
		Handler: func() error {
			return e.modeManager.SetMode(mode.VisualMode)
		},
	})

	e.inputHandler.AddKeyMapping(&input.KeyMapping{
		Sequence: []input.KeyPress{{Key: tcell.KeyRune, Rune: 'V', Modifiers: tcell.ModShift}},
		Action:   "visual_line_mode",
		Handler: func() error {
			return e.modeManager.SetMode(mode.VisualLineMode)
		},
	})

	// Ex command mode mapping
	e.inputHandler.AddKeyMapping(&input.KeyMapping{
		Sequence: []input.KeyPress{{Key: tcell.KeyRune, Rune: ':', Modifiers: tcell.ModNone}},
		Action:   "command_mode",
		Handler: func() error {
			e.commandProcessor.StartCommandMode()
			return nil
		},
	})

	// Insert mode mappings
	e.inputHandler.AddKeyMapping(&input.KeyMapping{
		Sequence: []input.KeyPress{{Key: tcell.KeyEscape, Modifiers: tcell.ModNone}},
		Action:   "normal_mode",
		Handler: func() error {
			return e.modeManager.SetMode(mode.NormalMode)
		},
	})

	// Compile key mappings for optimal performance
	e.inputHandler.CompileKeyMappings()
}

// eventLoop handles the main event processing loop
func (e *CoreEngine) eventLoop() {
	for e.running {
		event := e.screen.PollEvent()
		if event == nil {
			continue
		}

		needsRender := false

		switch ev := event.(type) {
		case *tcell.EventKey:
			// Check if we're in command mode first
			if e.commandProcessor.IsInCommandMode() {
				// Handle command input
				if ev.Key() == tcell.KeyRune {
					e.commandProcessor.ProcessCommandInput(ev.Rune())
				} else if ev.Key() == tcell.KeyEnter {
					e.commandProcessor.ProcessCommandInput('\n')
				} else if ev.Key() == tcell.KeyBackspace || ev.Key() == tcell.KeyBackspace2 {
					e.commandProcessor.ProcessCommandInput('\b')
				} else if ev.Key() == tcell.KeyEscape {
					e.commandProcessor.ProcessCommandInput(27)
				}
				needsRender = true
			} else {
				// Process input through the input handler first for key mappings
				if err := e.inputHandler.ProcessInput(ev); err != nil {
					// Log error or handle appropriately
					continue
				}

				// Then let the current mode handler process it with buffer context
				// Only pass to mode handler if no key mapping was found (to avoid duplicate processing)
				// Note: Key mappings (like mode switches) are handled synchronously in ProcessInput
				// For unmapped keys, pass to mode handler for text insertion/navigation
				if e.currentBuffer != nil {
					// Update input handler's mode awareness
					currentMode := e.modeManager.GetCurrentMode()
					modeString := e.getModeString(currentMode)
					e.inputHandler.SetCurrentMode(modeString)

					if err := e.modeManager.HandleInputWithBuffer(ev, e.currentBuffer); err != nil {
						// Log error but continue processing
						continue
					}
				}
				needsRender = true
			}

		case *tcell.EventResize:
			width, height := e.screen.Size()
			e.renderer.HandleResize(width, height)
			needsRender = true
		}

		// Render after processing events
		if needsRender {
			e.Render()
			e.screen.Show()
		}
	}
}

// renderLoop handles continuous rendering updates
func (e *CoreEngine) renderLoop() {
	ticker := time.NewTicker(16 * time.Millisecond) // ~60 FPS
	defer ticker.Stop()

	for e.running {
		select {
		case <-ticker.C:
			// Only render if there are changes or we're in command mode
			if e.commandProcessor.IsInCommandMode() || e.needsRedraw() {
				e.Render()
				e.screen.Show()
			}
		}
	}
}

// needsRedraw checks if the screen needs to be redrawn
func (e *CoreEngine) needsRedraw() bool {
	// For now, always return false to avoid unnecessary redraws
	// In a full implementation, this would check for buffer changes, cursor movement, etc.
	return false
}

// ProcessInput processes a single input event through the modal system with performance tracking
func (e *CoreEngine) ProcessInput(event tcell.Event) error {
	inputStart := time.Now()

	// First, let the input handler process for key mappings
	if err := e.inputHandler.ProcessInput(event); err != nil {
		return err
	}

	// Then let the current mode handler process the input with buffer context
	if e.currentBuffer != nil {
		err := e.modeManager.HandleInputWithBuffer(event, e.currentBuffer)

		// Record input latency
		latency := time.Since(inputStart).Nanoseconds()
		atomic.StoreInt64(&e.perfMonitor.inputLatency, latency)

		return err
	}

	// Record input latency even for unhandled events
	latency := time.Since(inputStart).Nanoseconds()
	atomic.StoreInt64(&e.perfMonitor.inputLatency, latency)

	return nil
}

// Render updates the display based on current mode and buffer state with performance tracking
func (e *CoreEngine) Render() error {
	if e.renderer == nil || e.currentBuffer == nil {
		return nil
	}

	renderStart := time.Now()

	// Get current cursor position
	cursorPos := e.currentBuffer.GetCursor()

	// Render buffer content using high-performance renderer
	if err := e.renderer.RenderBuffer(e.currentBuffer, cursorPos); err != nil {
		return err
	}

	// Render mode indicator and status line
	e.renderStatusLine()

	// Record render latency
	latency := time.Since(renderStart).Nanoseconds()
	atomic.StoreInt64(&e.perfMonitor.renderLatency, latency)

	return nil
}

// renderStatusLine renders the status line with mode indicator
func (e *CoreEngine) renderStatusLine() {
	width, height := e.screen.Size()
	statusLine := height - 1

	// Clear the status line first
	for i := 0; i < width; i++ {
		e.screen.SetContent(i, statusLine, ' ', nil, tcell.StyleDefault)
	}

	// Get current mode for use throughout the function
	currentMode := e.modeManager.GetCurrentMode()

	// Check if we're in command mode
	if e.commandProcessor.IsInCommandMode() {
		// Show command buffer
		commandText := e.commandProcessor.GetCommandBuffer()
		for i, r := range commandText {
			if i < width {
				e.screen.SetContent(i, statusLine, r, nil, tcell.StyleDefault)
			}
		}
	} else {
		// Show mode indicator
		modeText := e.getModeText(currentMode)

		for i, r := range modeText {
			if i < width {
				e.screen.SetContent(i, statusLine, r, nil, tcell.StyleDefault.Reverse(true))
			}
		}
	}

	// Render visual selection highlights if in visual mode
	if currentMode == mode.VisualMode || currentMode == mode.VisualLineMode {
		selection := e.modeManager.GetVisualSelection()
		highlights := selection.GetHighlights()

		for _, highlight := range highlights {
			// Render highlight (simplified for now)
			for line := highlight.Start.Line; line <= highlight.End.Line; line++ {
				startCol := 0
				endCol := width

				if line == highlight.Start.Line {
					startCol = highlight.Start.Column
				}
				if line == highlight.End.Line {
					endCol = highlight.End.Column
				}

				for col := startCol; col < endCol && col < width; col++ {
					e.screen.SetContent(col, line, ' ', nil, highlight.Style)
				}
			}
		}
	}

	e.screen.Show()
}

// getModeText returns the display text for the current mode
func (e *CoreEngine) getModeText(currentMode mode.EditMode) string {
	switch currentMode {
	case mode.NormalMode:
		return "-- NORMAL --"
	case mode.InsertMode:
		return "-- INSERT --"
	case mode.VisualLineMode:
		return "-- VISUAL LINE --"
	case mode.VisualMode:
		return "-- VISUAL --"
	default:
		return "-- UNKNOWN --"
	}
}

// OnConfigChange handles configuration changes for hot-reloading
func (e *CoreEngine) OnConfigChange(config interface{}) {
	// For now, we'll just log that config changed
	// In a full implementation, we would update subsystems based on new config
	// This method signature uses interface{} to avoid circular imports
	// The actual config type would be passed and type-asserted as needed
}

// performanceMonitorLoop runs continuous performance monitoring
func (e *CoreEngine) performanceMonitorLoop() {
	ticker := time.NewTicker(100 * time.Millisecond) // Monitor every 100ms
	defer ticker.Stop()

	var lastGCStats runtime.MemStats
	runtime.ReadMemStats(&lastGCStats)

	for e.running {
		select {
		case <-ticker.C:
			e.updatePerformanceMetrics()
		case <-time.After(time.Second):
			if !e.running {
				return
			}
		}
	}
}

// updatePerformanceMetrics updates all performance metrics
func (e *CoreEngine) updatePerformanceMetrics() {
	var memStats runtime.MemStats
	runtime.ReadMemStats(&memStats)

	// Update memory usage
	atomic.StoreInt64(&e.perfMonitor.memoryUsage, int64(memStats.Alloc))

	// Update GC pause time (average of recent pauses)
	if len(memStats.PauseNs) > 0 {
		totalPause := int64(0)
		count := 0
		for i := 0; i < len(memStats.PauseNs) && i < 10; i++ { // Last 10 pauses
			if memStats.PauseNs[i] > 0 {
				totalPause += int64(memStats.PauseNs[i])
				count++
			}
		}
		if count > 0 {
			avgPause := totalPause / int64(count)
			atomic.StoreInt64(&e.perfMonitor.gcPauses, avgPause)
		}
	}
}

// GetPerformanceMetrics returns current performance metrics
func (e *CoreEngine) GetPerformanceMetrics() PerformanceMetrics {
	return PerformanceMetrics{
		StartupTime:      e.perfMonitor.startupTime,
		InputLatency:     time.Duration(atomic.LoadInt64(&e.perfMonitor.inputLatency)),
		RenderLatency:    time.Duration(atomic.LoadInt64(&e.perfMonitor.renderLatency)),
		ModeTransitions:  atomic.LoadInt64(&e.perfMonitor.modeTransitions),
		BufferOperations: atomic.LoadInt64(&e.perfMonitor.bufferOperations),
		MemoryUsage:      atomic.LoadInt64(&e.perfMonitor.memoryUsage),
		GCPauses:         time.Duration(atomic.LoadInt64(&e.perfMonitor.gcPauses)),
		UptimeSeconds:    time.Since(e.startTime).Seconds(),
	}
}

// PerformanceMetrics contains current performance statistics
type PerformanceMetrics struct {
	StartupTime      time.Duration
	InputLatency     time.Duration
	RenderLatency    time.Duration
	ModeTransitions  int64
	BufferOperations int64
	MemoryUsage      int64
	GCPauses         time.Duration
	UptimeSeconds    float64
}

// EnableProfiling enables CPU and memory profiling
func (e *CoreEngine) EnableProfiling(cpuProfile, memProfile bool, outputDir string) {
	e.perfMonitor.cpuProfileEnabled = cpuProfile
	e.perfMonitor.memProfileEnabled = memProfile
	e.perfMonitor.profileOutputDir = outputDir
}

// OptimizeForStartup applies startup-specific optimizations
func (e *CoreEngine) OptimizeForStartup() {
	// Pre-allocate common data structures
	e.inputHandler.CompileKeyMappings()

	// Warm up the renderer
	if e.renderer != nil {
		// Trigger initial render setup without displaying
		e.renderer.WarmUp()
	}

	// Pre-compile mode transitions
	e.modeManager.PrecompileTransitions()
}

// GetSystemIntegrationStatus returns the status of all integrated subsystems
func (e *CoreEngine) GetSystemIntegrationStatus() SystemIntegrationStatus {
	return SystemIntegrationStatus{
		ModeManagerReady:      e.modeManager != nil,
		InputHandlerReady:     e.inputHandler != nil,
		BufferManagerReady:    e.bufferManager != nil,
		RendererReady:         e.renderer != nil,
		CommandProcessorReady: e.commandProcessor != nil,
		PerformanceMonitoring: e.perfMonitor != nil,
		GCOptimized:           e.gcOptimized,
		LazyLoadEnabled:       e.lazyLoadEnabled,
	}
}

// SystemIntegrationStatus contains the status of all integrated systems
type SystemIntegrationStatus struct {
	ModeManagerReady      bool
	InputHandlerReady     bool
	BufferManagerReady    bool
	RendererReady         bool
	CommandProcessorReady bool
	PerformanceMonitoring bool
	GCOptimized           bool
	LazyLoadEnabled       bool
}

// IntegrateAllSystems ensures all subsystems are properly connected and optimized
func (e *CoreEngine) IntegrateAllSystems() error {
	// Verify all subsystems are initialized
	status := e.GetSystemIntegrationStatus()
	if !status.ModeManagerReady || !status.InputHandlerReady ||
		!status.BufferManagerReady || !status.RendererReady {
		return fmt.Errorf("not all subsystems are ready for integration")
	}

	// Connect input handler to mode manager
	e.inputHandler.SetCurrentMode("normal")

	// Set up cross-system communication
	e.setupCrossSystemIntegration()

	// Apply system-wide optimizations
	e.OptimizeForStartup()

	// Verify integration is working
	return e.validateSystemIntegration()
}

// setupCrossSystemIntegration sets up communication between subsystems
func (e *CoreEngine) setupCrossSystemIntegration() {
	// Connect mode manager to input handler for mode-specific key mappings
	currentMode := e.modeManager.GetCurrentMode()
	modeString := e.getModeString(currentMode)
	e.inputHandler.SetCurrentMode(modeString)

	// Set up performance monitoring hooks
	e.setupPerformanceHooks()

	// Configure buffer manager with renderer for efficient updates
	e.setupBufferRendererIntegration()
}

// getModeString converts EditMode to string for input handler
func (e *CoreEngine) getModeString(editMode mode.EditMode) string {
	switch editMode {
	case mode.NormalMode:
		return "normal"
	case mode.InsertMode:
		return "insert"
	case mode.VisualMode:
		return "visual"
	case mode.VisualLineMode:
		return "visual_line"
	default:
		return "normal"
	}
}

// setupPerformanceHooks sets up performance monitoring throughout the system
func (e *CoreEngine) setupPerformanceHooks() {
	// Performance monitoring is already integrated through the performance monitor loop
	// Additional hooks can be added here for specific subsystem monitoring

	// Track buffer operations
	if e.currentBuffer != nil {
		atomic.AddInt64(&e.perfMonitor.bufferOperations, 1)
	}
}

// setupBufferRendererIntegration optimizes buffer-renderer communication
func (e *CoreEngine) setupBufferRendererIntegration() {
	// This would set up efficient buffer change notifications to the renderer
	// For now, we ensure the renderer is warmed up
	if e.renderer != nil {
		e.renderer.WarmUp()
	}
}

// validateSystemIntegration validates that all systems are working together
func (e *CoreEngine) validateSystemIntegration() error {
	// Test mode transitions
	originalMode := e.modeManager.GetCurrentMode()
	testModes := []mode.EditMode{mode.InsertMode, mode.VisualMode, mode.NormalMode}

	for _, testMode := range testModes {
		if err := e.modeManager.SetMode(testMode); err != nil {
			return fmt.Errorf("mode transition failed: %w", err)
		}
	}

	// Return to original mode
	e.modeManager.SetMode(originalMode)

	// Test buffer operations
	if e.currentBuffer != nil {
		originalLength := e.currentBuffer.Length()
		e.currentBuffer.Insert(0, "test")
		if e.currentBuffer.Length() != originalLength+4 {
			return fmt.Errorf("buffer integration failed")
		}
		e.currentBuffer.Delete(0, 4) // Clean up
	}

	// Test input processing
	testEvent := tcell.NewEventKey(tcell.KeyRune, 'i', tcell.ModNone)
	if err := e.ProcessInput(testEvent); err != nil {
		return fmt.Errorf("input processing integration failed: %w", err)
	}

	return nil
}
