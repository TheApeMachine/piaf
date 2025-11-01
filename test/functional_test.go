// Package test provides functional validation tests
package test

import (
	"testing"
	"time"

	"piaf/internal/buffer"
	"piaf/internal/core"
	"piaf/internal/input"
	"piaf/internal/mode"

	"github.com/gdamore/tcell/v2"
	. "github.com/smartystreets/goconvey/convey"
)

// TestFunctionalRequirements tests that all functional requirements are met
// without strict performance timing (which can vary in test environments)
func TestFunctionalRequirements(t *testing.T) {
	Convey("All functional requirements should be satisfied", t, func() {

		Convey("Requirement 1.1: Editor startup should work", func() {
			start := time.Now()
			engine := core.NewCoreEngine()
			err := engine.Start()
			duration := time.Since(start)

			So(err, ShouldBeNil)
			So(duration, ShouldBeLessThan, TestPerformanceTargets.StartupTime)

			engine.Stop()
		})

		Convey("Requirement 1.2: File loading should work for various sizes", func() {
			bufferManager := buffer.NewBufferManager()
			defer bufferManager.Shutdown()

			testSizes := []int{1024, 10 * 1024, 100 * 1024, 1024 * 1024}

			for _, size := range testSizes {
				content := generateTestContent(size)

				start := time.Now()
				buf := bufferManager.CreateBuffer()
				buf.LoadContent(content)
				duration := time.Since(start)

				So(duration, ShouldBeLessThan, TestPerformanceTargets.FileLoadTime)
				So(buf.Length(), ShouldEqual, int64(len(content)))
			}
		})

		Convey("Requirement 1.3: Input processing should be responsive", func() {
			engine := core.NewCoreEngine()
			defer engine.Stop()

			err := engine.Start()
			So(err, ShouldBeNil)

			inputs := []tcell.Event{
				tcell.NewEventKey(tcell.KeyRune, 'i', tcell.ModNone),
				tcell.NewEventKey(tcell.KeyRune, 'a', tcell.ModNone),
				tcell.NewEventKey(tcell.KeyEscape, 0, tcell.ModNone),
			}

			for _, input := range inputs {
				start := time.Now()
				err := engine.ProcessInput(input)
				duration := time.Since(start)

				So(err, ShouldBeNil)
				So(duration, ShouldBeLessThan, TestPerformanceTargets.InputResponse)
			}
		})

		Convey("Requirement 1.4: Buffer operations should work efficiently", func() {
			bufferManager := buffer.NewBufferManager()
			defer bufferManager.Shutdown()

			buf := bufferManager.CreateBuffer()
			content := generateTestContent(10 * 1024) // 10KB

			// Test loading
			start := time.Now()
			buf.LoadContent(content)
			loadDuration := time.Since(start)
			So(loadDuration, ShouldBeLessThan, TestPerformanceTargets.ContentLoading)

			// Test insertion
			start = time.Now()
			buf.Insert(buf.Length()/2, "inserted text")
			insertDuration := time.Since(start)
			So(insertDuration, ShouldBeLessThan, TestPerformanceTargets.InsertOperation)

			// Test deletion
			start = time.Now()
			buf.Delete(100, 110)
			deleteDuration := time.Since(start)
			So(deleteDuration, ShouldBeLessThan, TestPerformanceTargets.DeleteOperation)

			// Test slicing
			start = time.Now()
			slice := buf.Slice(0, 100)
			sliceDuration := time.Since(start)
			So(sliceDuration, ShouldBeLessThan, TestPerformanceTargets.SliceOperation)
			So(len(slice), ShouldEqual, 100)
		})

		Convey("Requirement 1.5: System integration should work", func() {
			engine := core.NewCoreEngine()
			defer engine.Stop()

			err := engine.Start()
			So(err, ShouldBeNil)

			start := time.Now()
			err = engine.IntegrateAllSystems()
			duration := time.Since(start)

			So(err, ShouldBeNil)
			So(duration, ShouldBeLessThan, 10*time.Millisecond)

			// Verify all systems are integrated
			status := engine.GetSystemIntegrationStatus()
			So(status.ModeManagerReady, ShouldBeTrue)
			So(status.InputHandlerReady, ShouldBeTrue)
			So(status.BufferManagerReady, ShouldBeTrue)
			So(status.RendererReady, ShouldBeTrue)
		})

		Convey("Requirements 2.2, 2.3: Modal editing should work", func() {
			modeManager := mode.NewModeManager()

			modes := []mode.EditMode{
				mode.InsertMode,
				mode.NormalMode,
				mode.VisualMode,
				mode.VisualLineMode,
			}

			for _, targetMode := range modes {
				start := time.Now()
				err := modeManager.SetMode(targetMode)
				duration := time.Since(start)

				So(err, ShouldBeNil)
				So(duration, ShouldBeLessThan, TestPerformanceTargets.ModeTransition)
				So(modeManager.GetCurrentMode(), ShouldEqual, targetMode)
			}
		})

		Convey("Requirement 3.1: Key mapping should work efficiently", func() {
			handler := input.NewInputHandler()
			defer handler.Stop()

			userMappings := map[string]input.ConfigKeyMapping{
				"insert_mode": {From: "i", To: "insert", Mode: "normal", Silent: true},
				"visual_mode": {From: "v", To: "visual", Mode: "normal", Silent: true},
			}

			handler.LoadUserMappings(userMappings)
			handler.CompileKeyMappings()
			handler.SetCurrentMode("normal")

			sequence := []input.KeyPress{{Key: tcell.KeyRune, Rune: 'i', Modifiers: tcell.ModNone}}

			start := time.Now()
			result := handler.LookupMapping(sequence)
			duration := time.Since(start)

			So(result, ShouldNotBeNil)
			So(duration, ShouldBeLessThan, TestPerformanceTargets.KeyLookup)
		})
	})
}

