package input

import (
	"fmt"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	. "github.com/smartystreets/goconvey/convey"
)

// BenchmarkKeyLookupPerformance benchmarks key lookup performance for single keys
func BenchmarkKeyLookupPerformance(b *testing.B) {
	handler := NewInputHandler()
	defer handler.Stop()

	// Add common key mappings
	userMappings := map[string]ConfigKeyMapping{
		"insert_mode":   {From: "i", To: "insert", Mode: "normal", Silent: true},
		"append_mode":   {From: "a", To: "append", Mode: "normal", Silent: true},
		"visual_mode":   {From: "v", To: "visual", Mode: "normal", Silent: true},
		"delete_char":   {From: "x", To: "delete", Mode: "normal", Silent: true},
		"undo":          {From: "u", To: "undo", Mode: "normal", Silent: true},
		"redo":          {From: "<C-r>", To: "redo", Mode: "normal", Silent: true},
		"save_file":     {From: "<C-s>", To: ":w<CR>", Mode: "normal", Silent: false},
		"quit_editor":   {From: "<C-q>", To: ":q<CR>", Mode: "normal", Silent: false},
		"escape_insert": {From: "jk", To: "<Esc>", Mode: "insert", Silent: true},
		"type_j":        {From: "j", To: "j", Mode: "insert", Silent: true},
	}

	handler.keyTrie.LoadUserMappings(userMappings)
	handler.keyTrie.Compile()
	handler.SetCurrentMode("normal")

	sequence := []KeyPress{{Key: tcell.KeyRune, Rune: 'i', Modifiers: tcell.ModNone}}

	b.ResetTimer()
	b.ReportAllocs()

	for i := 0; i < b.N; i++ {
		handler.keyTrie.LookupMappingForMode(sequence, "normal")
	}
}

// BenchmarkComplexSequenceLookupPerformance benchmarks multi-key sequence lookup performance
func BenchmarkComplexSequenceLookupPerformance(b *testing.B) {
	handler := NewInputHandler()
	defer handler.Stop()

	// Add complex multi-key sequences
	userMappings := map[string]ConfigKeyMapping{
		"goto_top":      {From: "gg", To: "1G", Mode: "normal", Silent: true},
		"goto_bottom":   {From: "G", To: "$G", Mode: "normal", Silent: true},
		"delete_word":   {From: "dw", To: "delete_word", Mode: "normal", Silent: true},
		"change_word":   {From: "cw", To: "change_word", Mode: "normal", Silent: true},
		"delete_line":   {From: "dd", To: "delete_line", Mode: "normal", Silent: true},
		"change_line":   {From: "cc", To: "change_line", Mode: "normal", Silent: true},
		"yank_word":     {From: "yw", To: "yank_word", Mode: "normal", Silent: true},
		"yank_line":     {From: "yy", To: "yank_line", Mode: "normal", Silent: true},
		"escape_insert": {From: "jk", To: "<Esc>", Mode: "insert", Silent: true},
		"escape_alt":    {From: "kj", To: "<Esc>", Mode: "insert", Silent: true},
	}

	handler.keyTrie.LoadUserMappings(userMappings)
	handler.keyTrie.Compile()
	handler.SetCurrentMode("normal")

	// Test multi-key sequence
	sequence := []KeyPress{
		{Key: tcell.KeyRune, Rune: 'g', Modifiers: tcell.ModNone},
		{Key: tcell.KeyRune, Rune: 'g', Modifiers: tcell.ModNone},
	}

	b.ResetTimer()
	b.ReportAllocs()

	for i := 0; i < b.N; i++ {
		handler.keyTrie.LookupMappingForMode(sequence, "normal")
	}
}

