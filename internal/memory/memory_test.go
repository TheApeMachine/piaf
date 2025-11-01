// Package memory provides tests for memory optimization systems
package memory

import (
	"context"
	"testing"
	"time"
)

func TestObjectPool(t *testing.T) {
	// Test basic object pool functionality
	pool := NewObjectPool(
		func() *string {
			s := ""
			return &s
		},
		func(s *string) {
			*s = ""
		},
	)

	// Test Get/Put cycle
	obj1 := pool.Get()
	*obj1 = "test"
	pool.Put(obj1)

	obj2 := pool.Get()
	if *obj2 != "" {
		t.Errorf("Expected empty string after reset, got %s", *obj2)
	}

	// Test statistics
	stats := pool.GetStats()
	if stats.PoolHits == 0 {
		t.Error("Expected pool hits > 0")
	}
}

func TestSlicePool(t *testing.T) {
	pool := NewSlicePool[int](1000, 100)

	// Test getting slices of different sizes
	slice1 := pool.Get(50)
	if cap(*slice1) < 50 {
		t.Errorf("Expected capacity >= 50, got %d", cap(*slice1))
	}

	slice2 := pool.Get(150)
	if cap(*slice2) < 150 {
		t.Errorf("Expected capacity >= 150, got %d", cap(*slice2))
	}

	// Test putting slices back
	pool.Put(slice1)
	pool.Put(slice2)

	// Test statistics
	stats := pool.GetStats()
	if len(stats) == 0 {
		t.Error("Expected non-empty statistics")
	}
}

func TestMemoryArena(t *testing.T) {
	arena := NewMemoryArena(1024)

	// Test allocation
	ptr1 := arena.Allocate(64)
	if ptr1 == nil {
		t.Error("Expected non-nil pointer")
	}

	ptr2 := arena.Allocate(64)
	if ptr2 == nil {
		t.Error("Expected non-nil pointer")
	}

	// Test usage tracking
	used, total := arena.GetUsage()
	if used == 0 {
		t.Error("Expected used memory > 0")
	}
	if total != 1024 {
		t.Errorf("Expected total memory = 1024, got %d", total)
	}

	// Test reset
	arena.Reset()
	used, _ = arena.GetUsage()
	if used != 0 {
		t.Errorf("Expected used memory = 0 after reset, got %d", used)
	}
}

func TestStackAllocator(t *testing.T) {
	allocator := NewStackAllocator(1024)

	// Test allocation
	ptr1 := allocator.Alloc(64)
	if ptr1 == nil {
		t.Error("Expected non-nil pointer")
	}

	ptr2 := allocator.Alloc(64)
	if ptr2 == nil {
		t.Error("Expected non-nil pointer")
	}

	// Test statistics
	stats := allocator.GetStats()
	if stats.CurrentAllocated == 0 {
		t.Error("Expected allocated memory > 0")
	}

	// Test reset
	allocator.Reset()
	stats = allocator.GetStats()
	if stats.CurrentAllocated != 0 {
		t.Error("Expected allocated memory = 0 after reset")
	}
}

func TestPoolAllocator(t *testing.T) {
	allocator := NewPoolAllocator(64, 10)

	// Test allocation
	ptr1 := allocator.Alloc(32)
	if ptr1 == nil {
		t.Error("Expected non-nil pointer")
	}

	ptr2 := allocator.Alloc(64)
	if ptr2 == nil {
		t.Error("Expected non-nil pointer")
	}

	// Test free
	allocator.Free(ptr1)
	allocator.Free(ptr2)

	// Test statistics
	stats := allocator.GetStats()
	if stats.AllocationCount == 0 {
		t.Error("Expected allocation count > 0")
	}
	if stats.FreeCount == 0 {
		t.Error("Expected free count > 0")
	}
}

func TestMemoryMonitor(t *testing.T) {
	monitor := NewMemoryMonitor()
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()

	// Test starting and stopping
	monitor.Start(ctx)
	if !monitor.IsMonitoring() {
		t.Error("Expected monitor to be running")
	}

	// Wait a bit for monitoring to occur
	time.Sleep(50 * time.Millisecond)

	// Test getting stats
	stats := monitor.GetStats()
	// HeapAlloc is uint64, so it's always >= 0, just verify it's accessible
	_ = stats.HeapAlloc // Verify the field is accessible

	// Test pressure level
	level := monitor.GetCurrentLevel()
	if level < PressureLow || level > PressureCritical {
		t.Errorf("Invalid pressure level: %v", level)
	}

	monitor.Stop()
}

