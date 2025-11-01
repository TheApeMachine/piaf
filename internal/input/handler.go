// Package input provides lock-free input handling and key mapping
package input

import (
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gdamore/tcell/v2"
)

// InputEvent represents a keyboard or mouse input event with cache-line alignment
type InputEvent struct {
	Type      EventType
	Key       tcell.Key
	Rune      rune
	Modifiers tcell.ModMask
	Timestamp time.Time
	next      *InputEvent // For lock-free queue
	_         [8]byte     // Padding for cache line alignment
}

// EventType represents the type of input event
type EventType int

const (
	KeyEvent EventType = iota
	RuneEvent
	MouseEvent
)

// KeyMapping represents a key sequence mapping with metadata
type KeyMapping struct {
	Sequence    []KeyPress
	Action      string
	Handler     func() error
	Mode        string // Mode this mapping applies to (normal, insert, visual, etc.)
	Priority    int    // Priority for conflict resolution (higher = more priority)
	UserDefined bool   // Whether this is a user-defined mapping
	Source      string // Source of the mapping (config file, built-in, etc.)
	Silent      bool   // Whether to suppress output when executed
}

// ConfigKeyMapping represents a key mapping from configuration
type ConfigKeyMapping struct {
	From   string
	To     string
	Mode   string
	Silent bool
}

// KeyPress represents a single key press with efficient hashing
type KeyPress struct {
	Key       tcell.Key
	Rune      rune
	Modifiers tcell.ModMask
}

// Hash returns a hash for efficient map lookups
func (kp KeyPress) Hash() uint64 {
	return uint64(kp.Key)<<32 | uint64(kp.Rune)<<16 | uint64(kp.Modifiers)
}

// TrieNode represents a node in the key mapping trie with optimized storage
type TrieNode struct {
	children map[uint64]*TrieNode   // Use hash for faster lookups
	mappings map[string]*KeyMapping // Multiple mappings per node (one per mode)
	isLeaf   bool
	depth    int // For optimization hints
}

// LockFreeQueue implements a high-performance queue optimized for input events
type LockFreeQueue struct {
	ch chan *InputEvent
}

// EventPool manages a pool of InputEvent objects with performance monitoring
type EventPool struct {
	pool sync.Pool
	hits int64 // Pool hit counter for monitoring
	miss int64 // Pool miss counter for monitoring
}

// KeyTrie implements trie-based key mapping with compile-time optimization
type KeyTrie struct {
	root         *TrieNode
	compiled     bool
	nodePool     sync.Pool // Pool for TrieNode allocation
	mu           sync.RWMutex
	lookupCache  map[uint64]*KeyMapping     // Compiled lookup cache for hot paths
	conflicts    map[string][]*KeyMapping   // Track conflicting mappings for resolution
	userMappings map[string]*KeyMapping     // User-defined mappings by name
	modeFilters  map[string]map[uint64]bool // Mode-specific mapping filters
}

// InputHandler manages keyboard input processing with sub-millisecond latency
type InputHandler struct {
	keyTrie       *KeyTrie
	inputQueue    *LockFreeQueue
	eventPool     *EventPool
	processing    int32 // atomic flag for processing state
	stopCh        chan struct{}
	metrics       *InputMetrics
	currentSeq    []KeyPress  // Current key sequence being built
	seqTimeout    time.Time   // Timeout for multi-key sequences
	configManager interface{} // Configuration manager for hot-reload
	currentMode   string      // Current editor mode for mode-specific mappings

	// Performance optimization pools
	keyPressPool sync.Pool // Pool for KeyPress slices
	stringPool   sync.Pool // Pool for string operations

	// Cache for hot path optimizations
	lastMapping  *KeyMapping // Cache last successful mapping
	lastSequence []KeyPress  // Cache last sequence for comparison
	cacheHits    int64       // Atomic counter for cache hits
}

// InputMetrics tracks performance metrics for monitoring
type InputMetrics struct {
	EventsProcessed  int64
	AvgLatency       int64 // nanoseconds
	QueueDepth       int64
	PoolHitRate      float64
	CacheHitRate     float64 // Mapping cache hit rate
	SequenceTimeouts int64   // Number of sequence timeouts
	MappingLookups   int64   // Total mapping lookups
	FastPathHits     int64   // Fast path cache hits
}

// NewInputHandler creates a new input handler instance with optimized settings
func NewInputHandler() *InputHandler {
	handler := &InputHandler{
		keyTrie:      NewKeyTrie(),
		inputQueue:   NewLockFreeQueue(),
		eventPool:    NewEventPool(),
		stopCh:       make(chan struct{}),
		metrics:      &InputMetrics{},
		currentSeq:   make([]KeyPress, 0, 10), // Pre-allocate for common sequences
		lastSequence: make([]KeyPress, 0, 10), // Pre-allocate for cache comparison

		// Initialize memory pools for hot path optimization
		keyPressPool: sync.Pool{
			New: func() interface{} {
				return make([]KeyPress, 0, 10) // Pre-allocate common sequence size
			},
		},
		stringPool: sync.Pool{
			New: func() interface{} {
				return make([]byte, 0, 64) // Pre-allocate for string operations
			},
		},
	}

	// Start the input processing pipeline
	go handler.processInputLoop()

	return handler
}

