package buffer

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
	"time"
)

// Benchmark data sizes from 1KB to 100MB
var benchmarkSizes = []struct {
	name string
	size int
}{
	{"1KB", 1024},
	{"10KB", 10 * 1024},
	{"100KB", 100 * 1024},
	{"1MB", 1024 * 1024},
	{"10MB", 10 * 1024 * 1024},
	{"100MB", 100 * 1024 * 1024},
}

// generateTestContent creates test content of specified size
func generateTestContent(size int) string {
	const chars = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789\n\t "
	var builder strings.Builder
	builder.Grow(size)

	for i := 0; i < size; i++ {
		builder.WriteByte(chars[i%len(chars)])
	}

	return builder.String()
}

// BenchmarkRopeCreation benchmarks rope creation from strings of various sizes
func BenchmarkRopeCreation(b *testing.B) {
	for _, size := range benchmarkSizes {
		content := generateTestContent(size.size)

		b.Run(size.name, func(b *testing.B) {
			b.SetBytes(int64(size.size))
			b.ResetTimer()

			for i := 0; i < b.N; i++ {
				rope := NewRope(content)
				_ = rope
			}
		})
	}
}

// BenchmarkRopeInsert benchmarks insert operations at various positions
func BenchmarkRopeInsert(b *testing.B) {
	insertText := "INSERTED_TEXT_"

	for _, size := range benchmarkSizes {
		if size.size > 10*1024*1024 { // Skip very large sizes for insert benchmarks
			continue
		}

		content := generateTestContent(size.size)
		rope := NewRope(content)

		b.Run(fmt.Sprintf("%s_Beginning", size.name), func(b *testing.B) {
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				newRope := rope.Insert(0, insertText)
				_ = newRope
			}
		})

		b.Run(fmt.Sprintf("%s_Middle", size.name), func(b *testing.B) {
			pos := rope.Length() / 2
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				newRope := rope.Insert(pos, insertText)
				_ = newRope
			}
		})

		b.Run(fmt.Sprintf("%s_End", size.name), func(b *testing.B) {
			pos := rope.Length()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				newRope := rope.Insert(pos, insertText)
				_ = newRope
			}
		})
	}
}

// BenchmarkRopeDelete benchmarks delete operations
func BenchmarkRopeDelete(b *testing.B) {
	deleteSize := int64(100) // Delete 100 characters

	for _, size := range benchmarkSizes {
		if size.size > 10*1024*1024 { // Skip very large sizes for delete benchmarks
			continue
		}

		content := generateTestContent(size.size)
		rope := NewRope(content)

		if rope.Length() < deleteSize*2 {
			continue // Skip if rope is too small
		}

		b.Run(fmt.Sprintf("%s_Beginning", size.name), func(b *testing.B) {
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				newRope := rope.Delete(0, deleteSize)
				_ = newRope
			}
		})

		b.Run(fmt.Sprintf("%s_Middle", size.name), func(b *testing.B) {
			start := rope.Length()/2 - deleteSize/2
			end := start + deleteSize
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				newRope := rope.Delete(start, end)
				_ = newRope
			}
		})

		b.Run(fmt.Sprintf("%s_End", size.name), func(b *testing.B) {
			start := rope.Length() - deleteSize
			end := rope.Length()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				newRope := rope.Delete(start, end)
				_ = newRope
			}
		})
	}
}

// BenchmarkRopeSlice benchmarks slice operations
func BenchmarkRopeSlice(b *testing.B) {
	sliceSize := int64(1000) // Extract 1000 characters

	for _, size := range benchmarkSizes {
		content := generateTestContent(size.size)
		rope := NewRope(content)

		if rope.Length() < sliceSize*2 {
			continue // Skip if rope is too small
		}

		b.Run(fmt.Sprintf("%s_Beginning", size.name), func(b *testing.B) {
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				result := rope.Slice(0, sliceSize)
				_ = result
			}
		})

		b.Run(fmt.Sprintf("%s_Middle", size.name), func(b *testing.B) {
			start := rope.Length()/2 - sliceSize/2
			end := start + sliceSize
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				result := rope.Slice(start, end)
				_ = result
			}
		})

		b.Run(fmt.Sprintf("%s_End", size.name), func(b *testing.B) {
			start := rope.Length() - sliceSize
			end := rope.Length()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				result := rope.Slice(start, end)
				_ = result
			}
		})
	}
}

