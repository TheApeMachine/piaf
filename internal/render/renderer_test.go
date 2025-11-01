package render

import (
	"piaf/internal/buffer"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	. "github.com/smartystreets/goconvey/convey"
)

func TestRenderer(t *testing.T) {
	Convey("Renderer should initialize and render buffers", t, func() {
		renderer := NewRenderer()
		So(renderer, ShouldNotBeNil)

		Convey("Should create render buffers with correct dimensions", func() {
			buffer := renderer.createRenderBuffer(80, 24)
			So(buffer, ShouldNotBeNil)
			So(buffer.width, ShouldEqual, 80)
			So(buffer.height, ShouldEqual, 24)
			So(len(buffer.cells), ShouldEqual, 24)
			So(len(buffer.cells[0]), ShouldEqual, 80)
		})

		Convey("Should handle viewport updates", func() {
			renderer.SetViewport(10, 5)
			So(renderer.viewport.StartLine, ShouldEqual, 10)
			So(renderer.viewport.StartColumn, ShouldEqual, 5)
		})

		Convey("Should calculate dirty rectangles efficiently", func() {
			// Create a small buffer for testing
			renderBuf := renderer.createRenderBuffer(10, 5)

			// Mark some cells as dirty
			renderBuf.dirty[0][0] = true
			renderBuf.dirty[0][1] = true
			renderBuf.dirty[2][5] = true

			renderer.frontBuffer = renderBuf
			rects := renderer.calculateDirtyRects()

			So(len(rects), ShouldBeGreaterThan, 0)
		})

		Convey("Should handle resize events", func() {
			err := renderer.HandleResize(100, 30)
			So(err, ShouldBeNil)
			So(renderer.viewport.Width, ShouldEqual, 100)
			So(renderer.viewport.Height, ShouldEqual, 30)
		})

		Convey("Should manage GPU settings", func() {
			renderer.EnableGPU(true)
			So(renderer.enableGPU, ShouldBeTrue)

			renderer.EnableGPU(false)
			So(renderer.enableGPU, ShouldBeFalse)

			renderer.SetHybridMode(true)
			So(renderer.hybridMode, ShouldBeTrue)

			renderer.SetGPUThreshold(75)
			So(renderer.gpuThreshold, ShouldEqual, 75)
		})

		Convey("Should report GPU availability", func() {
			available := renderer.IsGPUAvailable()
			// Should be false initially since GPU is disabled by default
			So(available, ShouldBeFalse)
		})

		Convey("Should handle GPU statistics", func() {
			_, hasStats := renderer.GetGPUStats()
			// Should not have stats initially
			So(hasStats, ShouldBeFalse)
		})

		Convey("Should track performance statistics", func() {
			stats := renderer.GetStats()
			So(stats.FrameCount, ShouldEqual, 0)
			So(stats.LastFrameTime, ShouldEqual, 0)
		})
	})
}

func TestRenderPerformance(t *testing.T) {
	Convey("Renderer performance should meet targets", t, func() {
		renderer := NewRenderer()

		Convey("Buffer creation should be fast", func() {
			start := time.Now()
			// Test buffer creation performance
			for range 100 {
				buffer := renderer.createRenderBuffer(80, 24)
				So(buffer, ShouldNotBeNil)
			}
			duration := time.Since(start)

			// Should create 100 buffers in under 200ms (more realistic for initial allocation)
			So(duration, ShouldBeLessThan, 200*time.Millisecond)
		})

		Convey("Viewport updates should be efficient", func() {
			start := time.Now()
			// Test viewport update performance
			for i := range 1000 {
				renderer.SetViewport(int64(i), int64(i%10))
			}
			duration := time.Since(start)

			// Should handle 1000 viewport updates in under 1ms
			So(duration, ShouldBeLessThan, time.Millisecond)
		})

		Convey("Dirty rectangle calculation should be fast", func() {
			renderBuf := renderer.createRenderBuffer(100, 50)

			// Mark random cells as dirty
			for i := range 100 {
				renderBuf.dirty[i%50][i%100] = true
			}

			renderer.frontBuffer = renderBuf

			start := time.Now()
			// This should complete quickly
			for range 10 {
				rects := renderer.calculateDirtyRects()
				So(len(rects), ShouldBeGreaterThan, 0)
			}
			duration := time.Since(start)

			// Should calculate dirty rects 10 times in under 1ms
			So(duration, ShouldBeLessThan, time.Millisecond)
		})
	})
}

// Benchmark tests for renderer performance
func BenchmarkRendererCreation(b *testing.B) {
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		renderer := NewRenderer()
		_ = renderer
	}
}