// NewKeyTrie creates a new key mapping trie with optimized pools
func NewKeyTrie() *KeyTrie {
	trie := &KeyTrie{
		root: &TrieNode{
			children: make(map[uint64]*TrieNode),
			mappings: make(map[string]*KeyMapping),
		},
		lookupCache:  make(map[uint64]*KeyMapping),
		conflicts:    make(map[string][]*KeyMapping),
		userMappings: make(map[string]*KeyMapping),
		modeFilters:  make(map[string]map[uint64]bool),
		nodePool: sync.Pool{
			New: func() any {
				return &TrieNode{
					children: make(map[uint64]*TrieNode),
					mappings: make(map[string]*KeyMapping),
				}
			},
		},
	}
	return trie
}

// NewLockFreeQueue creates a high-performance input queue
func NewLockFreeQueue() *LockFreeQueue {
	return &LockFreeQueue{
		ch: make(chan *InputEvent, 1000), // Buffered channel for performance
	}
}

// NewEventPool creates a new event pool with performance monitoring
func NewEventPool() *EventPool {
	pool := &EventPool{}
	pool.pool = sync.Pool{
		New: func() any {
			atomic.AddInt64(&pool.miss, 1)
			return &InputEvent{}
		},
	}
	return pool
}

// GetEvent retrieves a pooled InputEvent with performance tracking
func (p *EventPool) GetEvent() *InputEvent {
	event := p.pool.Get().(*InputEvent)
	atomic.AddInt64(&p.hits, 1)

	// Fast reset using pointer arithmetic for better performance
	*event = InputEvent{
		Type: KeyEvent,
		Key:  tcell.KeyNUL,
	}
	return event
}

// PutEvent returns an InputEvent to the pool
func (p *EventPool) PutEvent(event *InputEvent) {
	if event != nil {
		p.pool.Put(event)
	}
}

// Enqueue adds an event to the queue (non-blocking)
func (q *LockFreeQueue) Enqueue(event *InputEvent) {
	select {
	case q.ch <- event:
		// Event queued successfully
	default:
		// Queue is full, drop the event to maintain performance
		// In a production system, this could be logged or handled differently
	}
}

// Dequeue removes and returns an event from the queue (non-blocking)
func (q *LockFreeQueue) Dequeue() *InputEvent {
	select {
	case event := <-q.ch:
		return event
	default:
		return nil // No events available
	}
}

// AddMapping adds a key mapping to the trie with conflict resolution
func (t *KeyTrie) AddMapping(mapping *KeyMapping) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	// Check for conflicts and resolve them
	if err := t.resolveConflicts(mapping); err != nil {
		return err
	}

	// Add to user mappings if user-defined
	if mapping.UserDefined && mapping.Source != "" {
		t.userMappings[mapping.Source] = mapping
	}

	current := t.root
	sequenceKey := t.sequenceToString(mapping.Sequence)

	for i, keyPress := range mapping.Sequence {
		hash := keyPress.Hash()
		if current.children[hash] == nil {
			node := t.nodePool.Get().(*TrieNode)
			node.depth = i + 1
			node.isLeaf = false

			// Clear children map
			for k := range node.children {
				delete(node.children, k)
			}
			current.children[hash] = node
		}
		current = current.children[hash]
	}

	// Handle mode-specific mappings
	modeKey := mapping.Mode
	if modeKey == "" {
		modeKey = "global" // Use "global" as key for global mappings
	}

	// Check if there's already a mapping for this mode
	if existing, exists := current.mappings[modeKey]; exists {
		if existing.Priority < mapping.Priority {
			// New mapping has higher priority, replace
			t.addToConflicts(sequenceKey, existing)
			current.mappings[modeKey] = mapping
		} else {
			// Existing mapping has higher or equal priority, add to conflicts
			t.addToConflicts(sequenceKey, mapping)
			return nil // Don't replace existing mapping
		}
	} else {
		// No existing mapping for this mode, add it
		current.mappings[modeKey] = mapping
		current.isLeaf = true
	}

	// Update mode filters
	t.updateModeFilters(mapping)

	t.compiled = false // Mark as needing recompilation
	return nil
}

// LookupMapping performs optimized key sequence lookup with caching
func (t *KeyTrie) LookupMapping(sequence []KeyPress) *KeyMapping {
	// Fast path: check compiled cache for single key presses
	if len(sequence) == 1 && t.compiled {
		hash := sequence[0].Hash()
		if mapping, exists := t.lookupCache[hash]; exists {
			return mapping
		}
	}

	t.mu.RLock()
	defer t.mu.RUnlock()

	current := t.root
	for _, keyPress := range sequence {
		hash := keyPress.Hash()
		if current.children[hash] == nil {
			return nil
		}
		current = current.children[hash]
	}

	if current.isLeaf && len(current.mappings) > 0 {
		// Return global mapping if available, or any mapping
		if mapping, exists := current.mappings["global"]; exists {
			return mapping
		}
		// Return first available mapping
		for _, mapping := range current.mappings {
			return mapping
		}
	}
	return nil
}

// Compile pre-compiles the trie for optimal performance with caching
func (t *KeyTrie) Compile() {
	t.mu.Lock()
	defer t.mu.Unlock()

	// Clear existing cache
	for k := range t.lookupCache {
		delete(t.lookupCache, k)
	}

	// Build lookup cache for single key mappings (hot path optimization)
	t.buildLookupCache(t.root, []KeyPress{})

	// Pre-compile optimization: flatten common paths, optimize memory layout
	t.optimizeNode(t.root)
	t.compiled = true
}

