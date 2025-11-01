package input

import (
	"sync"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	. "github.com/smartystreets/goconvey/convey"
)

// BenchmarkOptimizedInputHandler benchmarks the optimized input handler
func BenchmarkOptimizedInputHandler(b *testing.B) {
	handler := NewOptimizedInputHandler()

	// Set up common key mappings
	userMappings := map[string]ConfigKeyMapping{
		"insert_mode": {From: "i", To: "insert", Mode: "normal", Silent: true},
		"append_mode": {From: "a", To: "append", Mode: "normal", Silent: true},
		"visual_mode": {From: "v", To: "visual", Mode: "normal", Silent: true},
		"escape_seq":  {From: "jk", To: "<Esc>", Mode: "insert", Silent: true},
	}

	handler.keyTrie.LoadUserMappings(userMappings)
	handler.keyTrie.Compile()
	handler.SetCurrentMode("normal")

	// Warmup cache
	commonKeys := []KeyPress{
		{Key: tcell.KeyRune, Rune: 'i', Modifiers: tcell.ModNone},
		{Key: tcell.KeyRune, Rune: 'a', Modifiers: tcell.ModNone},
		{Key: tcell.KeyRune, Rune: 'v', Modifiers: tcell.ModNone},
	}
	handler.WarmupCache(commonKeys, []string{"normal", "insert", "visual"})

	b.Run("OptimizedSingleKeyLookup", func(b *testing.B) {
		sequence := []KeyPress{{Key: tcell.KeyRune, Rune: 'i', Modifiers: tcell.ModNone}}

		b.ResetTimer()
		b.ReportAllocs()

		for i := 0; i < b.N; i++ {
			handler.OptimizedLookupMapping(sequence, "normal")
		}
	})

	b.Run("RegularSingleKeyLookup", func(b *testing.B) {
		sequence := []KeyPress{{Key: tcell.KeyRune, Rune: 'i', Modifiers: tcell.ModNone}}

		b.ResetTimer()
		b.ReportAllocs()

		for i := 0; i < b.N; i++ {
			handler.keyTrie.LookupMappingForMode(sequence, "normal")
		}
	})

	b.Run("ConcurrentOptimizedLookup", func(b *testing.B) {
		sequence := []KeyPress{{Key: tcell.KeyRune, Rune: 'i', Modifiers: tcell.ModNone}}

		b.ResetTimer()
		b.RunParallel(func(pb *testing.PB) {
			for pb.Next() {
				handler.OptimizedLookupMapping(sequence, "normal")
			}
		})
	})
}

// TestOptimizedInputHandlerPerformance validates performance targets
func TestOptimizedInputHandlerPerformance(t *testing.T) {
	Convey("Optimized input handler should meet performance targets", t, func() {
		handler := NewOptimizedInputHandler()

		// Set up test mappings
		userMappings := map[string]ConfigKeyMapping{
			"insert_mode": {From: "i", To: "insert", Mode: "normal", Silent: true},
			"append_mode": {From: "a", To: "append", Mode: "normal", Silent: true},
		}

		handler.keyTrie.LoadUserMappings(userMappings)
		handler.keyTrie.Compile()
		handler.SetCurrentMode("normal")

		Convey("Fast path lookup should be under 50ns", func() {
			sequence := []KeyPress{{Key: tcell.KeyRune, Rune: 'i', Modifiers: tcell.ModNone}}

			// Warmup
			for i := 0; i < 100; i++ {
				handler.OptimizedLookupMapping(sequence, "normal")
			}

			start := time.Now()
			for i := 0; i < 1000; i++ {
				handler.OptimizedLookupMapping(sequence, "normal")
			}
			duration := time.Since(start)

			avgTime := duration / 1000
			So(avgTime, ShouldBeLessThan, 50*time.Nanosecond)
		})

		Convey("Cache hit rate should be high for repeated lookups", func() {
			sequence := []KeyPress{{Key: tcell.KeyRune, Rune: 'i', Modifiers: tcell.ModNone}}

			// Perform many lookups
			for i := 0; i < 1000; i++ {
				handler.OptimizedLookupMapping(sequence, "normal")
			}

			metrics := handler.GetOptimizedMetrics()
			fastPathRate := metrics["fast_path_rate"].(float64)

			So(fastPathRate, ShouldBeGreaterThan, 0.9) // 90% cache hit rate
		})

		Convey("Concurrent access should be thread-safe", func() {
			sequence := []KeyPress{{Key: tcell.KeyRune, Rune: 'i', Modifiers: tcell.ModNone}}

			var wg sync.WaitGroup
			numGoroutines := 10
			wg.Add(numGoroutines)

			start := time.Now()
			for i := 0; i < numGoroutines; i++ {
				go func() {
					defer wg.Done()
					for j := 0; j < 100; j++ {
						handler.OptimizedLookupMapping(sequence, "normal")
					}
				}()
			}

			wg.Wait()
			duration := time.Since(start)

			// Should complete without deadlocks in reasonable time
			So(duration, ShouldBeLessThan, 100*time.Millisecond)
		})
	})
}

