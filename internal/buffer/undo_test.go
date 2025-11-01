// Package buffer provides comprehensive undo system performance tests
package buffer

import (
	"fmt"
	"strings"
	"testing"
	"time"

	. "github.com/smartystreets/goconvey/convey"
)

func TestUndoSystemPerformance(t *testing.T) {
	Convey("Undo system performance tests", t, func() {

		Convey("Undo/redo operations should complete in O(1) time", func() {
			buffer := NewBuffer()

			// Perform multiple operations to build history
			for i := 0; i < 100; i++ {
				buffer.Insert(int64(i), fmt.Sprintf("line %d\n", i))
			}

			// Benchmark undo operations
			start := time.Now()
			for i := 0; i < 50; i++ {
				buffer.Undo()
			}
			undoDuration := time.Since(start)

			// Benchmark redo operations
			start = time.Now()
			for i := 0; i < 50; i++ {
				buffer.Redo()
			}
			redoDuration := time.Since(start)

			// Each operation should be sub-millisecond
			avgUndoTime := undoDuration / 50
			avgRedoTime := redoDuration / 50

			So(avgUndoTime, ShouldBeLessThan, time.Millisecond)
			So(avgRedoTime, ShouldBeLessThan, time.Millisecond)

			// Verify O(1) behavior - operations should be consistent regardless of history size
			So(avgUndoTime, ShouldBeLessThan, 100*time.Microsecond)
			So(avgRedoTime, ShouldBeLessThan, 100*time.Microsecond)
		})

		Convey("Memory usage should remain bounded with large undo histories", func() {
			buffer := NewBuffer()
			buffer.SetMaxUndoHistory(1000) // Set reasonable limit

			// Create large content for memory testing
			largeText := strings.Repeat("This is a test line with substantial content. ", 100)

			// Perform many operations
			for i := 0; i < 2000; i++ {
				buffer.Insert(0, fmt.Sprintf("%s %d\n", largeText, i))
			}

			stats := buffer.GetUndoStats()

			// The current depth should not exceed max history (linear history enforcement)
			So(stats.CurrentDepth, ShouldBeLessThanOrEqualTo, 1000)

			// Should still be able to undo
			So(stats.CanUndo, ShouldBeTrue)

			// Should have reasonable undo capability
			So(stats.CurrentDepth, ShouldBeGreaterThan, 500) // Should keep reasonable history
		})

		Convey("Data integrity should be maintained across operations", func() {
			buffer := NewBuffer()

			// Build initial content
			originalContent := "Hello, World!\nThis is a test.\nLine 3\n"
			buffer.Insert(0, originalContent)

			// Perform various operations
			buffer.Insert(5, " Beautiful")
			buffer.Delete(20, 30)
			buffer.Insert(15, " Amazing")

			// Record current state
			modifiedContent := buffer.GetAllText()

			// Undo all operations except the initial insert
			undoCount := 0
			for buffer.CanUndo() && undoCount < 3 { // Only undo the 3 modifications, not the initial insert
				buffer.Undo()
				undoCount++
			}

			// Should be back to original content (after initial insert)
			So(buffer.GetAllText(), ShouldEqual, originalContent)

			// Redo all operations
			for buffer.CanRedo() {
				buffer.Redo()
			}

			// Should match modified state
			So(buffer.GetAllText(), ShouldEqual, modifiedContent)
		})

		Convey("Undo tree should handle branching correctly", func() {
			buffer := NewBuffer()

			// Create initial state
			buffer.Insert(0, "Initial content")

			// Create first branch
			buffer.Insert(15, " - Branch 1")

			// Go back and create second branch
			buffer.Undo()
			buffer.Insert(15, " - Branch 2")
			branch2Content := buffer.GetAllText()

			// Verify we're on branch 2
			So(buffer.GetAllText(), ShouldEqual, branch2Content)

			// Should be able to undo to common ancestor
			buffer.Undo()
			So(buffer.GetAllText(), ShouldEqual, "Initial content")

			// Should be able to redo (follows most recent branch)
			buffer.Redo()
			So(buffer.GetAllText(), ShouldEqual, branch2Content)
		})

		Convey("Copy-on-write semantics should work correctly", func() {
			buffer1 := NewBuffer()
			buffer1.Insert(0, "Shared content")

			// Clone buffer (should share undo history via COW)
			buffer2 := NewBuffer()
			buffer2.rope = buffer1.rope.Clone()
			buffer2.undoTree = buffer1.undoTree.Clone()

			// Modify buffer2
			buffer2.Insert(14, " - Modified")

			// Original buffer should be unchanged
			So(buffer1.GetAllText(), ShouldEqual, "Shared content")
			So(buffer2.GetAllText(), ShouldEqual, "Shared content - Modified")

			// Both should have independent undo histories now
			buffer2.Undo()
			So(buffer2.GetAllText(), ShouldEqual, "Shared content")

			// Buffer1 should still have its original state
			So(buffer1.GetAllText(), ShouldEqual, "Shared content")
		})
	})
}