// buildLookupCache recursively builds the lookup cache for fast single-key access
func (t *KeyTrie) buildLookupCache(node *TrieNode, sequence []KeyPress) {
	if node.isLeaf && len(sequence) == 1 && len(node.mappings) > 0 {
		hash := sequence[0].Hash()
		// Cache global mapping if available, or first mapping
		if mapping, exists := node.mappings["global"]; exists {
			t.lookupCache[hash] = mapping
		} else {
			for _, mapping := range node.mappings {
				t.lookupCache[hash] = mapping
				break
			}
		}
	}

	for hash, child := range node.children {
		// Reconstruct KeyPress from hash (simplified for single keys)
		if len(sequence) == 0 {
			keyPress := KeyPress{
				Key:       tcell.Key(hash >> 32),
				Rune:      rune((hash >> 16) & 0xFFFF),
				Modifiers: tcell.ModMask(hash & 0xFFFF),
			}
			t.buildLookupCache(child, append(sequence, keyPress))
		}
	}
}

// optimizeNode recursively optimizes trie nodes for performance
func (t *KeyTrie) optimizeNode(node *TrieNode) {
	if node == nil {
		return
	}

	// Optimize single-child chains by flattening
	for len(node.children) == 1 && !node.isLeaf {
		var child *TrieNode
		for _, c := range node.children {
			child = c
			break
		}
		if child != nil && !child.isLeaf {
			// Flatten the chain
			node.children = child.children
			node.mappings = child.mappings
			node.isLeaf = child.isLeaf
		} else {
			break
		}
	}

	// Recursively optimize children
	for _, child := range node.children {
		t.optimizeNode(child)
	}
}

// ProcessInput handles a single input event with sub-millisecond processing
func (h *InputHandler) ProcessInput(tcellEvent tcell.Event) error {
	switch ev := tcellEvent.(type) {
	case *tcell.EventKey:
		// Check for key mappings synchronously first (for mode switches and simple commands)
		keyPress := KeyPress{
			Key:       ev.Key(),
			Rune:      ev.Rune(),
			Modifiers: ev.Modifiers(),
		}

		// Try to find a mapping for this single key press
		// First try mode-specific, then fall back to global
		var mapping *KeyMapping
		if h.currentMode != "" {
			mapping = h.keyTrie.LookupMappingForMode([]KeyPress{keyPress}, h.currentMode)
		}
		// If no mode-specific mapping found, try global mapping
		if mapping == nil {
			mapping = h.keyTrie.LookupMapping([]KeyPress{keyPress})
		}

		// If a mapping exists and it's a simple handler (like mode switching), execute it synchronously
		if mapping != nil && mapping.Handler != nil {
			// Execute handler synchronously for immediate mode switches
			if err := mapping.Handler(); err != nil {
				return err
			}
			// Still enqueue for metrics tracking, but handler already executed
			event := h.eventPool.GetEvent()
			event.Timestamp = time.Now()
			event.Type = KeyEvent
			event.Key = ev.Key()
			event.Rune = ev.Rune()
			event.Modifiers = ev.Modifiers()
			h.inputQueue.Enqueue(event)
			return nil
		}

		// No immediate mapping found, enqueue for async processing
		event := h.eventPool.GetEvent()
		event.Timestamp = time.Now()
		event.Type = KeyEvent
		event.Key = ev.Key()
		event.Rune = ev.Rune()
		event.Modifiers = ev.Modifiers()
		h.inputQueue.Enqueue(event)
		return nil
	default:
		// Return event to pool if not handled
		event := h.eventPool.GetEvent()
		event.Timestamp = time.Now()
		h.eventPool.PutEvent(event)
		return nil
	}
}

// processInputLoop runs the main input processing pipeline with batching
func (h *InputHandler) processInputLoop() {
	atomic.StoreInt32(&h.processing, 1)
	defer atomic.StoreInt32(&h.processing, 0)

	// Pre-allocate batch buffer for better performance
	batch := make([]*InputEvent, 0, 32)

	// Pre-allocate timing variables to reduce allocations in hot path
	var start time.Time
	var duration time.Duration

	for {
		select {
		case <-h.stopCh:
			return
		default:
			// Batch processing for better throughput
			batch = batch[:0] // Reset slice but keep capacity

			// Collect up to 32 events in one batch
			for len(batch) < cap(batch) {
				event := h.inputQueue.Dequeue()
				if event == nil {
					break
				}
				batch = append(batch, event)
			}

			if len(batch) == 0 {
				// No events, yield CPU briefly with adaptive backoff
				time.Sleep(10 * time.Microsecond)
				continue
			}

			// Process batch with minimal overhead
			start = time.Now()
			for _, event := range batch {
				h.handleEventOptimized(event)
				h.eventPool.PutEvent(event)
			}

			// Update metrics efficiently
			duration = time.Since(start)
			atomic.AddInt64(&h.metrics.EventsProcessed, int64(len(batch)))
			if len(batch) > 0 {
				atomic.StoreInt64(&h.metrics.AvgLatency, duration.Nanoseconds()/int64(len(batch)))
			}
		}
	}
}

