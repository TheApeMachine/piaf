// Package memory provides buffer eviction strategies for memory optimization
package memory

import (
	"container/heap"
	"sync"
	"time"
)

// EvictionStrategy defines different buffer eviction strategies
type EvictionStrategy int

const (
	LRU    EvictionStrategy = iota // Least Recently Used
	LFU                            // Least Frequently Used
	TTL                            // Time To Live
	Size                           // Largest buffers first
	Hybrid                         // Combination of strategies
)

// BufferInfo contains metadata about a buffer for eviction decisions
type BufferInfo struct {
	ID           string
	Size         int64
	LastAccessed time.Time
	AccessCount  int64
	CreatedAt    time.Time
	Priority     int // Higher priority = less likely to be evicted
	Dirty        bool
	Filename     string
}

// EvictionCandidate represents a buffer candidate for eviction
type EvictionCandidate struct {
	BufferInfo
	Score float64 // Eviction score (higher = more likely to evict)
	Index int     // Heap index
}

// CandidateHeap implements a min-heap for eviction candidates
type CandidateHeap []*EvictionCandidate

func (h CandidateHeap) Len() int           { return len(h) }
func (h CandidateHeap) Less(i, j int) bool { return h[i].Score > h[j].Score } // Max heap for eviction
func (h CandidateHeap) Swap(i, j int) {
	h[i], h[j] = h[j], h[i]
	h[i].Index = i
	h[j].Index = j
}

func (h *CandidateHeap) Push(x interface{}) {
	n := len(*h)
	candidate := x.(*EvictionCandidate)
	candidate.Index = n
	*h = append(*h, candidate)
}

func (h *CandidateHeap) Pop() interface{} {
	old := *h
	n := len(old)
	candidate := old[n-1]
	candidate.Index = -1
	*h = old[0 : n-1]
	return candidate
}

// BufferEvictionManager manages buffer eviction based on memory pressure
type BufferEvictionManager struct {
	strategy   EvictionStrategy
	buffers    map[string]*BufferInfo
	candidates *CandidateHeap
	mu         sync.RWMutex

	// Configuration
	maxBuffers  int
	maxMemory   int64
	ttlDuration time.Duration

	// Statistics
	evictionCount     int64
	totalBytesEvicted int64
	lastEviction      time.Time

	// Callbacks
	evictionCallback func(bufferID string) error
	sizeCallback     func(bufferID string) int64
}

// NewBufferEvictionManager creates a new buffer eviction manager
func NewBufferEvictionManager(strategy EvictionStrategy) *BufferEvictionManager {
	candidates := &CandidateHeap{}
	heap.Init(candidates)

	return &BufferEvictionManager{
		strategy:    strategy,
		buffers:     make(map[string]*BufferInfo),
		candidates:  candidates,
		maxBuffers:  100,               // Default max buffers
		maxMemory:   500 * 1024 * 1024, // 500MB default
		ttlDuration: 30 * time.Minute,  // 30 minute TTL
	}
}

// RegisterBuffer registers a buffer for eviction tracking
func (bem *BufferEvictionManager) RegisterBuffer(info BufferInfo) {
	bem.mu.Lock()
	defer bem.mu.Unlock()

	bem.buffers[info.ID] = &info
	bem.updateCandidateScore(info.ID)
}

// UnregisterBuffer removes a buffer from eviction tracking
func (bem *BufferEvictionManager) UnregisterBuffer(bufferID string) {
	bem.mu.Lock()
	defer bem.mu.Unlock()

	delete(bem.buffers, bufferID)
	bem.removeCandidateFromHeap(bufferID)
}

// UpdateBufferAccess updates buffer access information for eviction scoring
func (bem *BufferEvictionManager) UpdateBufferAccess(bufferID string) {
	bem.mu.Lock()
	defer bem.mu.Unlock()

	if info, exists := bem.buffers[bufferID]; exists {
		info.LastAccessed = time.Now()
		info.AccessCount++
		bem.updateCandidateScore(bufferID)
	}
}

// UpdateBufferSize updates buffer size information
func (bem *BufferEvictionManager) UpdateBufferSize(bufferID string, size int64) {
	bem.mu.Lock()
	defer bem.mu.Unlock()

	if info, exists := bem.buffers[bufferID]; exists {
		info.Size = size
		bem.updateCandidateScore(bufferID)
	}
}

// SetBufferDirty marks a buffer as dirty (less likely to be evicted)
func (bem *BufferEvictionManager) SetBufferDirty(bufferID string, dirty bool) {
	bem.mu.Lock()
	defer bem.mu.Unlock()

	if info, exists := bem.buffers[bufferID]; exists {
		info.Dirty = dirty
		bem.updateCandidateScore(bufferID)
	}
}