// BenchmarkConflictResolutionPerformance benchmarks mapping conflict resolution performance
func BenchmarkConflictResolutionPerformance(b *testing.B) {
	trie := NewKeyTrie()

	// Create mappings that will conflict
	baseMapping := &KeyMapping{
		Sequence: []KeyPress{{Key: tcell.KeyRune, Rune: 'j', Modifiers: tcell.ModNone}},
		Action:   "base_action",
		Mode:     "insert",
		Priority: 50,
	}

	b.ResetTimer()
	b.ReportAllocs()

	for i := 0; i < b.N; i++ {
		// Create conflicting mapping with different priority
		conflictMapping := &KeyMapping{
			Sequence: []KeyPress{{Key: tcell.KeyRune, Rune: 'j', Modifiers: tcell.ModNone}},
			Action:   fmt.Sprintf("conflict_action_%d", i),
			Mode:     "insert",
			Priority: 30 + (i % 40), // Varying priorities
		}

		trie.AddMapping(baseMapping)
		trie.AddMapping(conflictMapping)
	}
}

// BenchmarkModeSpecificLookupPerformance benchmarks mode-specific key lookup performance
func BenchmarkModeSpecificLookupPerformance(b *testing.B) {
	handler := NewInputHandler()
	defer handler.Stop()

	// Add mode-specific mappings for the same key
	userMappings := map[string]ConfigKeyMapping{
		"normal_i": {From: "i", To: "insert", Mode: "normal", Silent: true},
		"insert_i": {From: "i", To: "type_i", Mode: "insert", Silent: true},
		"visual_i": {From: "i", To: "inner", Mode: "visual", Silent: true},
		"normal_j": {From: "j", To: "down", Mode: "normal", Silent: true},
		"insert_j": {From: "j", To: "type_j", Mode: "insert", Silent: true},
		"visual_j": {From: "j", To: "down_visual", Mode: "visual", Silent: true},
	}

	handler.keyTrie.LoadUserMappings(userMappings)
	handler.keyTrie.Compile()

	sequence := []KeyPress{{Key: tcell.KeyRune, Rune: 'i', Modifiers: tcell.ModNone}}
	modes := []string{"normal", "insert", "visual"}

	b.ResetTimer()
	b.ReportAllocs()

	for i := 0; i < b.N; i++ {
		mode := modes[i%len(modes)]
		handler.keyTrie.LookupMappingForMode(sequence, mode)
	}
}

// BenchmarkKeyMappingLoadPerformance benchmarks loading user key mappings
func BenchmarkKeyMappingLoadPerformance(b *testing.B) {
	handler := NewInputHandler()
	defer handler.Stop()

	// Create a realistic set of user mappings
	userMappings := map[string]ConfigKeyMapping{
		"escape_insert":    {From: "jk", To: "<Esc>", Mode: "insert", Silent: true},
		"escape_alt":       {From: "kj", To: "<Esc>", Mode: "insert", Silent: true},
		"save_file":        {From: "<C-s>", To: ":w<CR>", Mode: "normal", Silent: false},
		"quit_editor":      {From: "<C-q>", To: ":q<CR>", Mode: "normal", Silent: false},
		"goto_top":         {From: "gg", To: "1G", Mode: "normal", Silent: true},
		"goto_bottom":      {From: "G", To: "$G", Mode: "normal", Silent: true},
		"delete_word":      {From: "dw", To: "delete_word", Mode: "normal", Silent: true},
		"change_word":      {From: "cw", To: "change_word", Mode: "normal", Silent: true},
		"delete_line":      {From: "dd", To: "delete_line", Mode: "normal", Silent: true},
		"change_line":      {From: "cc", To: "change_line", Mode: "normal", Silent: true},
		"yank_word":        {From: "yw", To: "yank_word", Mode: "normal", Silent: true},
		"yank_line":        {From: "yy", To: "yank_line", Mode: "normal", Silent: true},
		"visual_line":      {From: "V", To: "visual_line", Mode: "normal", Silent: true},
		"visual_block":     {From: "<C-v>", To: "visual_block", Mode: "normal", Silent: true},
		"paste_after":      {From: "p", To: "paste_after", Mode: "normal", Silent: true},
		"paste_before":     {From: "P", To: "paste_before", Mode: "normal", Silent: true},
		"find_char":        {From: "f", To: "find_char", Mode: "normal", Silent: true},
		"find_char_back":   {From: "F", To: "find_char_back", Mode: "normal", Silent: true},
		"repeat_find":      {From: ";", To: "repeat_find", Mode: "normal", Silent: true},
		"repeat_find_back": {From: ",", To: "repeat_find_back", Mode: "normal", Silent: true},
	}

	b.ResetTimer()
	b.ReportAllocs()

	for i := 0; i < b.N; i++ {
		handler.keyTrie.LoadUserMappings(userMappings)
	}
}