// handleEventOptimized processes a single input event with optimizations
func (h *InputHandler) handleEventOptimized(event *InputEvent) {
	if event == nil {
		return
	}

	// Convert event to key press for trie lookup (reuse KeyPress struct)
	keyPress := KeyPress{
		Key:       event.Key,
		Rune:      event.Rune,
		Modifiers: event.Modifiers,
	}

	// Handle multi-key sequences with timeout (optimized path)
	now := time.Now()
	if len(h.currentSeq) > 0 && now.After(h.seqTimeout) {
		// Sequence timed out, reset efficiently and track metrics
		h.currentSeq = h.currentSeq[:0]
		atomic.AddInt64(&h.metrics.SequenceTimeouts, 1)
	}

	// Add current key to sequence (avoid append if possible)
	if len(h.currentSeq) < cap(h.currentSeq) {
		h.currentSeq = h.currentSeq[:len(h.currentSeq)+1]
		h.currentSeq[len(h.currentSeq)-1] = keyPress
	} else {
		h.currentSeq = append(h.currentSeq, keyPress)
	}
	h.seqTimeout = now.Add(1 * time.Second) // 1 second timeout for sequences

	// Hot path optimization: Check cache for single key mappings
	if len(h.currentSeq) == 1 && h.lastMapping != nil {
		if h.sequencesEqual(h.currentSeq, h.lastSequence) {
			atomic.AddInt64(&h.cacheHits, 1)
			if h.lastMapping.Handler != nil {
				h.lastMapping.Handler()
				h.currentSeq = h.currentSeq[:0]
				return
			}
		}
	}

	// Try to find a mapping for current sequence (hot path optimization)
	var mapping *KeyMapping
	if h.currentMode != "" {
		mapping = h.keyTrie.LookupMappingForMode(h.currentSeq, h.currentMode)
	} else {
		mapping = h.keyTrie.LookupMapping(h.currentSeq)
	}

	if mapping != nil && mapping.Handler != nil {
		// Cache successful mapping for single keys
		if len(h.currentSeq) == 1 {
			h.lastMapping = mapping
			h.copySequence(h.currentSeq, &h.lastSequence)
		}

		// Found complete mapping, execute and reset sequence
		mapping.Handler()
		h.currentSeq = h.currentSeq[:0]
		return
	}

	// Check if current sequence could be a prefix of a longer sequence
	if !h.hasPartialMatchOptimized(h.currentSeq) {
		// No partial match, try single key
		if len(h.currentSeq) > 1 {
			h.currentSeq = h.currentSeq[:0]
			h.currentSeq = append(h.currentSeq, keyPress)

			if h.currentMode != "" {
				mapping = h.keyTrie.LookupMappingForMode(h.currentSeq, h.currentMode)
			} else {
				mapping = h.keyTrie.LookupMapping(h.currentSeq)
			}

			if mapping != nil && mapping.Handler != nil {
				// Cache this mapping too
				h.lastMapping = mapping
				h.copySequence(h.currentSeq, &h.lastSequence)

				mapping.Handler()
				h.currentSeq = h.currentSeq[:0]
			}
		}
	}
}

// hasPartialMatchOptimized checks for partial matches with minimal allocations
func (h *InputHandler) hasPartialMatchOptimized(sequence []KeyPress) bool {
	h.keyTrie.mu.RLock()
	defer h.keyTrie.mu.RUnlock()

	current := h.keyTrie.root
	for _, keyPress := range sequence {
		hash := keyPress.Hash()
		if current.children[hash] == nil {
			return false
		}
		current = current.children[hash]
	}

	// Return true if there are more children (potential longer sequences)
	return len(current.children) > 0
}

// ProcessModeInput processes input specifically for modal editing integration
func (h *InputHandler) ProcessModeInput(tcellEvent tcell.Event, modeHandler func(tcell.Event) error) error {
	// First process through key mappings
	if err := h.ProcessInput(tcellEvent); err != nil {
		return err
	}

	// Then let mode handler process if no mapping was found
	if modeHandler != nil {
		return modeHandler(tcellEvent)
	}

	return nil
}

// AddKeyMapping adds a new key mapping
func (h *InputHandler) AddKeyMapping(mapping *KeyMapping) {
	h.keyTrie.AddMapping(mapping)
}

// CompileKeyMappings pre-compiles the key mapping trie for optimal performance
func (h *InputHandler) CompileKeyMappings() {
	h.keyTrie.Compile()
}

// LookupMapping performs key sequence lookup (wrapper for keyTrie.LookupMapping)
func (h *InputHandler) LookupMapping(sequence []KeyPress) *KeyMapping {
	return h.keyTrie.LookupMapping(sequence)
}

// LoadUserMappings loads user-defined key mappings (wrapper for keyTrie.LoadUserMappings)
func (h *InputHandler) LoadUserMappings(mappings map[string]ConfigKeyMapping) error {
	return h.keyTrie.LoadUserMappings(mappings)
}

// IsProcessing returns true if the input handler is actively processing events
func (h *InputHandler) IsProcessing() bool {
	return atomic.LoadInt32(&h.processing) == 1
}

// Stop gracefully stops the input handler
func (h *InputHandler) Stop() {
	close(h.stopCh)
}

// GetQueueLength returns the approximate number of events in the queue (for monitoring)
func (h *InputHandler) GetQueueLength() int {
	return len(h.inputQueue.ch)
}

// GetMetrics returns current performance metrics
func (h *InputHandler) GetMetrics() InputMetrics {
	cacheHits := atomic.LoadInt64(&h.cacheHits)
	totalLookups := atomic.LoadInt64(&h.metrics.MappingLookups)

	var cacheHitRate float64
	if totalLookups > 0 {
		cacheHitRate = float64(cacheHits) / float64(totalLookups)
	}

	return InputMetrics{
		EventsProcessed:  atomic.LoadInt64(&h.metrics.EventsProcessed),
		AvgLatency:       atomic.LoadInt64(&h.metrics.AvgLatency),
		QueueDepth:       int64(h.GetQueueLength()),
		PoolHitRate:      h.getPoolHitRate(),
		CacheHitRate:     cacheHitRate,
		SequenceTimeouts: atomic.LoadInt64(&h.metrics.SequenceTimeouts),
		MappingLookups:   totalLookups,
		FastPathHits:     atomic.LoadInt64(&h.metrics.FastPathHits),
	}
}

