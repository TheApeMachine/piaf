package input

import (
	"sync"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	. "github.com/smartystreets/goconvey/convey"
)

func TestInputHandler(t *testing.T) {
	Convey("InputHandler should provide lock-free input processing", t, func() {
		handler := NewInputHandler()
		defer handler.Stop()

		Convey("Should create handler with initialized components", func() {
			So(handler, ShouldNotBeNil)
			So(handler.keyTrie, ShouldNotBeNil)
			So(handler.inputQueue, ShouldNotBeNil)
			So(handler.eventPool, ShouldNotBeNil)
		})

		Convey("Should process input events with sub-millisecond latency", func() {
			// Create a test key event
			keyEvent := tcell.NewEventKey(tcell.KeyRune, 'a', tcell.ModNone)

			start := time.Now()
			err := handler.ProcessInput(keyEvent)
			duration := time.Since(start)

			So(err, ShouldBeNil)
			So(duration, ShouldBeLessThan, time.Millisecond)
		})

		Convey("Should handle concurrent input processing", func() {
			const numGoroutines = 100
			const eventsPerGoroutine = 10

			var wg sync.WaitGroup
			wg.Add(numGoroutines)

			start := time.Now()

			for i := 0; i < numGoroutines; i++ {
				go func(id int) {
					defer wg.Done()
					for j := 0; j < eventsPerGoroutine; j++ {
						keyEvent := tcell.NewEventKey(tcell.KeyRune, rune('a'+j%26), tcell.ModNone)
						handler.ProcessInput(keyEvent)
					}
				}(i)
			}

			wg.Wait()
			duration := time.Since(start)

			// Should handle 1000 events in under 10ms
			So(duration, ShouldBeLessThan, 10*time.Millisecond)
		})
	})
}

func TestKeyTrie(t *testing.T) {
	Convey("KeyTrie should provide O(1) key mapping lookup", t, func() {
		trie := NewKeyTrie()

		Convey("Should add and lookup single key mappings", func() {
			mapping := &KeyMapping{
				Sequence: []KeyPress{{Key: tcell.KeyRune, Rune: 'i', Modifiers: tcell.ModNone}},
				Action:   "insert_mode",
				Handler:  func() error { return nil },
			}

			trie.AddMapping(mapping)

			result := trie.LookupMapping(mapping.Sequence)
			So(result, ShouldNotBeNil)
			So(result.Action, ShouldEqual, "insert_mode")
		})

		Convey("Should handle multi-key sequences", func() {
			mapping := &KeyMapping{
				Sequence: []KeyPress{
					{Key: tcell.KeyRune, Rune: 'g', Modifiers: tcell.ModNone},
					{Key: tcell.KeyRune, Rune: 'g', Modifiers: tcell.ModNone},
				},
				Action:  "goto_top",
				Handler: func() error { return nil },
			}

			trie.AddMapping(mapping)

			result := trie.LookupMapping(mapping.Sequence)
			So(result, ShouldNotBeNil)
			So(result.Action, ShouldEqual, "goto_top")
		})

		Convey("Should return nil for non-existent mappings", func() {
			sequence := []KeyPress{{Key: tcell.KeyRune, Rune: 'z', Modifiers: tcell.ModNone}}
			result := trie.LookupMapping(sequence)
			So(result, ShouldBeNil)
		})

		Convey("Should optimize trie structure when compiled", func() {
			// Add several mappings
			mappings := []*KeyMapping{
				{
					Sequence: []KeyPress{{Key: tcell.KeyRune, Rune: 'i', Modifiers: tcell.ModNone}},
					Action:   "insert_mode",
				},
				{
					Sequence: []KeyPress{{Key: tcell.KeyRune, Rune: 'a', Modifiers: tcell.ModNone}},
					Action:   "append_mode",
				},
			}

			for _, mapping := range mappings {
				trie.AddMapping(mapping)
			}

			// Compile should not panic and should mark as compiled
			So(func() { trie.Compile() }, ShouldNotPanic)
			So(trie.compiled, ShouldBeTrue)
		})
	})
}

