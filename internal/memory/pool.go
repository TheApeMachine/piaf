// Package memory provides high-performance memory optimization systems
package memory

import (
	"runtime"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"
)

// PoolStats contains memory pool statistics for monitoring
type PoolStats struct {
	Allocations   int64
	Deallocations int64
	PoolHits      int64
	PoolMisses    int64
	CurrentSize   int64
	MaxSize       int64
	HitRate       float64
}

// ObjectPool provides a generic high-performance object pool with monitoring
type ObjectPool[T any] struct {
	pool      sync.Pool
	newFunc   func() *T
	resetFunc func(*T)

	// Performance metrics
	allocations   int64
	deallocations int64
	hits          int64
	misses        int64
	maxSize       int64
	currentSize   int64
}

// NewObjectPool creates a new generic object pool with custom allocator and reset functions
func NewObjectPool[T any](newFunc func() *T, resetFunc func(*T)) *ObjectPool[T] {
	pool := &ObjectPool[T]{
		newFunc:   newFunc,
		resetFunc: resetFunc,
		maxSize:   10000, // Default max size
	}

	pool.pool = sync.Pool{
		New: func() any {
			atomic.AddInt64(&pool.misses, 1)
			atomic.AddInt64(&pool.allocations, 1)
			atomic.AddInt64(&pool.currentSize, 1)
			return pool.newFunc()
		},
	}

	return pool
}

// Get retrieves an object from the pool with performance tracking
func (p *ObjectPool[T]) Get() *T {
	obj := p.pool.Get().(*T)
	atomic.AddInt64(&p.hits, 1)

	// Reset object state if reset function provided
	if p.resetFunc != nil {
		p.resetFunc(obj)
	}

	return obj
}

// Put returns an object to the pool with size limiting
func (p *ObjectPool[T]) Put(obj *T) {
	if obj == nil {
		return
	}

	// Check pool size limit to prevent unbounded growth
	currentSize := atomic.LoadInt64(&p.currentSize)
	if currentSize >= p.maxSize {
		// Pool is full, just discard the object
		atomic.AddInt64(&p.deallocations, 1)
		atomic.AddInt64(&p.currentSize, -1)
		return
	}

	atomic.AddInt64(&p.deallocations, 1)
	p.pool.Put(obj)
}

// GetStats returns current pool statistics
func (p *ObjectPool[T]) GetStats() PoolStats {
	hits := atomic.LoadInt64(&p.hits)
	misses := atomic.LoadInt64(&p.misses)
	total := hits + misses

	var hitRate float64
	if total > 0 {
		hitRate = float64(hits) / float64(total)
	}

	return PoolStats{
		Allocations:   atomic.LoadInt64(&p.allocations),
		Deallocations: atomic.LoadInt64(&p.deallocations),
		PoolHits:      hits,
		PoolMisses:    misses,
		CurrentSize:   atomic.LoadInt64(&p.currentSize),
		MaxSize:       p.maxSize,
		HitRate:       hitRate,
	}
}

// SetMaxSize sets the maximum pool size
func (p *ObjectPool[T]) SetMaxSize(maxSize int64) {
	atomic.StoreInt64(&p.maxSize, maxSize)
}

// Clear empties the pool and resets statistics
func (p *ObjectPool[T]) Clear() {
	// Create new pool to clear old objects
	p.pool = sync.Pool{
		New: func() any {
			atomic.AddInt64(&p.misses, 1)
			atomic.AddInt64(&p.allocations, 1)
			atomic.AddInt64(&p.currentSize, 1)
			return p.newFunc()
		},
	}

	// Reset statistics
	atomic.StoreInt64(&p.allocations, 0)
	atomic.StoreInt64(&p.deallocations, 0)
	atomic.StoreInt64(&p.hits, 0)
	atomic.StoreInt64(&p.misses, 0)
	atomic.StoreInt64(&p.currentSize, 0)
}

// SlicePool provides optimized slice pooling with size classes
type SlicePool[T any] struct {
	pools    []*ObjectPool[[]T] // Size class pools
	maxSize  int
	sizeStep int
}

// NewSlicePool creates a new slice pool with size classes for optimal memory usage
func NewSlicePool[T any](maxSize, sizeStep int) *SlicePool[T] {
	numPools := (maxSize / sizeStep) + 1
	pools := make([]*ObjectPool[[]T], numPools)

	for i := 0; i < numPools; i++ {
		capacity := (i + 1) * sizeStep
		pools[i] = NewObjectPool(
			func() *[]T {
				slice := make([]T, 0, capacity)
				return &slice
			},
			func(slice *[]T) {
				*slice = (*slice)[:0] // Reset length but keep capacity
			},
		)
	}

	return &SlicePool[T]{
		pools:    pools,
		maxSize:  maxSize,
		sizeStep: sizeStep,
	}
}

// Get retrieves a slice with at least the requested capacity
func (sp *SlicePool[T]) Get(minCapacity int) *[]T {
	if minCapacity > sp.maxSize {
		// Too large for pool, allocate directly
		slice := make([]T, 0, minCapacity)
		return &slice
	}

	// Find appropriate size class
	poolIndex := (minCapacity - 1) / sp.sizeStep
	if poolIndex >= len(sp.pools) {
		poolIndex = len(sp.pools) - 1
	}

	return sp.pools[poolIndex].Get()
}

