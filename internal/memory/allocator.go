// Package memory provides custom memory allocators for hot paths
package memory

import (
	"sync"
	"sync/atomic"
	"unsafe"
)

// Allocator provides custom memory allocation for performance-critical paths
type Allocator interface {
	Alloc(size uintptr) unsafe.Pointer
	Free(ptr unsafe.Pointer)
	Reset()
	GetStats() AllocatorStats
}

// AllocatorStats contains allocator performance statistics
type AllocatorStats struct {
	TotalAllocated   int64
	TotalFreed       int64
	CurrentAllocated int64
	AllocationCount  int64
	FreeCount        int64
	FragmentationPct float64
}

// StackAllocator provides extremely fast stack-based allocation for temporary objects
type StackAllocator struct {
	buffer    []byte
	offset    int64
	size      int64
	allocated int64
	count     int64
	mu        sync.Mutex
}

// NewStackAllocator creates a new stack allocator with the specified size
func NewStackAllocator(size int64) *StackAllocator {
	return &StackAllocator{
		buffer: make([]byte, size),
		size:   size,
	}
}

// Alloc allocates memory from the stack (LIFO order)
func (sa *StackAllocator) Alloc(size uintptr) unsafe.Pointer {
	sa.mu.Lock()
	defer sa.mu.Unlock()

	// Align to 8-byte boundary for better performance
	alignedSize := (size + 7) &^ 7

	if sa.offset+int64(alignedSize) > sa.size {
		return nil // Stack overflow
	}

	ptr := unsafe.Pointer(&sa.buffer[sa.offset])
	sa.offset += int64(alignedSize)
	atomic.AddInt64(&sa.allocated, int64(alignedSize))
	atomic.AddInt64(&sa.count, 1)

	return ptr
}

// Free is a no-op for stack allocator (use Reset instead)
func (sa *StackAllocator) Free(ptr unsafe.Pointer) {
	// Stack allocator doesn't support individual frees
	// Use Reset() to free all allocations
}

// Reset resets the stack allocator, freeing all allocations
func (sa *StackAllocator) Reset() {
	sa.mu.Lock()
	defer sa.mu.Unlock()

	atomic.AddInt64(&sa.allocated, -sa.offset)
	sa.offset = 0
}

// GetStats returns current allocator statistics
func (sa *StackAllocator) GetStats() AllocatorStats {
	return AllocatorStats{
		TotalAllocated:   atomic.LoadInt64(&sa.allocated),
		CurrentAllocated: sa.offset,
		AllocationCount:  atomic.LoadInt64(&sa.count),
		FragmentationPct: 0, // Stack allocator has no fragmentation
	}
}

// PoolAllocator provides fixed-size block allocation with free list management
type PoolAllocator struct {
	blockSize  uintptr
	blocks     [][]byte
	freeList   []unsafe.Pointer
	allocated  int64
	freed      int64
	allocCount int64
	freeCount  int64
	mu         sync.Mutex
}

// NewPoolAllocator creates a new pool allocator for fixed-size blocks
func NewPoolAllocator(blockSize uintptr, initialBlocks int) *PoolAllocator {
	pa := &PoolAllocator{
		blockSize: blockSize,
		blocks:    make([][]byte, 0, 10),
		freeList:  make([]unsafe.Pointer, 0, initialBlocks),
	}

	// Pre-allocate initial blocks
	pa.addBlocks(initialBlocks)

	return pa
}

// addBlocks adds more blocks to the allocator
func (pa *PoolAllocator) addBlocks(count int) {
	blockData := make([]byte, pa.blockSize*uintptr(count))
	pa.blocks = append(pa.blocks, blockData)

	// Add individual blocks to free list
	for i := 0; i < count; i++ {
		offset := uintptr(i) * pa.blockSize
		ptr := unsafe.Pointer(&blockData[offset])
		pa.freeList = append(pa.freeList, ptr)
	}
}

// Alloc allocates a fixed-size block
func (pa *PoolAllocator) Alloc(size uintptr) unsafe.Pointer {
	if size > pa.blockSize {
		return nil // Size too large for this pool
	}

	pa.mu.Lock()
	defer pa.mu.Unlock()

	// Check if we need more blocks
	if len(pa.freeList) == 0 {
		pa.addBlocks(100) // Add 100 more blocks
	}

	// Pop from free list
	ptr := pa.freeList[len(pa.freeList)-1]
	pa.freeList = pa.freeList[:len(pa.freeList)-1]

	atomic.AddInt64(&pa.allocated, int64(pa.blockSize))
	atomic.AddInt64(&pa.allocCount, 1)

	return ptr
}