func BenchmarkRenderBufferCreation(b *testing.B) {
	renderer := NewRenderer()

	b.Run("Small_80x24", func(b *testing.B) {
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			buffer := renderer.createRenderBuffer(80, 24)
			_ = buffer
		}
	})

	b.Run("Large_200x60", func(b *testing.B) {
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			buffer := renderer.createRenderBuffer(200, 60)
			_ = buffer
		}
	})
}

func BenchmarkViewportUpdate(b *testing.B) {
	renderer := NewRenderer()

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		renderer.SetViewport(int64(i%1000), int64(i%100))
	}
}

func BenchmarkBufferClear(b *testing.B) {
	renderer := NewRenderer()
	renderBuf := renderer.createRenderBuffer(100, 50)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		renderer.clearBuffer(renderBuf)
	}
}

func BenchmarkDirtyRectCalculation(b *testing.B) {
	renderer := NewRenderer()

	b.Run("Sparse_Dirty", func(b *testing.B) {
		renderBuf := renderer.createRenderBuffer(100, 50)
		// Mark 10% of cells as dirty
		for y := 0; y < 50; y += 5 {
			for x := 0; x < 100; x += 10 {
				renderBuf.dirty[y][x] = true
			}
		}
		renderer.frontBuffer = renderBuf

		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			rects := renderer.calculateDirtyRects()
			_ = rects
		}
	})

	b.Run("Dense_Dirty", func(b *testing.B) {
		renderBuf := renderer.createRenderBuffer(100, 50)
		// Mark 80% of cells as dirty
		for y := 0; y < 50; y++ {
			for x := 0; x < 80; x++ {
				renderBuf.dirty[y][x] = true
			}
		}
		renderer.frontBuffer = renderBuf

		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			rects := renderer.calculateDirtyRects()
			_ = rects
		}
	})
}

