package buffer

import (
	"os"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestBufferManagerBasicOperations(t *testing.T) {
	bm := NewBufferManager()
	defer bm.Shutdown()

	// Test creating a buffer
	buffer := bm.CreateBuffer()
	if buffer == nil {
		t.Fatal("CreateBuffer should return a valid buffer")
	}

	if buffer.Length() != 0 {
		t.Errorf("New buffer should have length 0, got %d", buffer.Length())
	}

	// Test buffer retrieval
	retrievedBuffer, exists := bm.GetBuffer(buffer.ID())
	if !exists {
		t.Error("Buffer should exist after creation")
	}

	if retrievedBuffer.ID() != buffer.ID() {
		t.Errorf("Retrieved buffer ID mismatch: expected %s, got %s", buffer.ID(), retrievedBuffer.ID())
	}

	// Test buffer listing
	bufferIDs := bm.ListBuffers()
	if len(bufferIDs) != 1 {
		t.Errorf("Expected 1 buffer, got %d", len(bufferIDs))
	}

	// Test buffer closing
	err := bm.CloseBuffer(buffer.ID())
	if err != nil {
		t.Errorf("CloseBuffer failed: %v", err)
	}

	// Verify buffer is removed
	_, exists = bm.GetBuffer(buffer.ID())
	if exists {
		t.Error("Buffer should not exist after closing")
	}
}

func TestBufferManagerFileOperations(t *testing.T) {
	bm := NewBufferManager()
	defer bm.Shutdown()

	// Create a temporary file
	tmpfile, err := os.CreateTemp("", "buffer_manager_test")
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(tmpfile.Name())

	content := "Test file content for buffer manager"
	if _, err := tmpfile.Write([]byte(content)); err != nil {
		t.Fatal(err)
	}
	tmpfile.Close()

	// Test loading buffer from file
	buffer, err := bm.LoadBuffer(tmpfile.Name())
	if err != nil {
		t.Errorf("LoadBuffer failed: %v", err)
	}

	if buffer.GetAllText() != content {
		t.Errorf("Expected content %q, got %q", content, buffer.GetAllText())
	}

	if buffer.Filename() != tmpfile.Name() {
		t.Errorf("Expected filename %q, got %q", tmpfile.Name(), buffer.Filename())
	}

	// Test modification and save
	err = buffer.Insert(buffer.Length(), " - modified")
	if err != nil {
		t.Errorf("Insert failed: %v", err)
	}

	if !buffer.IsDirty() {
		t.Error("Buffer should be dirty after modification")
	}

	// Test atomic save
	err = bm.SaveBuffer(buffer.ID())
	if err != nil {
		t.Errorf("SaveBuffer failed: %v", err)
	}

	if buffer.IsDirty() {
		t.Error("Buffer should not be dirty after save")
	}

	// Verify file was saved correctly
	savedContent, err := os.ReadFile(tmpfile.Name())
	if err != nil {
		t.Fatal(err)
	}

	expected := content + " - modified"
	if string(savedContent) != expected {
		t.Errorf("Expected saved content %q, got %q", expected, string(savedContent))
	}
}

func TestBufferManagerMemoryMapping(t *testing.T) {
	bm := NewBufferManager()
	defer bm.Shutdown()

	// Create a large temporary file (larger than mmap threshold)
	tmpfile, err := os.CreateTemp("", "large_buffer_test")
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(tmpfile.Name())

	// Create content larger than 100MB threshold
	largeContent := strings.Repeat("Large file content line\n", 5*1024*1024) // ~125MB
	if _, err := tmpfile.Write([]byte(largeContent)); err != nil {
		t.Fatal(err)
	}
	tmpfile.Close()

	// Test loading large file (should use memory mapping)
	start := time.Now()
	buffer, err := bm.LoadBuffer(tmpfile.Name())
	loadTime := time.Since(start)

	if err != nil {
		t.Errorf("LoadBuffer failed for large file: %v", err)
	}

	// Verify content is correct
	if len(buffer.GetAllText()) != len(largeContent) {
		t.Errorf("Large file content length mismatch")
	}

	// Check that loading was reasonably fast (should be faster with mmap)
	if loadTime > 5*time.Second {
		t.Errorf("Large file loading too slow: %v", loadTime)
	}

	// Check buffer manager stats
	stats := bm.GetBufferStats()
	if stats.MappedFiles == 0 {
		t.Error("Expected memory-mapped files in stats")
	}

	t.Logf("Large file load time: %v", loadTime)
	t.Logf("Buffer stats: %+v", stats)
}

func TestBufferManagerConcurrency(t *testing.T) {
	bm := NewBufferManager()
	defer bm.Shutdown()

	const numGoroutines = 10
	const numOperations = 100

	done := make(chan bool, numGoroutines)

	// Test concurrent buffer creation and operations
	for i := 0; i < numGoroutines; i++ {
		go func(id int) {
			defer func() { done <- true }()

			for j := 0; j < numOperations; j++ {
				// Create buffer
				buffer := bm.CreateBuffer()

				// Perform operations
				buffer.Insert(0, "test content")
				_ = buffer.GetAllText()
				_ = buffer.Length()

				// Close buffer
				bm.CloseBuffer(buffer.ID())
			}
		}(i)
	}

	// Wait for all goroutines to complete
	for i := 0; i < numGoroutines; i++ {
		select {
		case <-done:
		case <-time.After(30 * time.Second):
			t.Fatal("Concurrency test timed out")
		}
	}

	// Verify no buffers are left
	bufferCount := bm.GetBufferCount()
	if bufferCount != 0 {
		t.Errorf("Expected 0 buffers after concurrent test, got %d", bufferCount)
	}
}

func TestBufferManagerPerformance(t *testing.T) {
	bm := NewBufferManager()
	defer bm.Shutdown()

	// Test buffer creation performance
	start := time.Now()
	buffers := make([]*Buffer, 1000)
	for i := 0; i < 1000; i++ {
		buffers[i] = bm.CreateBuffer()
	}
	createTime := time.Since(start)

	avgCreate := createTime / 1000
	if avgCreate > time.Millisecond {
		t.Errorf("Buffer creation too slow: %v (target: < 1ms)", avgCreate)
	}

	// Test buffer operations performance
	start = time.Now()
	for _, buffer := range buffers {
		buffer.Insert(0, "performance test")
		_ = buffer.GetAllText()
	}
	opTime := time.Since(start)

	avgOp := opTime / 1000
	if avgOp > time.Millisecond {
		t.Errorf("Buffer operations too slow: %v (target: < 1ms)", avgOp)
	}

	// Clean up
	for _, buffer := range buffers {
		bm.CloseBuffer(buffer.ID())
	}

	t.Logf("Performance results:")
	t.Logf("  Average buffer creation: %v", avgCreate)
	t.Logf("  Average buffer operation: %v", avgOp)
}

func TestBufferManagerMemoryEfficiency(t *testing.T) {
	bm := NewBufferManager()
	defer bm.Shutdown()

	// Measure memory before operations
	runtime.GC()
	var m1 runtime.MemStats
	runtime.ReadMemStats(&m1)

	// Create and destroy many buffers to test pooling
	for i := 0; i < 1000; i++ {
		buffer := bm.CreateBuffer()
		buffer.Insert(0, "memory test content")
		_ = buffer.GetAllText()
		bm.CloseBuffer(buffer.ID())
	}

	// Force garbage collection
	runtime.GC()
	var m2 runtime.MemStats
	runtime.ReadMemStats(&m2)

	// Use TotalAlloc to avoid underflow issues
	allocatedMemory := m2.TotalAlloc - m1.TotalAlloc

	// Memory usage should be reasonable due to pooling
	if allocatedMemory > 50*1024*1024 { // 50MB threshold (more reasonable for total alloc)
		t.Errorf("Excessive memory allocation: %d bytes", allocatedMemory)
	}

	t.Logf("Total memory allocated for 1000 buffer operations: %d KB", allocatedMemory/1024)
	t.Logf("Current heap size: %d KB", m2.Alloc/1024)
}

func TestBufferManagerStats(t *testing.T) {
	bm := NewBufferManager()
	defer bm.Shutdown()

	// Create some buffers
	buffer1 := bm.CreateBuffer()
	buffer2 := bm.CreateBuffer()

	// Modify one buffer
	buffer1.Insert(0, "test content")

	// Use buffer2 to avoid unused variable error
	_ = buffer2.Length()

	// Get stats
	stats := bm.GetBufferStats()

	if stats.BufferCount != 2 {
		t.Errorf("Expected 2 buffers, got %d", stats.BufferCount)
	}

	if stats.DirtyBuffers != 1 {
		t.Errorf("Expected 1 dirty buffer, got %d", stats.DirtyBuffers)
	}

	if stats.TotalSize == 0 {
		t.Error("Expected non-zero total size")
	}

	// Test memory usage calculation
	memUsage := bm.GetMemoryUsage()
	if memUsage == 0 {
		t.Error("Expected non-zero memory usage")
	}

	t.Logf("Buffer manager stats: %+v", stats)
	t.Logf("Memory usage: %d bytes", memUsage)
}

func TestBufferManagerErrorHandling(t *testing.T) {
	bm := NewBufferManager()
	defer bm.Shutdown()

	// Test loading non-existent file
	_, err := bm.LoadBuffer("/non/existent/file.txt")
	if err == nil {
		t.Error("Expected error when loading non-existent file")
	}

	// Test operations on non-existent buffer
	err = bm.SaveBuffer("non-existent-buffer")
	if err == nil {
		t.Error("Expected error when saving non-existent buffer")
	}

	err = bm.CloseBuffer("non-existent-buffer")
	if err == nil {
		t.Error("Expected error when closing non-existent buffer")
	}

	// Test getting non-existent buffer
	_, exists := bm.GetBuffer("non-existent-buffer")
	if exists {
		t.Error("Expected false when getting non-existent buffer")
	}
}

func BenchmarkBufferManagerCreation(b *testing.B) {
	bm := NewBufferManager()
	defer bm.Shutdown()

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		buffer := bm.CreateBuffer()
		bm.CloseBuffer(buffer.ID())
	}
}

func BenchmarkBufferManagerFileLoading(b *testing.B) {
	// Create a test file
	tmpfile, err := os.CreateTemp("", "benchmark_test")
	if err != nil {
		b.Fatal(err)
	}
	defer os.Remove(tmpfile.Name())

	content := strings.Repeat("benchmark test content\n", 1000)
	if _, err := tmpfile.Write([]byte(content)); err != nil {
		b.Fatal(err)
	}
	tmpfile.Close()

	bm := NewBufferManager()
	defer bm.Shutdown()

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		buffer, err := bm.LoadBuffer(tmpfile.Name())
		if err != nil {
			b.Fatal(err)
		}
		bm.CloseBuffer(buffer.ID())
	}
}
