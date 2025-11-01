package mode

import (
	"sync"
	"testing"
	"time"

	"piaf/internal/buffer"

	"github.com/gdamore/tcell/v2"
	. "github.com/smartystreets/goconvey/convey"
)

// mockBuffer is a simple mock buffer for testing
type mockBuffer struct {
	cursor buffer.CursorPosition
	lines  []string
}

func newMockBuffer() *mockBuffer {
	return &mockBuffer{
		cursor: buffer.CursorPosition{Line: 0, Column: 0, Offset: 0},
		lines:  []string{""},
	}
}

func (m *mockBuffer) GetCursor() buffer.CursorPosition {
	return m.cursor
}

func (m *mockBuffer) SetCursor(pos buffer.CursorPosition) {
	m.cursor = pos
}

func (m *mockBuffer) Insert(pos int64, text string) error {
	// Simple mock implementation
	return nil
}

func (m *mockBuffer) Delete(start, end int64) error {
	// Simple mock implementation
	return nil
}

func (m *mockBuffer) GetOffsetFromLineColumn(line, column int64) int64 {
	// Simple mock: assume fixed width
	return line*80 + column
}

func (m *mockBuffer) Length() int64 {
	total := int64(0)
	for _, line := range m.lines {
		total += int64(len(line)) + 1 // +1 for newline
	}
	return total
}

func (m *mockBuffer) LineCount() int64 {
	return int64(len(m.lines))
}

func (m *mockBuffer) GetLine(lineNum int64) string {
	if lineNum < 0 || lineNum >= int64(len(m.lines)) {
		return ""
	}
	return m.lines[lineNum]
}

func TestModeManager(t *testing.T) {
	Convey("ModeManager should provide fast mode transitions", t, func() {
		manager := NewModeManager()

		Convey("Should initialize in normal mode", func() {
			So(manager.GetCurrentMode(), ShouldEqual, NormalMode)
		})

		Convey("Should transition between modes with sub-0.1ms latency", func() {
			// Test Normal -> Insert transition
			start := time.Now()
			err := manager.SetMode(InsertMode)
			duration := time.Since(start)

			So(err, ShouldBeNil)
			So(manager.GetCurrentMode(), ShouldEqual, InsertMode)
			So(duration, ShouldBeLessThan, 100*time.Microsecond) // 0.1ms target

			// Test Insert -> Normal transition
			start = time.Now()
			err = manager.SetMode(NormalMode)
			duration = time.Since(start)

			So(err, ShouldBeNil)
			So(manager.GetCurrentMode(), ShouldEqual, NormalMode)
			So(duration, ShouldBeLessThan, 100*time.Microsecond) // 0.1ms target

			// Test Normal -> Visual transition
			start = time.Now()
			err = manager.SetMode(VisualMode)
			duration = time.Since(start)

			So(err, ShouldBeNil)
			So(manager.GetCurrentMode(), ShouldEqual, VisualMode)
			So(duration, ShouldBeLessThan, 100*time.Microsecond) // 0.1ms target

			// Test Visual -> Normal transition
			start = time.Now()
			err = manager.SetMode(NormalMode)
			duration = time.Since(start)

			So(err, ShouldBeNil)
			So(manager.GetCurrentMode(), ShouldEqual, NormalMode)
			So(duration, ShouldBeLessThan, 100*time.Microsecond) // 0.1ms target
		})

		Convey("Should handle concurrent mode transitions", func() {
			const numGoroutines = 100
			var wg sync.WaitGroup
			wg.Add(numGoroutines)

			start := time.Now()

			for i := 0; i < numGoroutines; i++ {
				go func(id int) {
					defer wg.Done()
					mode := EditMode(id % 4) // Cycle through all modes
					manager.SetMode(mode)
				}(i)
			}

			wg.Wait()
			duration := time.Since(start)

			// Should handle 100 concurrent transitions in under 1ms
			So(duration, ShouldBeLessThan, time.Millisecond)
		})

		Convey("Should provide mode-specific input handling", func() {
			mockBuf := newMockBuffer()

			// Test normal mode input handling
			manager.SetMode(NormalMode)
			handler := manager.GetInputHandler()
			So(handler, ShouldNotBeNil)

			start := time.Now()
			err := handler.HandleInput(tcell.NewEventKey(tcell.KeyRune, 'i', tcell.ModNone), mockBuf)
			duration := time.Since(start)

			So(err, ShouldBeNil)
			So(duration, ShouldBeLessThan, 100*time.Microsecond) // Sub-0.1ms input handling

			// Test insert mode input handling
			manager.SetMode(InsertMode)
			handler = manager.GetInputHandler()
			So(handler, ShouldNotBeNil)

			start = time.Now()
			err = handler.HandleInput(tcell.NewEventKey(tcell.KeyRune, 'a', tcell.ModNone), mockBuf)
			duration = time.Since(start)

			So(err, ShouldBeNil)
			So(duration, ShouldBeLessThan, 100*time.Microsecond) // Sub-0.1ms input handling
		})

		Convey("Should handle visual selection with real-time performance", func() {
			manager.SetMode(VisualMode)
			selection := manager.GetVisualSelection()
			So(selection, ShouldNotBeNil)

			// Test selection start
			start := time.Now()
			err := selection.SetStart(Position{Line: 0, Column: 0})
			duration := time.Since(start)

			So(err, ShouldBeNil)
			So(duration, ShouldBeLessThan, 50*time.Microsecond) // Real-time selection

			// Test selection update
			start = time.Now()
			err = selection.UpdateEnd(Position{Line: 0, Column: 10})
			duration = time.Since(start)

			So(err, ShouldBeNil)
			So(duration, ShouldBeLessThan, 50*time.Microsecond) // Real-time selection

			// Test selection highlighting
			start = time.Now()
			highlights := selection.GetHighlights()
			duration = time.Since(start)

			So(highlights, ShouldNotBeNil)
			So(duration, ShouldBeLessThan, 50*time.Microsecond) // Real-time highlighting
		})
	})
}