// updateCandidateScore updates the eviction score for a buffer
func (bem *BufferEvictionManager) updateCandidateScore(bufferID string) {
	info, exists := bem.buffers[bufferID]
	if !exists {
		return
	}

	score := bem.calculateEvictionScore(*info)

	// Find existing candidate or create new one
	var candidate *EvictionCandidate
	for _, c := range *bem.candidates {
		if c.ID == bufferID {
			candidate = c
			break
		}
	}

	if candidate == nil {
		candidate = &EvictionCandidate{
			BufferInfo: *info,
			Score:      score,
		}
		heap.Push(bem.candidates, candidate)
	} else {
		candidate.BufferInfo = *info
		candidate.Score = score
		heap.Fix(bem.candidates, candidate.Index)
	}
}

// calculateEvictionScore calculates eviction score based on strategy
func (bem *BufferEvictionManager) calculateEvictionScore(info BufferInfo) float64 {
	now := time.Now()

	switch bem.strategy {
	case LRU:
		// Score based on last access time (older = higher score)
		timeSinceAccess := now.Sub(info.LastAccessed).Seconds()
		return timeSinceAccess

	case LFU:
		// Score based on access frequency (less frequent = higher score)
		if info.AccessCount == 0 {
			return 1000000 // Very high score for never accessed
		}
		return 1.0 / float64(info.AccessCount)

	case TTL:
		// Score based on age (older = higher score)
		age := now.Sub(info.CreatedAt).Seconds()
		if age > bem.ttlDuration.Seconds() {
			return age
		}
		return 0 // Not expired yet

	case Size:
		// Score based on size (larger = higher score)
		return float64(info.Size)

	case Hybrid:
		// Combination of multiple factors
		timeFactor := now.Sub(info.LastAccessed).Seconds() / 3600.0 // Hours since access
		sizeFactor := float64(info.Size) / (1024 * 1024)            // Size in MB
		frequencyFactor := 1.0 / (float64(info.AccessCount) + 1)    // Inverse frequency
		priorityFactor := 1.0 / (float64(info.Priority) + 1)        // Inverse priority

		// Dirty buffers get lower scores (less likely to evict)
		dirtyPenalty := 1.0
		if info.Dirty {
			dirtyPenalty = 0.1
		}

		return (timeFactor*0.4 + sizeFactor*0.3 + frequencyFactor*0.2 + priorityFactor*0.1) * dirtyPenalty

	default:
		return 0
	}
}

// removeCandidateFromHeap removes a candidate from the heap
func (bem *BufferEvictionManager) removeCandidateFromHeap(bufferID string) {
	for i, candidate := range *bem.candidates {
		if candidate.ID == bufferID {
			heap.Remove(bem.candidates, i)
			break
		}
	}
}

// EvictBuffers evicts buffers based on memory pressure level
func (bem *BufferEvictionManager) EvictBuffers(pressureLevel MemoryPressureLevel) error {
	bem.mu.Lock()
	defer bem.mu.Unlock()

	// Determine how many buffers to evict based on pressure level
	var targetEvictions int
	switch pressureLevel {
	case PressureMedium:
		targetEvictions = 1
	case PressureHigh:
		targetEvictions = 3
	case PressureCritical:
		targetEvictions = 5
	default:
		return nil // No eviction needed for low pressure
	}

	evicted := 0
	for evicted < targetEvictions && bem.candidates.Len() > 0 {
		candidate := heap.Pop(bem.candidates).(*EvictionCandidate)

		// Skip dirty buffers in non-critical situations
		if candidate.Dirty && pressureLevel != PressureCritical {
			continue
		}

		// Call eviction callback
		if bem.evictionCallback != nil {
			if err := bem.evictionCallback(candidate.ID); err != nil {
				// Re-add to heap if eviction failed
				heap.Push(bem.candidates, candidate)
				continue
			}
		}

		// Update statistics
		bem.evictionCount++
		bem.totalBytesEvicted += candidate.Size
		bem.lastEviction = time.Now()

		// Remove from tracking
		delete(bem.buffers, candidate.ID)
		evicted++
	}

	return nil
}

// EvictBySize evicts buffers until total size is under the target
func (bem *BufferEvictionManager) EvictBySize(targetSize int64) error {
	bem.mu.Lock()
	defer bem.mu.Unlock()

	currentSize := bem.getTotalSize()
	if currentSize <= targetSize {
		return nil // Already under target
	}

	for currentSize > targetSize && bem.candidates.Len() > 0 {
		candidate := heap.Pop(bem.candidates).(*EvictionCandidate)

		// Call eviction callback
		if bem.evictionCallback != nil {
			if err := bem.evictionCallback(candidate.ID); err != nil {
				// Re-add to heap if eviction failed
				heap.Push(bem.candidates, candidate)
				continue
			}
		}

		// Update statistics and size
		bem.evictionCount++
		bem.totalBytesEvicted += candidate.Size
		bem.lastEviction = time.Now()
		currentSize -= candidate.Size

		// Remove from tracking
		delete(bem.buffers, candidate.ID)
	}

	return nil
}

