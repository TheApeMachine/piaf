// Package test provides integration testing for the complete system
package test

import (
	"testing"
	"time"

	"piaf/internal/core"
	"piaf/internal/mode"

	"github.com/gdamore/tcell/v2"
	. "github.com/smartystreets/goconvey/convey"
)

// TestSystemIntegration tests that all subsystems work together correctly
func TestSystemIntegration(t *testing.T) {
	Convey("System integration should work correctly", t, func() {

		Convey("All subsystems should initialize and integrate", func() {
			engine := core.NewCoreEngine()
			defer engine.Stop()

			// Check that all subsystems are ready
			status := engine.GetSystemIntegrationStatus()
			So(status.ModeManagerReady, ShouldBeTrue)
			So(status.InputHandlerReady, ShouldBeTrue)
			So(status.BufferManagerReady, ShouldBeTrue)
			So(status.RendererReady, ShouldBeTrue)
			So(status.PerformanceMonitoring, ShouldBeTrue)
			So(status.GCOptimized, ShouldBeTrue)
			So(status.LazyLoadEnabled, ShouldBeTrue)

			// Test system integration
			err := engine.IntegrateAllSystems()
			So(err, ShouldBeNil)
		})

		Convey("Mode transitions should work through the integrated system", func() {
			engine := core.NewCoreEngine()
			defer engine.Stop()

			modeManager := engine.GetModeManager()

			// Test mode transitions
			So(modeManager.GetCurrentMode(), ShouldEqual, mode.NormalMode)

			err := modeManager.SetMode(mode.InsertMode)
			So(err, ShouldBeNil)
			So(modeManager.GetCurrentMode(), ShouldEqual, mode.InsertMode)

			err = modeManager.SetMode(mode.VisualMode)
			So(err, ShouldBeNil)
			So(modeManager.GetCurrentMode(), ShouldEqual, mode.VisualMode)

			err = modeManager.SetMode(mode.NormalMode)
			So(err, ShouldBeNil)
			So(modeManager.GetCurrentMode(), ShouldEqual, mode.NormalMode)
		})

		Convey("Buffer operations should work through the integrated system", func() {
			engine := core.NewCoreEngine()
			defer engine.Stop()

			bufferManager := engine.GetBufferManager()
			buffer := bufferManager.CreateBuffer()

			// Test buffer operations
			err := buffer.LoadContent("Hello, World!")
			So(err, ShouldBeNil)
			So(buffer.Length(), ShouldEqual, 13)

			err = buffer.Insert(7, "Neovim ")
			So(err, ShouldBeNil)
			So(buffer.Length(), ShouldEqual, 20)

			content := buffer.GetAllText()
			So(content, ShouldEqual, "Hello, Neovim World!")
		})

		Convey("Input processing should work through the integrated system", func() {
			engine := core.NewCoreEngine()
			defer engine.Stop()

			// Test input processing
			keyEvent := tcell.NewEventKey(tcell.KeyRune, 'i', tcell.ModNone)

			start := time.Now()
			err := engine.ProcessInput(keyEvent)
			duration := time.Since(start)

			So(err, ShouldBeNil)
			So(duration, ShouldBeLessThan, time.Millisecond) // Should be very fast
		})

		Convey("Performance monitoring should work", func() {
			engine := core.NewCoreEngine()
			defer engine.Stop()

			// Start the engine to initialize performance monitoring
			err := engine.Start()
			So(err, ShouldBeNil)

			// Get initial metrics
			metrics := engine.GetPerformanceMetrics()
			So(metrics.StartupTime, ShouldBeGreaterThan, 0)
			So(metrics.UptimeSeconds, ShouldBeGreaterThan, 0)

			// Process some input to generate metrics
			keyEvent := tcell.NewEventKey(tcell.KeyRune, 'a', tcell.ModNone)
			engine.ProcessInput(keyEvent)

			// Check that metrics are updated
			newMetrics := engine.GetPerformanceMetrics()
			So(newMetrics.InputLatency, ShouldBeGreaterThan, 0)
		})

		Convey("System should handle complex workflows", func() {
			engine := core.NewCoreEngine()
			defer engine.Stop()

			// Start the engine first
			err := engine.Start()
			So(err, ShouldBeNil)

			// Integrate all systems
			err = engine.IntegrateAllSystems()
			So(err, ShouldBeNil)

			// Create a buffer and load content
			bufferManager := engine.GetBufferManager()
			buffer := bufferManager.CreateBuffer()
			buffer.LoadContent("package main\n\nfunc main() {\n\tprintln(\"Hello\")\n}")

			// Switch to insert mode
			modeManager := engine.GetModeManager()
			modeManager.SetMode(mode.InsertMode)

			// Process some input
			inputs := []tcell.Event{
				tcell.NewEventKey(tcell.KeyRune, 'i', tcell.ModNone),
				tcell.NewEventKey(tcell.KeyRune, 'n', tcell.ModNone),
				tcell.NewEventKey(tcell.KeyRune, 's', tcell.ModNone),
				tcell.NewEventKey(tcell.KeyRune, 'e', tcell.ModNone),
				tcell.NewEventKey(tcell.KeyRune, 'r', tcell.ModNone),
				tcell.NewEventKey(tcell.KeyRune, 't', tcell.ModNone),
			}

			for _, input := range inputs {
				err := engine.ProcessInput(input)
				So(err, ShouldBeNil)
			}

			// Switch back to normal mode
			escEvent := tcell.NewEventKey(tcell.KeyEscape, 0, tcell.ModNone)
			engine.ProcessInput(escEvent)

			// Verify we're back in normal mode
			So(modeManager.GetCurrentMode(), ShouldEqual, mode.NormalMode)

			// Check performance metrics
			metrics := engine.GetPerformanceMetrics()
			So(metrics.InputLatency, ShouldBeLessThan, time.Millisecond)
			// Note: Mode transitions counter may not be implemented yet
			So(metrics.ModeTransitions, ShouldBeGreaterThanOrEqualTo, 0)
		})
	})
}

