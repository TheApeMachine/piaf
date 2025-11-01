package buffer

import (
	"fmt"
	"os"
	"runtime"
	"testing"
	"time"
)

// TestFileLoadingPerformanceVariousSizes tests file loading performance across different file sizes
func TestFileLoadingPerformanceVariousSizes(t *testing.T) {
	bm := NewBufferManager()
	defer bm.Shutdown()

	// Test different file sizes as per requirements
	testSizes := []struct {
		name        string
		size        int
		maxLoadTime time.Duration
		maxMemory   int64
	}{
		{"1KB", 1024, 5 * time.Millisecond, 1024 * 1024},                      // 1MB memory limit
		{"10KB", 10 * 1024, 10 * time.Millisecond, 1024 * 1024},               // 1MB memory limit
		{"100KB", 100 * 1024, 20 * time.Millisecond, 2 * 1024 * 1024},         // 2MB memory limit
		{"1MB", 1024 * 1024, 50 * time.Millisecond, 5 * 1024 * 1024},          // 5MB memory limit
		{"10MB", 10 * 1024 * 1024, 50 * time.Millisecond, 30 * 1024 * 1024},   // 30MB memory limit as per requirements
		{"50MB", 50 * 1024 * 1024, 100 * time.Millisecond, 100 * 1024 * 1024}, // 100MB memory limit
	}

	for _, test := range testSizes {
		t.Run(test.name, func(t *testing.T) {
			// Create test file
			tmpfile, err := createTestFile(test.size)
			if err != nil {
				t.Fatalf("Failed to create test file: %v", err)
			}
			defer os.Remove(tmpfile)

			// Measure memory before loading
			runtime.GC()
			var memBefore runtime.MemStats
			runtime.ReadMemStats(&memBefore)

			// Load file and measure performance
			start := time.Now()
			buffer, err := bm.LoadBuffer(tmpfile)
			loadTime := time.Since(start)

			if err != nil {
				t.Fatalf("Failed to load %s file: %v", test.name, err)
			}

			// Measure memory after loading
			var memAfter runtime.MemStats
			runtime.ReadMemStats(&memAfter)
			memoryUsed := int64(memAfter.Alloc - memBefore.Alloc)

			// Validate performance requirements
			if loadTime > test.maxLoadTime {
				t.Errorf("%s file loading too slow: %v (max: %v)", test.name, loadTime, test.maxLoadTime)
			}

			if memoryUsed > test.maxMemory {
				t.Errorf("%s file memory usage too high: %d bytes (max: %d bytes)", test.name, memoryUsed, test.maxMemory)
			}

			// Validate content integrity
			if buffer.Length() != int64(test.size) {
				t.Errorf("%s file length mismatch: expected %d, got %d", test.name, test.size, buffer.Length())
			}

			// Clean up
			bm.CloseBuffer(buffer.ID())

			t.Logf("%s file performance: load_time=%v, memory_used=%d bytes", test.name, loadTime, memoryUsed)
		})
	}
}

// TestLazyLoadingPerformance tests lazy loading performance for large files
func TestLazyLoadingPerformance(t *testing.T) {
	bm := NewBufferManager()
	defer bm.Shutdown()

	// Create a large file that should trigger lazy loading (>10MB)
	largeFileSize := 20 * 1024 * 1024 // 20MB
	tmpfile, err := createTestFile(largeFileSize)
	if err != nil {
		t.Fatalf("Failed to create large test file: %v", err)
	}
	defer os.Remove(tmpfile)

	// Measure memory before loading
	runtime.GC()
	var memBefore runtime.MemStats
	runtime.ReadMemStats(&memBefore)

	// Load file with lazy loading
	start := time.Now()
	buffer, err := bm.LoadBuffer(tmpfile)
	loadTime := time.Since(start)

	if err != nil {
		t.Fatalf("Failed to load large file with lazy loading: %v", err)
	}

	// Measure memory after loading (should be minimal for lazy loading)
	var memAfter runtime.MemStats
	runtime.ReadMemStats(&memAfter)
	memoryUsed := int64(memAfter.Alloc - memBefore.Alloc)

	// Lazy loading should be fast and use minimal memory initially
	if loadTime > 10*time.Millisecond {
		t.Errorf("Lazy loading too slow: %v (expected < 10ms)", loadTime)
	}

	// Memory usage should be much less than file size for lazy loading
	if memoryUsed > 5*1024*1024 { // 5MB threshold for lazy loading
		t.Errorf("Lazy loading memory usage too high: %d bytes (expected < 5MB)", memoryUsed)
	}

	// Test partial content access (should load chunks on demand)
	start = time.Now()
	partialContent := buffer.GetText(0, 1024) // Get first 1KB
	accessTime := time.Since(start)

	if accessTime > 1*time.Millisecond {
		t.Errorf("Lazy chunk access too slow: %v (expected < 1ms)", accessTime)
	}

	if len(partialContent) != 1024 {
		t.Errorf("Partial content length mismatch: expected 1024, got %d", len(partialContent))
	}

	// Clean up
	bm.CloseBuffer(buffer.ID())

	t.Logf("Lazy loading performance: initial_load=%v, memory_used=%d bytes, chunk_access=%v",
		loadTime, memoryUsed, accessTime)
}