// BenchmarkTrieCompilation benchmarks trie compilation performance
func BenchmarkTrieCompilation(b *testing.B) {
	handler := NewInputHandler()
	defer handler.Stop()

	// Add many mappings to make compilation more expensive
	userMappings := make(map[string]ConfigKeyMapping)

	// Generate mappings for all printable ASCII characters
	for i := 32; i < 127; i++ {
		char := rune(i)
		userMappings[fmt.Sprintf("normal_%c", char)] = ConfigKeyMapping{
			From: string(char), To: fmt.Sprintf("action_%c", char), Mode: "normal", Silent: true,
		}
		userMappings[fmt.Sprintf("insert_%c", char)] = ConfigKeyMapping{
			From: string(char), To: fmt.Sprintf("type_%c", char), Mode: "insert", Silent: true,
		}
	}

	// Add some multi-key sequences
	sequences := []string{"gg", "dd", "cc", "yy", "jk", "kj", "dw", "cw", "yw"}
	for i, seq := range sequences {
		userMappings[fmt.Sprintf("seq_%d", i)] = ConfigKeyMapping{
			From: seq, To: fmt.Sprintf("action_%s", seq), Mode: "normal", Silent: true,
		}
	}

	handler.keyTrie.LoadUserMappings(userMappings)

	b.ResetTimer()
	b.ReportAllocs()

	for i := 0; i < b.N; i++ {
		handler.keyTrie.Compile()
	}
}

