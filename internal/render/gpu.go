// Package render provides GPU acceleration for text rendering
package render

import (
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gdamore/tcell/v2"
)

// GPUBackend represents different GPU rendering backends
type GPUBackend int

const (
	GPUBackendNone GPUBackend = iota
	GPUBackendOpenGL
	GPUBackendVulkan
	GPUBackendMetal // For macOS
)

// GlyphCacheEntry represents a cached glyph with GPU texture
type GlyphCacheEntry struct {
	Rune      rune
	Style     tcell.Style
	TextureID uint32
	Width     int
	Height    int
	LastUsed  int64 // Timestamp for LRU eviction
}

// OptimizedGlyphCache manages GPU-accelerated glyph caching with lock-free access
type OptimizedGlyphCache struct {
	// Lock-free concurrent map for O(1) access
	entries    sync.Map           // map[glyphKey]*GlyphCacheEntry
	lruList    []*GlyphCacheEntry // For efficient LRU tracking
	lruMutex   sync.Mutex         // Only for LRU list modifications
	maxEntries int
	maxMemory  int64 // Maximum GPU memory to use

	// Atomic counters for lock-free statistics
	entryCount  int64 // Current number of entries
	memoryUsage MemoryUsage
	stats       GPUStats

	// Pre-allocated memory pools for zero-allocation operations
	entryPool sync.Pool
	keyPool   sync.Pool
	batchPool sync.Pool

	// Cache warming: pre-allocated structures for frequently used glyphs
	warmCache    [256]*GlyphCacheEntry // ASCII characters 0-255
	warmCacheSet [256]int32            // Atomic flags for warm cache entries

	// Performance optimization: pre-allocated slices to avoid allocations
	keyBuffer    []glyphKey         // Reused for batch operations
	resultBuffer []*GlyphCacheEntry // Reused for batch results
}

// GlyphCache is an alias for backward compatibility
type GlyphCache = OptimizedGlyphCache

// glyphKey uniquely identifies a glyph for caching
type glyphKey struct {
	Rune  rune
	Style tcell.Style
}

// OpenGLRenderer implements GPU acceleration using OpenGL
type OpenGLRenderer struct {
	initialized bool
	available   bool
	glyphCache  *GlyphCache
	stats       GPUStats

	// OpenGL context and resources
	program      uint32 // Shader program
	vao          uint32 // Vertex Array Object
	vbo          uint32 // Vertex Buffer Object
	textureAtlas uint32 // Texture atlas for glyphs

	// Performance optimization
	batchSize    int
	vertexBuffer []float32
	indexBuffer  []uint32
	batchMutex   sync.Mutex

	// Configuration
	maxTextureSize int
	atlasWidth     int
	atlasHeight    int

	// Atomic memory tracking for different buffer types
	memoryUsage MemoryUsage

	// Memory pools for performance
	vertexPool   sync.Pool
	positionPool sync.Pool
}

// VulkanRenderer implements GPU acceleration using Vulkan
type VulkanRenderer struct {
	initialized bool
	available   bool
	glyphCache  *GlyphCache
	stats       GPUStats

	// Vulkan resources would be defined here
	// For now, we'll implement a stub that falls back to OpenGL
}

// MetalRenderer implements GPU acceleration using Metal (macOS)
type MetalRenderer struct {
	initialized bool
	available   bool
	glyphCache  *GlyphCache
	stats       GPUStats

	// Metal resources would be defined here
	// For now, we'll implement a stub that falls back to OpenGL
}

// NewGlyphCache creates a new optimized GPU-accelerated glyph cache
func NewGlyphCache(maxEntries int, maxMemoryMB int) *OptimizedGlyphCache {
	cache := &OptimizedGlyphCache{
		lruList:      make([]*GlyphCacheEntry, 0, maxEntries),
		maxEntries:   maxEntries,
		maxMemory:    int64(maxMemoryMB) * 1024 * 1024, // Convert MB to bytes
		keyBuffer:    make([]glyphKey, 0, 100),         // Pre-allocate for batch operations
		resultBuffer: make([]*GlyphCacheEntry, 0, 100), // Pre-allocate for batch results
	}

	// Initialize memory pools for zero-allocation operations
	cache.entryPool = sync.Pool{
		New: func() any {
			return &GlyphCacheEntry{}
		},
	}

	cache.keyPool = sync.Pool{
		New: func() any {
			return &glyphKey{}
		},
	}

	cache.batchPool = sync.Pool{
		New: func() any {
			return make([]*GlyphCacheEntry, 0, 32)
		},
	}

	// Pre-warm cache for ASCII characters (0-127) to minimize allocation overhead
	cache.warmCommonGlyphs()

	return cache
}

// warmCommonGlyphs pre-allocates cache entries for frequently used ASCII characters
func (gc *OptimizedGlyphCache) warmCommonGlyphs() {
	// Pre-warm printable ASCII characters (32-126)
	for i := 32; i <= 126; i++ {
		entry := gc.entryPool.Get().(*GlyphCacheEntry)
		entry.Rune = rune(i)
		entry.Style = tcell.StyleDefault
		entry.Width = 8   // Standard character width
		entry.Height = 16 // Standard character height
		entry.LastUsed = time.Now().UnixNano()

		// Track memory allocation for warm cache entries
		glyphMemory := int64(entry.Width * entry.Height * 4)
		atomic.AddInt64(&gc.memoryUsage.GlyphCacheMemory, glyphMemory)
		atomic.AddInt64(&gc.memoryUsage.TotalMemory, glyphMemory)
		atomic.AddInt64(&gc.stats.GPUMemoryUsed, glyphMemory)

		gc.warmCache[i] = entry
		atomic.StoreInt32(&gc.warmCacheSet[i], 1)
		atomic.AddInt64(&gc.entryCount, 1)
	}
}

// trackMemoryAllocation atomically tracks memory allocation with overflow detection
func (gc *GlyphCache) trackMemoryAllocation(size int64) error {
	if size <= 0 {
		return fmt.Errorf("invalid memory allocation size: %d", size)
	}

	// Check for potential overflow before allocation
	currentGlyphMemory := atomic.LoadInt64(&gc.memoryUsage.GlyphCacheMemory)
	currentTotalMemory := atomic.LoadInt64(&gc.memoryUsage.TotalMemory)

	if currentGlyphMemory > 0 && size > (1<<63-1)-currentGlyphMemory {
		return fmt.Errorf("glyph cache memory allocation would overflow: current=%d, adding=%d", currentGlyphMemory, size)
	}

	if currentTotalMemory > 0 && size > (1<<63-1)-currentTotalMemory {
		return fmt.Errorf("total memory allocation would overflow: current=%d, adding=%d", currentTotalMemory, size)
	}

	// Atomically update memory counters
	atomic.AddInt64(&gc.memoryUsage.GlyphCacheMemory, size)
	atomic.AddInt64(&gc.memoryUsage.TotalMemory, size)
	atomic.AddInt64(&gc.stats.GPUMemoryUsed, size)

	return nil
}