// getPoolHitRate calculates the pool hit rate for performance monitoring
func (h *InputHandler) getPoolHitRate() float64 {
	hits := atomic.LoadInt64(&h.eventPool.hits)
	miss := atomic.LoadInt64(&h.eventPool.miss)
	total := hits + miss

	if total == 0 {
		return 0.0
	}

	return float64(hits) / float64(total)
}

// ResetMetrics resets performance counters
func (h *InputHandler) ResetMetrics() {
	atomic.StoreInt64(&h.metrics.EventsProcessed, 0)
	atomic.StoreInt64(&h.metrics.AvgLatency, 0)
	atomic.StoreInt64(&h.eventPool.hits, 0)
	atomic.StoreInt64(&h.eventPool.miss, 0)
}

// SetSequenceTimeout sets the timeout for multi-key sequences
func (h *InputHandler) SetSequenceTimeout(timeout time.Duration) {
	// This would need proper synchronization in a real implementation
	// For now, we'll just document that it should be called before starting
}

// resolveConflicts handles conflict resolution for overlapping key mappings
func (t *KeyTrie) resolveConflicts(newMapping *KeyMapping) error {
	sequenceKey := t.sequenceToString(newMapping.Sequence)

	// Check for exact sequence conflicts
	if conflicts, exists := t.conflicts[sequenceKey]; exists {
		for _, existing := range conflicts {
			if existing.Mode == newMapping.Mode || existing.Mode == "" || newMapping.Mode == "" {
				// Conflict in same mode or global mode
				if existing.Priority >= newMapping.Priority && !newMapping.UserDefined {
					return fmt.Errorf("key mapping conflict: sequence %s already mapped to %s with higher priority",
						sequenceKey, existing.Action)
				}
			}
		}
	}

	// Note: We allow prefix sequences like Vim does (e.g., "g" and "gg" can coexist)
	// The input handler will handle timeouts to distinguish between them

	return nil
}

// addToConflicts adds a mapping to the conflicts tracking
func (t *KeyTrie) addToConflicts(sequenceKey string, mapping *KeyMapping) {
	if t.conflicts[sequenceKey] == nil {
		t.conflicts[sequenceKey] = make([]*KeyMapping, 0, 2)
	}
	t.conflicts[sequenceKey] = append(t.conflicts[sequenceKey], mapping)
}

// updateModeFilters updates mode-specific mapping filters for fast lookup
func (t *KeyTrie) updateModeFilters(mapping *KeyMapping) {
	if mapping.Mode == "" {
		return // Global mapping, no mode filter needed
	}

	if t.modeFilters[mapping.Mode] == nil {
		t.modeFilters[mapping.Mode] = make(map[uint64]bool)
	}

	// Add all hashes in the sequence to the mode filter
	for _, keyPress := range mapping.Sequence {
		hash := keyPress.Hash()
		t.modeFilters[mapping.Mode][hash] = true
	}
}

// sequenceToString converts a key sequence to a string for conflict tracking
func (t *KeyTrie) sequenceToString(sequence []KeyPress) string {
	var result strings.Builder
	for i, keyPress := range sequence {
		if i > 0 {
			result.WriteString(" ")
		}
		if keyPress.Key != tcell.KeyRune {
			result.WriteString(fmt.Sprintf("<%d>", int(keyPress.Key)))
		} else {
			if keyPress.Modifiers != tcell.ModNone {
				result.WriteString(fmt.Sprintf("<%d-%c>", int(keyPress.Modifiers), keyPress.Rune))
			} else {
				result.WriteRune(keyPress.Rune)
			}
		}
	}
	return result.String()
}

// RemoveUserMapping removes a user-defined key mapping
func (t *KeyTrie) RemoveUserMapping(name string) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	mapping, exists := t.userMappings[name]
	if !exists {
		return fmt.Errorf("user mapping %s not found", name)
	}

	// Remove from trie
	sequenceKey := t.sequenceToString(mapping.Sequence)
	if err := t.removeMappingFromTrie(mapping.Sequence); err != nil {
		return err
	}

	// Remove from conflicts
	if conflicts, exists := t.conflicts[sequenceKey]; exists {
		for i, conflict := range conflicts {
			if conflict == mapping {
				t.conflicts[sequenceKey] = append(conflicts[:i], conflicts[i+1:]...)
				break
			}
		}
		if len(t.conflicts[sequenceKey]) == 0 {
			delete(t.conflicts, sequenceKey)
		}
	}

	// Remove from user mappings
	delete(t.userMappings, name)

	t.compiled = false
	return nil
}

// removeMappingFromTrie removes a mapping from the trie structure
func (t *KeyTrie) removeMappingFromTrie(sequence []KeyPress) error {
	if len(sequence) == 0 {
		return fmt.Errorf("empty sequence")
	}

	current := t.root
	path := make([]*TrieNode, 0, len(sequence)+1)
	path = append(path, current)

	// Navigate to the target node
	for _, keyPress := range sequence {
		hash := keyPress.Hash()
		if current.children[hash] == nil {
			return fmt.Errorf("mapping not found in trie")
		}
		current = current.children[hash]
		path = append(path, current)
	}

	if !current.isLeaf {
		return fmt.Errorf("no mapping at sequence end")
	}

	// Remove all mappings
	for k := range current.mappings {
		delete(current.mappings, k)
	}
	current.isLeaf = false

	// Clean up empty nodes from leaf to root
	for i := len(path) - 1; i > 0; i-- {
		node := path[i]
		parent := path[i-1]

		// If node has no children and no mapping, remove it
		if len(node.children) == 0 && !node.isLeaf {
			// Find and remove this node from parent
			for hash, child := range parent.children {
				if child == node {
					delete(parent.children, hash)
					t.nodePool.Put(node) // Return to pool
					break
				}
			}
		} else {
			break // Stop cleanup if node is still needed
		}
	}

	return nil
}