// TestKeyMappingPerformanceTargets tests that key mapping meets performance targets
func TestKeyMappingPerformanceTargets(t *testing.T) {
	Convey("Key mapping system should meet performance targets", t, func() {
		handler := NewInputHandler()
		defer handler.Stop()

		Convey("Single key lookup should be sub-100ns", func() {
			userMappings := map[string]ConfigKeyMapping{
				"insert_mode": {From: "i", To: "insert", Mode: "normal", Silent: true},
				"append_mode": {From: "a", To: "append", Mode: "normal", Silent: true},
				"visual_mode": {From: "v", To: "visual", Mode: "normal", Silent: true},
			}
			handler.keyTrie.LoadUserMappings(userMappings)
			handler.keyTrie.Compile()
			handler.SetCurrentMode("normal")

			sequence := []KeyPress{{Key: tcell.KeyRune, Rune: 'i', Modifiers: tcell.ModNone}}

			// Warm up
			for i := 0; i < 100; i++ {
				handler.keyTrie.LookupMappingForMode(sequence, "normal")
			}

			// Measure performance
			start := time.Now()
			for i := 0; i < 1000; i++ {
				handler.keyTrie.LookupMappingForMode(sequence, "normal")
			}
			duration := time.Since(start)

			avgLookupTime := duration / 1000
			So(avgLookupTime, ShouldBeLessThan, 100*time.Nanosecond)
		})

		Convey("Complex sequence lookup should be sub-500ns", func() {
			userMappings := map[string]ConfigKeyMapping{
				"goto_top":    {From: "gg", To: "1G", Mode: "normal", Silent: true},
				"delete_word": {From: "dw", To: "delete_word", Mode: "normal", Silent: true},
				"change_word": {From: "cw", To: "change_word", Mode: "normal", Silent: true},
			}
			handler.keyTrie.LoadUserMappings(userMappings)
			handler.keyTrie.Compile()
			handler.SetCurrentMode("normal")

			sequence := []KeyPress{
				{Key: tcell.KeyRune, Rune: 'g', Modifiers: tcell.ModNone},
				{Key: tcell.KeyRune, Rune: 'g', Modifiers: tcell.ModNone},
			}

			// Warm up
			for i := 0; i < 100; i++ {
				handler.keyTrie.LookupMappingForMode(sequence, "normal")
			}

			// Measure performance
			start := time.Now()
			for i := 0; i < 1000; i++ {
				handler.keyTrie.LookupMappingForMode(sequence, "normal")
			}
			duration := time.Since(start)

			avgLookupTime := duration / 1000
			So(avgLookupTime, ShouldBeLessThan, 500*time.Nanosecond)
		})

		Convey("User mapping load should be sub-1ms", func() {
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
			So(duration, ShouldBeLessThan, time.Millisecond)
		})

		Convey("Conflict resolution should be efficient", func() {
			trie := NewKeyTrie()

			// Create conflicting mappings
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
				Priority: 30,
			}

			start := time.Now()
			err1 := trie.AddMapping(mapping1)
			err2 := trie.AddMapping(mapping2)
			duration := time.Since(start)

			So(err1, ShouldBeNil)
			So(err2, ShouldBeNil)
			So(duration, ShouldBeLessThan, 100*time.Microsecond) // Conflict resolution should be very fast

			// Verify conflict tracking works
			conflicts := trie.GetConflicts()
			So(len(conflicts), ShouldBeGreaterThan, 0)
		})

		Convey("Mode-specific lookup should be fast", func() {
			userMappings := map[string]ConfigKeyMapping{
				"normal_i": {From: "i", To: "insert", Mode: "normal", Silent: true},
				"insert_i": {From: "i", To: "type_i", Mode: "insert", Silent: true},
				"visual_i": {From: "i", To: "inner", Mode: "visual", Silent: true},
			}
			handler.keyTrie.LoadUserMappings(userMappings)
			handler.keyTrie.Compile()

			sequence := []KeyPress{{Key: tcell.KeyRune, Rune: 'i', Modifiers: tcell.ModNone}}
			modes := []string{"normal", "insert", "visual"}

			// Warm up
			for _, mode := range modes {
				for i := 0; i < 100; i++ {
					handler.keyTrie.LookupMappingForMode(sequence, mode)
				}
			}

			// Measure performance
			start := time.Now()
			for _, mode := range modes {
				for i := 0; i < 1000; i++ {
					handler.keyTrie.LookupMappingForMode(sequence, mode)
				}
			}
			duration := time.Since(start)

			avgLookupTime := duration / (3 * 1000)
			So(avgLookupTime, ShouldBeLessThan, 150*time.Nanosecond)
		})
	})
}