// BenchmarkMemoryEfficiency tests memory usage patterns
func BenchmarkMemoryEfficiency(b *testing.B) {
	handler := NewOptimizedInputHandler()

	userMappings := map[string]ConfigKeyMapping{
		"insert_mode": {From: "i", To: "insert", Mode: "normal", Silent: true},
	}

	handler.keyTrie.LoadUserMappings(userMappings)
	handler.keyTrie.Compile()

	b.Run("MemoryUsagePattern", func(b *testing.B) {
		sequence := []KeyPress{{Key: tcell.KeyRune, Rune: 'i', Modifiers: tcell.ModNone}}

		b.ReportAllocs()
		b.ResetTimer()

		for i := 0; i < b.N; i++ {
			handler.OptimizedLookupMapping(sequence, "normal")
		}
	})
}

// TestCacheManagement tests cache behavior
func TestCacheManagement(t *testing.T) {
	Convey("Cache management should work correctly", t, func() {
		handler := NewOptimizedInputHandler()

		userMappings := map[string]ConfigKeyMapping{
			"insert_mode": {From: "i", To: "insert", Mode: "normal", Silent: true},
		}

		handler.keyTrie.LoadUserMappings(userMappings)
		handler.keyTrie.Compile()

		Convey("Cache should populate on first lookup", func() {
			sequence := []KeyPress{{Key: tcell.KeyRune, Rune: 'i', Modifiers: tcell.ModNone}}

			// First lookup should populate cache
			mapping := handler.OptimizedLookupMapping(sequence, "normal")
			So(mapping, ShouldNotBeNil)

			metrics := handler.GetOptimizedMetrics()
			cacheSize := metrics["cache_size"].(int)
			So(cacheSize, ShouldEqual, 1)
		})

		Convey("Cache clear should reset all counters", func() {
			sequence := []KeyPress{{Key: tcell.KeyRune, Rune: 'i', Modifiers: tcell.ModNone}}

			// Populate cache
			handler.OptimizedLookupMapping(sequence, "normal")

			// Clear cache
			handler.ClearOptimizedCache()

			metrics := handler.GetOptimizedMetrics()
			cacheSize := metrics["cache_size"].(int)
			totalLookups := metrics["total_lookups"].(int64)

			So(cacheSize, ShouldEqual, 0)
			So(totalLookups, ShouldEqual, 0)
		})

		Convey("Cache warmup should pre-populate entries", func() {
			commonKeys := []KeyPress{
				{Key: tcell.KeyRune, Rune: 'i', Modifiers: tcell.ModNone},
				{Key: tcell.KeyRune, Rune: 'a', Modifiers: tcell.ModNone},
			}

			handler.WarmupCache(commonKeys, []string{"normal"})

			metrics := handler.GetOptimizedMetrics()
			cacheSize := metrics["cache_size"].(int)
			So(cacheSize, ShouldBeGreaterThan, 0)
		})
	})
}

// BenchmarkComparisonWithOriginal compares optimized vs original performance
func BenchmarkComparisonWithOriginal(b *testing.B) {
	// Original handler
	originalHandler := NewInputHandler()

	// Optimized handler
	optimizedHandler := NewOptimizedInputHandler()

	// Set up identical mappings
	userMappings := map[string]ConfigKeyMapping{
		"insert_mode": {From: "i", To: "insert", Mode: "normal", Silent: true},
		"append_mode": {From: "a", To: "append", Mode: "normal", Silent: true},
		"visual_mode": {From: "v", To: "visual", Mode: "normal", Silent: true},
	}

	originalHandler.keyTrie.LoadUserMappings(userMappings)
	originalHandler.keyTrie.Compile()
	originalHandler.SetCurrentMode("normal")

	optimizedHandler.keyTrie.LoadUserMappings(userMappings)
	optimizedHandler.keyTrie.Compile()
	optimizedHandler.SetCurrentMode("normal")

	sequence := []KeyPress{{Key: tcell.KeyRune, Rune: 'i', Modifiers: tcell.ModNone}}

	b.Run("Original", func(b *testing.B) {
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			originalHandler.keyTrie.LookupMappingForMode(sequence, "normal")
		}
	})

	b.Run("Optimized", func(b *testing.B) {
		// Warmup cache
		optimizedHandler.OptimizedLookupMapping(sequence, "normal")

		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			optimizedHandler.OptimizedLookupMapping(sequence, "normal")
		}
	})
}