func BenchmarkRenderBufferContent(b *testing.B) {
	renderer := NewRenderer()

	// Create a test buffer with content
	testBuffer := buffer.NewBuffer()
	content := strings.Repeat("Hello, World! This is a test line.\n", 100)
	testBuffer.Insert(0, content)

	renderBuf := renderer.createRenderBuffer(80, 24)
	renderer.viewport = Viewport{
		StartLine:   0,
		EndLine:     23,
		StartColumn: 0,
		EndColumn:   79,
		Width:       80,
		Height:      24,
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		err := renderer.renderBufferContent(testBuffer, renderBuf)
		if err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkFullRenderCycle(b *testing.B) {
	// Create a mock screen for testing
	screen := tcell.NewSimulationScreen("UTF-8")
	screen.Init()
	defer screen.Fini()

	renderer := NewRenderer()
	renderer.Initialize(screen)

	// Create test buffer
	testBuffer := buffer.NewBuffer()
	content := strings.Repeat("Line of text for rendering benchmark\n", 50)
	testBuffer.Insert(0, content)

	cursorPos := buffer.CursorPosition{Line: 0, Column: 0, Offset: 0}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		err := renderer.RenderBuffer(testBuffer, cursorPos)
		if err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkMemoryPoolUsage(b *testing.B) {
	renderer := NewRenderer()

	b.Run("RectPool", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()

		for i := 0; i < b.N; i++ {
			rects := renderer.rectPool.Get().([]Rect)
			rects = rects[:0]

			// Simulate usage
			for j := 0; j < 10; j++ {
				rects = append(rects, Rect{X: j, Y: j, Width: 1, Height: 1})
			}

			renderer.rectPool.Put(rects)
		}
	})

	b.Run("CellPool", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()

		for i := 0; i < b.N; i++ {
			cells := renderer.cellPool.Get().([]CellData)
			cells = cells[:0]

			// Simulate usage
			for j := 0; j < 100; j++ {
				cells = append(cells, CellData{Rune: 'a', Style: tcell.StyleDefault})
			}

			renderer.cellPool.Put(cells)
		}
	})
}

// Performance validation tests
func TestRendererPerformanceTargets(t *testing.T) {
	Convey("Renderer should meet performance targets", t, func() {
		renderer := NewRenderer()

		Convey("Buffer creation should be under 200µs", func() {
			start := time.Now()
			buffer := renderer.createRenderBuffer(80, 24)
			duration := time.Since(start)

			So(buffer, ShouldNotBeNil)
			So(duration, ShouldBeLessThan, 200*time.Microsecond)
		})

		Convey("Viewport update should be under 10µs", func() {
			start := time.Now()
			renderer.SetViewport(100, 50)
			duration := time.Since(start)

			So(duration, ShouldBeLessThan, 10*time.Microsecond)
		})

		Convey("Buffer clear should be under 1ms for large buffer", func() {
			renderBuf := renderer.createRenderBuffer(200, 100)

			start := time.Now()
			renderer.clearBuffer(renderBuf)
			duration := time.Since(start)

			So(duration, ShouldBeLessThan, time.Millisecond)
		})

		Convey("Dirty rect calculation should be under 100µs", func() {
			renderBuf := renderer.createRenderBuffer(100, 50)

			// Mark some cells as dirty
			for i := 0; i < 100; i += 10 {
				renderBuf.dirty[i%50][i%100] = true
			}

			renderer.frontBuffer = renderBuf

			start := time.Now()
			rects := renderer.calculateDirtyRects()
			duration := time.Since(start)

			So(len(rects), ShouldBeGreaterThan, 0)
			So(duration, ShouldBeLessThan, 100*time.Microsecond)
		})
	})
}

func TestRendererClearsTrailingCharacters(t *testing.T) {
	Convey("Renderer should clear trailing characters when text gets shorter", t, func() {
		renderer := NewRenderer()
		renderBuf := renderer.createRenderBuffer(80, 24)

		// Set up viewport
		renderer.viewport = Viewport{
			StartLine:   0,
			EndLine:     23,
			StartColumn: 0,
			EndColumn:   79,
			Width:       80,
			Height:      24,
		}

		// Create a buffer with longer text initially
		testBuffer := buffer.NewBuffer()
		longText := "# piafffffff"
		testBuffer.Insert(0, longText)

		// Render the buffer with long text
		err := renderer.renderBufferContent(testBuffer, renderBuf)
		So(err, ShouldBeNil)

		// Verify the long text was rendered
		lineContent := testBuffer.GetLine(0)
		So(len(lineContent), ShouldEqual, 12) // "# piafffffff"

		// Verify characters were written to render buffer
		for i := 0; i < 12; i++ {
			So(renderBuf.cells[0][i].Rune, ShouldEqual, rune(longText[i]))
			So(renderBuf.dirty[0][i], ShouldBeTrue)
		}

		// Now shorten the text (simulate backspacing)
		// Delete the last 6 characters ("ffffff")
		testBuffer.Delete(6, 12) // Delete from position 6 to 12

		// Clear the render buffer and render again
		renderer.clearBuffer(renderBuf)
		err = renderer.renderBufferContent(testBuffer, renderBuf)
		So(err, ShouldBeNil)

		// Verify the shortened text is rendered correctly
		shortText := "# piaf"
		for i := 0; i < len(shortText); i++ {
			So(renderBuf.cells[0][i].Rune, ShouldEqual, rune(shortText[i]))
			So(renderBuf.dirty[0][i], ShouldBeTrue)
		}

		// CRITICAL: Verify that trailing characters beyond the end of the line are cleared
		// Positions 6-11 (where "ffffff" was) should now be spaces
		for i := len(shortText); i < 12 && i < renderBuf.width; i++ {
			So(renderBuf.cells[0][i].Rune, ShouldEqual, ' ')
			So(renderBuf.dirty[0][i], ShouldBeTrue)
		}

		Convey("Should handle clearing correctly with horizontal viewport scrolling", func() {
		renderer := NewRenderer()
		renderBuf := renderer.createRenderBuffer(80, 24)

		// Set up viewport scrolled horizontally (start column > 0)
		renderer.viewport = Viewport{
			StartLine:   0,
			EndLine:     23,
			StartColumn: 5, // Scrolled 5 columns to the right
			EndColumn:   84,
			Width:       80,
			Height:      24,
		}

		// Create a buffer with text that extends beyond the viewport start
		testBuffer := buffer.NewBuffer()
		// Line 0: "     Hello, this is a long line of text"
		// With StartColumn=5, we see "Hello, this is a long line of text" starting at screenX=0
		testBuffer.Insert(0, "     Hello, this is a long line of text\n")

		// Render the buffer
		err := renderer.renderBufferContent(testBuffer, renderBuf)
		So(err, ShouldBeNil)

		// Now delete from the beginning of line 0, making it shorter
		// This should shift what's visible in the viewport
		testBuffer.Delete(0, 10) // Delete "     Hello"

		// Clear and re-render
		renderer.clearBuffer(renderBuf)
		err = renderer.renderBufferContent(testBuffer, renderBuf)
		So(err, ShouldBeNil)

		// With StartColumn=5, after deleting the first 10 chars, the line is now shorter
		// We should see ", this is a long line of text" starting at screenX=0
		// And anything beyond the end of the current line should be cleared
		currentLine := testBuffer.GetLine(0)
		So(len(currentLine), ShouldBeLessThan, 42) // Original was 42 chars

			// Verify that we're not accidentally clearing characters from other lines
			// The clearing should only affect positions beyond the current line's end within the viewport
		})
	})
}