// EvictExpired evicts buffers that have exceeded their TTL
func (bem *BufferEvictionManager) EvictExpired() error {
	bem.mu.Lock()
	defer bem.mu.Unlock()

	now := time.Now()
	var toEvict []string

	for id, info := range bem.buffers {
		if now.Sub(info.CreatedAt) > bem.ttlDuration {
			toEvict = append(toEvict, id)
		}
	}

	for _, id := range toEvict {
		if bem.evictionCallback != nil {
			if err := bem.evictionCallback(id); err != nil {
				continue // Skip if eviction failed
			}
		}

		// Update statistics
		if info, exists := bem.buffers[id]; exists {
			bem.evictionCount++
			bem.totalBytesEvicted += info.Size
		}

		delete(bem.buffers, id)
		bem.removeCandidateFromHeap(id)
	}

	bem.lastEviction = now
	return nil
}

// getTotalSize calculates total size of all tracked buffers
func (bem *BufferEvictionManager) getTotalSize() int64 {
	var total int64
	for _, info := range bem.buffers {
		total += info.Size
	}
	return total
}

// GetStats returns eviction manager statistics
func (bem *BufferEvictionManager) GetStats() EvictionStats {
	bem.mu.RLock()
	defer bem.mu.RUnlock()

	return EvictionStats{
		TrackedBuffers:    len(bem.buffers),
		TotalSize:         bem.getTotalSize(),
		EvictionCount:     bem.evictionCount,
		TotalBytesEvicted: bem.totalBytesEvicted,
		LastEviction:      bem.lastEviction,
		Strategy:          bem.strategy,
	}
}

// EvictionStats contains eviction manager statistics
type EvictionStats struct {
	TrackedBuffers    int
	TotalSize         int64
	EvictionCount     int64
	TotalBytesEvicted int64
	LastEviction      time.Time
	Strategy          EvictionStrategy
}

// SetEvictionCallback sets the callback function for buffer eviction
func (bem *BufferEvictionManager) SetEvictionCallback(callback func(bufferID string) error) {
	bem.evictionCallback = callback
}

// SetSizeCallback sets the callback function for getting buffer size
func (bem *BufferEvictionManager) SetSizeCallback(callback func(bufferID string) int64) {
	bem.sizeCallback = callback
}

// SetMaxBuffers sets the maximum number of buffers to track
func (bem *BufferEvictionManager) SetMaxBuffers(maxBuffers int) {
	bem.maxBuffers = maxBuffers
}

// SetMaxMemory sets the maximum memory usage for buffers
func (bem *BufferEvictionManager) SetMaxMemory(maxMemory int64) {
	bem.maxMemory = maxMemory
}

// SetTTL sets the time-to-live duration for buffers
func (bem *BufferEvictionManager) SetTTL(ttl time.Duration) {
	bem.ttlDuration = ttl
}

// GetBufferCount returns the number of tracked buffers
func (bem *BufferEvictionManager) GetBufferCount() int {
	bem.mu.RLock()
	defer bem.mu.RUnlock()
	return len(bem.buffers)
}

// GetTotalSize returns the total size of all tracked buffers
func (bem *BufferEvictionManager) GetTotalSize() int64 {
	bem.mu.RLock()
	defer bem.mu.RUnlock()
	return bem.getTotalSize()
}

// ListBuffers returns information about all tracked buffers
func (bem *BufferEvictionManager) ListBuffers() []BufferInfo {
	bem.mu.RLock()
	defer bem.mu.RUnlock()

	buffers := make([]BufferInfo, 0, len(bem.buffers))
	for _, info := range bem.buffers {
		buffers = append(buffers, *info)
	}
	return buffers
}

// GetTopCandidates returns the top N eviction candidates
func (bem *BufferEvictionManager) GetTopCandidates(n int) []EvictionCandidate {
	bem.mu.RLock()
	defer bem.mu.RUnlock()

	candidates := make([]EvictionCandidate, 0, n)
	tempHeap := make(CandidateHeap, len(*bem.candidates))
	copy(tempHeap, *bem.candidates)

	for i := 0; i < n && len(tempHeap) > 0; i++ {
		candidate := heap.Pop(&tempHeap).(*EvictionCandidate)
		candidates = append(candidates, *candidate)
	}

	return candidates
}

// Global eviction manager instance
var GlobalEvictionManager = NewBufferEvictionManager(Hybrid)

// InitializeGlobalEviction initializes the global eviction manager with memory monitor integration
func InitializeGlobalEviction() {
	// Set up eviction callback for memory pressure
	GlobalMonitor.AddEvictionCallback(func(pressureLevel MemoryPressureLevel) error {
		return GlobalEvictionManager.EvictBuffers(pressureLevel)
	})

	// Set up periodic expired buffer cleanup
	go func() {
		ticker := time.NewTicker(5 * time.Minute)
		defer ticker.Stop()

		for range ticker.C {
			GlobalEvictionManager.EvictExpired()
		}
	}()
}