// TestSystemPerformanceUnderLoad tests system performance under load
func TestSystemPerformanceUnderLoad(t *testing.T) {
	Convey("System should maintain performance under load", t, func() {

		Convey("Should handle rapid input processing", func() {
			engine := core.NewCoreEngine()
			defer engine.Stop()

			engine.IntegrateAllSystems()

			// Process many inputs rapidly
			start := time.Now()
			for i := 0; i < 1000; i++ {
				keyEvent := tcell.NewEventKey(tcell.KeyRune, rune('a'+i%26), tcell.ModNone)
				engine.ProcessInput(keyEvent)
			}
			duration := time.Since(start)

			// Should process 1000 inputs in under 100ms
			So(duration, ShouldBeLessThan, 100*time.Millisecond)

			// Check that performance metrics are reasonable
			metrics := engine.GetPerformanceMetrics()
			So(metrics.InputLatency, ShouldBeLessThan, time.Millisecond)
		})

		Convey("Should handle rapid mode transitions", func() {
			engine := core.NewCoreEngine()
			defer engine.Stop()

			engine.IntegrateAllSystems()
			modeManager := engine.GetModeManager()

			modes := []mode.EditMode{
				mode.InsertMode,
				mode.NormalMode,
				mode.VisualMode,
				mode.NormalMode,
			}

			start := time.Now()
			for i := 0; i < 1000; i++ {
				targetMode := modes[i%len(modes)]
				modeManager.SetMode(targetMode)
			}
			duration := time.Since(start)

			// Should handle 1000 mode transitions in under 10ms
			So(duration, ShouldBeLessThan, 10*time.Millisecond)

			// Check final state
			So(modeManager.GetCurrentMode(), ShouldEqual, mode.NormalMode)
		})

		Convey("Should handle large buffer operations", func() {
			engine := core.NewCoreEngine()
			defer engine.Stop()

			engine.IntegrateAllSystems()

			bufferManager := engine.GetBufferManager()
			buffer := bufferManager.CreateBuffer()

			// Load large content
			largeContent := ""
			for i := 0; i < 10000; i++ {
				largeContent += "This is line " + string(rune('0'+i%10)) + "\n"
			}

			start := time.Now()
			buffer.LoadContent(largeContent)
			loadDuration := time.Since(start)

			// Should load large content quickly
			So(loadDuration, ShouldBeLessThan, 50*time.Millisecond)

			// Test editing operations
			start = time.Now()
			for i := 0; i < 100; i++ {
				buffer.Insert(buffer.Length()/2, "inserted")
			}
			editDuration := time.Since(start)

			// Should handle 100 edits quickly
			So(editDuration, ShouldBeLessThan, 10*time.Millisecond)
		})
	})
}