// TestStreamingLoadingPerformance tests streaming file loading performance
func TestStreamingLoadingPerformance(t *testing.T) {
	bm := NewBufferManager()
	defer bm.Shutdown()

	// Test different chunk sizes
	testCases := []struct {
		name      string
		fileSize  int
		chunkSize int
		maxTime   time.Duration
		maxMemory int64
	}{
		{"1MB_4KB_chunks", 1024 * 1024, 4 * 1024, 30 * time.Millisecond, 5 * 1024 * 1024},
		{"5MB_16KB_chunks", 5 * 1024 * 1024, 16 * 1024, 40 * time.Millisecond, 15 * 1024 * 1024},
		{"10MB_64KB_chunks", 10 * 1024 * 1024, 64 * 1024, 50 * time.Millisecond, 30 * 1024 * 1024},
	}

	for _, test := range testCases {
		t.Run(test.name, func(t *testing.T) {
			// Create test file
			tmpfile, err := createTestFile(test.fileSize)
			if err != nil {
				t.Fatalf("Failed to create test file: %v", err)
			}
			defer os.Remove(tmpfile)

			// Measure memory before loading
			runtime.GC()
			var memBefore runtime.MemStats
			runtime.ReadMemStats(&memBefore)

			// Load file with streaming
			start := time.Now()
			buffer, err := bm.LoadBufferStreaming(tmpfile, test.chunkSize)
			loadTime := time.Since(start)

			if err != nil {
				t.Fatalf("Failed to load file with streaming: %v", err)
			}

			// Measure memory after loading
			var memAfter runtime.MemStats
			runtime.ReadMemStats(&memAfter)
			memoryUsed := int64(memAfter.Alloc - memBefore.Alloc)

			// Validate performance requirements
			if loadTime > test.maxTime {
				t.Errorf("%s streaming loading too slow: %v (max: %v)", test.name, loadTime, test.maxTime)
			}

			if memoryUsed > test.maxMemory {
				t.Errorf("%s streaming memory usage too high: %d bytes (max: %d bytes)",
					test.name, memoryUsed, test.maxMemory)
			}

			// Validate content integrity
			if buffer.Length() != int64(test.fileSize) {
				t.Errorf("%s file length mismatch: expected %d, got %d",
					test.name, test.fileSize, buffer.Length())
			}

			// Clean up
			bm.CloseBuffer(buffer.ID())

			t.Logf("%s streaming performance: load_time=%v, memory_used=%d bytes",
				test.name, loadTime, memoryUsed)
		})
	}
}

