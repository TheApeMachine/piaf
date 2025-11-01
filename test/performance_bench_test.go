// Package test provides comprehensive performance benchmarks for critical paths
package test

import (
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"

	"piaf/internal/buffer"
	"piaf/internal/core"
	"piaf/internal/input"

	"github.com/gdamore/tcell/v2"
)

// BenchmarkCriticalPaths benchmarks the most performance-critical operations
func BenchmarkCriticalPaths(b *testing.B) {
	// Ensure consistent benchmark environment
	runtime.GC()

	b.Run("BufferInsert", benchmarkBufferInsert)
	b.Run("BufferDelete", benchmarkBufferDelete)
	b.Run("BufferSlice", benchmarkBufferSlice)
	b.Run("InputProcessing", benchmarkInputProcessing)
	b.Run("KeyMappingLookup", benchmarkKeyMappingLookup)
	b.Run("LargeFileLoading", benchmarkLargeFileLoading)
}

func benchmarkBufferInsert(b *testing.B) {
	buf := buffer.NewBuffer()
	content := "Initial content for testing buffer insert performance."
	buf.LoadContent(content)

	insertText := "inserted text"

	b.ResetTimer()
	b.ReportAllocs()

	for i := 0; i < b.N; i++ {
		pos := int64(i % len(content))
		buf.Insert(pos, insertText)
	}
}

func benchmarkBufferDelete(b *testing.B) {
	// Create buffer with substantial content
	content := strings.Repeat("This is test content for delete benchmarking. ", 1000)
	buf := buffer.NewBuffer()
	buf.LoadContent(content)

	b.ResetTimer()
	b.ReportAllocs()

	for i := 0; i < b.N; i++ {
		start := int64(i % (len(content) - 10))
		end := start + 5
		buf.Delete(start, end)

		// Restore content periodically to maintain buffer size
		if i%100 == 0 {
			buf.LoadContent(content)
		}
	}
}

func benchmarkBufferSlice(b *testing.B) {
	content := strings.Repeat("This is test content for slice benchmarking. ", 1000)
	buf := buffer.NewBuffer()
	buf.LoadContent(content)

	b.ResetTimer()
	b.ReportAllocs()

	for i := 0; i < b.N; i++ {
		start := int64(i % (len(content) - 20))
		end := start + 10
		_ = buf.GetText(start, end)
	}
}

func benchmarkInputProcessing(b *testing.B) {
	handler := input.NewInputHandler()
	defer handler.Stop()

	keyEvent := tcell.NewEventKey(tcell.KeyRune, 'a', tcell.ModNone)

	b.ResetTimer()
	b.ReportAllocs()

	for i := 0; i < b.N; i++ {
		handler.ProcessInput(keyEvent)
	}
}

func benchmarkKeyMappingLookup(b *testing.B) {
	handler := input.NewInputHandler()
	defer handler.Stop()

	// Add some test mappings
	userMappings := map[string]input.ConfigKeyMapping{
		"escape_insert": {From: "jk", To: "<Esc>", Mode: "insert", Silent: true},
		"save_file":     {From: "<C-s>", To: ":w<CR>", Mode: "normal", Silent: false},
		"goto_top":      {From: "gg", To: "1G", Mode: "normal", Silent: true},
	}
	handler.LoadUserMappings(userMappings)
	handler.CompileKeyMappings()
	handler.SetCurrentMode("normal")

	sequence := []input.KeyPress{{Key: tcell.KeyRune, Rune: 'g', Modifiers: tcell.ModNone}}

	b.ResetTimer()
	b.ReportAllocs()

	for i := 0; i < b.N; i++ {
		handler.LookupMapping(sequence)
	}
}

func benchmarkLargeFileLoading(b *testing.B) {
	// Test with different file sizes
	sizes := []int{
		1024,             // 1KB
		10 * 1024,        // 10KB
		100 * 1024,       // 100KB
		1024 * 1024,      // 1MB
		10 * 1024 * 1024, // 10MB
	}

	for _, size := range sizes {
		b.Run(formatSize(size), func(b *testing.B) {
			content := generateBenchmarkContent(size)

			b.ResetTimer()
			b.ReportAllocs()

			for i := 0; i < b.N; i++ {
				buf := buffer.NewBuffer()
				buf.LoadContent(content)

				// Verify content was loaded
				if buf.Length() != int64(len(content)) {
					b.Fatalf("Content length mismatch: expected %d, got %d", len(content), buf.Length())
				}
			}
		})
	}
}

// BenchmarkMemoryEfficiency tests memory usage patterns
func BenchmarkMemoryEfficiency(b *testing.B) {
	b.Run("BufferManager", benchmarkBufferManagerMemory)
	b.Run("InputHandler", benchmarkInputHandlerMemory)
	b.Run("CoreEngine", benchmarkCoreEngineMemory)
}

