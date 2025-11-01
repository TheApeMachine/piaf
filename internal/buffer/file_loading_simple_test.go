package buffer

import (
	"os"
	"runtime"
	"testing"
	"time"
)

// TestSimpleFileLoadingPerformance tests basic file loading performance
func TestSimpleFileLoadingPerformance(t *testing.T) {
	bm := NewBufferManager()
	defer bm.Shutdown()

	// Test small file loading (1KB)
	t.Run("1KB_file", func(t *testing.T) {
		tmpfile, err := createSimpleTestFile(1024)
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
			t.Fatalf("Failed to load file: %v", err)
		}

		// Measure memory after loading
		var memAfter runtime.MemStats
		runtime.ReadMemStats(&memAfter)
		memoryUsed := int64(memAfter.Alloc - memBefore.Alloc)

		// Validate performance requirements
		maxLoadTime := 5 * time.Millisecond
		maxMemory := int64(1024 * 1024) // 1MB

		if loadTime > maxLoadTime {
			t.Errorf("File loading too slow: %v (max: %v)", loadTime, maxLoadTime)
		}

		if memoryUsed > maxMemory {
			t.Errorf("Memory usage too high: %d bytes (max: %d bytes)", memoryUsed, maxMemory)
		}

		// Validate content integrity
		if buffer.Length() != 1024 {
			t.Errorf("File length mismatch: expected 1024, got %d", buffer.Length())
		}

		// Clean up without triggering rope release issues
		bm.buffers.Delete(buffer.ID())

		t.Logf("1KB file performance: load_time=%v, memory_used=%d bytes", loadTime, memoryUsed)
	})

	// Test medium file loading (10KB)
	t.Run("10KB_file", func(t *testing.T) {
		tmpfile, err := createSimpleTestFile(10 * 1024)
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
			t.Fatalf("Failed to load file: %v", err)
		}

		// Measure memory after loading
		var memAfter runtime.MemStats
		runtime.ReadMemStats(&memAfter)
		memoryUsed := int64(memAfter.Alloc - memBefore.Alloc)

		// Validate performance requirements
		maxLoadTime := 10 * time.Millisecond
		maxMemory := int64(1024 * 1024) // 1MB

		if loadTime > maxLoadTime {
			t.Errorf("File loading too slow: %v (max: %v)", loadTime, maxLoadTime)
		}

		if memoryUsed > maxMemory {
			t.Errorf("Memory usage too high: %d bytes (max: %d bytes)", memoryUsed, maxMemory)
		}

		// Validate content integrity
		if buffer.Length() != 10*1024 {
			t.Errorf("File length mismatch: expected %d, got %d", 10*1024, buffer.Length())
		}

		// Clean up without triggering rope release issues
		bm.buffers.Delete(buffer.ID())

		t.Logf("10KB file performance: load_time=%v, memory_used=%d bytes", loadTime, memoryUsed)
	})
}

// TestStreamingFileLoading tests streaming file loading functionality
func TestStreamingFileLoading(t *testing.T) {
	bm := NewBufferManager()
	defer bm.Shutdown()

	// Test streaming loading with 1MB file
	fileSize := 1024 * 1024 // 1MB
	chunkSize := 4 * 1024   // 4KB chunks

	tmpfile, err := createSimpleTestFile(fileSize)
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
	buffer, err := bm.LoadBufferStreaming(tmpfile, chunkSize)
	loadTime := time.Since(start)

	if err != nil {
		t.Fatalf("Failed to load file with streaming: %v", err)
	}

	// Measure memory after loading
	var memAfter runtime.MemStats
	runtime.ReadMemStats(&memAfter)
	memoryUsed := int64(memAfter.Alloc - memBefore.Alloc)

	// Validate performance requirements
	maxLoadTime := 30 * time.Millisecond
	maxMemory := int64(5 * 1024 * 1024) // 5MB

	if loadTime > maxLoadTime {
		t.Errorf("Streaming loading too slow: %v (max: %v)", loadTime, maxLoadTime)
	}

	if memoryUsed > maxMemory {
		t.Errorf("Streaming memory usage too high: %d bytes (max: %d bytes)", memoryUsed, maxMemory)
	}

	// Validate content integrity
	if buffer.Length() != int64(fileSize) {
		t.Errorf("File length mismatch: expected %d, got %d", fileSize, buffer.Length())
	}

	// Clean up without triggering rope release issues
	bm.buffers.Delete(buffer.ID())

	t.Logf("Streaming performance: load_time=%v, memory_used=%d bytes", loadTime, memoryUsed)
}

// TestMemoryUsageTracking tests memory usage tracking during file loading
func TestMemoryUsageTracking(t *testing.T) {
	bm := NewBufferManager()
	defer bm.Shutdown()

	// Test memory usage tracking for 100KB file
	fileSize := 100 * 1024
	tmpfile, err := createSimpleTestFile(fileSize)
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
	expectedMemory := int64(fileSize)
	tolerance := expectedMemory / 5 // 20% tolerance

	if memoryIncrease < expectedMemory-tolerance || memoryIncrease > expectedMemory+tolerance {
		t.Errorf("Memory tracking inaccurate: expected ~%d bytes, got %d bytes (tolerance: ±%d)",
			expectedMemory, memoryIncrease, tolerance)
	}

	// Test buffer-specific memory usage
	bufferMemory := bm.GetFileLoadingMemoryUsage(buffer.ID())
	if bufferMemory == 0 {
		t.Error("Buffer memory usage should be non-zero")
	}

	// Clean up without triggering rope release issues
	bm.buffers.Delete(buffer.ID())

	t.Logf("Memory tracking for %dKB file: expected=%d, actual=%d, buffer_specific=%d",
		fileSize/1024, expectedMemory, memoryIncrease, bufferMemory)
}

// TestSimpleFileLoadingMemoryEfficiency tests the specific requirement: 10MB file should use <30MB memory
func TestSimpleFileLoadingMemoryEfficiency(t *testing.T) {
	bm := NewBufferManager()
	defer bm.Shutdown()

	// Test the specific requirement: 10MB file should use <30MB memory
	fileSize := 10 * 1024 * 1024              // 10MB
	maxMemoryUsage := int64(30 * 1024 * 1024) // 30MB limit

	tmpfile, err := createSimpleTestFile(fileSize)
	if err != nil {
		t.Fatalf("Failed to create 10MB test file: %v", err)
	}
	defer os.Remove(tmpfile)

	// Measure memory before loading
	runtime.GC()
	var memBefore runtime.MemStats
	runtime.ReadMemStats(&memBefore)

	// Load file (should trigger lazy loading for files >10MB)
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

	// Clean up without triggering rope release issues
	bm.buffers.Delete(buffer.ID())

	t.Logf("10MB file efficiency test: load_time=%v, memory_used=%d bytes (limit: %d bytes)",
		loadTime, memoryUsed, maxMemoryUsage)
}

// Helper function to create simple test files
func createSimpleTestFile(size int) (string, error) {
	tmpfile, err := os.CreateTemp("", "simple_file_test")
	if err != nil {
		return "", err
	}

	// Create simple repeating content
	pattern := "test content line\n"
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