func TestModeTransitions(t *testing.T) {
	Convey("Mode transitions should be optimized for performance", t, func() {
		manager := NewModeManager()

		Convey("Should validate all possible mode transitions", func() {
			transitions := []struct {
				from EditMode
				to   EditMode
			}{
				{NormalMode, InsertMode},
				{NormalMode, VisualMode},
				{NormalMode, VisualLineMode},
				{InsertMode, NormalMode},
				{VisualMode, NormalMode},
				{VisualMode, InsertMode},
				{VisualLineMode, NormalMode},
				{VisualLineMode, InsertMode},
			}

			for _, transition := range transitions {
				manager.SetMode(transition.from)

				start := time.Now()
				err := manager.SetMode(transition.to)
				duration := time.Since(start)

				So(err, ShouldBeNil)
				So(manager.GetCurrentMode(), ShouldEqual, transition.to)
				So(duration, ShouldBeLessThan, 100*time.Microsecond) // 0.1ms target
			}
		})

		Convey("Should maintain transition state consistency", func() {
			manager.SetMode(NormalMode)
			So(manager.GetCurrentMode(), ShouldEqual, NormalMode)

			// Rapid transitions should maintain consistency
			for i := 0; i < 1000; i++ {
				mode := EditMode(i % 4)
				manager.SetMode(mode)
				So(manager.GetCurrentMode(), ShouldEqual, mode)
			}
		})
	})
}