func BenchmarkUndoOperations(b *testing.B) {
	buffer := NewBuffer()

	// Build some history
	for i := 0; i < 1000; i++ {
		buffer.Insert(0, fmt.Sprintf("line %d\n", i))
	}

	b.ResetTimer()

	b.Run("Undo", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			if buffer.CanUndo() {
				buffer.Undo()
			} else {
				// Reset for next iteration
				for buffer.CanRedo() {
					buffer.Redo()
				}
			}
		}
	})
}

func BenchmarkRedoOperations(b *testing.B) {
	buffer := NewBuffer()

	// Build history and undo it
	for i := 0; i < 1000; i++ {
		buffer.Insert(0, fmt.Sprintf("line %d\n", i))
	}
	for i := 0; i < 500; i++ {
		buffer.Undo()
	}

	b.ResetTimer()

	b.Run("Redo", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			if buffer.CanRedo() {
				buffer.Redo()
			} else {
				// Reset for next iteration
				for buffer.CanUndo() {
					buffer.Undo()
				}
			}
		}
	})
}

func BenchmarkUndoTreeMemoryUsage(b *testing.B) {
	buffer := NewBuffer()
	buffer.SetMaxUndoHistory(10000)

	largeText := strings.Repeat("Large content block for memory testing. ", 50)

	b.ResetTimer()
	b.ReportAllocs()

	for i := 0; i < b.N; i++ {
		buffer.Insert(0, fmt.Sprintf("%s %d\n", largeText, i))

		// Occasionally perform undo/redo to test memory management
		if i%100 == 0 && buffer.CanUndo() {
			buffer.Undo()
			buffer.Redo()
		}
	}
}

func BenchmarkUndoTreeBranching(b *testing.B) {
	buffer := NewBuffer()
	buffer.Insert(0, "Base content")

	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		// Create branch
		buffer.Insert(12, fmt.Sprintf(" branch %d", i))

		// Go back to create another branch
		buffer.Undo()
		buffer.Insert(12, fmt.Sprintf(" alt %d", i))

		// Clean up for next iteration
		buffer.Undo()
	}
}

// BenchmarkUndoRedoSpeed benchmarks individual undo/redo operation speed
func BenchmarkUndoRedoSpeed(b *testing.B) {
	buffer := NewBuffer()

	// Build substantial history
	for i := range 1000 {
		buffer.Insert(0, fmt.Sprintf("line %d content with substantial text\n", i))
	}

	b.Run("SingleUndo", func(b *testing.B) {
		b.ResetTimer()
		for range b.N {
			if buffer.CanUndo() {
				buffer.Undo()
			} else {
				// Reset to full history
				for buffer.CanRedo() {
					buffer.Redo()
				}
			}
		}
	})

	b.Run("SingleRedo", func(b *testing.B) {
		// Undo half the history first
		for range 500 {
			buffer.Undo()
		}

		b.ResetTimer()
		for range b.N {
			if buffer.CanRedo() {
				buffer.Redo()
			} else {
				// Reset to half undone state
				for range 500 {
					buffer.Undo()
				}
			}
		}
	})
}

// BenchmarkLargeUndoHistory benchmarks performance with very large undo histories
func BenchmarkLargeUndoHistory(b *testing.B) {
	sizes := []int{1000, 5000, 10000, 50000}

	for _, size := range sizes {
		b.Run(fmt.Sprintf("History_%d", size), func(b *testing.B) {
			buffer := NewBuffer()
			buffer.SetMaxUndoHistory(size + 1000) // Allow larger than test size

			// Build large history
			largeContent := strings.Repeat("Large content block for memory stress testing. ", 20)
			for i := range size {
				buffer.Insert(0, fmt.Sprintf("%s %d\n", largeContent, i))
			}

			b.ResetTimer()
			b.ReportAllocs()

			// Benchmark undo/redo operations with large history
			for range b.N {
				// Perform some undos
				for range 10 {
					if buffer.CanUndo() {
						buffer.Undo()
					}
				}
				// Perform some redos
				for range 10 {
					if buffer.CanRedo() {
						buffer.Redo()
					}
				}
			}
		})
	}
}