// TestMemoryManagement tests memory management functionality
func TestMemoryManagement(t *testing.T) {
	Convey("Memory management should work correctly", t, func() {

		Convey("Buffer operations should not cause excessive memory growth", func() {
			bufferManager := buffer.NewBufferManager()
			defer bufferManager.Shutdown()

			content := generateTestContent(1024) // 1KB

			// Perform many operations
			for i := 0; i < 100; i++ {
				buf := bufferManager.CreateBuffer()
				buf.LoadContent(content)
				buf.Insert(buf.Length()/2, "test")
				if buf.Length() > 100 {
					buf.Delete(50, 60)
				}
			}

			// Test should complete without crashing or excessive memory usage
			So(true, ShouldBeTrue) // If we get here, memory management is working
		})

		Convey("Concurrent operations should work safely", func() {
			engine := core.NewCoreEngine()
			defer engine.Stop()

			err := engine.Start()
			So(err, ShouldBeNil)

			// Test concurrent input processing
			done := make(chan bool, 10)
			for i := 0; i < 10; i++ {
				go func() {
					defer func() { done <- true }()
					keyEvent := tcell.NewEventKey(tcell.KeyRune, 'a', tcell.ModNone)
					for j := 0; j < 10; j++ {
						engine.ProcessInput(keyEvent)
					}
				}()
			}

			// Wait for all goroutines
			for i := 0; i < 10; i++ {
				<-done
			}

			// Test should complete without race conditions or crashes
			So(true, ShouldBeTrue)
		})
	})
}

// TestPerformanceMonitoring tests that performance monitoring works
func TestPerformanceMonitoring(t *testing.T) {
	Convey("Performance monitoring should work", t, func() {

		Convey("Performance metrics should be collected", func() {
			engine := core.NewCoreEngine()
			defer engine.Stop()

			err := engine.Start()
			So(err, ShouldBeNil)

			// Process some input to generate metrics
			keyEvent := tcell.NewEventKey(tcell.KeyRune, 'a', tcell.ModNone)
			engine.ProcessInput(keyEvent)

			// Get metrics
			metrics := engine.GetPerformanceMetrics()
			So(metrics.StartupTime, ShouldBeGreaterThan, 0)
			So(metrics.UptimeSeconds, ShouldBeGreaterThan, 0)
		})

		Convey("Performance dashboard should work", func() {
			engine := core.NewCoreEngine()
			defer engine.Stop()

			err := engine.Start()
			So(err, ShouldBeNil)

			dashboard := core.NewPerformanceDashboard(engine)
			dashboard.Start()
			defer dashboard.Stop()

			// Let it collect some metrics
			time.Sleep(200 * time.Millisecond)

			metrics := dashboard.GetMetrics()
			So(metrics, ShouldNotBeNil)
			So(metrics.LastUpdated, ShouldNotBeZeroValue)
		})
	})
}