func TestVisualSelection(t *testing.T) {
	Convey("Visual selection should provide real-time performance", t, func() {
		manager := NewModeManager()
		manager.SetMode(VisualMode)
		selection := manager.GetVisualSelection()

		Convey("Should handle rapid selection updates", func() {
			selection.SetStart(Position{Line: 0, Column: 0})

			start := time.Now()
			for i := 0; i < 1000; i++ {
				selection.UpdateEnd(Position{Line: 0, Column: i})
			}
			duration := time.Since(start)

			// Should handle 1000 updates in under 1ms
			So(duration, ShouldBeLessThan, time.Millisecond)
		})

		Convey("Should provide efficient highlight calculation", func() {
			selection.SetStart(Position{Line: 0, Column: 0})
			selection.UpdateEnd(Position{Line: 10, Column: 50})

			start := time.Now()
			highlights := selection.GetHighlights()
			duration := time.Since(start)

			So(highlights, ShouldNotBeNil)
			So(len(highlights), ShouldBeGreaterThan, 0)
			So(duration, ShouldBeLessThan, 50*time.Microsecond) // Real-time highlighting
		})

		Convey("Should handle large selections efficiently", func() {
			selection.SetStart(Position{Line: 0, Column: 0})
			selection.UpdateEnd(Position{Line: 1000, Column: 100})

			start := time.Now()
			highlights := selection.GetHighlights()
			duration := time.Since(start)

			So(highlights, ShouldNotBeNil)
			So(duration, ShouldBeLessThan, 100*time.Microsecond) // Even large selections should be fast
		})
	})
}

func TestModeMetrics(t *testing.T) {
	Convey("Mode manager should provide performance metrics", t, func() {
		manager := NewModeManager()

		Convey("Should track mode transitions", func() {
			initialMetrics := manager.GetMetrics()
			So(initialMetrics.TransitionCount, ShouldEqual, 0)

			manager.SetMode(InsertMode)
			manager.SetMode(NormalMode)
			manager.SetMode(VisualMode)

			finalMetrics := manager.GetMetrics()
			So(finalMetrics.TransitionCount, ShouldEqual, 3)
			So(finalMetrics.CurrentMode, ShouldEqual, VisualMode)
		})

		Convey("Should track input events", func() {
			mockBuf := newMockBuffer()
			manager.SetMode(NormalMode)
			handler := manager.GetInputHandler()

			initialMetrics := manager.GetMetrics()
			inputCount := initialMetrics.InputCount

			// Simulate input events
			for i := 0; i < 10; i++ {
				handler.HandleInput(tcell.NewEventKey(tcell.KeyRune, 'a', tcell.ModNone), mockBuf)
			}

			finalMetrics := manager.GetMetrics()
			So(finalMetrics.InputCount, ShouldEqual, inputCount+10)
		})
	})
}

// Benchmark tests for mode transition performance
func BenchmarkModeTransition(b *testing.B) {
	manager := NewModeManager()

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		mode := EditMode(i % 4)
		manager.SetMode(mode)
	}
}

func BenchmarkInputHandling(b *testing.B) {
	manager := NewModeManager()
	manager.SetMode(NormalMode)
	handler := manager.GetInputHandler()
	mockBuf := newMockBuffer()

	keyEvent := tcell.NewEventKey(tcell.KeyRune, 'i', tcell.ModNone)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		handler.HandleInput(keyEvent, mockBuf)
	}
}

func BenchmarkVisualSelection(b *testing.B) {
	manager := NewModeManager()
	manager.SetMode(VisualMode)
	selection := manager.GetVisualSelection()

	selection.SetStart(Position{Line: 0, Column: 0})

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		selection.UpdateEnd(Position{Line: 0, Column: i % 100})
	}
}

func BenchmarkVisualHighlighting(b *testing.B) {
	manager := NewModeManager()
	manager.SetMode(VisualMode)
	selection := manager.GetVisualSelection()

	selection.SetStart(Position{Line: 0, Column: 0})
	selection.UpdateEnd(Position{Line: 10, Column: 50})

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		selection.GetHighlights()
	}
}

func BenchmarkModeMetrics(b *testing.B) {
	manager := NewModeManager()

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		manager.GetMetrics()
	}
}

func BenchmarkHighlightPool(b *testing.B) {
	pool := NewHighlightPool(100)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		highlight := pool.Get()
		highlight.Start = Position{Line: 0, Column: 0}
		highlight.End = Position{Line: 1, Column: 10}
		if i%100 == 0 {
			pool.Reset()
		}
	}
}