func TestLockFreeQueue(t *testing.T) {
	Convey("LockFreeQueue should provide thread-safe operations", t, func() {
		queue := NewLockFreeQueue()

		Convey("Should handle enqueue and dequeue operations", func() {
			event := &InputEvent{
				Type: KeyEvent,
				Key:  tcell.KeyRune,
				Rune: 'a',
			}

			// Queue should be empty initially
			result := queue.Dequeue()
			So(result, ShouldBeNil)

			// Enqueue and dequeue
			queue.Enqueue(event)
			result = queue.Dequeue()
			So(result, ShouldNotBeNil)
			So(result.Rune, ShouldEqual, 'a')
		})

		Convey("Should handle concurrent operations", func() {
			const numProducers = 50
			const numConsumers = 50
			const eventsPerProducer = 10

			var wg sync.WaitGroup
			wg.Add(numProducers + numConsumers)

			// Start producers
			for i := 0; i < numProducers; i++ {
				go func(id int) {
					defer wg.Done()
					for j := 0; j < eventsPerProducer; j++ {
						event := &InputEvent{
							Type: KeyEvent,
							Rune: rune('a' + (id*eventsPerProducer+j)%26),
						}
						queue.Enqueue(event)
					}
				}(i)
			}

			// Start consumers
			for i := 0; i < numConsumers; i++ {
				go func() {
					defer wg.Done()
					for {
						event := queue.Dequeue()
						if event != nil {
							// Simulate processing
							time.Sleep(time.Microsecond)
						} else {
							// No more events, yield briefly
							time.Sleep(100 * time.Microsecond)
							break
						}
					}
				}()
			}

			wg.Wait()
			// Test should complete without deadlocks or panics
		})
	})
}

func TestEventPool(t *testing.T) {
	Convey("EventPool should minimize allocations", t, func() {
		pool := NewEventPool()

		Convey("Should provide clean events from pool", func() {
			event := pool.GetEvent()
			So(event, ShouldNotBeNil)
			So(event.Type, ShouldEqual, KeyEvent)
			So(event.Key, ShouldEqual, tcell.KeyNUL)
			So(event.Rune, ShouldEqual, 0)
		})

		Convey("Should reuse events efficiently", func() {
			event1 := pool.GetEvent()
			event1.Rune = 'x'

			pool.PutEvent(event1)

			event2 := pool.GetEvent()
			// Should be reset when retrieved from pool
			So(event2.Rune, ShouldEqual, 0)
		})

		Convey("Should handle concurrent access", func() {
			const numGoroutines = 100
			var wg sync.WaitGroup
			wg.Add(numGoroutines)

			for i := 0; i < numGoroutines; i++ {
				go func() {
					defer wg.Done()
					event := pool.GetEvent()
					event.Rune = 'a'
					pool.PutEvent(event)
				}()
			}

			wg.Wait()
			// Should complete without panics
		})
	})
}

// Benchmark tests for performance validation
func BenchmarkInputProcessing(b *testing.B) {
	handler := NewInputHandler()
	defer handler.Stop()

	keyEvent := tcell.NewEventKey(tcell.KeyRune, 'a', tcell.ModNone)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		handler.ProcessInput(keyEvent)
	}
}

func BenchmarkKeyTrieLookup(b *testing.B) {
	trie := NewKeyTrie()

	// Add some mappings
	mapping := &KeyMapping{
		Sequence: []KeyPress{{Key: tcell.KeyRune, Rune: 'i', Modifiers: tcell.ModNone}},
		Action:   "insert_mode",
	}
	trie.AddMapping(mapping)
	trie.Compile()

	sequence := []KeyPress{{Key: tcell.KeyRune, Rune: 'i', Modifiers: tcell.ModNone}}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		trie.LookupMapping(sequence)
	}
}

func BenchmarkLockFreeQueue(b *testing.B) {
	queue := NewLockFreeQueue()
	event := &InputEvent{Type: KeyEvent, Rune: 'a'}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		queue.Enqueue(event)
		queue.Dequeue()
	}
}

func BenchmarkEventPool(b *testing.B) {
	pool := NewEventPool()

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		event := pool.GetEvent()
		pool.PutEvent(event)
	}
}