// TestMemoryUsageValidation tests memory usage validation during file loading
func TestMemoryUsageValidation(t *testing.T) {
	bm := NewBufferManager()
	defer bm.Shutdown()

	// Test memory usage tracking for different file sizes
	testSizes := []int{
		1024,             // 1KB
		10 * 1024,        // 10KB
		100 * 1024,       // 100KB
		1024 * 1024,      // 1MB
		10 * 1024 * 1024, // 10MB
	}

	for _, size := range testSizes {
		t.Run(fmt.Sprintf("size_%dKB", size/1024), func(t *testing.T) {
			// Create test file
			tmpfile, err := createTestFile(size)
			if err != nil {
				t.Fatalf("Failed to create test file: %v", err)
			}
			defer os.Remove(tmpfile)

			// Track memory usage before loading
			memBefore := bm.GetMemoryUsage()

			// Load file
			buffer, err := bm.LoadBuffer(tmpfile)
			if err != nil {
				t.Fatalf("Failed to load file: %v", err)
			}

			// Track memory usage after loading
			memAfter := bm.GetMemoryUsage()
			memoryIncrease := memAfter - memBefore

			// Validate memory tracking accuracy
			expectedMemory := int64(size)
			tolerance := expectedMemory / 10 // 10% tolerance

			if memoryIncrease < expectedMemory-tolerance || memoryIncrease > expectedMemory+tolerance {
				t.Errorf("Memory tracking inaccurate: expected ~%d bytes, got %d bytes (tolerance: ±%d)",
					expectedMemory, memoryIncrease, tolerance)
			}

			// Test buffer-specific memory usage
			bufferMemory := bm.GetFileLoadingMemoryUsage(buffer.ID())
			if bufferMemory == 0 {
				t.Error("Buffer memory usage should be non-zero")
			}

			// Clean up
			bm.CloseBuffer(buffer.ID())

			t.Logf("Memory validation for %dKB file: expected=%d, actual=%d, buffer_specific=%d",
				size/1024, expectedMemory, memoryIncrease, bufferMemory)
		})
	}
}

// TestFileLoadingMemoryEfficiency tests memory efficiency requirements
func TestFileLoadingMemoryEfficiency(t *testing.T) {
	bm := NewBufferManager()
	defer bm.Shutdown()

	// Test the specific requirement: 10MB file should use <30MB memory
	fileSize := 10 * 1024 * 1024              // 10MB
	maxMemoryUsage := int64(30 * 1024 * 1024) // 30MB limit

	tmpfile, err := createTestFile(fileSize)
	if err != nil {
		t.Fatalf("Failed to create 10MB test file: %v", err)
	}
	defer os.Remove(tmpfile)

	// Measure memory before loading
	runtime.GC()
	var memBefore runtime.MemStats
	runtime.ReadMemStats(&memBefore)

	// Load file
	start := time.Now()
	buffer, err := bm.LoadBuffer(tmpfile)
	loadTime := time.Since(start)

	if err != nil {
		t.Fatalf("Failed to load 10MB file: %v", err)
	}

	// Measure memory after loading
	var memAfter runtime.MemStats
	runtime.ReadMemStats(&memAfter)
	memoryUsed := int64(memAfter.Alloc - memBefore.Alloc)

	// Validate memory efficiency requirement
	if memoryUsed > maxMemoryUsage {
		t.Errorf("10MB file memory usage exceeds requirement: %d bytes (max: %d bytes)",
			memoryUsed, maxMemoryUsage)
	}

	// Validate load time requirement (should be <50ms)
	if loadTime > 50*time.Millisecond {
		t.Errorf("10MB file loading too slow: %v (max: 50ms)", loadTime)
	}

	// Clean up
	bm.CloseBuffer(buffer.ID())

	t.Logf("10MB file efficiency test: load_time=%v, memory_used=%d bytes (limit: %d bytes)",
		loadTime, memoryUsed, maxMemoryUsage)
}

// BenchmarkFileLoadingPerformance benchmarks file loading performance
func BenchmarkFileLoadingPerformance(b *testing.B) {
	bm := NewBufferManager()
	defer bm.Shutdown()

	// Test different file sizes
	benchmarks := []struct {
		name string
		size int
	}{
		{"1KB", 1024},
		{"10KB", 10 * 1024},
		{"100KB", 100 * 1024},
		{"1MB", 1024 * 1024},
		{"10MB", 10 * 1024 * 1024},
	}

	for _, bench := range benchmarks {
		b.Run(bench.name, func(b *testing.B) {
			// Create test file
			tmpfile, err := createTestFile(bench.size)
			if err != nil {
				b.Fatalf("Failed to create test file: %v", err)
			}
			defer os.Remove(tmpfile)

			b.ResetTimer()
			b.ReportAllocs()

			for i := 0; i < b.N; i++ {
				buffer, err := bm.LoadBuffer(tmpfile)
				if err != nil {
					b.Fatalf("Failed to load file: %v", err)
				}
				bm.CloseBuffer(buffer.ID())
			}
		})
	}
}