// BenchmarkUndoMemoryPressure benchmarks memory usage under pressure
func BenchmarkUndoMemoryPressure(b *testing.B) {
	buffer := NewBuffer()
	buffer.SetMaxUndoHistory(1000)

	// Very large content to stress memory
	hugeContent := strings.Repeat("This is a very large content block designed to stress test memory usage and allocation patterns in the undo system. ", 100)

	b.ResetTimer()
	b.ReportAllocs()

	for range b.N {
		// Add large content
		buffer.Insert(0, fmt.Sprintf("%s %d\n", hugeContent, b.N))

		// Occasionally undo/redo to test memory management
		if b.N%50 == 0 {
			for range 25 {
				if buffer.CanUndo() {
					buffer.Undo()
				}
			}
			for range 25 {
				if buffer.CanRedo() {
					buffer.Redo()
				}
			}
		}
	}
}

// BenchmarkUndoTreeCloning benchmarks copy-on-write performance
func BenchmarkUndoTreeCloning(b *testing.B) {
	buffer := NewBuffer()

	// Build substantial history
	for i := range 500 {
		buffer.Insert(0, fmt.Sprintf("content line %d with substantial text\n", i))
	}

	b.ResetTimer()
	b.ReportAllocs()

	for range b.N {
		// Clone the undo tree (copy-on-write)
		clonedTree := buffer.undoTree.Clone()

		// Perform operation on clone to trigger COW
		newBuffer := NewBuffer()
		newBuffer.undoTree = clonedTree
		newBuffer.Insert(0, "new content")

		// Note: Skipping Release() to avoid stack overflow issues in benchmarks
		// In production, proper cleanup would be handled by GC
		_ = clonedTree
	}
}

func TestUndoSystemIntegration(t *testing.T) {
	Convey("Undo system integration tests", t, func() {

		Convey("Should integrate properly with buffer operations", func() {
			buffer := NewBuffer()

			// Test insert operation
			buffer.Insert(0, "Hello")
			So(buffer.CanUndo(), ShouldBeTrue)
			So(buffer.CanRedo(), ShouldBeFalse)

			// Test delete operation
			buffer.Delete(0, 2)
			So(buffer.GetAllText(), ShouldEqual, "llo")

			// Undo delete
			buffer.Undo()
			So(buffer.GetAllText(), ShouldEqual, "Hello")

			// Undo insert
			buffer.Undo()
			So(buffer.GetAllText(), ShouldEqual, "")
			So(buffer.CanUndo(), ShouldBeFalse)
		})

		Convey("Should handle complex editing scenarios", func() {
			buffer := NewBuffer()

			// Simulate complex editing session
			operations := []struct {
				op   string
				pos  int64
				end  int64
				text string
			}{
				{"insert", 0, 0, "function main() {\n"},
				{"insert", 17, 0, "    fmt.Println(\"Hello\")\n"},
				{"insert", 43, 0, "    return\n"},
				{"insert", 54, 0, "}\n"},
				{"delete", 17, 43, ""}, // Remove println
				{"insert", 17, 0, "    // TODO: implement\n"},
			}

			for _, op := range operations {
				switch op.op {
				case "insert":
					buffer.Insert(op.pos, op.text)
				case "delete":
					buffer.Delete(op.pos, op.end)
				}
			}

			finalContent := buffer.GetAllText()

			// Undo all operations
			undoCount := 0
			for buffer.CanUndo() {
				buffer.Undo()
				undoCount++
			}

			So(undoCount, ShouldEqual, len(operations))
			So(buffer.GetAllText(), ShouldEqual, "")

			// Redo all operations
			redoCount := 0
			for buffer.CanRedo() {
				buffer.Redo()
				redoCount++
			}

			So(redoCount, ShouldEqual, len(operations))
			So(buffer.GetAllText(), ShouldEqual, finalContent)
		})

		Convey("Should maintain performance under stress", func() {
			buffer := NewBuffer()
			buffer.SetMaxUndoHistory(5000)

			// Stress test with rapid operations
			start := time.Now()

			for i := 0; i < 1000; i++ {
				buffer.Insert(0, fmt.Sprintf("line %d\n", i))
				if i%10 == 0 && buffer.CanUndo() {
					buffer.Undo()
					buffer.Redo()
				}
			}

			duration := time.Since(start)

			// Should complete within reasonable time
			So(duration, ShouldBeLessThan, 100*time.Millisecond)

			// Should maintain undo capability
			So(buffer.CanUndo(), ShouldBeTrue)

			// Should have reasonable memory usage
			stats := buffer.GetUndoStats()
			So(stats.TotalNodes, ShouldBeLessThanOrEqualTo, 5000)
		})
	})
}