// Performance tests for custom key mapping system
func TestCustomKeyMappingPerformance(t *testing.T) {
	Convey("Custom key mapping system should meet performance targets", t, func() {
		handler := NewInputHandler()
		defer handler.Stop()

		Convey("Should load user mappings quickly", func() {
			// Create test user mappings
			userMappings := map[string]ConfigKeyMapping{
				"escape_insert": {From: "jk", To: "<Esc>", Mode: "insert", Silent: true},
				"save_file":     {From: "<C-s>", To: ":w<CR>", Mode: "normal", Silent: false},
				"quit_editor":   {From: "<C-q>", To: ":q<CR>", Mode: "normal", Silent: false},
				"goto_top":      {From: "gg", To: "1G", Mode: "normal", Silent: true},
				"goto_bottom":   {From: "G", To: "$G", Mode: "normal", Silent: true},
			}

			start := time.Now()
			err := handler.keyTrie.LoadUserMappings(userMappings)
			duration := time.Since(start)

			So(err, ShouldBeNil)
			So(duration, ShouldBeLessThan, time.Millisecond) // Should load in under 1ms
		})

		Convey("Should perform key lookup in O(1) time for single keys", func() {
			// Add test mappings
			userMappings := map[string]ConfigKeyMapping{
				"insert_mode": {From: "i", To: "insert", Mode: "normal", Silent: true},
				"append_mode": {From: "a", To: "append", Mode: "normal", Silent: true},
			}
			handler.keyTrie.LoadUserMappings(userMappings)
			handler.keyTrie.Compile()
			handler.SetCurrentMode("normal")

			sequence := []KeyPress{{Key: tcell.KeyRune, Rune: 'i', Modifiers: tcell.ModNone}}

			// Benchmark lookup performance
			start := time.Now()
			for i := 0; i < 1000; i++ {
				handler.keyTrie.LookupMappingForMode(sequence, "normal")
			}
			duration := time.Since(start)

			avgLookupTime := duration / 1000
			So(avgLookupTime, ShouldBeLessThan, 100*time.Nanosecond) // Sub-100ns per lookup
		})

		Convey("Should handle complex key sequences efficiently", func() {
			// Add multi-key sequence mappings
			userMappings := map[string]ConfigKeyMapping{
				"goto_top":    {From: "gg", To: "1G", Mode: "normal", Silent: true},
				"delete_word": {From: "dw", To: "delete_word", Mode: "normal", Silent: true},
				"change_word": {From: "cw", To: "change_word", Mode: "normal", Silent: true},
				"visual_line": {From: "V", To: "visual_line", Mode: "normal", Silent: true},
			}
			handler.keyTrie.LoadUserMappings(userMappings)
			handler.keyTrie.Compile()
			handler.SetCurrentMode("normal")

			// Test multi-key sequence lookup
			sequence := []KeyPress{
				{Key: tcell.KeyRune, Rune: 'g', Modifiers: tcell.ModNone},
				{Key: tcell.KeyRune, Rune: 'g', Modifiers: tcell.ModNone},
			}

			start := time.Now()
			for i := 0; i < 1000; i++ {
				handler.keyTrie.LookupMappingForMode(sequence, "normal")
			}
			duration := time.Since(start)

			avgLookupTime := duration / 1000
			So(avgLookupTime, ShouldBeLessThan, 500*time.Nanosecond) // Sub-500ns per complex lookup
		})

		Convey("Should resolve mapping conflicts efficiently", func() {
			// Create conflicting mappings
			userMappings := map[string]ConfigKeyMapping{
				"mapping1": {From: "jk", To: "escape1", Mode: "insert", Silent: true},
				"mapping2": {From: "jk", To: "escape2", Mode: "insert", Silent: false}, // Conflict
			}

			start := time.Now()
			err := handler.keyTrie.LoadUserMappings(userMappings)
			duration := time.Since(start)

			So(err, ShouldBeNil)                             // Should handle conflicts gracefully
			So(duration, ShouldBeLessThan, time.Millisecond) // Conflict resolution should be fast

			// Verify conflict tracking
			conflicts := handler.keyTrie.GetConflicts()
			So(len(conflicts), ShouldBeGreaterThan, 0)
		})

		Convey("Should handle mode-specific lookups efficiently", func() {
			// Add mode-specific mappings
			userMappings := map[string]ConfigKeyMapping{
				"normal_i": {From: "i", To: "insert", Mode: "normal", Silent: true},
				"insert_i": {From: "i", To: "type_i", Mode: "insert", Silent: true},
				"visual_i": {From: "i", To: "inner", Mode: "visual", Silent: true},
			}
			handler.keyTrie.LoadUserMappings(userMappings)
			handler.keyTrie.Compile()

			sequence := []KeyPress{{Key: tcell.KeyRune, Rune: 'i', Modifiers: tcell.ModNone}}

			// Test mode-specific lookup performance
			modes := []string{"normal", "insert", "visual"}

			start := time.Now()
			for _, mode := range modes {
				for i := 0; i < 1000; i++ {
					handler.keyTrie.LookupMappingForMode(sequence, mode)
				}
			}
			duration := time.Since(start)

			avgLookupTime := duration / (3 * 1000)
			So(avgLookupTime, ShouldBeLessThan, 150*time.Nanosecond) // Mode filtering should be fast
		})
	})
}