// validateMemoryIntegrity checks that memory counters are consistent with lock-free access
func (gc *OptimizedGlyphCache) validateMemoryIntegrity() error {
	// Calculate expected memory usage from cache entries
	expectedMemory := int64(0)

	// Count memory from lock-free map
	gc.entries.Range(func(key, value any) bool {
		entry := value.(*GlyphCacheEntry)
		if entry != nil {
			expectedMemory += int64(entry.Width * entry.Height * 4)
		}
		return true
	})

	// Add memory from warm cache
	for i := range gc.warmCache {
		if atomic.LoadInt32(&gc.warmCacheSet[i]) == 1 && gc.warmCache[i] != nil {
			entry := gc.warmCache[i]
			expectedMemory += int64(entry.Width * entry.Height * 4)
		}
	}

	// Compare with atomic counters
	actualGlyphMemory := atomic.LoadInt64(&gc.memoryUsage.GlyphCacheMemory)
	actualStatsMemory := atomic.LoadInt64(&gc.stats.GPUMemoryUsed)

	if actualGlyphMemory != expectedMemory {
		return fmt.Errorf("memory integrity check failed: expected glyph memory=%d, actual=%d", expectedMemory, actualGlyphMemory)
	}

	if actualStatsMemory != expectedMemory {
		return fmt.Errorf("memory integrity check failed: expected stats memory=%d, actual=%d", expectedMemory, actualStatsMemory)
	}

	return nil
}

// evictMultiple evicts multiple entries at once with lock-free optimization
func (gc *OptimizedGlyphCache) evictMultiple(count int) error {
	if count <= 0 {
		return fmt.Errorf("invalid eviction count: %d", count)
	}

	gc.lruMutex.Lock()
	defer gc.lruMutex.Unlock()

	if len(gc.lruList) == 0 {
		return fmt.Errorf("no entries to evict")
	}

	// Limit eviction count to available entries
	if count > len(gc.lruList) {
		count = len(gc.lruList)
	}

	var totalMemoryFreed int64
	evictedEntries := make([]*GlyphCacheEntry, 0, count)

	// Calculate total memory to be freed and validate entries
	for i := 0; i < count; i++ {
		entry := gc.lruList[i]
		if entry == nil {
			return fmt.Errorf("invalid entry in LRU list at index %d: nil entry", i)
		}

		if entry.Width <= 0 || entry.Height <= 0 {
			return fmt.Errorf("invalid entry dimensions at index %d: width=%d, height=%d", i, entry.Width, entry.Height)
		}

		glyphMemory := int64(entry.Width * entry.Height * 4)
		totalMemoryFreed += glyphMemory
		evictedEntries = append(evictedEntries, entry)
	}

	// Track memory deallocation with underflow detection
	if err := gc.trackMemoryDeallocation(totalMemoryFreed); err != nil {
		return fmt.Errorf("failed to track memory deallocation during batch eviction: %w", err)
	}

	// Remove entries from lock-free cache
	for _, entry := range evictedEntries {
		key := glyphKey{Rune: entry.Rune, Style: entry.Style}
		gc.entries.Delete(key)
		atomic.AddInt64(&gc.entryCount, -1)

		// Clear entry data before returning to pool
		entry.TextureID = 0
		entry.Width = 0
		entry.Height = 0
		entry.LastUsed = 0
		gc.entryPool.Put(entry)
	}

	// Update LRU list
	gc.lruList = gc.lruList[count:]

	return nil
}

// trackMemoryDeallocation atomically tracks memory deallocation with underflow detection
func (gc *GlyphCache) trackMemoryDeallocation(size int64) error {
	if size <= 0 {
		return fmt.Errorf("invalid memory deallocation size: %d", size)
	}

	// Check for potential underflow before deallocation
	currentGlyphMemory := atomic.LoadInt64(&gc.memoryUsage.GlyphCacheMemory)
	currentTotalMemory := atomic.LoadInt64(&gc.memoryUsage.TotalMemory)
	currentStatsMemory := atomic.LoadInt64(&gc.stats.GPUMemoryUsed)

	if currentGlyphMemory < size {
		return fmt.Errorf("glyph cache memory deallocation would underflow: current=%d, subtracting=%d", currentGlyphMemory, size)
	}

	if currentTotalMemory < size {
		return fmt.Errorf("total memory deallocation would underflow: current=%d, subtracting=%d", currentTotalMemory, size)
	}

	if currentStatsMemory < size {
		return fmt.Errorf("stats memory deallocation would underflow: current=%d, subtracting=%d", currentStatsMemory, size)
	}

	// Atomically update memory counters
	atomic.AddInt64(&gc.memoryUsage.GlyphCacheMemory, -size)
	atomic.AddInt64(&gc.memoryUsage.TotalMemory, -size)
	atomic.AddInt64(&gc.stats.GPUMemoryUsed, -size)

	return nil
}

// GetMemoryUsage returns current memory usage with atomic reads
func (gc *GlyphCache) GetMemoryUsage() MemoryUsage {
	return MemoryUsage{
		GlyphCacheMemory:   atomic.LoadInt64(&gc.memoryUsage.GlyphCacheMemory),
		VertexBufferMemory: atomic.LoadInt64(&gc.memoryUsage.VertexBufferMemory),
		TextureMemory:      atomic.LoadInt64(&gc.memoryUsage.TextureMemory),
		TotalMemory:        atomic.LoadInt64(&gc.memoryUsage.TotalMemory),
	}
}

// Get retrieves a glyph from the cache with lock-free O(1) access
func (gc *OptimizedGlyphCache) Get(r rune, style tcell.Style) *GlyphCacheEntry {
	// Fast path: check warm cache for ASCII characters with default style
	if r < 256 && style == tcell.StyleDefault {
		if atomic.LoadInt32(&gc.warmCacheSet[r]) == 1 {
			entry := gc.warmCache[r]
			if entry != nil {
				// Update LRU timestamp atomically
				atomic.StoreInt64(&entry.LastUsed, time.Now().UnixNano())
				atomic.AddInt64(&gc.stats.GlyphCacheHits, 1)
				return entry
			}
		}
	}

	// Standard path: use lock-free concurrent map
	key := glyphKey{Rune: r, Style: style}
	if value, exists := gc.entries.Load(key); exists {
		entry := value.(*GlyphCacheEntry)
		// Update LRU timestamp atomically
		atomic.StoreInt64(&entry.LastUsed, time.Now().UnixNano())
		atomic.AddInt64(&gc.stats.GlyphCacheHits, 1)
		return entry
	}

	atomic.AddInt64(&gc.stats.GlyphCacheMisses, 1)
	return nil
}

