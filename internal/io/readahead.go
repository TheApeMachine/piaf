// Package io provides read-ahead caching for optimized sequential file access
package io

import (
	"fmt"
	"sync"
	"time"
)

// ReadAheadCache implements an intelligent read-ahead cache for sequential file access
type ReadAheadCache struct {
	cache   map[string]*CacheEntry
	mutex   sync.RWMutex
	maxSize int64
	curSize int64

	// LRU eviction
	head, tail *CacheEntry

	// Statistics
	hits       int64
	misses     int64
	evictions  int64
	totalReads int64
}

// CacheEntry represents a cached read-ahead entry
type CacheEntry struct {
	filename   string
	offset     int64
	data       []byte
	size       int64
	timestamp  time.Time
	accessTime time.Time
	hitCount   int64

	// LRU linked list pointers
	prev, next *CacheEntry
}

// ReadAheadStats contains read-ahead cache statistics
type ReadAheadStats struct {
	Hits         int64
	Misses       int64
	Evictions    int64
	TotalReads   int64
	HitRatio     float64
	CacheSize    int64
	MaxSize      int64
	EntryCount   int
	AvgEntrySize int64
}

// NewReadAheadCache creates a new read-ahead cache with specified maximum size
func NewReadAheadCache(maxSize int64) *ReadAheadCache {
	cache := &ReadAheadCache{
		cache:   make(map[string]*CacheEntry),
		maxSize: maxSize,
	}

	// Initialize LRU list with sentinel nodes
	cache.head = &CacheEntry{}
	cache.tail = &CacheEntry{}
	cache.head.next = cache.tail
	cache.tail.prev = cache.head

	return cache
}

// Get retrieves data from the cache if available and covers the requested range
func (rac *ReadAheadCache) Get(filename string, offset, size int64) ([]byte, bool) {
	rac.mutex.RLock()
	defer rac.mutex.RUnlock()

	rac.totalReads++

	// Look for cache entries that cover the requested range
	key := rac.makeKey(filename, offset)

	// Check exact match first
	if entry, exists := rac.cache[key]; exists {
		if rac.entryCovers(entry, offset, size) {
			rac.hits++

			// Update access time and move to front of LRU
			entry.accessTime = time.Now()
			entry.hitCount++
			rac.moveToFront(entry)

			// Extract the requested portion
			startIdx := offset - entry.offset
			endIdx := startIdx + size
			if endIdx > int64(len(entry.data)) {
				endIdx = int64(len(entry.data))
			}

			return entry.data[startIdx:endIdx], true
		}
	}

	// Check for overlapping entries
	for _, entry := range rac.cache {
		if entry.filename == filename && rac.entryCovers(entry, offset, size) {
			rac.hits++

			// Update access time and move to front of LRU
			entry.accessTime = time.Now()
			entry.hitCount++
			rac.moveToFront(entry)

			// Extract the requested portion
			startIdx := offset - entry.offset
			endIdx := startIdx + size
			if endIdx > int64(len(entry.data)) {
				endIdx = int64(len(entry.data))
			}

			return entry.data[startIdx:endIdx], true
		}
	}

	rac.misses++
	return nil, false
}

// Put stores data in the cache with intelligent eviction
func (rac *ReadAheadCache) Put(filename string, offset int64, data []byte) {
	if len(data) == 0 {
		return
	}

	rac.mutex.Lock()
	defer rac.mutex.Unlock()

	dataSize := int64(len(data))

	// Don't cache entries larger than 25% of max cache size
	if dataSize > rac.maxSize/4 {
		return
	}

	// Evict entries if necessary to make room
	rac.evictToMakeRoom(dataSize)

	key := rac.makeKey(filename, offset)

	// Check if entry already exists (update case)
	if existingEntry, exists := rac.cache[key]; exists {
		// Update existing entry
		rac.curSize -= existingEntry.size
		existingEntry.data = make([]byte, len(data))
		copy(existingEntry.data, data)
		existingEntry.size = dataSize
		existingEntry.timestamp = time.Now()
		existingEntry.accessTime = time.Now()
		rac.curSize += dataSize

		// Move to front of LRU
		rac.moveToFront(existingEntry)
		return
	}

	// Create new entry
	entry := &CacheEntry{
		filename:   filename,
		offset:     offset,
		data:       make([]byte, len(data)),
		size:       dataSize,
		timestamp:  time.Now(),
		accessTime: time.Now(),
		hitCount:   0,
	}
	copy(entry.data, data)

	// Add to cache and LRU list
	rac.cache[key] = entry
	rac.curSize += dataSize
	rac.addToFront(entry)
}

// entryCovers checks if a cache entry covers the requested range
func (rac *ReadAheadCache) entryCovers(entry *CacheEntry, offset, size int64) bool {
	entryEnd := entry.offset + int64(len(entry.data))
	requestEnd := offset + size

	return entry.offset <= offset && entryEnd >= requestEnd
}

// makeKey creates a cache key for the given filename and offset
func (rac *ReadAheadCache) makeKey(filename string, offset int64) string {
	// Align offset to 64KB boundaries for better cache efficiency
	alignedOffset := (offset / 65536) * 65536
	return fmt.Sprintf("%s:%d", filename, alignedOffset)
}

// evictToMakeRoom evicts entries to make room for new data
func (rac *ReadAheadCache) evictToMakeRoom(neededSize int64) {
	// Evict from tail (least recently used) until we have enough space
	for rac.curSize+neededSize > rac.maxSize && rac.tail.prev != rac.head {
		rac.evictEntry(rac.tail.prev)
	}
}