func TestKeyMappingConflictResolution(t *testing.T) {
	Convey("Key mapping conflict resolution should work correctly", t, func() {
		trie := NewKeyTrie()

		Convey("Should detect exact sequence conflicts", func() {
			mapping1 := &KeyMapping{
				Sequence: []KeyPress{{Key: tcell.KeyRune, Rune: 'j', Modifiers: tcell.ModNone}},
				Action:   "action1",
				Mode:     "insert",
				Priority: 50,
			}
			mapping2 := &KeyMapping{
				Sequence: []KeyPress{{Key: tcell.KeyRune, Rune: 'j', Modifiers: tcell.ModNone}},
				Action:   "action2",
				Mode:     "insert",
				Priority: 30, // Lower priority
			}

			err1 := trie.AddMapping(mapping1)
			So(err1, ShouldBeNil)

			err2 := trie.AddMapping(mapping2)
			So(err2, ShouldBeNil) // Should succeed but not replace higher priority mapping

			// Verify higher priority mapping is active
			result := trie.LookupMappingForMode(mapping1.Sequence, "insert")
			So(result, ShouldNotBeNil)
			So(result.Action, ShouldEqual, "action1")

			// Verify conflict is tracked
			conflicts := trie.GetConflicts()
			So(len(conflicts), ShouldBeGreaterThan, 0)
		})

		Convey("Should handle prefix sequences correctly", func() {
			mapping1 := &KeyMapping{
				Sequence: []KeyPress{{Key: tcell.KeyRune, Rune: 'g', Modifiers: tcell.ModNone}},
				Action:   "single_g",
				Mode:     "normal",
				Priority: 50,
			}
			mapping2 := &KeyMapping{
				Sequence: []KeyPress{
					{Key: tcell.KeyRune, Rune: 'g', Modifiers: tcell.ModNone},
					{Key: tcell.KeyRune, Rune: 'g', Modifiers: tcell.ModNone},
				},
				Action:   "double_g",
				Mode:     "normal",
				Priority: 50,
			}

			err1 := trie.AddMapping(mapping1)
			So(err1, ShouldBeNil)

			err2 := trie.AddMapping(mapping2)
			So(err2, ShouldBeNil) // Should allow prefix sequences like Vim does

			// Both mappings should be accessible
			result1 := trie.LookupMappingForMode(mapping1.Sequence, "normal")
			So(result1, ShouldNotBeNil)
			So(result1.Action, ShouldEqual, "single_g")

			result2 := trie.LookupMappingForMode(mapping2.Sequence, "normal")
			So(result2, ShouldNotBeNil)
			So(result2.Action, ShouldEqual, "double_g")
		})

		Convey("Should allow same sequence in different modes", func() {
			mapping1 := &KeyMapping{
				Sequence: []KeyPress{{Key: tcell.KeyRune, Rune: 'i', Modifiers: tcell.ModNone}},
				Action:   "insert_mode",
				Mode:     "normal",
				Priority: 50,
			}
			mapping2 := &KeyMapping{
				Sequence: []KeyPress{{Key: tcell.KeyRune, Rune: 'i', Modifiers: tcell.ModNone}},
				Action:   "type_i",
				Mode:     "insert",
				Priority: 50,
			}

			err1 := trie.AddMapping(mapping1)
			So(err1, ShouldBeNil)

			err2 := trie.AddMapping(mapping2)
			So(err2, ShouldBeNil) // Should succeed - different modes

			// Verify both mappings work in their respective modes
			result1 := trie.LookupMappingForMode(mapping1.Sequence, "normal")
			So(result1, ShouldNotBeNil)
			So(result1.Action, ShouldEqual, "insert_mode")

			result2 := trie.LookupMappingForMode(mapping2.Sequence, "insert")
			So(result2, ShouldNotBeNil)
			So(result2.Action, ShouldEqual, "type_i")
		})
	})
}