// TestComplexKeySequenceHandling tests complex key sequence scenarios
func TestComplexKeySequenceHandling(t *testing.T) {
	Convey("Complex key sequence handling should work correctly", t, func() {
		handler := NewInputHandler()
		defer handler.Stop()

		Convey("Should handle prefix sequences correctly", func() {
			userMappings := map[string]ConfigKeyMapping{
				"single_g": {From: "g", To: "single_g_action", Mode: "normal", Silent: true},
				"double_g": {From: "gg", To: "double_g_action", Mode: "normal", Silent: true},
				"triple_g": {From: "ggg", To: "triple_g_action", Mode: "normal", Silent: true},
			}
			handler.keyTrie.LoadUserMappings(userMappings)
			handler.keyTrie.Compile()
			handler.SetCurrentMode("normal")

			// Test single 'g'
			seq1 := []KeyPress{{Key: tcell.KeyRune, Rune: 'g', Modifiers: tcell.ModNone}}
			result1 := handler.keyTrie.LookupMappingForMode(seq1, "normal")
			So(result1, ShouldNotBeNil)
			So(result1.Action, ShouldEqual, "single_g_action")

			// Test double 'gg'
			seq2 := []KeyPress{
				{Key: tcell.KeyRune, Rune: 'g', Modifiers: tcell.ModNone},
				{Key: tcell.KeyRune, Rune: 'g', Modifiers: tcell.ModNone},
			}
			result2 := handler.keyTrie.LookupMappingForMode(seq2, "normal")
			So(result2, ShouldNotBeNil)
			So(result2.Action, ShouldEqual, "double_g_action")

			// Test triple 'ggg'
			seq3 := []KeyPress{
				{Key: tcell.KeyRune, Rune: 'g', Modifiers: tcell.ModNone},
				{Key: tcell.KeyRune, Rune: 'g', Modifiers: tcell.ModNone},
				{Key: tcell.KeyRune, Rune: 'g', Modifiers: tcell.ModNone},
			}
			result3 := handler.keyTrie.LookupMappingForMode(seq3, "normal")
			So(result3, ShouldNotBeNil)
			So(result3.Action, ShouldEqual, "triple_g_action")
		})

		Convey("Should handle modifier key combinations", func() {
			userMappings := map[string]ConfigKeyMapping{
				"ctrl_s":       {From: "<C-s>", To: "save", Mode: "normal", Silent: false},
				"ctrl_alt_s":   {From: "<C-A-s>", To: "save_as", Mode: "normal", Silent: false},
				"shift_ctrl_s": {From: "<S-C-s>", To: "save_all", Mode: "normal", Silent: false},
			}
			handler.keyTrie.LoadUserMappings(userMappings)
			handler.keyTrie.Compile()
			handler.SetCurrentMode("normal")

			// Test Ctrl+S
			seq1 := []KeyPress{{Key: tcell.KeyRune, Rune: 's', Modifiers: tcell.ModCtrl}}
			result1 := handler.keyTrie.LookupMappingForMode(seq1, "normal")
			So(result1, ShouldNotBeNil)
			So(result1.Action, ShouldEqual, "save")

			// Test Ctrl+Alt+S
			seq2 := []KeyPress{{Key: tcell.KeyRune, Rune: 's', Modifiers: tcell.ModCtrl | tcell.ModAlt}}
			result2 := handler.keyTrie.LookupMappingForMode(seq2, "normal")
			So(result2, ShouldNotBeNil)
			So(result2.Action, ShouldEqual, "save_as")
		})

		Convey("Should handle mixed character and special key sequences", func() {
			userMappings := map[string]ConfigKeyMapping{
				"leader_w": {From: "<Space>w", To: "window_command", Mode: "normal", Silent: true},
				"g_ctrl_g": {From: "g<C-g>", To: "file_info", Mode: "normal", Silent: true},
				"esc_seq":  {From: "g<Esc>", To: "cancel_g", Mode: "normal", Silent: true},
			}
			handler.keyTrie.LoadUserMappings(userMappings)
			handler.keyTrie.Compile()
			handler.SetCurrentMode("normal")

			// Test space + w
			seq1 := []KeyPress{
				{Key: tcell.KeyRune, Rune: ' ', Modifiers: tcell.ModNone},
				{Key: tcell.KeyRune, Rune: 'w', Modifiers: tcell.ModNone},
			}
			result1 := handler.keyTrie.LookupMappingForMode(seq1, "normal")
			So(result1, ShouldNotBeNil)
			So(result1.Action, ShouldEqual, "window_command")

			// Test g + Ctrl+G
			seq2 := []KeyPress{
				{Key: tcell.KeyRune, Rune: 'g', Modifiers: tcell.ModNone},
				{Key: tcell.KeyRune, Rune: 'g', Modifiers: tcell.ModCtrl},
			}
			result2 := handler.keyTrie.LookupMappingForMode(seq2, "normal")
			So(result2, ShouldNotBeNil)
			So(result2.Action, ShouldEqual, "file_info")
		})
	})
}