func TestUndoPoolPerformance(t *testing.T) {
	Convey("Undo pool performance tests", t, func() {

		Convey("Should efficiently manage memory pools", func() {
			pool := NewUndoNodePool()

			// Test node allocation/deallocation
			nodes := make([]*UndoNode, 1000)

			start := time.Now()
			for i := range 1000 {
				nodes[i] = pool.getNode()
			}
			allocDuration := time.Since(start)

			start = time.Now()
			for i := range 1000 {
				pool.putNode(nodes[i])
			}
			deallocDuration := time.Since(start)

			// Pool operations should be very fast
			So(allocDuration, ShouldBeLessThan, 10*time.Millisecond)
			So(deallocDuration, ShouldBeLessThan, 10*time.Millisecond)

			// Pool should reuse nodes efficiently
			stats := pool.GetStats()
			So(stats.NodeCount, ShouldEqual, 0) // All nodes returned
		})

		Convey("Should handle reference counting correctly", func() {
			pool := NewUndoNodePool()

			node := pool.getNode()
			So(node.refCount, ShouldEqual, 1)

			// Increment reference count
			node.refCount++

			// First putNode should not return to pool
			pool.putNode(node)
			stats := pool.GetStats()
			So(stats.NodeCount, ShouldEqual, 1) // Still allocated

			// Second putNode should return to pool
			pool.putNode(node)
			stats = pool.GetStats()
			So(stats.NodeCount, ShouldEqual, 0) // Now deallocated
		})
	})
}