func benchmarkBufferManagerMemory(b *testing.B) {
	var m1, m2 runtime.MemStats

	runtime.GC()
	runtime.ReadMemStats(&m1)

	b.ResetTimer()
	b.ReportAllocs()

	for i := 0; i < b.N; i++ {
		manager := buffer.NewBufferManager()
		buf := manager.CreateBuffer()
		buf.LoadContent("Test content for memory benchmarking")
		buf.Insert(5, " inserted")
		buf.Delete(10, 15)
		manager.Shutdown()
	}

	b.StopTimer()
	runtime.GC()
	runtime.ReadMemStats(&m2)

	b.ReportMetric(float64(m2.Alloc-m1.Alloc)/float64(b.N), "bytes/op")
}

func benchmarkInputHandlerMemory(b *testing.B) {
	var m1, m2 runtime.MemStats

	runtime.GC()
	runtime.ReadMemStats(&m1)

	b.ResetTimer()
	b.ReportAllocs()

	for i := 0; i < b.N; i++ {
		handler := input.NewInputHandler()

		// Simulate typical input processing
		keyEvent := tcell.NewEventKey(tcell.KeyRune, 'a', tcell.ModNone)
		handler.ProcessInput(keyEvent)

		handler.Stop()
	}

	b.StopTimer()
	runtime.GC()
	runtime.ReadMemStats(&m2)

	b.ReportMetric(float64(m2.Alloc-m1.Alloc)/float64(b.N), "bytes/op")
}

func benchmarkCoreEngineMemory(b *testing.B) {
	var m1, m2 runtime.MemStats

	runtime.GC()
	runtime.ReadMemStats(&m1)

	b.ResetTimer()
	b.ReportAllocs()

	for i := 0; i < b.N; i++ {
		engine := core.NewCoreEngine()
		engine.Start()

		// Simulate basic operations
		time.Sleep(time.Microsecond) // Minimal operation time

		engine.Stop()
	}

	b.StopTimer()
	runtime.GC()
	runtime.ReadMemStats(&m2)

	b.ReportMetric(float64(m2.Alloc-m1.Alloc)/float64(b.N), "bytes/op")
}

// BenchmarkConcurrency tests concurrent performance
func BenchmarkConcurrency(b *testing.B) {
	b.Run("ConcurrentBufferOps", benchmarkConcurrentBufferOps)
	b.Run("ConcurrentInputProcessing", benchmarkConcurrentInputProcessing)
}

func benchmarkConcurrentBufferOps(b *testing.B) {
	manager := buffer.NewBufferManager()
	defer manager.Shutdown()

	content := strings.Repeat("Concurrent test content. ", 100)

	b.ResetTimer()
	b.ReportAllocs()

	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			buf := manager.CreateBuffer()
			buf.LoadContent(content)
			buf.Insert(50, " inserted")
			buf.Delete(100, 110)
		}
	})
}

func benchmarkConcurrentInputProcessing(b *testing.B) {
	handler := input.NewInputHandler()
	defer handler.Stop()

	keyEvent := tcell.NewEventKey(tcell.KeyRune, 'a', tcell.ModNone)

	b.ResetTimer()
	b.ReportAllocs()

	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			handler.ProcessInput(keyEvent)
		}
	})
}

// Helper functions

func generateBenchmarkContent(size int) string {
	line := "This is a benchmark test line with realistic content for performance testing.\n"
	linesNeeded := size / len(line)
	if linesNeeded == 0 {
		linesNeeded = 1
	}

	return strings.Repeat(line, linesNeeded)[:size]
}

func formatSize(size int) string {
	if size >= 1024*1024 {
		return fmt.Sprintf("%dMB", size/(1024*1024))
	} else if size >= 1024 {
		return fmt.Sprintf("%dKB", size/1024)
	}
	return fmt.Sprintf("%dB", size)
}

// Performance validation benchmarks
func BenchmarkPerformanceTargets(b *testing.B) {
	b.Run("StartupTime", benchmarkStartupTime)
	b.Run("InputLatency", benchmarkInputLatency)
	b.Run("ModeTransition", benchmarkModeTransition)
}

func benchmarkStartupTime(b *testing.B) {
	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		start := time.Now()

		engine := core.NewCoreEngine()
		engine.Start()

		duration := time.Since(start)

		engine.Stop()

		// Validate startup time target (<10ms)
		if duration > 10*time.Millisecond {
			b.Errorf("Startup time %v exceeds 10ms target", duration)
		}
	}
}

func benchmarkInputLatency(b *testing.B) {
	handler := input.NewInputHandler()
	defer handler.Stop()

	keyEvent := tcell.NewEventKey(tcell.KeyRune, 'a', tcell.ModNone)

	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		start := time.Now()

		handler.ProcessInput(keyEvent)

		duration := time.Since(start)

		// Validate input latency target (<1ms)
		if duration > time.Millisecond {
			b.Errorf("Input latency %v exceeds 1ms target", duration)
		}
	}
}

func benchmarkModeTransition(b *testing.B) {
	handler := input.NewInputHandler()
	defer handler.Stop()

	modes := []string{"normal", "insert", "visual", "command"}

	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		mode := modes[i%len(modes)]

		start := time.Now()

		handler.SetCurrentMode(mode)

		duration := time.Since(start)

		// Validate mode transition target (<0.1ms)
		if duration > 100*time.Microsecond {
			b.Errorf("Mode transition %v exceeds 0.1ms target", duration)
		}
	}
}