// BenchmarkLazyLoadingPerformance benchmarks lazy loading performance
func BenchmarkLazyLoadingPerformance(b *testing.B) {
	bm := NewBufferManager()
	defer bm.Shutdown()

	// Create large file for lazy loading
	largeFileSize := 20 * 1024 * 1024 // 20MB
	tmpfile, err := createTestFile(largeFileSize)
	if err != nil {
		b.Fatalf("Failed to create large test file: %v", err)
	}
	defer os.Remove(tmpfile)

	b.ResetTimer()
	b.ReportAllocs()

	for i := 0; i < b.N; i++ {
		buffer, err := bm.LoadBuffer(tmpfile)
		if err != nil {
			b.Fatalf("Failed to load file: %v", err)
		}

		// Access small portion to trigger chunk loading
		_ = buffer.GetText(0, 1024)

		bm.CloseBuffer(buffer.ID())
	}
}

// BenchmarkStreamingLoadingPerformance benchmarks streaming loading performance
func BenchmarkStreamingLoadingPerformance(b *testing.B) {
	bm := NewBufferManager()
	defer bm.Shutdown()

	// Create test file
	fileSize := 5 * 1024 * 1024 // 5MB
	chunkSize := 64 * 1024      // 64KB chunks

	tmpfile, err := createTestFile(fileSize)
	if err != nil {
		b.Fatalf("Failed to create test file: %v", err)
	}
	defer os.Remove(tmpfile)

	b.ResetTimer()
	b.ReportAllocs()

	for i := 0; i < b.N; i++ {
		buffer, err := bm.LoadBufferStreaming(tmpfile, chunkSize)
		if err != nil {
			b.Fatalf("Failed to load file with streaming: %v", err)
		}
		bm.CloseBuffer(buffer.ID())
	}
}

// Helper function to create test files of specified size
func createTestFile(size int) (string, error) {
	tmpfile, err := os.CreateTemp("", "file_loading_test")
	if err != nil {
		return "", err
	}

	// Create content with repeating pattern for better compression testing
	pattern := "This is a test file content line for performance testing.\n"
	patternSize := len(pattern)

	written := 0
	for written < size {
		writeSize := patternSize
		if written+writeSize > size {
			writeSize = size - written
		}

		if _, err := tmpfile.Write([]byte(pattern[:writeSize])); err != nil {
			tmpfile.Close()
			os.Remove(tmpfile.Name())
			return "", err
		}

		written += writeSize
	}

	tmpfile.Close()
	return tmpfile.Name(), nil
}

// TestMemoryCleanupAfterFileLoading tests automatic memory cleanup after file loading
func TestMemoryCleanupAfterFileLoading(t *testing.T) {
	bm := NewBufferManager()
	defer bm.Shutdown()

	// Load multiple files and verify memory is cleaned up
	fileSize := 1024 * 1024 // 1MB each
	numFiles := 10

	var buffers []*Buffer

	// Load multiple files
	for i := 0; i < numFiles; i++ {
		tmpfile, err := createTestFile(fileSize)
		if err != nil {
			t.Fatalf("Failed to create test file %d: %v", i, err)
		}
		defer os.Remove(tmpfile)

		buffer, err := bm.LoadBuffer(tmpfile)
		if err != nil {
			t.Fatalf("Failed to load file %d: %v", i, err)
		}
		buffers = append(buffers, buffer)
	}

	// Measure memory usage
	memBefore := bm.GetMemoryUsage()

	// Close all buffers
	for _, buffer := range buffers {
		bm.CloseBuffer(buffer.ID())
	}

	// Trigger memory optimization
	bm.OptimizeMemoryAllocation()

	// Force garbage collection
	runtime.GC()
	time.Sleep(100 * time.Millisecond) // Allow cleanup to complete

	// Measure memory after cleanup
	memAfter := bm.GetMemoryUsage()

	// Memory should be significantly reduced after cleanup
	memoryReduction := memBefore - memAfter
	expectedReduction := int64(numFiles * fileSize / 2) // At least 50% should be cleaned up

	if memoryReduction < expectedReduction {
		t.Errorf("Insufficient memory cleanup: reduced %d bytes, expected at least %d bytes",
			memoryReduction, expectedReduction)
	}

	t.Logf("Memory cleanup test: before=%d bytes, after=%d bytes, reduction=%d bytes",
		memBefore, memAfter, memoryReduction)
}
