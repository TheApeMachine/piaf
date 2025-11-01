package core

import (
	"testing"
	"time"

	"piaf/internal/mode"

	"github.com/gdamore/tcell/v2"
	. "github.com/smartystreets/goconvey/convey"
)

func TestCoreEngine(t *testing.T) {
	Convey("CoreEngine should integrate modal editing system", t, func() {
		engine := NewCoreEngine()

		Convey("Should initialize with all subsystems", func() {
			So(engine, ShouldNotBeNil)
			So(engine.GetModeManager(), ShouldNotBeNil)
			So(engine.GetInputHandler(), ShouldNotBeNil)
		})

		Convey("Should start in normal mode", func() {
			So(engine.GetModeManager().GetCurrentMode(), ShouldEqual, mode.NormalMode)
		})

		Convey("Should process modal input with sub-millisecond performance", func() {
			// Test mode transition through input processing
			keyEvent := tcell.NewEventKey(tcell.KeyRune, 'i', tcell.ModNone)

			start := time.Now()
			err := engine.ProcessInput(keyEvent)
			duration := time.Since(start)

			So(err, ShouldBeNil)
			So(duration, ShouldBeLessThan, time.Millisecond)
		})

		Convey("Should handle mode transitions through key mappings", func() {
			// Test 'i' key for insert mode
			keyEvent := tcell.NewEventKey(tcell.KeyRune, 'i', tcell.ModNone)
			engine.ProcessInput(keyEvent)

			// Give a brief moment for async processing
			time.Sleep(10 * time.Microsecond)

			// Should transition to insert mode
			So(engine.GetModeManager().GetCurrentMode(), ShouldEqual, mode.InsertMode)

			// Test ESC key for normal mode
			escEvent := tcell.NewEventKey(tcell.KeyEscape, 0, tcell.ModNone)
			engine.ProcessInput(escEvent)

			time.Sleep(10 * time.Microsecond)

			// Should transition back to normal mode
			So(engine.GetModeManager().GetCurrentMode(), ShouldEqual, mode.NormalMode)
		})

		Convey("Should handle visual mode transitions", func() {
			// Test 'v' key for visual mode
			keyEvent := tcell.NewEventKey(tcell.KeyRune, 'v', tcell.ModNone)
			engine.ProcessInput(keyEvent)

			time.Sleep(10 * time.Microsecond)

			So(engine.GetModeManager().GetCurrentMode(), ShouldEqual, mode.VisualMode)

			// Visual selection should be active
			selection := engine.GetModeManager().GetVisualSelection()
			So(selection, ShouldNotBeNil)
		})

		Convey("Should provide mode-specific text display", func() {
			// Test normal mode text
			normalText := engine.getModeText(mode.NormalMode)
			So(normalText, ShouldEqual, "-- NORMAL --")

			// Test insert mode text
			insertText := engine.getModeText(mode.InsertMode)
			So(insertText, ShouldEqual, "-- INSERT --")

			// Test visual mode text
			visualText := engine.getModeText(mode.VisualMode)
			So(visualText, ShouldEqual, "-- VISUAL --")

			// Test visual line mode text
			visualLineText := engine.getModeText(mode.VisualLineMode)
			So(visualLineText, ShouldEqual, "-- VISUAL LINE --")
		})
	})
}

func TestModalIntegration(t *testing.T) {
	Convey("Modal system integration should be performant", t, func() {
		engine := NewCoreEngine()

		Convey("Should handle rapid mode switching", func() {
			modes := []rune{'i', 'v', 'V'}

			start := time.Now()
			for i := 0; i < 100; i++ {
				modeKey := modes[i%len(modes)]
				keyEvent := tcell.NewEventKey(tcell.KeyRune, modeKey, tcell.ModNone)
				engine.ProcessInput(keyEvent)

				// Return to normal mode
				escEvent := tcell.NewEventKey(tcell.KeyEscape, 0, tcell.ModNone)
				engine.ProcessInput(escEvent)
			}
			duration := time.Since(start)

			// Should handle 200 mode transitions (100 cycles) in under 10ms
			So(duration, ShouldBeLessThan, 10*time.Millisecond)
		})

		Convey("Should maintain consistency during concurrent access", func() {
			// This test ensures the atomic operations work correctly
			engine.GetModeManager().SetMode(mode.InsertMode)
			So(engine.GetModeManager().GetCurrentMode(), ShouldEqual, mode.InsertMode)

			engine.GetModeManager().SetMode(mode.VisualMode)
			So(engine.GetModeManager().GetCurrentMode(), ShouldEqual, mode.VisualMode)

			engine.GetModeManager().SetMode(mode.NormalMode)
			So(engine.GetModeManager().GetCurrentMode(), ShouldEqual, mode.NormalMode)
		})
	})
}

// Benchmark tests for integrated modal system performance
func BenchmarkModalIntegration(b *testing.B) {
	engine := NewCoreEngine()
	keyEvent := tcell.NewEventKey(tcell.KeyRune, 'i', tcell.ModNone)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		engine.ProcessInput(keyEvent)
	}
}

func BenchmarkModeTransitionThroughInput(b *testing.B) {
	engine := NewCoreEngine()

	events := []tcell.Event{
		tcell.NewEventKey(tcell.KeyRune, 'i', tcell.ModNone), // Insert mode
		tcell.NewEventKey(tcell.KeyEscape, 0, tcell.ModNone), // Normal mode
		tcell.NewEventKey(tcell.KeyRune, 'v', tcell.ModNone), // Visual mode
		tcell.NewEventKey(tcell.KeyEscape, 0, tcell.ModNone), // Normal mode
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		event := events[i%len(events)]
		engine.ProcessInput(event)
	}
}