// LoadUserMappings loads user-defined key mappings from configuration
func (t *KeyTrie) LoadUserMappings(mappings map[string]ConfigKeyMapping) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	// Clear existing user mappings
	for name := range t.userMappings {
		if err := t.removeUserMappingUnsafe(name); err != nil {
			// Log error but continue loading other mappings
			continue
		}
	}

	// Add new user mappings
	for name, configMapping := range mappings {
		// Parse key sequence from config
		sequence, err := t.parseKeySequence(configMapping.From)
		if err != nil {
			return fmt.Errorf("invalid key sequence '%s' in mapping '%s': %w",
				configMapping.From, name, err)
		}

		// Create mapping with user-defined flag
		mapping := &KeyMapping{
			Sequence:    sequence,
			Action:      configMapping.To,
			Mode:        configMapping.Mode,
			Priority:    100, // User mappings get high priority
			UserDefined: true,
			Source:      name,
			Silent:      configMapping.Silent,
			Handler:     t.createHandlerFromAction(configMapping.To),
		}

		if err := t.addMappingUnsafe(mapping); err != nil {
			return fmt.Errorf("failed to add user mapping '%s': %w", name, err)
		}
	}

	t.compiled = false
	return nil
}

// removeUserMappingUnsafe removes a user mapping without locking (internal use)
func (t *KeyTrie) removeUserMappingUnsafe(name string) error {
	mapping, exists := t.userMappings[name]
	if !exists {
		return fmt.Errorf("user mapping %s not found", name)
	}

	sequenceKey := t.sequenceToString(mapping.Sequence)
	if err := t.removeMappingFromTrie(mapping.Sequence); err != nil {
		return err
	}

	// Remove from conflicts
	if conflicts, exists := t.conflicts[sequenceKey]; exists {
		for i, conflict := range conflicts {
			if conflict == mapping {
				t.conflicts[sequenceKey] = append(conflicts[:i], conflicts[i+1:]...)
				break
			}
		}
		if len(t.conflicts[sequenceKey]) == 0 {
			delete(t.conflicts, sequenceKey)
		}
	}

	delete(t.userMappings, name)
	return nil
}

// addMappingUnsafe adds a mapping without locking (internal use)
func (t *KeyTrie) addMappingUnsafe(mapping *KeyMapping) error {
	// Check for conflicts
	if err := t.resolveConflicts(mapping); err != nil {
		return err
	}

	// Add to user mappings if user-defined
	if mapping.UserDefined && mapping.Source != "" {
		t.userMappings[mapping.Source] = mapping
	}

	current := t.root
	sequenceKey := t.sequenceToString(mapping.Sequence)

	for i, keyPress := range mapping.Sequence {
		hash := keyPress.Hash()
		if current.children[hash] == nil {
			node := t.nodePool.Get().(*TrieNode)
			node.depth = i + 1
			node.isLeaf = false
			// Clear children and mappings maps
			for k := range node.children {
				delete(node.children, k)
			}
			for k := range node.mappings {
				delete(node.mappings, k)
			}
			current.children[hash] = node
		}
		current = current.children[hash]
	}

	// Handle mode-specific mappings
	modeKey := mapping.Mode
	if modeKey == "" {
		modeKey = "global" // Use "global" as key for global mappings
	}

	// Check if there's already a mapping for this mode
	if existing, exists := current.mappings[modeKey]; exists {
		if existing.Priority < mapping.Priority {
			// New mapping has higher priority, replace
			t.addToConflicts(sequenceKey, existing)
			current.mappings[modeKey] = mapping
		} else {
			// Existing mapping has higher or equal priority, add to conflicts
			t.addToConflicts(sequenceKey, mapping)
			return nil // Don't replace existing mapping
		}
	} else {
		// No existing mapping for this mode, add it
		current.mappings[modeKey] = mapping
		current.isLeaf = true
	}

	t.updateModeFilters(mapping)
	return nil
}

// parseKeySequence parses a key sequence string into KeyPress slice
func (t *KeyTrie) parseKeySequence(sequence string) ([]KeyPress, error) {
	if sequence == "" {
		return nil, fmt.Errorf("empty key sequence")
	}

	var result []KeyPress
	i := 0

	for i < len(sequence) {
		if sequence[i] == '<' {
			// Parse special key
			end := strings.Index(sequence[i:], ">")
			if end == -1 {
				return nil, fmt.Errorf("unclosed special key at position %d", i)
			}
			end += i

			keyStr := sequence[i+1 : end]
			keyPress, err := t.parseSpecialKey(keyStr)
			if err != nil {
				return nil, fmt.Errorf("invalid special key '%s': %w", keyStr, err)
			}

			result = append(result, keyPress)
			i = end + 1
		} else {
			// Regular character
			result = append(result, KeyPress{
				Key:       tcell.KeyRune,
				Rune:      rune(sequence[i]),
				Modifiers: tcell.ModNone,
			})
			i++
		}
	}

	return result, nil
}