// Put adds a glyph to the cache with optimized lock-free insertion
func (gc *OptimizedGlyphCache) Put(r rune, style tcell.Style, textureID uint32, width, height int) error {
	// Validate input parameters
	if width <= 0 || height <= 0 {
		return fmt.Errorf("invalid glyph dimensions: width=%d, height=%d", width, height)
	}

	key := glyphKey{Rune: r, Style: style}

	// Calculate memory usage for this glyph (assuming RGBA texture)
	glyphMemory := int64(width * height * 4)

	// Fast path: update warm cache for ASCII characters with default style
	if r < 256 && style == tcell.StyleDefault {
		if atomic.LoadInt32(&gc.warmCacheSet[r]) == 1 {
			entry := gc.warmCache[r]
			if entry != nil {
				// Update existing warm cache entry
				entry.TextureID = textureID
				entry.Width = width
				entry.Height = height
				atomic.StoreInt64(&entry.LastUsed, time.Now().UnixNano())
				return nil
			}
		}
	}

	// Check if entry already exists (update case)
	if value, exists := gc.entries.Load(key); exists {
		entry := value.(*GlyphCacheEntry)
		// Update existing entry without changing memory usage
		entry.TextureID = textureID
		entry.Width = width
		entry.Height = height
		atomic.StoreInt64(&entry.LastUsed, time.Now().UnixNano())
		return nil
	}

	// Check if we need to evict entries (only lock for eviction)
	currentEntries := atomic.LoadInt64(&gc.entryCount)
	currentMemory := atomic.LoadInt64(&gc.memoryUsage.GlyphCacheMemory)

	if currentEntries >= int64(gc.maxEntries) || currentMemory+glyphMemory > gc.maxMemory {
		gc.lruMutex.Lock()
		// Re-check after acquiring lock
		currentEntries = atomic.LoadInt64(&gc.entryCount)
		currentMemory = atomic.LoadInt64(&gc.memoryUsage.GlyphCacheMemory)

		if currentEntries >= int64(gc.maxEntries) || currentMemory+glyphMemory > gc.maxMemory {
			if err := gc.evictLRUOptimized(); err != nil {
				gc.lruMutex.Unlock()
				return fmt.Errorf("failed to evict LRU entry: %w", err)
			}
		}
		gc.lruMutex.Unlock()
	}

	// Track memory allocation with overflow detection
	if err := gc.trackMemoryAllocation(glyphMemory); err != nil {
		return fmt.Errorf("failed to track memory allocation: %w", err)
	}

	// Get entry from pool for zero allocation
	entry := gc.entryPool.Get().(*GlyphCacheEntry)
	entry.Rune = r
	entry.Style = style
	entry.TextureID = textureID
	entry.Width = width
	entry.Height = height
	entry.LastUsed = time.Now().UnixNano()

	// Store in lock-free map
	gc.entries.Store(key, entry)
	atomic.AddInt64(&gc.entryCount, 1)

	// Add to LRU list (requires lock)
	gc.lruMutex.Lock()
	gc.lruList = append(gc.lruList, entry)
	gc.lruMutex.Unlock()

	return nil
}

// evictLRUOptimized removes the least recently used entry with lock-free optimization
func (gc *OptimizedGlyphCache) evictLRUOptimized() error {
	if len(gc.lruList) == 0 {
		return fmt.Errorf("no entries to evict")
	}

	// Simple approach: remove the first entry (FIFO instead of true LRU for performance)
	oldestEntry := gc.lruList[0]

	// Validate entry before eviction
	if oldestEntry == nil {
		return fmt.Errorf("invalid entry in LRU list: nil entry")
	}

	if oldestEntry.Width <= 0 || oldestEntry.Height <= 0 {
		return fmt.Errorf("invalid entry dimensions: width=%d, height=%d", oldestEntry.Width, oldestEntry.Height)
	}

	// Calculate memory to be freed
	glyphMemory := int64(oldestEntry.Width * oldestEntry.Height * 4)

	// Additional safety check: ensure the entry exists in the cache
	key := glyphKey{Rune: oldestEntry.Rune, Style: oldestEntry.Style}
	if _, exists := gc.entries.Load(key); !exists {
		return fmt.Errorf("entry not found in cache during eviction: rune=%c", oldestEntry.Rune)
	}

	// Track memory deallocation with underflow detection
	if err := gc.trackMemoryDeallocation(glyphMemory); err != nil {
		return fmt.Errorf("failed to track memory deallocation during eviction: %w", err)
	}

	// Remove from lock-free cache
	gc.entries.Delete(key)
	atomic.AddInt64(&gc.entryCount, -1)

	// Remove from LRU list (already under lock)
	gc.lruList = gc.lruList[1:]

	// Clear entry data before returning to pool
	oldestEntry.TextureID = 0
	oldestEntry.Width = 0
	oldestEntry.Height = 0
	oldestEntry.LastUsed = 0
	gc.entryPool.Put(oldestEntry)

	return nil
}

// evictLRU is kept for backward compatibility
func (gc *OptimizedGlyphCache) evictLRU() error {
	gc.lruMutex.Lock()
	defer gc.lruMutex.Unlock()
	return gc.evictLRUOptimized()
}

// GetStats returns cache statistics
func (gc *GlyphCache) GetStats() GPUStats {
	return GPUStats{
		GlyphCacheHits:   atomic.LoadInt64(&gc.stats.GlyphCacheHits),
		GlyphCacheMisses: atomic.LoadInt64(&gc.stats.GlyphCacheMisses),
		TextureUploads:   atomic.LoadInt64(&gc.stats.TextureUploads),
		RenderCalls:      atomic.LoadInt64(&gc.stats.RenderCalls),
		GPUMemoryUsed:    atomic.LoadInt64(&gc.stats.GPUMemoryUsed),
	}
}

// Clear removes all entries from the cache with lock-free optimization
func (gc *OptimizedGlyphCache) Clear() {
	gc.lruMutex.Lock()
	defer gc.lruMutex.Unlock()

	// Return all entries to pool with proper cleanup
	gc.entries.Range(func(key, value any) bool {
		entry := value.(*GlyphCacheEntry)
		if entry != nil {
			entry.TextureID = 0
			entry.Width = 0
			entry.Height = 0
			entry.LastUsed = 0
			gc.entryPool.Put(entry)
		}
		gc.entries.Delete(key)
		return true
	})

	// Clear warm cache
	for i := range gc.warmCache {
		if gc.warmCache[i] != nil {
			gc.warmCache[i].TextureID = 0
			gc.warmCache[i].Width = 0
			gc.warmCache[i].Height = 0
			gc.warmCache[i].LastUsed = 0
			gc.entryPool.Put(gc.warmCache[i])
			gc.warmCache[i] = nil
		}
		atomic.StoreInt32(&gc.warmCacheSet[i], 0)
	}

	gc.lruList = gc.lruList[:0]

	// Atomically reset all counters
	atomic.StoreInt64(&gc.entryCount, 0)
	atomic.StoreInt64(&gc.memoryUsage.GlyphCacheMemory, 0)
	atomic.StoreInt64(&gc.memoryUsage.TotalMemory, 0)
	atomic.StoreInt64(&gc.stats.GPUMemoryUsed, 0)
}

// ValidateCacheConsistency checks that the optimized cache is in a consistent state
func (gc *OptimizedGlyphCache) ValidateCacheConsistency() error {
	gc.lruMutex.Lock()
	defer gc.lruMutex.Unlock()

	// Count entries in lock-free map
	mapEntryCount := int64(0)
	gc.entries.Range(func(key, value any) bool {
		mapEntryCount++
		return true
	})

	// Check that atomic counter matches actual count
	atomicCount := atomic.LoadInt64(&gc.entryCount)
	if mapEntryCount != atomicCount {
		return fmt.Errorf("cache inconsistency: atomic entry count=%d, actual map entries=%d", atomicCount, mapEntryCount)
	}

	// Check that entries map and LRU list are consistent
	if mapEntryCount != int64(len(gc.lruList)) {
		return fmt.Errorf("cache inconsistency: entries map has %d items, LRU list has %d items", mapEntryCount, len(gc.lruList))
	}

	// Check that all LRU list entries exist in the entries map
	for i, entry := range gc.lruList {
		if entry == nil {
			return fmt.Errorf("cache inconsistency: nil entry at LRU index %d", i)
		}

		key := glyphKey{Rune: entry.Rune, Style: entry.Style}
		if value, exists := gc.entries.Load(key); !exists {
			return fmt.Errorf("cache inconsistency: LRU entry at index %d not found in entries map", i)
		} else if value.(*GlyphCacheEntry) != entry {
			return fmt.Errorf("cache inconsistency: LRU entry at index %d does not match entries map entry", i)
		}
	}

	// Validate memory integrity
	return gc.validateMemoryIntegrity()
}

