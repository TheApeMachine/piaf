// Package input provides optimized input handling improvements
package input

import (
	"sync"
	"sync/atomic"
)

// OptimizedInputHandler extends InputHandler with additional performance optimizations
type OptimizedInputHandler struct {
	*InputHandler

	// Additional performance optimization fields
	fastPathCache map[uint64]*KeyMapping // Ultra-fast single-key cache
	cacheMutex    sync.RWMutex           // Protects fastPathCache

	// Performance counters
	fastPathHits int64 // Atomic counter for fast path hits
	slowPathHits int64 // Atomic counter for slow path hits
	totalLookups int64 // Total lookup attempts
}

// NewOptimizedInputHandler creates an optimized input handler
func NewOptimizedInputHandler() *OptimizedInputHandler {
	baseHandler := NewInputHandler()

	return &OptimizedInputHandler{
		InputHandler:  baseHandler,
		fastPathCache: make(map[uint64]*KeyMapping, 256), // Pre-allocate for common keys
	}
}

// OptimizedLookupMapping performs ultra-fast key mapping lookup
func (h *OptimizedInputHandler) OptimizedLookupMapping(sequence []KeyPress, mode string) *KeyMapping {
	atomic.AddInt64(&h.totalLookups, 1)

	// Ultra-fast path for single keys with mode
	if len(sequence) == 1 {
		hash := sequence[0].Hash()
		modeHash := hash
		if mode != "" {
			modeHash ^= uint64(len(mode)) << 32
			if len(mode) > 0 {
				modeHash ^= uint64(mode[0]) << 24
			}
		}

		// Check fast path cache first
		h.cacheMutex.RLock()
		if mapping, exists := h.fastPathCache[modeHash]; exists {
			h.cacheMutex.RUnlock()
			atomic.AddInt64(&h.fastPathHits, 1)
			return mapping
		}
		h.cacheMutex.RUnlock()
	}

	// Fall back to regular lookup
	atomic.AddInt64(&h.slowPathHits, 1)
	var mapping *KeyMapping
	if mode != "" {
		mapping = h.keyTrie.LookupMappingForMode(sequence, mode)
	} else {
		mapping = h.keyTrie.LookupMapping(sequence)
	}

	// Cache single-key results for future fast path access
	if mapping != nil && len(sequence) == 1 {
		hash := sequence[0].Hash()
		modeHash := hash
		if mode != "" {
			modeHash ^= uint64(len(mode)) << 32
			if len(mode) > 0 {
				modeHash ^= uint64(mode[0]) << 24
			}
		}

		h.cacheMutex.Lock()
		// Limit cache size to prevent unbounded growth
		if len(h.fastPathCache) < 1000 {
			h.fastPathCache[modeHash] = mapping
		}
		h.cacheMutex.Unlock()
	}

	return mapping
}

// GetOptimizedMetrics returns enhanced performance metrics
func (h *OptimizedInputHandler) GetOptimizedMetrics() map[string]interface{} {
	baseMetrics := h.GetMetrics()

	totalLookups := atomic.LoadInt64(&h.totalLookups)
	fastPathHits := atomic.LoadInt64(&h.fastPathHits)
	slowPathHits := atomic.LoadInt64(&h.slowPathHits)

	var fastPathRate float64
	if totalLookups > 0 {
		fastPathRate = float64(fastPathHits) / float64(totalLookups)
	}

	h.cacheMutex.RLock()
	cacheSize := len(h.fastPathCache)
	h.cacheMutex.RUnlock()

	return map[string]interface{}{
		"base_metrics":   baseMetrics,
		"fast_path_hits": fastPathHits,
		"slow_path_hits": slowPathHits,
		"total_lookups":  totalLookups,
		"fast_path_rate": fastPathRate,
		"cache_size":     cacheSize,
	}
}

// ClearOptimizedCache clears the fast path cache
func (h *OptimizedInputHandler) ClearOptimizedCache() {
	h.cacheMutex.Lock()
	defer h.cacheMutex.Unlock()

	// Clear the cache
	for k := range h.fastPathCache {
		delete(h.fastPathCache, k)
	}

	// Reset counters
	atomic.StoreInt64(&h.fastPathHits, 0)
	atomic.StoreInt64(&h.slowPathHits, 0)
	atomic.StoreInt64(&h.totalLookups, 0)
}

// WarmupCache pre-populates the cache with common key mappings
func (h *OptimizedInputHandler) WarmupCache(commonKeys []KeyPress, modes []string) {
	h.cacheMutex.Lock()
	defer h.cacheMutex.Unlock()

	for _, key := range commonKeys {
		for _, mode := range modes {
			// Pre-populate cache with common key/mode combinations
			mapping := h.keyTrie.LookupMappingForMode([]KeyPress{key}, mode)
			if mapping != nil {
				hash := key.Hash()
				modeHash := hash
				if mode != "" {
					modeHash ^= uint64(len(mode)) << 32
					if len(mode) > 0 {
						modeHash ^= uint64(mode[0]) << 24
					}
				}
				h.fastPathCache[modeHash] = mapping
			}
		}
	}
}