func TestKeySequenceParsing(t *testing.T) {
	Convey("Key sequence parsing should handle various formats", t, func() {
		trie := NewKeyTrie()

		Convey("Should parse simple character sequences", func() {
			sequence, err := trie.parseKeySequence("jk")
			So(err, ShouldBeNil)
			So(len(sequence), ShouldEqual, 2)
			So(sequence[0].Rune, ShouldEqual, 'j')
			So(sequence[1].Rune, ShouldEqual, 'k')
		})

		Convey("Should parse special keys", func() {
			sequence, err := trie.parseKeySequence("<Esc>")
			So(err, ShouldBeNil)
			So(len(sequence), ShouldEqual, 1)
			So(sequence[0].Key, ShouldEqual, tcell.KeyEscape)
		})

		Convey("Should parse modifier combinations", func() {
			sequence, err := trie.parseKeySequence("<C-s>")
			So(err, ShouldBeNil)
			So(len(sequence), ShouldEqual, 1)
			So(sequence[0].Modifiers, ShouldEqual, tcell.ModCtrl)
			So(sequence[0].Rune, ShouldEqual, 's')
		})

		Convey("Should parse complex sequences", func() {
			sequence, err := trie.parseKeySequence("g<C-g><Esc>")
			So(err, ShouldBeNil)
			So(len(sequence), ShouldEqual, 3)
			So(sequence[0].Rune, ShouldEqual, 'g')
			So(sequence[1].Modifiers, ShouldEqual, tcell.ModCtrl)
			So(sequence[2].Key, ShouldEqual, tcell.KeyEscape)
		})

		Convey("Should handle parsing errors gracefully", func() {
			_, err := trie.parseKeySequence("<invalid")
			So(err, ShouldNotBeNil)

			_, err = trie.parseKeySequence("")
			So(err, ShouldNotBeNil)
		})
	})
}

// Benchmark tests for key mapping performance
func BenchmarkUserMappingLoad(b *testing.B) {
	handler := NewInputHandler()
	defer handler.Stop()

	userMappings := map[string]ConfigKeyMapping{
		"escape_insert": {From: "jk", To: "<Esc>", Mode: "insert", Silent: true},
		"save_file":     {From: "<C-s>", To: ":w<CR>", Mode: "normal", Silent: false},
		"quit_editor":   {From: "<C-q>", To: ":q<CR>", Mode: "normal", Silent: false},
		"goto_top":      {From: "gg", To: "1G", Mode: "normal", Silent: true},
		"goto_bottom":   {From: "G", To: "$G", Mode: "normal", Silent: true},
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		handler.keyTrie.LoadUserMappings(userMappings)
	}
}

func BenchmarkModeSpecificLookup(b *testing.B) {
	handler := NewInputHandler()
	defer handler.Stop()

	userMappings := map[string]ConfigKeyMapping{
		"normal_i": {From: "i", To: "insert", Mode: "normal", Silent: true},
		"insert_i": {From: "i", To: "type_i", Mode: "insert", Silent: true},
		"visual_i": {From: "i", To: "inner", Mode: "visual", Silent: true},
	}
	handler.keyTrie.LoadUserMappings(userMappings)
	handler.keyTrie.Compile()

	sequence := []KeyPress{{Key: tcell.KeyRune, Rune: 'i', Modifiers: tcell.ModNone}}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		handler.keyTrie.LookupMappingForMode(sequence, "normal")
	}
}

func BenchmarkComplexSequenceLookup(b *testing.B) {
	handler := NewInputHandler()
	defer handler.Stop()

	userMappings := map[string]ConfigKeyMapping{
		"goto_top": {From: "gg", To: "1G", Mode: "normal", Silent: true},
	}
	handler.keyTrie.LoadUserMappings(userMappings)
	handler.keyTrie.Compile()

	sequence := []KeyPress{
		{Key: tcell.KeyRune, Rune: 'g', Modifiers: tcell.ModNone},
		{Key: tcell.KeyRune, Rune: 'g', Modifiers: tcell.ModNone},
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		handler.keyTrie.LookupMappingForMode(sequence, "normal")
	}
}

func BenchmarkConflictResolution(b *testing.B) {
	trie := NewKeyTrie()

	mapping := &KeyMapping{
		Sequence: []KeyPress{{Key: tcell.KeyRune, Rune: 'j', Modifiers: tcell.ModNone}},
		Action:   "test_action",
		Mode:     "insert",
		Priority: 50,
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		trie.AddMapping(mapping)
	}
}

func BenchmarkKeySequenceParsing(b *testing.B) {
	trie := NewKeyTrie()
	testSequences := []string{
		"jk",
		"<C-s>",
		"gg",
		"<Esc>",
		"<C-A-s>",
		"g<C-g><Esc>",
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for _, seq := range testSequences {
			trie.parseKeySequence(seq)
		}
	}
}