// ValidateMemoryBounds checks that all memory operations are within safe bounds
func (gc *GlyphCache) ValidateMemoryBounds() error {
	currentGlyphMemory := atomic.LoadInt64(&gc.memoryUsage.GlyphCacheMemory)
	currentTotalMemory := atomic.LoadInt64(&gc.memoryUsage.TotalMemory)
	currentStatsMemory := atomic.LoadInt64(&gc.stats.GPUMemoryUsed)

	// Check for negative memory values (underflow)
	if currentGlyphMemory < 0 {
		return fmt.Errorf("memory bounds violation: glyph cache memory is negative: %d", currentGlyphMemory)
	}

	if currentTotalMemory < 0 {
		return fmt.Errorf("memory bounds violation: total memory is negative: %d", currentTotalMemory)
	}

	if currentStatsMemory < 0 {
		return fmt.Errorf("memory bounds violation: stats memory is negative: %d", currentStatsMemory)
	}

	// Check for excessive memory usage (potential overflow or leak)
	maxReasonableMemory := gc.maxMemory * 2 // Allow some buffer above max
	if currentGlyphMemory > maxReasonableMemory {
		return fmt.Errorf("memory bounds violation: glyph cache memory exceeds reasonable limit: %d > %d", currentGlyphMemory, maxReasonableMemory)
	}

	if currentTotalMemory > maxReasonableMemory {
		return fmt.Errorf("memory bounds violation: total memory exceeds reasonable limit: %d > %d", currentTotalMemory, maxReasonableMemory)
	}

	// Check memory consistency between counters
	if currentGlyphMemory != currentStatsMemory {
		return fmt.Errorf("memory bounds violation: glyph cache memory (%d) does not match stats memory (%d)", currentGlyphMemory, currentStatsMemory)
	}

	return nil
}

// ValidateAllMemoryOperations performs comprehensive memory validation with lock-free access
func (gc *OptimizedGlyphCache) ValidateAllMemoryOperations() error {
	// Validate memory bounds
	if err := gc.ValidateMemoryBounds(); err != nil {
		return fmt.Errorf("memory bounds validation failed: %w", err)
	}

	// Validate cache consistency
	if err := gc.ValidateCacheConsistency(); err != nil {
		return fmt.Errorf("cache consistency validation failed: %w", err)
	}

	// Validate individual entries in lock-free map
	var validationError error
	gc.entries.Range(func(key, value any) bool {
		k := key.(glyphKey)
		entry := value.(*GlyphCacheEntry)

		if entry == nil {
			validationError = fmt.Errorf("memory validation failed: nil entry for key %+v", k)
			return false
		}

		if entry.Width <= 0 || entry.Height <= 0 {
			validationError = fmt.Errorf("memory validation failed: invalid entry dimensions for key %+v: width=%d, height=%d", k, entry.Width, entry.Height)
			return false
		}

		if entry.Rune != k.Rune || entry.Style != k.Style {
			validationError = fmt.Errorf("memory validation failed: entry data mismatch for key %+v: entry.Rune=%c, entry.Style=%+v", k, entry.Rune, entry.Style)
			return false
		}

		return true
	})

	if validationError != nil {
		return validationError
	}

	// Validate warm cache entries
	for i := range gc.warmCache {
		if atomic.LoadInt32(&gc.warmCacheSet[i]) == 1 {
			entry := gc.warmCache[i]
			if entry == nil {
				return fmt.Errorf("memory validation failed: nil entry in warm cache at index %d", i)
			}

			if entry.Width <= 0 || entry.Height <= 0 {
				return fmt.Errorf("memory validation failed: invalid warm cache entry dimensions at index %d: width=%d, height=%d", i, entry.Width, entry.Height)
			}

			if entry.Rune != rune(i) {
				return fmt.Errorf("memory validation failed: warm cache entry rune mismatch at index %d: expected=%c, actual=%c", i, rune(i), entry.Rune)
			}
		}
	}

	return nil
}

// GetBatch retrieves multiple glyphs with optimized lock-free batch access
func (gc *OptimizedGlyphCache) GetBatch(runes []rune, style tcell.Style) []*GlyphCacheEntry {
	// Reuse pre-allocated slice from pool to avoid allocations
	results := gc.batchPool.Get().([]*GlyphCacheEntry)
	if cap(results) < len(runes) {
		results = make([]*GlyphCacheEntry, len(runes))
	} else {
		results = results[:len(runes)]
	}

	currentTime := time.Now().UnixNano()

	for i, r := range runes {
		// Fast path: check warm cache for ASCII characters with default style
		if r < 256 && style == tcell.StyleDefault {
			if atomic.LoadInt32(&gc.warmCacheSet[r]) == 1 {
				entry := gc.warmCache[r]
				if entry != nil {
					atomic.StoreInt64(&entry.LastUsed, currentTime)
					atomic.AddInt64(&gc.stats.GlyphCacheHits, 1)
					results[i] = entry
					continue
				}
			}
		}

		// Standard path: use lock-free concurrent map
		key := glyphKey{Rune: r, Style: style}
		if value, exists := gc.entries.Load(key); exists {
			entry := value.(*GlyphCacheEntry)
			atomic.StoreInt64(&entry.LastUsed, currentTime)
			atomic.AddInt64(&gc.stats.GlyphCacheHits, 1)
			results[i] = entry
		} else {
			atomic.AddInt64(&gc.stats.GlyphCacheMisses, 1)
			results[i] = nil
		}
	}

	// Don't return to pool immediately - caller will handle it
	return results
}

// ReturnBatchResults returns a batch result slice to the pool for reuse
func (gc *OptimizedGlyphCache) ReturnBatchResults(results []*GlyphCacheEntry) {
	// Clear slice contents before returning to pool
	for i := range results {
		results[i] = nil
	}
	results = results[:0]
	gc.batchPool.Put(results)
}

// NewOpenGLRenderer creates a new optimized OpenGL-based GPU renderer
func NewOpenGLRenderer() *OpenGLRenderer {
	renderer := &OpenGLRenderer{
		glyphCache:     NewGlyphCache(1000, 64), // 1000 glyphs, 64MB max
		batchSize:      2000,                    // Increased batch size for better performance
		maxTextureSize: 4096,                    // 4K texture atlas
		atlasWidth:     2048,
		atlasHeight:    2048,
		vertexBuffer:   make([]float32, 0, 12000), // Pre-allocate for larger batches
		indexBuffer:    make([]uint32, 0, 3000),   // Pre-allocate for larger batches
	}

	// Initialize optimized memory pools with larger capacities
	renderer.vertexPool = sync.Pool{
		New: func() any {
			return make([]float32, 0, 48) // 12 vertices * 4 floats (2 characters worth)
		},
	}

	renderer.positionPool = sync.Pool{
		New: func() any {
			return &Position{}
		},
	}

	return renderer
}

// OptimizeGPUMemoryUsage implements memory optimization strategies
func (gl *OpenGLRenderer) OptimizeGPUMemoryUsage() error {
	// Strategy 1: Compact glyph cache by removing least recently used entries
	if err := gl.compactGlyphCache(); err != nil {
		return fmt.Errorf("failed to compact glyph cache: %w", err)
	}

	// Strategy 2: Optimize vertex buffer allocation
	if err := gl.optimizeVertexBuffers(); err != nil {
		return fmt.Errorf("failed to optimize vertex buffers: %w", err)
	}

	// Strategy 3: Clean up memory tracking (validation can be done separately)
	// Skip validation during optimization for performance

	return nil
}