// parseSpecialKey parses special key notation like "C-s", "Esc", etc.
func (t *KeyTrie) parseSpecialKey(keyStr string) (KeyPress, error) {
	keyPress := KeyPress{}

	// Handle modifier combinations
	parts := strings.Split(keyStr, "-")
	if len(parts) > 1 {
		// Has modifiers
		for i := 0; i < len(parts)-1; i++ {
			switch strings.ToUpper(parts[i]) {
			case "C", "CTRL":
				keyPress.Modifiers |= tcell.ModCtrl
			case "A", "ALT":
				keyPress.Modifiers |= tcell.ModAlt
			case "S", "SHIFT":
				keyPress.Modifiers |= tcell.ModShift
			case "M", "META":
				keyPress.Modifiers |= tcell.ModMeta
			default:
				return keyPress, fmt.Errorf("unknown modifier: %s", parts[i])
			}
		}
		keyStr = parts[len(parts)-1]
	}

	// Handle special keys
	switch strings.ToLower(keyStr) {
	case "esc", "escape":
		keyPress.Key = tcell.KeyEscape
	case "enter", "cr":
		keyPress.Key = tcell.KeyEnter
	case "tab":
		keyPress.Key = tcell.KeyTab
	case "space":
		keyPress.Key = tcell.KeyRune
		keyPress.Rune = ' '
	case "backspace", "bs":
		keyPress.Key = tcell.KeyBackspace
	case "delete", "del":
		keyPress.Key = tcell.KeyDelete
	case "up":
		keyPress.Key = tcell.KeyUp
	case "down":
		keyPress.Key = tcell.KeyDown
	case "left":
		keyPress.Key = tcell.KeyLeft
	case "right":
		keyPress.Key = tcell.KeyRight
	case "home":
		keyPress.Key = tcell.KeyHome
	case "end":
		keyPress.Key = tcell.KeyEnd
	case "pageup", "pgup":
		keyPress.Key = tcell.KeyPgUp
	case "pagedown", "pgdn":
		keyPress.Key = tcell.KeyPgDn
	default:
		// Single character
		if len(keyStr) == 1 {
			keyPress.Key = tcell.KeyRune
			keyPress.Rune = rune(keyStr[0])
		} else {
			return keyPress, fmt.Errorf("unknown special key: %s", keyStr)
		}
	}

	return keyPress, nil
}

// createHandlerFromAction creates a handler function from an action string
func (t *KeyTrie) createHandlerFromAction(action string) func() error {
	return func() error {
		// This is a placeholder - in a real implementation, this would
		// integrate with the command system to execute the action
		// For now, we'll just return nil to indicate successful handling
		_ = action // Acknowledge parameter usage
		return nil
	}
}

// GetConflicts returns current mapping conflicts for debugging
func (t *KeyTrie) GetConflicts() map[string][]*KeyMapping {
	t.mu.RLock()
	defer t.mu.RUnlock()

	conflicts := make(map[string][]*KeyMapping)
	for key, mappings := range t.conflicts {
		conflicts[key] = make([]*KeyMapping, len(mappings))
		copy(conflicts[key], mappings)
	}
	return conflicts
}

// GetUserMappings returns current user-defined mappings
func (t *KeyTrie) GetUserMappings() map[string]*KeyMapping {
	t.mu.RLock()
	defer t.mu.RUnlock()

	mappings := make(map[string]*KeyMapping)
	for name, mapping := range t.userMappings {
		mappings[name] = mapping
	}
	return mappings
}

// LookupMappingForMode performs mode-aware key sequence lookup with optimizations
func (t *KeyTrie) LookupMappingForMode(sequence []KeyPress, mode string) *KeyMapping {
	// Fast path: check compiled cache for single key presses in specific mode
	if len(sequence) == 1 && t.compiled {
		hash := sequence[0].Hash()

		// Check mode-specific filter first (O(1) lookup)
		if modeFilter, exists := t.modeFilters[mode]; exists {
			if !modeFilter[hash] {
				return nil // This key is not mapped in this mode
			}
		}

		// Create mode-specific cache key for better cache hit rates
		modeHash := hash ^ (uint64(len(mode)) << 32)
		if len(mode) > 0 {
			modeHash ^= uint64(mode[0]) << 24
		}

		if mapping, exists := t.lookupCache[modeHash]; exists {
			return mapping
		}
	}

	t.mu.RLock()
	defer t.mu.RUnlock()

	current := t.root
	for _, keyPress := range sequence {
		hash := keyPress.Hash()
		if current.children[hash] == nil {
			return nil
		}
		current = current.children[hash]
	}

	if current.isLeaf && len(current.mappings) > 0 {
		// First try to find mode-specific mapping
		if mapping, exists := current.mappings[mode]; exists {
			// Cache the result for single-key lookups
			if len(sequence) == 1 && t.compiled {
				hash := sequence[0].Hash()
				modeHash := hash ^ (uint64(len(mode)) << 32)
				if len(mode) > 0 {
					modeHash ^= uint64(mode[0]) << 24
				}
				t.lookupCache[modeHash] = mapping
			}
			return mapping
		}
		// Fall back to global mapping
		if mapping, exists := current.mappings["global"]; exists {
			return mapping
		}
	}

	return nil
}

// SetConfigManager sets the configuration manager for hot-reload
func (h *InputHandler) SetConfigManager(configManager interface{}) {
	h.configManager = configManager
}

// SetCurrentMode sets the current editor mode for mode-specific mappings
func (h *InputHandler) SetCurrentMode(mode string) {
	h.currentMode = mode
}

// GetCurrentMode returns the current editor mode
func (h *InputHandler) GetCurrentMode() string {
	return h.currentMode
}