// Free returns a block to the free list
func (pa *PoolAllocator) Free(ptr unsafe.Pointer) {
	if ptr == nil {
		return
	}

	pa.mu.Lock()
	defer pa.mu.Unlock()

	pa.freeList = append(pa.freeList, ptr)
	atomic.AddInt64(&pa.freed, int64(pa.blockSize))
	atomic.AddInt64(&pa.freeCount, 1)
}

// Reset clears all allocations and rebuilds free list
func (pa *PoolAllocator) Reset() {
	pa.mu.Lock()
	defer pa.mu.Unlock()

	// Rebuild free list from all blocks
	pa.freeList = pa.freeList[:0]
	for _, blockData := range pa.blocks {
		blockCount := len(blockData) / int(pa.blockSize)
		for i := 0; i < blockCount; i++ {
			offset := uintptr(i) * pa.blockSize
			ptr := unsafe.Pointer(&blockData[offset])
			pa.freeList = append(pa.freeList, ptr)
		}
	}

	atomic.StoreInt64(&pa.allocated, 0)
	atomic.StoreInt64(&pa.freed, 0)
}

// GetStats returns current allocator statistics
func (pa *PoolAllocator) GetStats() AllocatorStats {
	allocated := atomic.LoadInt64(&pa.allocated)
	freed := atomic.LoadInt64(&pa.freed)

	return AllocatorStats{
		TotalAllocated:   allocated,
		TotalFreed:       freed,
		CurrentAllocated: allocated - freed,
		AllocationCount:  atomic.LoadInt64(&pa.allocCount),
		FreeCount:        atomic.LoadInt64(&pa.freeCount),
		FragmentationPct: 0, // Pool allocator has no fragmentation
	}
}

// MultiSizeAllocator provides allocation for multiple size classes
type MultiSizeAllocator struct {
	allocators map[uintptr]*PoolAllocator
	fallback   Allocator
	mu         sync.RWMutex
}

// NewMultiSizeAllocator creates a new multi-size allocator with common size classes
func NewMultiSizeAllocator() *MultiSizeAllocator {
	msa := &MultiSizeAllocator{
		allocators: make(map[uintptr]*PoolAllocator),
		fallback:   NewStackAllocator(10 * 1024 * 1024), // 10MB fallback
	}

	// Common size classes for text editor operations
	sizes := []uintptr{8, 16, 32, 64, 128, 256, 512, 1024, 2048, 4096}
	for _, size := range sizes {
		msa.allocators[size] = NewPoolAllocator(size, 100)
	}

	return msa
}

// Alloc allocates memory using the appropriate size class
func (msa *MultiSizeAllocator) Alloc(size uintptr) unsafe.Pointer {
	// Find the smallest size class that fits
	var bestSize uintptr = ^uintptr(0) // Max uintptr value

	msa.mu.RLock()
	for allocSize := range msa.allocators {
		if allocSize >= size && allocSize < bestSize {
			bestSize = allocSize
		}
	}

	if bestSize != ^uintptr(0) {
		allocator := msa.allocators[bestSize]
		msa.mu.RUnlock()
		return allocator.Alloc(size)
	}
	msa.mu.RUnlock()

	// Use fallback for large or unusual sizes
	return msa.fallback.Alloc(size)
}

// Free returns memory to the appropriate allocator
func (msa *MultiSizeAllocator) Free(ptr unsafe.Pointer) {
	// For simplicity, we don't track which allocator a pointer came from
	// In a production system, you might embed size information in the allocation
	// For now, we'll just ignore individual frees and rely on Reset()
}

// Reset resets all allocators
func (msa *MultiSizeAllocator) Reset() {
	msa.mu.RLock()
	defer msa.mu.RUnlock()

	for _, allocator := range msa.allocators {
		allocator.Reset()
	}
	msa.fallback.Reset()
}

// GetStats returns aggregated statistics for all allocators
func (msa *MultiSizeAllocator) GetStats() AllocatorStats {
	msa.mu.RLock()
	defer msa.mu.RUnlock()

	var totalStats AllocatorStats

	for _, allocator := range msa.allocators {
		stats := allocator.GetStats()
		totalStats.TotalAllocated += stats.TotalAllocated
		totalStats.TotalFreed += stats.TotalFreed
		totalStats.CurrentAllocated += stats.CurrentAllocated
		totalStats.AllocationCount += stats.AllocationCount
		totalStats.FreeCount += stats.FreeCount
	}

	// Add fallback stats
	fallbackStats := msa.fallback.GetStats()
	totalStats.TotalAllocated += fallbackStats.TotalAllocated
	totalStats.TotalFreed += fallbackStats.TotalFreed
	totalStats.CurrentAllocated += fallbackStats.CurrentAllocated
	totalStats.AllocationCount += fallbackStats.AllocationCount
	totalStats.FreeCount += fallbackStats.FreeCount

	return totalStats
}