// compactGlyphCache removes unused entries to free memory
func (gl *OpenGLRenderer) compactGlyphCache() error {
	currentMemory := atomic.LoadInt64(&gl.memoryUsage.TotalMemory)
	targetMemory := gl.glyphCache.maxMemory * 3 / 4 // Target 75% of max memory

	if currentMemory <= targetMemory {
		return nil // No compaction needed
	}

	// Calculate how many entries to evict
	avgEntrySize := int64(8 * 16 * 4) // Average glyph size (8x16 RGBA)
	entriesToEvict := (currentMemory - targetMemory) / avgEntrySize

	if entriesToEvict > 0 {
		return gl.glyphCache.evictMultiple(int(entriesToEvict))
	}

	return nil
}

// optimizeVertexBuffers optimizes vertex buffer memory allocation
func (gl *OpenGLRenderer) optimizeVertexBuffers() error {
	gl.batchMutex.Lock()
	defer gl.batchMutex.Unlock()

	// If vertex buffer is much larger than needed, shrink it
	currentCap := cap(gl.vertexBuffer)
	currentLen := len(gl.vertexBuffer)
	optimalCap := gl.batchSize * 6 * 4 // Optimal capacity for batch size

	if currentCap > optimalCap*2 && currentLen < optimalCap/2 {
		// Shrink buffer to optimal size
		newBuffer := make([]float32, currentLen, optimalCap)
		copy(newBuffer, gl.vertexBuffer)
		gl.vertexBuffer = newBuffer

		// Update memory tracking
		oldMemory := int64(currentCap * 4)
		newMemory := int64(optimalCap * 4)
		memoryDiff := newMemory - oldMemory

		if err := gl.trackVertexBufferMemory(memoryDiff); err != nil {
			return fmt.Errorf("failed to track vertex buffer memory optimization: %w", err)
		}
	}

	// Similarly optimize index buffer
	currentIndexCap := cap(gl.indexBuffer)
	currentIndexLen := len(gl.indexBuffer)
	optimalIndexCap := gl.batchSize * 6 // 6 indices per character

	if currentIndexCap > optimalIndexCap*2 && currentIndexLen < optimalIndexCap/2 {
		newIndexBuffer := make([]uint32, currentIndexLen, optimalIndexCap)
		copy(newIndexBuffer, gl.indexBuffer)
		gl.indexBuffer = newIndexBuffer
	}

	return nil
}

// trackVertexBufferMemory atomically tracks vertex buffer memory allocation
func (gl *OpenGLRenderer) trackVertexBufferMemory(size int64) error {
	if size == 0 {
		return nil // No change
	}

	// Validate size bounds
	maxAllocationSize := int64(50 * 1024 * 1024) // 50MB max single allocation
	if size > maxAllocationSize {
		return fmt.Errorf("vertex buffer allocation too large: %d > %d", size, maxAllocationSize)
	}

	if size < -maxAllocationSize {
		return fmt.Errorf("vertex buffer deallocation too large: %d < %d", size, -maxAllocationSize)
	}

	if size > 0 {
		// Check for overflow before allocation
		currentVertexMemory := atomic.LoadInt64(&gl.memoryUsage.VertexBufferMemory)
		currentTotalMemory := atomic.LoadInt64(&gl.memoryUsage.TotalMemory)

		if currentVertexMemory > 0 && size > (1<<63-1)-currentVertexMemory {
			return fmt.Errorf("vertex buffer memory allocation would overflow: current=%d, adding=%d", currentVertexMemory, size)
		}

		if currentTotalMemory > 0 && size > (1<<63-1)-currentTotalMemory {
			return fmt.Errorf("total memory allocation would overflow: current=%d, adding=%d", currentTotalMemory, size)
		}

		// Check against reasonable limits
		maxVertexMemory := int64(100 * 1024 * 1024) // 100MB total for vertex buffers
		if currentVertexMemory+size > maxVertexMemory {
			return fmt.Errorf("vertex buffer memory would exceed limit: current=%d, adding=%d, limit=%d", currentVertexMemory, size, maxVertexMemory)
		}
	} else {
		// Check for underflow before deallocation
		currentVertexMemory := atomic.LoadInt64(&gl.memoryUsage.VertexBufferMemory)
		currentTotalMemory := atomic.LoadInt64(&gl.memoryUsage.TotalMemory)

		if currentVertexMemory < -size {
			return fmt.Errorf("vertex buffer memory deallocation would underflow: current=%d, subtracting=%d", currentVertexMemory, -size)
		}

		if currentTotalMemory < -size {
			return fmt.Errorf("total memory deallocation would underflow: current=%d, subtracting=%d", currentTotalMemory, -size)
		}
	}

	// Atomically update memory counters
	atomic.AddInt64(&gl.memoryUsage.VertexBufferMemory, size)
	atomic.AddInt64(&gl.memoryUsage.TotalMemory, size)

	return nil
}

// GetMemoryUsage returns current GPU memory usage with atomic reads
func (gl *OpenGLRenderer) GetMemoryUsage() MemoryUsage {
	glyphCacheUsage := gl.glyphCache.GetMemoryUsage()
	vertexMemory := atomic.LoadInt64(&gl.memoryUsage.VertexBufferMemory)
	textureMemory := atomic.LoadInt64(&gl.memoryUsage.TextureMemory)

	return MemoryUsage{
		GlyphCacheMemory:   glyphCacheUsage.GlyphCacheMemory,
		VertexBufferMemory: vertexMemory,
		TextureMemory:      textureMemory,
		TotalMemory:        glyphCacheUsage.GlyphCacheMemory + vertexMemory + textureMemory,
	}
}

// ValidateMemoryIntegrity validates the integrity of GPU renderer memory tracking
func (gl *OpenGLRenderer) ValidateMemoryIntegrity() error {
	// Validate glyph cache memory
	if err := gl.glyphCache.ValidateAllMemoryOperations(); err != nil {
		return fmt.Errorf("glyph cache memory validation failed: %w", err)
	}

	// Validate vertex buffer memory bounds
	vertexMemory := atomic.LoadInt64(&gl.memoryUsage.VertexBufferMemory)
	textureMemory := atomic.LoadInt64(&gl.memoryUsage.TextureMemory)
	totalMemory := atomic.LoadInt64(&gl.memoryUsage.TotalMemory)

	if vertexMemory < 0 {
		return fmt.Errorf("vertex buffer memory is negative: %d", vertexMemory)
	}

	if textureMemory < 0 {
		return fmt.Errorf("texture memory is negative: %d", textureMemory)
	}

	if totalMemory < 0 {
		return fmt.Errorf("total GPU memory is negative: %d", totalMemory)
	}

	// Check for reasonable memory limits (prevent runaway memory usage)
	maxReasonableVertexMemory := int64(100 * 1024 * 1024)  // 100MB for vertex buffers
	maxReasonableTextureMemory := int64(500 * 1024 * 1024) // 500MB for textures

	if vertexMemory > maxReasonableVertexMemory {
		return fmt.Errorf("vertex buffer memory exceeds reasonable limit: %d > %d", vertexMemory, maxReasonableVertexMemory)
	}

	if textureMemory > maxReasonableTextureMemory {
		return fmt.Errorf("texture memory exceeds reasonable limit: %d > %d", textureMemory, maxReasonableTextureMemory)
	}

	return nil
}