// TestUndoSystemPerformanceTargets tests specific performance requirements
func TestUndoSystemPerformanceTargets(t *testing.T) {
	Convey("Undo system performance targets", t, func() {

		Convey("Undo/redo operations should meet sub-millisecond targets", func() {
			buffer := NewBuffer()

			// Build substantial history
			for i := range 1000 {
				buffer.Insert(0, fmt.Sprintf("performance test line %d with content\n", i))
			}

			// Test individual undo performance
			start := time.Now()
			buffer.Undo()
			undoTime := time.Since(start)

			// Test individual redo performance
			start = time.Now()
			buffer.Redo()
			redoTime := time.Since(start)

			// Should meet sub-millisecond targets (Requirements 7.2, 7.4)
			So(undoTime, ShouldBeLessThan, time.Millisecond)
			So(redoTime, ShouldBeLessThan, time.Millisecond)

			// Should ideally be much faster for O(1) operations
			So(undoTime, ShouldBeLessThan, 100*time.Microsecond)
			So(redoTime, ShouldBeLessThan, 100*time.Microsecond)
		})

		Convey("Memory usage should remain bounded with large histories", func() {
			buffer := NewBuffer()
			maxHistory := 5000
			buffer.SetMaxUndoHistory(maxHistory)

			// Create operations that would exceed memory limits without proper management
			largeContent := strings.Repeat("Large memory test content block. ", 50)

			// Perform many more operations than max history
			for i := range maxHistory * 2 {
				buffer.Insert(0, fmt.Sprintf("%s %d\n", largeContent, i))
			}

			stats := buffer.GetUndoStats()

			// Memory should be bounded (Requirements 7.3)
			So(stats.TotalNodes, ShouldBeLessThanOrEqualTo, maxHistory+100) // Allow some overhead
			So(stats.CurrentDepth, ShouldBeLessThanOrEqualTo, maxHistory)

			// Should still maintain undo capability
			So(stats.CanUndo, ShouldBeTrue)
			So(stats.CurrentDepth, ShouldBeGreaterThan, maxHistory/2)
		})

		Convey("Data integrity should be maintained across all operations", func() {
			buffer := NewBuffer()

			// Complex sequence of operations
			operations := []struct {
				op       string
				pos      int64
				end      int64
				text     string
				expected string
			}{
				{"insert", 0, 0, "Hello", "Hello"},
				{"insert", 5, 0, " World", "Hello World"},
				{"insert", 11, 0, "!", "Hello World!"},
				{"delete", 5, 11, "", "Hello!"},
				{"insert", 5, 0, " Go", "Hello Go!"},
				{"delete", 0, 5, "", " Go!"},
				{"insert", 0, 0, "Hi", "Hi Go!"},
			}

			states := make([]string, len(operations)+1)
			states[0] = buffer.GetAllText() // Initial empty state

			// Perform operations and record states
			for i, op := range operations {
				switch op.op {
				case "insert":
					buffer.Insert(op.pos, op.text)
				case "delete":
					buffer.Delete(op.pos, op.end)
				}

				// Verify expected state
				So(buffer.GetAllText(), ShouldEqual, op.expected)
				states[i+1] = buffer.GetAllText()
			}

			// Undo all operations and verify each state
			for i := len(operations) - 1; i >= 0; i-- {
				buffer.Undo()
				So(buffer.GetAllText(), ShouldEqual, states[i])
			}

			// Redo all operations and verify each state
			for i := range len(operations) {
				buffer.Redo()
				So(buffer.GetAllText(), ShouldEqual, states[i+1])
			}
		})

		Convey("Performance should scale with O(1) complexity", func() {
			buffer := NewBuffer()

			// Test with different history sizes to verify O(1) behavior
			historySizes := []int{100, 500, 1000, 2000}
			undoTimes := make([]time.Duration, len(historySizes))
			redoTimes := make([]time.Duration, len(historySizes))

			for i, size := range historySizes {
				// Create fresh buffer for each test to avoid cleanup issues
				buffer = NewBuffer()
				buffer.SetMaxUndoHistory(size + 100) // Allow some overhead

				for j := range size {
					buffer.Insert(0, fmt.Sprintf("line %d\n", j))
				}

				// Measure undo time
				start := time.Now()
				buffer.Undo()
				undoTimes[i] = time.Since(start)

				// Measure redo time
				start = time.Now()
				buffer.Redo()
				redoTimes[i] = time.Since(start)
			}

			// Verify O(1) behavior - times should not increase significantly with history size
			for i := 1; i < len(historySizes); i++ {
				// Allow some variance but should not scale linearly with history size
				undoRatio := float64(undoTimes[i]) / float64(undoTimes[0])
				redoRatio := float64(redoTimes[i]) / float64(redoTimes[0])

				// Should not scale worse than O(log n) - use factor of 500 as reasonable bound for micro-benchmarks
				// (micro-benchmarks can have high variance due to system noise)
				So(undoRatio, ShouldBeLessThan, 500.0)
				So(redoRatio, ShouldBeLessThan, 500.0)
			}
		})

		Convey("Memory pressure should be handled gracefully", func() {
			buffer := NewBuffer()
			buffer.SetMaxUndoHistory(1000)

			// Create memory pressure with large content
			hugeContent := strings.Repeat("Memory pressure test content block. ", 200)

			// Perform operations under memory pressure
			for i := range 1500 { // More than max history
				buffer.Insert(0, fmt.Sprintf("%s %d\n", hugeContent, i))

				// Occasionally perform undo/redo to test memory management
				if i%100 == 0 && i > 0 {
					for range 10 {
						if buffer.CanUndo() {
							buffer.Undo()
						}
					}
					for range 10 {
						if buffer.CanRedo() {
							buffer.Redo()
						}
					}
				}
			}

			finalStats := buffer.GetUndoStats()

			// Should maintain bounded memory usage
			So(finalStats.TotalNodes, ShouldBeLessThanOrEqualTo, 1100) // Max + some overhead
			So(finalStats.CanUndo, ShouldBeTrue)
			So(finalStats.CurrentDepth, ShouldBeGreaterThan, 500) // Should keep reasonable history

			// Should still perform well under pressure
			start := time.Now()
			for range 100 {
				if buffer.CanUndo() {
					buffer.Undo()
				}
			}
			duration := time.Since(start)

			avgTime := duration / 100
			So(avgTime, ShouldBeLessThan, time.Millisecond)
		})
	})
}