// HotPathAllocator provides ultra-fast allocation for the most performance-critical paths
type HotPathAllocator struct {
	buffer     []byte
	offset     int64
	size       int64
	resetCount int64
}

// NewHotPathAllocator creates a new hot path allocator optimized for minimal overhead
func NewHotPathAllocator(size int64) *HotPathAllocator {
	return &HotPathAllocator{
		buffer: make([]byte, size),
		size:   size,
	}
}

// FastAlloc provides ultra-fast allocation without locking (not thread-safe)
func (hpa *HotPathAllocator) FastAlloc(size uintptr) unsafe.Pointer {
	// Align to 8-byte boundary for better performance
	alignedSize := (size + 7) &^ 7

	newOffset := hpa.offset + int64(alignedSize)
	if newOffset > hpa.size {
		// Reset and try again with optimized reset
		hpa.offset = 0
		atomic.AddInt64(&hpa.resetCount, 1)
		newOffset = int64(alignedSize)

		if newOffset > hpa.size {
			return nil // Still too large
		}
	}

	ptr := unsafe.Pointer(&hpa.buffer[hpa.offset])
	hpa.offset = newOffset
	return ptr
}

// FastAllocZeroed provides ultra-fast zero-initialized allocation
func (hpa *HotPathAllocator) FastAllocZeroed(size uintptr) unsafe.Pointer {
	ptr := hpa.FastAlloc(size)
	if ptr != nil {
		// Use optimized zero clearing for small allocations
		if size <= 64 {
			// Unrolled loop for small sizes
			buf := (*[64]byte)(ptr)
			for i := uintptr(0); i < size; i++ {
				buf[i] = 0
			}
		} else {
			// Use slice clearing for larger allocations
			slice := (*[]byte)(unsafe.Pointer(&struct {
				data unsafe.Pointer
				len  int
				cap  int
			}{ptr, int(size), int(size)}))
			for i := range *slice {
				(*slice)[i] = 0
			}
		}
	}
	return ptr
}

// Alloc provides thread-safe allocation (slower than FastAlloc)
func (hpa *HotPathAllocator) Alloc(size uintptr) unsafe.Pointer {
	// Use atomic operations for thread safety
	alignedSize := (size + 7) &^ 7

	for {
		currentOffset := atomic.LoadInt64(&hpa.offset)
		newOffset := currentOffset + int64(alignedSize)

		if newOffset > hpa.size {
			// Try to reset
			if atomic.CompareAndSwapInt64(&hpa.offset, currentOffset, 0) {
				atomic.AddInt64(&hpa.resetCount, 1)
				continue
			}
			// Someone else reset, try again
			continue
		}

		if atomic.CompareAndSwapInt64(&hpa.offset, currentOffset, newOffset) {
			return unsafe.Pointer(&hpa.buffer[currentOffset])
		}
		// CAS failed, try again
	}
}

// Free is a no-op for hot path allocator
func (hpa *HotPathAllocator) Free(ptr unsafe.Pointer) {
	// No-op - use Reset() to free all
}

// Reset resets the allocator
func (hpa *HotPathAllocator) Reset() {
	atomic.StoreInt64(&hpa.offset, 0)
	atomic.AddInt64(&hpa.resetCount, 1)
}

// GetStats returns allocator statistics
func (hpa *HotPathAllocator) GetStats() AllocatorStats {
	return AllocatorStats{
		CurrentAllocated: atomic.LoadInt64(&hpa.offset),
		AllocationCount:  atomic.LoadInt64(&hpa.resetCount),
	}
}

// Global allocators for maximum performance
var (
	GlobalStackAllocator     = NewStackAllocator(5 * 1024 * 1024) // 5MB stack
	GlobalMultiSizeAllocator = NewMultiSizeAllocator()
	GlobalHotPathAllocator   = NewHotPathAllocator(1024 * 1024) // 1MB hot path
)

// GetGlobalAllocatorStats returns statistics for all global allocators
func GetGlobalAllocatorStats() map[string]AllocatorStats {
	return map[string]AllocatorStats{
		"stack":     GlobalStackAllocator.GetStats(),
		"multisize": GlobalMultiSizeAllocator.GetStats(),
		"hotpath":   GlobalHotPathAllocator.GetStats(),
	}
}