// ReloadKeyMappings reloads key mappings from configuration
func (h *InputHandler) ReloadKeyMappings() error {
	if h.configManager == nil {
		return fmt.Errorf("no configuration manager set")
	}

	// Use type assertion to get key mappings from config manager
	if configGetter, ok := h.configManager.(interface {
		GetConfig() interface{}
	}); ok {
		config := configGetter.GetConfig()

		// Type assert to get the actual config
		if actualConfig, ok := config.(interface {
			GetKeyMappings() map[string]interface{}
		}); ok {
			mappings := actualConfig.GetKeyMappings()

			// Convert to ConfigKeyMapping format
			configMappings := make(map[string]ConfigKeyMapping)
			for name, mapping := range mappings {
				if mappingMap, ok := mapping.(map[string]interface{}); ok {
					configMapping := ConfigKeyMapping{}
					if from, exists := mappingMap["from"]; exists {
						if fromStr, ok := from.(string); ok {
							configMapping.From = fromStr
						}
					}
					if to, exists := mappingMap["to"]; exists {
						if toStr, ok := to.(string); ok {
							configMapping.To = toStr
						}
					}
					if mode, exists := mappingMap["mode"]; exists {
						if modeStr, ok := mode.(string); ok {
							configMapping.Mode = modeStr
						}
					}
					if silent, exists := mappingMap["silent"]; exists {
						if silentBool, ok := silent.(bool); ok {
							configMapping.Silent = silentBool
						}
					}
					configMappings[name] = configMapping
				}
			}

			// Reload the mappings
			return h.keyTrie.LoadUserMappings(configMappings)
		}
	}

	return fmt.Errorf("configuration manager does not support key mapping retrieval")
}

// GetKeyMappingStats returns statistics about key mappings
func (h *InputHandler) GetKeyMappingStats() map[string]interface{} {
	userMappings := h.keyTrie.GetUserMappings()
	return map[string]interface{}{
		"user_mappings":        len(userMappings),
		"compiled":             h.keyTrie.compiled,
		"current_mode":         h.currentMode,
		"sequence_in_progress": len(h.currentSeq) > 0,
	}
}

// ReloadKeyMappingsFromConfig reloads key mappings from configuration manager
func (h *InputHandler) ReloadKeyMappingsFromConfig() error {
	if h.configManager == nil {
		return fmt.Errorf("no configuration manager set")
	}

	// Use type assertion to get key mappings from config manager
	if configGetter, ok := h.configManager.(interface {
		GetConfig() interface{}
	}); ok {
		config := configGetter.GetConfig()

		if configWithMappings, ok := config.(interface {
			GetKeyMappings() map[string]interface{}
		}); ok {
			mappings := configWithMappings.GetKeyMappings()

			// Convert interface{} mappings to ConfigKeyMapping structs
			keyMappings := make(map[string]ConfigKeyMapping)
			for name, mappingInterface := range mappings {
				if mapping, ok := mappingInterface.(ConfigKeyMapping); ok {
					keyMappings[name] = mapping
				}
			}

			return h.keyTrie.LoadUserMappings(keyMappings)
		}
	}

	return fmt.Errorf("configuration manager does not support key mappings")
}

// AddBuiltinMapping adds a built-in key mapping with lower priority
func (h *InputHandler) AddBuiltinMapping(sequence []KeyPress, action string, mode string, handler func() error) error {
	mapping := &KeyMapping{
		Sequence:    sequence,
		Action:      action,
		Handler:     handler,
		Mode:        mode,
		Priority:    10, // Built-in mappings have lower priority
		UserDefined: false,
		Source:      "builtin",
		Silent:      false,
	}

	return h.keyTrie.AddMapping(mapping)
}

// GetMappingStats returns statistics about current key mappings
func (h *InputHandler) GetMappingStats() map[string]interface{} {
	conflicts := h.keyTrie.GetConflicts()
	userMappings := h.keyTrie.GetUserMappings()

	return map[string]interface{}{
		"total_conflicts":      len(conflicts),
		"user_mappings":        len(userMappings),
		"compiled":             h.keyTrie.compiled,
		"current_mode":         h.currentMode,
		"sequence_in_progress": len(h.currentSeq) > 0,
		"cache_hits":           atomic.LoadInt64(&h.cacheHits),
	}
}

// sequencesEqual compares two key sequences efficiently
func (h *InputHandler) sequencesEqual(seq1, seq2 []KeyPress) bool {
	if len(seq1) != len(seq2) {
		return false
	}

	// Optimized comparison for single key (most common case)
	if len(seq1) == 1 {
		return seq1[0].Key == seq2[0].Key &&
			seq1[0].Rune == seq2[0].Rune &&
			seq1[0].Modifiers == seq2[0].Modifiers
	}

	// General case for multi-key sequences
	for i := range seq1 {
		if seq1[i].Key != seq2[i].Key ||
			seq1[i].Rune != seq2[i].Rune ||
			seq1[i].Modifiers != seq2[i].Modifiers {
			return false
		}
	}
	return true
}

// copySequence efficiently copies a key sequence
func (h *InputHandler) copySequence(src []KeyPress, dst *[]KeyPress) {
	// Ensure destination has enough capacity
	if cap(*dst) < len(src) {
		*dst = make([]KeyPress, len(src))
	} else {
		*dst = (*dst)[:len(src)]
	}

	copy(*dst, src)
}

// ClearCache clears the mapping cache (useful for testing or config reload)
func (h *InputHandler) ClearCache() {
	h.lastMapping = nil
	h.lastSequence = h.lastSequence[:0]
	atomic.StoreInt64(&h.cacheHits, 0)
}