func TestBufferEvictionManager(t *testing.T) {
	manager := NewBufferEvictionManager(LRU)

	// Register some test buffers
	buffer1 := BufferInfo{
		ID:           "buffer1",
		Size:         1024,
		LastAccessed: time.Now().Add(-time.Hour),
		AccessCount:  1,
		CreatedAt:    time.Now().Add(-time.Hour),
		Priority:     1,
		Dirty:        false,
		Filename:     "test1.txt",
	}

	buffer2 := BufferInfo{
		ID:           "buffer2",
		Size:         2048,
		LastAccessed: time.Now(),
		AccessCount:  10,
		CreatedAt:    time.Now(),
		Priority:     2,
		Dirty:        true,
		Filename:     "test2.txt",
	}

	manager.RegisterBuffer(buffer1)
	manager.RegisterBuffer(buffer2)

	// Test buffer count
	if manager.GetBufferCount() != 2 {
		t.Errorf("Expected 2 buffers, got %d", manager.GetBufferCount())
	}

	// Test total size
	expectedSize := int64(1024 + 2048)
	if manager.GetTotalSize() != expectedSize {
		t.Errorf("Expected total size %d, got %d", expectedSize, manager.GetTotalSize())
	}

	// Test getting candidates
	candidates := manager.GetTopCandidates(1)
	if len(candidates) == 0 {
		t.Error("Expected at least one eviction candidate")
	}

	// Test statistics
	stats := manager.GetStats()
	if stats.TrackedBuffers != 2 {
		t.Errorf("Expected 2 tracked buffers, got %d", stats.TrackedBuffers)
	}
}

func TestSystemOptimizer(t *testing.T) {
	optimizer := NewSystemOptimizer()
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()

	// Test starting and stopping
	optimizer.Start(ctx)
	time.Sleep(50 * time.Millisecond)

	// Test getting stats
	stats := optimizer.GetOptimizationStats()
	if !stats.IsRunning {
		t.Error("Expected optimizer to be running")
	}

	optimizer.Stop()
}

func TestGlobalPools(t *testing.T) {
	// Test global byte pool
	bytes := Global.BytePool.Get(1024)
	if len(bytes) != 0 || cap(bytes) < 1024 {
		t.Errorf("Expected empty slice with capacity >= 1024, got len=%d cap=%d", len(bytes), cap(bytes))
	}
	Global.BytePool.Put(bytes)

	// Test global string pool
	str := Global.StringPool.Get()
	if *str != "" {
		t.Errorf("Expected empty string, got %s", *str)
	}
	Global.StringPool.Put(str)

	// Test global rune pool
	runes := Global.RunePool.Get(100)
	if len(*runes) != 0 || cap(*runes) < 100 {
		t.Errorf("Expected empty slice with capacity >= 100, got len=%d cap=%d", len(*runes), cap(*runes))
	}
	Global.RunePool.Put(runes)

	// Test global stats
	stats := GetGlobalStats()
	if stats == nil {
		t.Error("Expected non-nil global stats")
	}
}

func BenchmarkObjectPool(b *testing.B) {
	pool := NewObjectPool(
		func() *string {
			s := ""
			return &s
		},
		func(s *string) {
			*s = ""
		},
	)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		obj := pool.Get()
		pool.Put(obj)
	}
}

func BenchmarkStackAllocator(b *testing.B) {
	allocator := NewStackAllocator(1024 * 1024) // 1MB

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ptr := allocator.Alloc(64)
		if ptr == nil {
			allocator.Reset()
			ptr = allocator.Alloc(64)
		}
	}
}

func BenchmarkHotPathAllocator(b *testing.B) {
	allocator := NewHotPathAllocator(1024 * 1024) // 1MB

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ptr := allocator.FastAlloc(64)
		if ptr == nil {
			allocator.Reset()
			ptr = allocator.FastAlloc(64)
		}
	}
}

func BenchmarkGlobalBytePool(b *testing.B) {
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		bytes := Global.BytePool.Get(1024)
		Global.BytePool.Put(bytes)
	}
}