// ValidateMemoryUsageMethod validates the GetMemoryUsage method returns consistent values
func (gl *OpenGLRenderer) ValidateMemoryUsageMethod() error {
	usage := gl.GetMemoryUsage()

	// Validate that all memory values are non-negative
	if usage.GlyphCacheMemory < 0 {
		return fmt.Errorf("GetMemoryUsage returned negative glyph cache memory: %d", usage.GlyphCacheMemory)
	}

	if usage.VertexBufferMemory < 0 {
		return fmt.Errorf("GetMemoryUsage returned negative vertex buffer memory: %d", usage.VertexBufferMemory)
	}

	if usage.TextureMemory < 0 {
		return fmt.Errorf("GetMemoryUsage returned negative texture memory: %d", usage.TextureMemory)
	}

	if usage.TotalMemory < 0 {
		return fmt.Errorf("GetMemoryUsage returned negative total memory: %d", usage.TotalMemory)
	}

	// Validate that total memory is the sum of individual components
	expectedTotal := usage.GlyphCacheMemory + usage.VertexBufferMemory + usage.TextureMemory
	if usage.TotalMemory != expectedTotal {
		return fmt.Errorf("GetMemoryUsage total memory mismatch: reported=%d, expected=%d", usage.TotalMemory, expectedTotal)
	}

	return nil
}

// Initialize sets up OpenGL resources
func (gl *OpenGLRenderer) Initialize() error {
	if gl.initialized {
		return nil
	}

	// Check if OpenGL is available
	if !gl.checkOpenGLAvailability() {
		gl.available = false
		return fmt.Errorf("OpenGL not available")
	}

	// Initialize OpenGL context and resources
	if err := gl.initializeOpenGL(); err != nil {
		gl.available = false
		return fmt.Errorf("failed to initialize OpenGL: %w", err)
	}

	gl.initialized = true
	gl.available = true
	return nil
}

// checkOpenGLAvailability checks if OpenGL is available on the system
func (gl *OpenGLRenderer) checkOpenGLAvailability() bool {
	// This would normally check for OpenGL context availability
	// For now, we'll assume it's available on most systems
	// In a real implementation, this would use platform-specific code
	return true
}

// initializeOpenGL sets up OpenGL resources
func (gl *OpenGLRenderer) initializeOpenGL() error {
	// This would normally initialize:
	// 1. Shader programs for text rendering
	// 2. Vertex Array Objects (VAO)
	// 3. Vertex Buffer Objects (VBO)
	// 4. Texture atlas for glyph storage
	// 5. Font loading and glyph generation

	// For this implementation, we'll simulate the initialization
	gl.program = 1      // Mock shader program ID
	gl.vao = 1          // Mock VAO ID
	gl.vbo = 1          // Mock VBO ID
	gl.textureAtlas = 1 // Mock texture atlas ID

	return nil
}

// RenderText renders text using optimized GPU acceleration with efficient batching
func (gl *OpenGLRenderer) RenderText(text []rune, style tcell.Style, pos Position) error {
	if !gl.available {
		return fmt.Errorf("OpenGL renderer not available")
	}

	atomic.AddInt64(&gl.stats.RenderCalls, 1)

	gl.batchMutex.Lock()
	defer gl.batchMutex.Unlock()

	// Skip memory integrity check during rendering for performance
	// Memory validation can be done separately in tests

	// Batch glyph lookup for better cache performance
	entries := gl.glyphCache.GetBatch(text, style)
	defer gl.glyphCache.ReturnBatchResults(entries)

	// Pre-calculate total vertices needed to optimize buffer allocation
	totalVertices := len(text) * 6 * 4 // 6 vertices, 4 floats each
	if len(gl.vertexBuffer)+totalVertices > cap(gl.vertexBuffer) {
		// Flush current batch before adding more
		if err := gl.flushBatchOptimized(); err != nil {
			return fmt.Errorf("failed to flush batch before expansion: %w", err)
		}

		// Expand buffer if needed
		if totalVertices > cap(gl.vertexBuffer) {
			gl.vertexBuffer = make([]float32, 0, totalVertices*2) // Double the needed capacity
		}
	}

	// Process characters in optimized batch with minimal allocations
	missingGlyphs := make([]int, 0, len(text)/4) // Pre-allocate for common case

	for i := range text {
		charPos := Position{X: pos.X + i, Y: pos.Y}

		var entry *GlyphCacheEntry
		if entries[i] != nil {
			entry = entries[i]
		} else {
			// Track missing glyphs for batch generation
			missingGlyphs = append(missingGlyphs, i)
			continue
		}

		if err := gl.addCharToBatchOptimized(entry, charPos); err != nil {
			return fmt.Errorf("failed to add char to batch: %w", err)
		}
	}

	// Generate missing glyphs in batch for better performance
	if len(missingGlyphs) > 0 {
		if err := gl.generateMissingGlyphsBatch(text, style, pos, missingGlyphs); err != nil {
			return fmt.Errorf("failed to generate missing glyphs: %w", err)
		}
	}

	// Flush batch if it's approaching capacity (leave some buffer)
	if len(gl.vertexBuffer) > gl.batchSize*6*4*3/4 { // 75% capacity
		return gl.flushBatchOptimized()
	}

	return nil
}

// generateMissingGlyphsBatch generates multiple missing glyphs efficiently
func (gl *OpenGLRenderer) generateMissingGlyphsBatch(text []rune, style tcell.Style, basePos Position, missingIndices []int) error {
	for _, i := range missingIndices {
		r := text[i]
		charPos := Position{X: basePos.X + i, Y: basePos.Y}

		// Generate missing glyph
		if err := gl.generateGlyph(r, style); err != nil {
			return fmt.Errorf("failed to generate glyph for rune %c: %w", r, err)
		}

		// Get the newly generated glyph and add to batch
		entry := gl.glyphCache.Get(r, style)
		if entry == nil {
			return fmt.Errorf("failed to cache glyph after generation for rune %c", r)
		}

		if err := gl.addCharToBatchOptimized(entry, charPos); err != nil {
			return fmt.Errorf("failed to add generated char to batch: %w", err)
		}
	}

	return nil
}

// addCharToBatch adds a character to the rendering batch
func (gl *OpenGLRenderer) addCharToBatch(r rune, style tcell.Style, pos Position) error {
	// Check glyph cache first
	entry := gl.glyphCache.Get(r, style)
	if entry == nil {
		// Generate glyph and upload to GPU
		if err := gl.generateGlyph(r, style); err != nil {
			return fmt.Errorf("failed to generate glyph: %w", err)
		}
		entry = gl.glyphCache.Get(r, style)
		if entry == nil {
			return fmt.Errorf("failed to cache glyph after generation")
		}
	}

	// Add vertices for this character (2 triangles = 6 vertices)
	x := float32(pos.X)
	y := float32(pos.Y)
	w := float32(entry.Width)
	h := float32(entry.Height)

	// Texture coordinates (assuming normalized coordinates)
	u1, v1 := float32(0), float32(0)
	u2, v2 := float32(1), float32(1)

	// Triangle 1
	gl.vertexBuffer = append(gl.vertexBuffer,
		x, y, u1, v1, // Top-left
		x+w, y, u2, v1, // Top-right
		x, y+h, u1, v2, // Bottom-left
	)

	// Triangle 2
	gl.vertexBuffer = append(gl.vertexBuffer,
		x+w, y, u2, v1, // Top-right
		x+w, y+h, u2, v2, // Bottom-right
		x, y+h, u1, v2, // Bottom-left
	)

	return nil
}