// evictEntry removes an entry from the cache
func (rac *ReadAheadCache) evictEntry(entry *CacheEntry) {
	if entry == rac.head || entry == rac.tail {
		return // Don't evict sentinel nodes
	}

	// Remove from cache map
	key := rac.makeKey(entry.filename, entry.offset)
	delete(rac.cache, key)

	// Update size
	rac.curSize -= entry.size

	// Remove from LRU list
	rac.removeFromList(entry)

	rac.evictions++
}

// moveToFront moves an entry to the front of the LRU list
func (rac *ReadAheadCache) moveToFront(entry *CacheEntry) {
	rac.removeFromList(entry)
	rac.addToFront(entry)
}

// addToFront adds an entry to the front of the LRU list
func (rac *ReadAheadCache) addToFront(entry *CacheEntry) {
	entry.prev = rac.head
	entry.next = rac.head.next
	rac.head.next.prev = entry
	rac.head.next = entry
}

// removeFromList removes an entry from the LRU list
func (rac *ReadAheadCache) removeFromList(entry *CacheEntry) {
	if entry.prev != nil {
		entry.prev.next = entry.next
	}
	if entry.next != nil {
		entry.next.prev = entry.prev
	}
}

// GetStats returns comprehensive cache statistics
func (rac *ReadAheadCache) GetStats() ReadAheadStats {
	rac.mutex.RLock()
	defer rac.mutex.RUnlock()

	var avgEntrySize int64
	if len(rac.cache) > 0 {
		avgEntrySize = rac.curSize / int64(len(rac.cache))
	}

	var hitRatio float64
	if rac.totalReads > 0 {
		hitRatio = float64(rac.hits) / float64(rac.totalReads)
	}

	return ReadAheadStats{
		Hits:         rac.hits,
		Misses:       rac.misses,
		Evictions:    rac.evictions,
		TotalReads:   rac.totalReads,
		HitRatio:     hitRatio,
		CacheSize:    rac.curSize,
		MaxSize:      rac.maxSize,
		EntryCount:   len(rac.cache),
		AvgEntrySize: avgEntrySize,
	}
}

// Clear removes all entries from the cache
func (rac *ReadAheadCache) Clear() {
	rac.mutex.Lock()
	defer rac.mutex.Unlock()

	rac.cache = make(map[string]*CacheEntry)
	rac.curSize = 0

	// Reset LRU list
	rac.head.next = rac.tail
	rac.tail.prev = rac.head
}

// InvalidateFile removes all cache entries for a specific file
func (rac *ReadAheadCache) InvalidateFile(filename string) {
	rac.mutex.Lock()
	defer rac.mutex.Unlock()

	// Find and remove all entries for this file
	var toRemove []*CacheEntry
	for _, entry := range rac.cache {
		if entry.filename == filename {
			toRemove = append(toRemove, entry)
		}
	}

	for _, entry := range toRemove {
		rac.evictEntry(entry)
	}
}

// Resize changes the maximum cache size, evicting entries if necessary
func (rac *ReadAheadCache) Resize(newMaxSize int64) {
	rac.mutex.Lock()
	defer rac.mutex.Unlock()

	rac.maxSize = newMaxSize

	// Evict entries if current size exceeds new maximum
	for rac.curSize > rac.maxSize && rac.tail.prev != rac.head {
		rac.evictEntry(rac.tail.prev)
	}
}

// GetEntryCount returns the number of cached entries
func (rac *ReadAheadCache) GetEntryCount() int {
	rac.mutex.RLock()
	defer rac.mutex.RUnlock()
	return len(rac.cache)
}

// GetCacheSize returns the current cache size in bytes
func (rac *ReadAheadCache) GetCacheSize() int64 {
	rac.mutex.RLock()
	defer rac.mutex.RUnlock()
	return rac.curSize
}

// GetMaxSize returns the maximum cache size in bytes
func (rac *ReadAheadCache) GetMaxSize() int64 {
	rac.mutex.RLock()
	defer rac.mutex.RUnlock()
	return rac.maxSize
}

// PrefetchSequential prefetches data for sequential access patterns
func (rac *ReadAheadCache) PrefetchSequential(filename string, startOffset, totalSize, chunkSize int64) {
	// This would be called by the async I/O manager to prefetch data
	// Implementation would submit read-ahead requests for sequential chunks
	for offset := startOffset; offset < startOffset+totalSize; offset += chunkSize {
		remainingSize := totalSize - (offset - startOffset)
		if remainingSize > chunkSize {
			remainingSize = chunkSize
		}

		// Check if already cached
		if _, hit := rac.Get(filename, offset, remainingSize); !hit {
			// Would submit async read request here
			// This is a placeholder for the actual prefetch logic
		}
	}
}

// OptimizeForPattern optimizes cache behavior for specific access patterns
func (rac *ReadAheadCache) OptimizeForPattern(pattern AccessPattern) {
	switch pattern {
	case SequentialAccess:
		// Increase read-ahead size for sequential access
		// This would adjust internal parameters
	case RandomAccess:
		// Reduce read-ahead size for random access
		// This would adjust internal parameters
	case MixedAccess:
		// Use balanced settings
		// This would adjust internal parameters
	}
}

// AccessPattern represents different file access patterns
type AccessPattern int

const (
	SequentialAccess AccessPattern = iota
	RandomAccess
	MixedAccess
)