// BenchmarkRopeRandomOperations benchmarks mixed random operations
func BenchmarkRopeRandomOperations(b *testing.B) {
	content := generateTestContent(1024 * 1024) // 1MB base content

	b.Run("RandomMixed", func(b *testing.B) {
		rope := NewRope(content)
		rand.Seed(42) // Deterministic for consistent benchmarks

		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			switch rand.Intn(3) {
			case 0: // Insert
				pos := rand.Int63n(rope.Length() + 1)
				rope = rope.Insert(pos, "test")
			case 1: // Delete
				if rope.Length() > 100 {
					start := rand.Int63n(rope.Length() - 50)
					end := start + rand.Int63n(50) + 1
					rope = rope.Delete(start, end)
				}
			case 2: // Slice
				if rope.Length() > 100 {
					start := rand.Int63n(rope.Length() - 50)
					end := start + rand.Int63n(50) + 1
					_ = rope.Slice(start, end)
				}
			}
		}
	})
}

// BenchmarkRopeMemoryUsage benchmarks memory allocation patterns
func BenchmarkRopeMemoryUsage(b *testing.B) {
	content := generateTestContent(1024 * 1024) // 1MB

	b.Run("MemoryAllocation", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()

		for i := 0; i < b.N; i++ {
			rope := NewRope(content)
			// Perform some operations to test memory pooling
			rope = rope.Insert(rope.Length()/2, "inserted")
			rope = rope.Delete(100, 200)
			_ = rope.Slice(0, 1000)
		}
	})
}

// BenchmarkRopeCopyOnWrite benchmarks copy-on-write performance
func BenchmarkRopeCopyOnWrite(b *testing.B) {
	content := generateTestContent(1024 * 1024) // 1MB
	originalRope := NewRope(content)

	b.Run("CopyOnWrite", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()

		for i := 0; i < b.N; i++ {
			// Create multiple versions through copy-on-write
			rope1 := originalRope.Insert(1000, "version1")
			rope2 := originalRope.Insert(2000, "version2")
			rope3 := originalRope.Insert(3000, "version3")

			// Use the ropes to prevent optimization
			_ = rope1.Length()
			_ = rope2.Length()
			_ = rope3.Length()
		}
	})
}

// Performance validation tests to ensure sub-millisecond performance
func TestRopePerformanceTargets(t *testing.T) {
	// Test typical operations meet performance targets
	content := generateTestContent(10 * 1024) // 10KB typical file
	rope := NewRope(content)

	// Test insert performance (should be < 1ms)
	start := time.Now()
	for i := 0; i < 1000; i++ {
		rope.Insert(rope.Length()/2, "x")
	}
	insertDuration := time.Since(start)
	avgInsert := insertDuration / 1000

	if avgInsert > time.Millisecond {
		t.Errorf("Insert operation too slow: %v (target: < 1ms)", avgInsert)
	}

	// Test slice performance (should be < 1ms)
	start = time.Now()
	for i := 0; i < 1000; i++ {
		rope.Slice(100, 200)
	}
	sliceDuration := time.Since(start)
	avgSlice := sliceDuration / 1000

	if avgSlice > time.Millisecond {
		t.Errorf("Slice operation too slow: %v (target: < 1ms)", avgSlice)
	}

	// Test delete performance (should be < 1ms)
	start = time.Now()
	for i := 0; i < 1000; i++ {
		if rope.Length() > 200 {
			rope.Delete(100, 110)
		}
	}
	deleteDuration := time.Since(start)
	avgDelete := deleteDuration / 1000

	if avgDelete > time.Millisecond {
		t.Errorf("Delete operation too slow: %v (target: < 1ms)", avgDelete)
	}

	t.Logf("Performance results:")
	t.Logf("  Average insert: %v", avgInsert)
	t.Logf("  Average slice:  %v", avgSlice)
	t.Logf("  Average delete: %v", avgDelete)
}

// BenchmarkRopeVsString compares rope performance with standard string operations
func BenchmarkRopeVsString(b *testing.B) {
	content := generateTestContent(100 * 1024) // 100KB
	insertText := "INSERTED"

	b.Run("Rope_Insert", func(b *testing.B) {
		rope := NewRope(content)
		pos := rope.Length() / 2
		b.ResetTimer()

		for i := 0; i < b.N; i++ {
			newRope := rope.Insert(pos, insertText)
			_ = newRope
		}
	})

	b.Run("String_Insert", func(b *testing.B) {
		str := content
		pos := len(str) / 2
		b.ResetTimer()

		for i := 0; i < b.N; i++ {
			newStr := str[:pos] + insertText + str[pos:]
			_ = newStr
		}
	})
}