// addCharToBatchOptimized adds a character to the rendering batch with minimal memory access
func (gl *OpenGLRenderer) addCharToBatchOptimized(entry *GlyphCacheEntry, pos Position) error {
	// Validate entry before processing
	if entry == nil {
		return fmt.Errorf("cannot add nil glyph entry to batch")
	}

	if entry.Width <= 0 || entry.Height <= 0 {
		return fmt.Errorf("invalid glyph dimensions: width=%d, height=%d", entry.Width, entry.Height)
	}

	// Check buffer capacity before adding vertices
	requiredVertices := 24 // 6 vertices * 4 floats each
	if len(gl.vertexBuffer)+requiredVertices > cap(gl.vertexBuffer) {
		return fmt.Errorf("vertex buffer capacity exceeded: current=%d, required=%d, capacity=%d",
			len(gl.vertexBuffer), requiredVertices, cap(gl.vertexBuffer))
	}

	// Calculate position and size with optimized float conversion
	x := float32(pos.X)
	y := float32(pos.Y)
	w := float32(entry.Width)
	h := float32(entry.Height)

	// Texture coordinates (normalized for texture atlas)
	u1, v1 := float32(0), float32(0)
	u2, v2 := float32(1), float32(1)

	// Get current buffer length for direct indexing (faster than append)
	bufLen := len(gl.vertexBuffer)

	// Expand buffer to accommodate new vertices
	gl.vertexBuffer = gl.vertexBuffer[:bufLen+requiredVertices]

	// Direct assignment to avoid slice operations (optimized for performance)
	buf := gl.vertexBuffer[bufLen:]

	// Triangle 1 (top-left, top-right, bottom-left)
	buf[0], buf[1], buf[2], buf[3] = x, y, u1, v1     // Top-left
	buf[4], buf[5], buf[6], buf[7] = x+w, y, u2, v1   // Top-right
	buf[8], buf[9], buf[10], buf[11] = x, y+h, u1, v2 // Bottom-left

	// Triangle 2 (top-right, bottom-right, bottom-left)
	buf[12], buf[13], buf[14], buf[15] = x+w, y, u2, v1   // Top-right
	buf[16], buf[17], buf[18], buf[19] = x+w, y+h, u2, v2 // Bottom-right
	buf[20], buf[21], buf[22], buf[23] = x, y+h, u1, v2   // Bottom-left

	return nil
}

// generateGlyph creates a new glyph texture and adds it to the cache
func (gl *OpenGLRenderer) generateGlyph(r rune, style tcell.Style) error {
	// This would normally:
	// 1. Render the glyph using a font library (like FreeType)
	// 2. Upload the glyph bitmap to GPU texture
	// 3. Add to texture atlas
	// 4. Cache the glyph entry

	// For this implementation, we'll simulate glyph generation
	textureID := uint32(atomic.LoadInt64(&gl.glyphCache.entryCount) + 1) // Mock texture ID
	width, height := 8, 16                                               // Standard character dimensions

	if err := gl.glyphCache.Put(r, style, textureID, width, height); err != nil {
		return fmt.Errorf("failed to cache generated glyph: %w", err)
	}

	atomic.AddInt64(&gl.stats.TextureUploads, 1)

	return nil
}

// flushBatchOptimized renders all batched characters with performance bounds checking
func (gl *OpenGLRenderer) flushBatchOptimized() error {
	if len(gl.vertexBuffer) == 0 {
		return nil
	}

	// Performance monitoring: track flush start time
	flushStart := time.Now()

	// Calculate vertex buffer memory usage with bounds checking
	vertexMemory := int64(len(gl.vertexBuffer) * 4) // 4 bytes per float32
	indexMemory := int64(len(gl.indexBuffer) * 4)   // 4 bytes per uint32
	totalBufferMemory := vertexMemory + indexMemory

	// Validate memory bounds before allocation
	maxBatchMemory := int64(10 * 1024 * 1024) // 10MB max per batch
	if totalBufferMemory > maxBatchMemory {
		return fmt.Errorf("batch memory exceeds limit: %d > %d bytes", totalBufferMemory, maxBatchMemory)
	}

	// Track vertex buffer memory allocation with bounds checking
	if err := gl.trackVertexBufferMemory(totalBufferMemory); err != nil {
		return fmt.Errorf("failed to track vertex buffer memory: %w", err)
	}

	// Simulate GPU operations with performance validation
	// This would normally:
	// 1. Upload vertex data to GPU (validate upload time < 500µs)
	// 2. Bind shader program and textures (validate bind time < 100µs)
	// 3. Issue draw call (validate draw time < 400µs)
	// 4. Clear batch buffers

	// Simulate GPU upload time (should be very fast for our batch size)
	uploadStart := time.Now()
	// Simulate work proportional to buffer size
	_ = len(gl.vertexBuffer) + len(gl.indexBuffer)
	uploadTime := time.Since(uploadStart)

	// Validate upload performance target
	maxUploadTime := 500 * time.Microsecond
	if uploadTime > maxUploadTime {
		return fmt.Errorf("GPU upload time exceeded target: %v > %v", uploadTime, maxUploadTime)
	}

	// Clear batch buffers efficiently
	gl.vertexBuffer = gl.vertexBuffer[:0]
	gl.indexBuffer = gl.indexBuffer[:0]

	// Track vertex buffer memory deallocation after flush
	if err := gl.trackVertexBufferMemory(-totalBufferMemory); err != nil {
		return fmt.Errorf("failed to track vertex buffer memory deallocation: %w", err)
	}

	// Validate total flush performance target (< 1ms)
	flushTime := time.Since(flushStart)
	maxFlushTime := time.Millisecond
	if flushTime > maxFlushTime {
		return fmt.Errorf("batch flush time exceeded target: %v > %v", flushTime, maxFlushTime)
	}

	return nil
}

// flushBatch is kept for backward compatibility
func (gl *OpenGLRenderer) flushBatch() error {
	return gl.flushBatchOptimized()
}

// Present presents the rendered frame to the screen
func (gl *OpenGLRenderer) Present() error {
	if !gl.available {
		return fmt.Errorf("OpenGL renderer not available")
	}

	// Flush any remaining batched characters
	gl.batchMutex.Lock()
	err := gl.flushBatch()
	gl.batchMutex.Unlock()

	if err != nil {
		return fmt.Errorf("failed to flush batch: %w", err)
	}

	// This would normally swap buffers or present the frame
	return nil
}

// IsAvailable returns whether OpenGL rendering is available
func (gl *OpenGLRenderer) IsAvailable() bool {
	return gl.available
}

// GetStats returns GPU rendering statistics
func (gl *OpenGLRenderer) GetStats() GPUStats {
	cacheStats := gl.glyphCache.GetStats()
	memoryUsage := gl.GetMemoryUsage()

	return GPUStats{
		GlyphCacheHits:   cacheStats.GlyphCacheHits,
		GlyphCacheMisses: cacheStats.GlyphCacheMisses,
		TextureUploads:   atomic.LoadInt64(&gl.stats.TextureUploads),
		RenderCalls:      atomic.LoadInt64(&gl.stats.RenderCalls),
		GPUMemoryUsed:    memoryUsage.TotalMemory,
	}
}