// TestMappingConflictResolution tests mapping conflict resolution scenarios
func TestMappingConflictResolution(t *testing.T) {
	Convey("Mapping conflict resolution should work correctly", t, func() {
		trie := NewKeyTrie()

		Convey("Should prioritize higher priority mappings", func() {
			mapping1 := &KeyMapping{
				Sequence: []KeyPress{{Key: tcell.KeyRune, Rune: 'j', Modifiers: tcell.ModNone}},
				Action:   "low_priority",
				Mode:     "insert",
				Priority: 30,
			}
			mapping2 := &KeyMapping{
				Sequence: []KeyPress{{Key: tcell.KeyRune, Rune: 'j', Modifiers: tcell.ModNone}},
				Action:   "high_priority",
				Mode:     "insert",
				Priority: 70,
			}

			err1 := trie.AddMapping(mapping1)
			So(err1, ShouldBeNil)

			err2 := trie.AddMapping(mapping2)
			So(err2, ShouldBeNil)

			// Higher priority mapping should be active
			result := trie.LookupMappingForMode(mapping1.Sequence, "insert")
			So(result, ShouldNotBeNil)
			So(result.Action, ShouldEqual, "high_priority")

			// Conflict should be tracked
			conflicts := trie.GetConflicts()
			So(len(conflicts), ShouldBeGreaterThan, 0)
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
			So(err2, ShouldBeNil)

			// Both mappings should work in their respective modes
			result1 := trie.LookupMappingForMode(mapping1.Sequence, "normal")
			So(result1, ShouldNotBeNil)
			So(result1.Action, ShouldEqual, "insert_mode")

			result2 := trie.LookupMappingForMode(mapping2.Sequence, "insert")
			So(result2, ShouldNotBeNil)
			So(result2.Action, ShouldEqual, "type_i")
		})

		Convey("Should handle user-defined vs built-in priority", func() {
			builtinMapping := &KeyMapping{
				Sequence:    []KeyPress{{Key: tcell.KeyRune, Rune: 'j', Modifiers: tcell.ModNone}},
				Action:      "builtin_action",
				Mode:        "insert",
				Priority:    10, // Built-in priority
				UserDefined: false,
			}
			userMapping := &KeyMapping{
				Sequence:    []KeyPress{{Key: tcell.KeyRune, Rune: 'j', Modifiers: tcell.ModNone}},
				Action:      "user_action",
				Mode:        "insert",
				Priority:    100, // User-defined priority
				UserDefined: true,
			}

			err1 := trie.AddMapping(builtinMapping)
			So(err1, ShouldBeNil)

			err2 := trie.AddMapping(userMapping)
			So(err2, ShouldBeNil)

			// User mapping should override built-in
			result := trie.LookupMappingForMode(userMapping.Sequence, "insert")
			So(result, ShouldNotBeNil)
			So(result.Action, ShouldEqual, "user_action")
		})

		Convey("Should track conflicts for debugging", func() {
			mapping1 := &KeyMapping{
				Sequence: []KeyPress{{Key: tcell.KeyRune, Rune: 'x', Modifiers: tcell.ModNone}},
				Action:   "action1",
				Mode:     "normal",
				Priority: 50,
			}
			mapping2 := &KeyMapping{
				Sequence: []KeyPress{{Key: tcell.KeyRune, Rune: 'x', Modifiers: tcell.ModNone}},
				Action:   "action2",
				Mode:     "normal",
				Priority: 30,
			}

			trie.AddMapping(mapping1)
			trie.AddMapping(mapping2)

			conflicts := trie.GetConflicts()
			So(len(conflicts), ShouldBeGreaterThan, 0)

			// Should be able to get user mappings
			userMappings := trie.GetUserMappings()
			So(userMappings, ShouldNotBeNil)
		})
	})
}