// Put returns a slice to the appropriate pool
func (sp *SlicePool[T]) Put(slice *[]T) {
	if slice == nil {
		return
	}

	capacity := cap(*slice)
	if capacity > sp.maxSize {
		// Too large for pool, let GC handle it
		return
	}

	// Find appropriate size class
	poolIndex := (capacity - 1) / sp.sizeStep
	if poolIndex >= len(sp.pools) {
		return // Shouldn't happen, but be safe
	}

	sp.pools[poolIndex].Put(slice)
}

// GetStats returns aggregated statistics for all size class pools
func (sp *SlicePool[T]) GetStats() []PoolStats {
	stats := make([]PoolStats, len(sp.pools))
	for i, pool := range sp.pools {
		stats[i] = pool.GetStats()
	}
	return stats
}

// BytePool provides specialized byte slice pooling for high-frequency allocations
type BytePool struct {
	slicePool *SlicePool[byte]
}

// NewBytePool creates a new byte pool optimized for text operations
func NewBytePool() *BytePool {
	return &BytePool{
		slicePool: NewSlicePool[byte](1024*1024, 1024), // Up to 1MB, 1KB steps
	}
}

// Get retrieves a byte slice with at least the requested capacity
func (bp *BytePool) Get(minCapacity int) []byte {
	slice := bp.slicePool.Get(minCapacity)
	return *slice
}

// Put returns a byte slice to the pool
func (bp *BytePool) Put(slice []byte) {
	bp.slicePool.Put(&slice)
}

// GetStats returns byte pool statistics
func (bp *BytePool) GetStats() []PoolStats {
	return bp.slicePool.GetStats()
}

// MemoryArena provides arena-based allocation for temporary objects
type MemoryArena struct {
	buffer  []byte
	offset  int64
	size    int64
	mu      sync.Mutex
	resetCh chan struct{}
}

// NewMemoryArena creates a new memory arena with the specified size
func NewMemoryArena(size int64) *MemoryArena {
	arena := &MemoryArena{
		buffer:  make([]byte, size),
		size:    size,
		resetCh: make(chan struct{}, 1),
	}

	// Start background reset goroutine
	go arena.resetLoop()

	return arena
}

// Allocate allocates memory from the arena (not thread-safe for performance)
func (a *MemoryArena) Allocate(size int) unsafe.Pointer {
	a.mu.Lock()
	defer a.mu.Unlock()

	// Align to 8-byte boundary for better performance
	alignedSize := (size + 7) &^ 7

	if a.offset+int64(alignedSize) > a.size {
		// Arena is full, trigger reset
		select {
		case a.resetCh <- struct{}{}:
		default:
		}
		return nil
	}

	ptr := unsafe.Pointer(&a.buffer[a.offset])
	a.offset += int64(alignedSize)
	return ptr
}

// Reset resets the arena for reuse
func (a *MemoryArena) Reset() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.offset = 0
}

// resetLoop handles periodic arena resets
func (a *MemoryArena) resetLoop() {
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-a.resetCh:
			a.Reset()
		case <-ticker.C:
			// Periodic reset to prevent memory leaks
			if atomic.LoadInt64(&a.offset) > a.size/2 {
				a.Reset()
			}
		}
	}
}

// GetUsage returns current arena usage statistics
func (a *MemoryArena) GetUsage() (used, total int64) {
	return atomic.LoadInt64(&a.offset), a.size
}

// GlobalPools provides access to global memory pools for maximum performance
type GlobalPools struct {
	BytePool   *BytePool
	StringPool *ObjectPool[string]
	RunePool   *SlicePool[rune]
	IntPool    *SlicePool[int]
	Arena      *MemoryArena
}

// Global instance for maximum performance (avoid allocation overhead)
var Global = &GlobalPools{
	BytePool: NewBytePool(),
	StringPool: NewObjectPool(
		func() *string {
			s := ""
			return &s
		},
		func(s *string) {
			*s = ""
		},
	),
	RunePool: NewSlicePool[rune](10000, 100),
	IntPool:  NewSlicePool[int](10000, 100),
	Arena:    NewMemoryArena(10 * 1024 * 1024), // 10MB arena
}

// GetGlobalStats returns statistics for all global pools
func GetGlobalStats() map[string]interface{} {
	return map[string]interface{}{
		"byte_pool":   Global.BytePool.GetStats(),
		"string_pool": Global.StringPool.GetStats(),
		"rune_pool":   Global.RunePool.GetStats(),
		"int_pool":    Global.IntPool.GetStats(),
		"arena_usage": func() map[string]int64 {
			used, total := Global.Arena.GetUsage()
			return map[string]int64{"used": used, "total": total}
		}(),
	}
}

// OptimizeGC configures garbage collection for optimal performance
func OptimizeGC() {
	// Set aggressive GC target for low latency
	runtime.GC()
	runtime.GOMAXPROCS(runtime.NumCPU())

	// Set GC target to 50% for more frequent but smaller GC cycles
	oldPercent := debug.SetGCPercent(50)
	_ = oldPercent // Suppress unused variable warning

	// Force initial GC to establish baseline
	runtime.GC()
}

// ForceGC triggers an immediate garbage collection cycle
func ForceGC() {
	runtime.GC()
}

// GetMemStats returns current memory statistics
func GetMemStats() runtime.MemStats {
	var stats runtime.MemStats
	runtime.ReadMemStats(&stats)
	return stats
}