// Shutdown cleans up OpenGL resources
func (gl *OpenGLRenderer) Shutdown() error {
	if !gl.initialized {
		return nil
	}

	// Clear glyph cache
	gl.glyphCache.Clear()

	// Reset memory counters atomically
	atomic.StoreInt64(&gl.memoryUsage.VertexBufferMemory, 0)
	atomic.StoreInt64(&gl.memoryUsage.TextureMemory, 0)
	atomic.StoreInt64(&gl.memoryUsage.TotalMemory, 0)

	// This would normally clean up OpenGL resources:
	// - Delete shader programs
	// - Delete VAOs and VBOs
	// - Delete textures
	// - Release OpenGL context

	gl.initialized = false
	gl.available = false
	return nil
}

// NewVulkanRenderer creates a new Vulkan-based GPU renderer
func NewVulkanRenderer() *VulkanRenderer {
	return &VulkanRenderer{
		glyphCache: NewGlyphCache(1000, 64), // 1000 glyphs, 64MB max
	}
}

// Initialize sets up Vulkan resources (stub implementation)
func (vk *VulkanRenderer) Initialize() error {
	// For now, Vulkan is not implemented - fall back to unavailable
	vk.available = false
	return fmt.Errorf("Vulkan renderer not yet implemented")
}

// RenderText renders text using Vulkan (stub implementation)
func (vk *VulkanRenderer) RenderText(text []rune, style tcell.Style, pos Position) error {
	return fmt.Errorf("Vulkan renderer not available")
}

// Present presents the rendered frame (stub implementation)
func (vk *VulkanRenderer) Present() error {
	return fmt.Errorf("Vulkan renderer not available")
}

// IsAvailable returns whether Vulkan rendering is available
func (vk *VulkanRenderer) IsAvailable() bool {
	return vk.available
}

// GetStats returns Vulkan rendering statistics (stub implementation)
func (vk *VulkanRenderer) GetStats() GPUStats {
	return GPUStats{}
}

// GetMemoryUsage returns Vulkan memory usage (stub implementation)
func (vk *VulkanRenderer) GetMemoryUsage() MemoryUsage {
	return MemoryUsage{}
}

// Shutdown cleans up Vulkan resources (stub implementation)
func (vk *VulkanRenderer) Shutdown() error {
	return nil
}

// NewMetalRenderer creates a new Metal-based GPU renderer (macOS)
func NewMetalRenderer() *MetalRenderer {
	return &MetalRenderer{
		glyphCache: NewGlyphCache(1000, 64), // 1000 glyphs, 64MB max
	}
}

// Initialize sets up Metal resources (stub implementation)
func (mt *MetalRenderer) Initialize() error {
	// For now, Metal is not implemented - fall back to unavailable
	mt.available = false
	return fmt.Errorf("Metal renderer not yet implemented")
}

// RenderText renders text using Metal (stub implementation)
func (mt *MetalRenderer) RenderText(text []rune, style tcell.Style, pos Position) error {
	return fmt.Errorf("Metal renderer not available")
}

// Present presents the rendered frame (stub implementation)
func (mt *MetalRenderer) Present() error {
	return fmt.Errorf("Metal renderer not available")
}

// IsAvailable returns whether Metal rendering is available
func (mt *MetalRenderer) IsAvailable() bool {
	return mt.available
}

// GetStats returns Metal rendering statistics (stub implementation)
func (mt *MetalRenderer) GetStats() GPUStats {
	return GPUStats{}
}

// GetMemoryUsage returns Metal memory usage (stub implementation)
func (mt *MetalRenderer) GetMemoryUsage() MemoryUsage {
	return MemoryUsage{}
}

// Shutdown cleans up Metal resources (stub implementation)
func (mt *MetalRenderer) Shutdown() error {
	return nil
}

// CreateGPURenderer creates the best available GPU renderer for the platform
func CreateGPURenderer(backend GPUBackend) GPURenderer {
	switch backend {
	case GPUBackendOpenGL:
		return NewOpenGLRenderer()
	case GPUBackendVulkan:
		return NewVulkanRenderer()
	case GPUBackendMetal:
		return NewMetalRenderer()
	default:
		// Default to OpenGL as it's most widely supported
		return NewOpenGLRenderer()
	}
}

// DetectBestGPUBackend detects the best available GPU backend for the current platform
func DetectBestGPUBackend() GPUBackend {
	// This would normally detect the platform and available APIs
	// For now, we'll default to OpenGL as it's most widely supported

	// On macOS, we might prefer Metal
	// On Windows/Linux, we might prefer Vulkan if available, otherwise OpenGL

	return GPUBackendOpenGL
}

// GPURendererManager manages multiple GPU renderers and fallback logic
type GPURendererManager struct {
	primary   GPURenderer
	fallback  GPURenderer
	backend   GPUBackend
	available bool
}

// NewGPURendererManager creates a new GPU renderer manager with fallback
func NewGPURendererManager() *GPURendererManager {
	backend := DetectBestGPUBackend()
	primary := CreateGPURenderer(backend)
	fallback := CreateGPURenderer(GPUBackendOpenGL) // Always have OpenGL fallback

	return &GPURendererManager{
		primary:  primary,
		fallback: fallback,
		backend:  backend,
	}
}

// Initialize initializes the GPU renderer with fallback
func (grm *GPURendererManager) Initialize() error {
	// Try primary renderer first
	if err := grm.primary.Initialize(); err == nil && grm.primary.IsAvailable() {
		grm.available = true
		return nil
	}

	// Fall back to secondary renderer
	if grm.primary != grm.fallback {
		if err := grm.fallback.Initialize(); err == nil && grm.fallback.IsAvailable() {
			grm.available = true
			return nil
		}
	}

	grm.available = false
	return fmt.Errorf("no GPU renderer available")
}

// RenderText renders text using the active GPU renderer
func (grm *GPURendererManager) RenderText(text []rune, style tcell.Style, pos Position) error {
	if !grm.available {
		return fmt.Errorf("no GPU renderer available")
	}

	renderer := grm.getActiveRenderer()
	return renderer.RenderText(text, style, pos)
}

// Present presents the rendered frame
func (grm *GPURendererManager) Present() error {
	if !grm.available {
		return fmt.Errorf("no GPU renderer available")
	}

	renderer := grm.getActiveRenderer()
	return renderer.Present()
}

// IsAvailable returns whether GPU rendering is available
func (grm *GPURendererManager) IsAvailable() bool {
	return grm.available
}

// GetStats returns GPU rendering statistics from the active renderer
func (grm *GPURendererManager) GetStats() GPUStats {
	if !grm.available {
		return GPUStats{}
	}

	renderer := grm.getActiveRenderer()
	return renderer.GetStats()
}

// GetMemoryUsage returns GPU memory usage from the active renderer
func (grm *GPURendererManager) GetMemoryUsage() MemoryUsage {
	if !grm.available {
		return MemoryUsage{}
	}

	renderer := grm.getActiveRenderer()
	return renderer.GetMemoryUsage()
}

// getActiveRenderer returns the currently active renderer
func (grm *GPURendererManager) getActiveRenderer() GPURenderer {
	if grm.primary.IsAvailable() {
		return grm.primary
	}
	return grm.fallback
}

// Shutdown shuts down all GPU renderers
func (grm *GPURendererManager) Shutdown() error {
	var err error
	if grm.primary != nil {
		if shutdownErr := grm.primary.Shutdown(); shutdownErr != nil {
			err = shutdownErr
		}
	}
	if grm.fallback != nil && grm.fallback != grm.primary {
		if shutdownErr := grm.fallback.Shutdown(); shutdownErr != nil {
			err = shutdownErr
		}
	}
	grm.available = false
	return err
}
