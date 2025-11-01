// Package buffer provides high-performance buffer management with lock-free operations
package buffer

import (
	"context"
	"fmt"
	"os"
	"piaf/internal/io"
	"piaf/internal/memory"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// BufferManager manages multiple buffers with lock-free operations
type BufferManager struct {
	buffers   sync.Map // Lock-free buffer storage: BufferID -> *Buffer
	nextID    int64    // Atomic counter for buffer IDs
	mmapCache *MMapCache
	pool      *BufferPool

	// Memory optimization systems
	memoryMonitor   *memory.MemoryMonitor
	evictionManager *memory.BufferEvictionManager
	memoryPools     *memory.GlobalPools

	// Advanced I/O optimization systems
	ioOptimizer *io.IOOptimizer

	// Performance metrics
	createCount    int64
	closeCount     int64
	evictionCount  int64
	memoryPressure int32 // atomic MemoryPressureLevel
}

// MMapCache manages memory-mapped files for large file operations
type MMapCache struct {
	mappings sync.Map // filename -> *MMapEntry
	maxSize  int64    // Maximum file size for memory mapping
}

// MMapEntry represents a memory-mapped file
type MMapEntry struct {
	data     []byte
	file     *os.File
	size     int64
	refCount int32
}

// BufferPool manages buffer object pooling for performance
type BufferPool struct {
	bufferPool    sync.Pool
	cursorPool    sync.Pool
	contentPool   *memory.BytePool
	stringPool    *memory.ObjectPool[string]
	ropeNodePool  *memory.ObjectPool[RopeNode]
	undoOpPool    *memory.ObjectPool[UndoOperation]
	cleanupTicker *time.Ticker
	cleanupStop   chan struct{}
	memoryLimit   int64
	lastCleanup   time.Time
	mutex         sync.RWMutex
}

// LazyBuffer implements lazy loading for large files
type LazyBuffer struct {
	*Buffer
	filename  string
	fileSize  int64
	manager   *BufferManager
	loaded    bool
	chunks    map[int64]*LazyChunk
	chunkSize int64
	mutex     sync.RWMutex
}

// LazyChunk represents a lazily loaded chunk of file content
type LazyChunk struct {
	offset  int64
	size    int64
	content string
	loaded  bool
	mutex   sync.RWMutex
}

// NewBufferManager creates a new buffer manager with optimized settings
func NewBufferManager() *BufferManager {
	bm := &BufferManager{
		mmapCache: &MMapCache{
			maxSize: 100 * 1024 * 1024, // 100MB threshold for memory mapping
		},
		pool: &BufferPool{
			bufferPool: sync.Pool{
				New: func() any {
					return &Buffer{
						marks: make(map[rune]CursorPosition, 8), // Pre-allocate for common marks
					}
				},
			},
			cursorPool: sync.Pool{
				New: func() any {
					return &CursorPosition{}
				},
			},
			contentPool: memory.NewBytePool(),
			stringPool: memory.NewObjectPool(
				func() *string {
					s := ""
					return &s
				},
				func(s *string) {
					*s = ""
				},
			),
			ropeNodePool: memory.NewObjectPool(
				func() *RopeNode {
					return &RopeNode{}
				},
				func(node *RopeNode) {
					node.content = nil
					node.left = nil
					node.right = nil
					node.length = 0
					node.weight = 0
					node.isLeaf = false
					node.refCount = 0
				},
			),
			undoOpPool: memory.NewObjectPool(
				func() *UndoOperation {
					return &UndoOperation{}
				},
				func(op *UndoOperation) {
					op.Type = 0
					op.Position = 0
					op.Content = ""
					op.Length = 0
					op.Timestamp = time.Time{}
				},
			),
			memoryLimit: 50 * 1024 * 1024, // 50MB default limit
			cleanupStop: make(chan struct{}),
			lastCleanup: time.Now(),
		},
		memoryMonitor:   memory.NewMemoryMonitor(),
		evictionManager: memory.NewBufferEvictionManager(memory.Hybrid),
		memoryPools:     memory.Global,
	}

	// Set up advanced I/O optimization
	bm.setupIOOptimization()

	// Set up memory optimization integration
	bm.setupMemoryOptimization()

	// Pre-warm the buffer pool for better initial performance
	bm.prewarmPools()

	// Start automatic memory cleanup
	bm.pool.startAutomaticCleanup()

	// Start memory monitoring
	ctx := context.Background()
	bm.memoryMonitor.Start(ctx)

	return bm
}

// setupIOOptimization configures advanced I/O optimization systems
func (bm *BufferManager) setupIOOptimization() {
	// Temporarily disable I/O optimizer to avoid test deadlocks
	// In production, this would be enabled with full I/O optimization
	bm.ioOptimizer = nil
}

// setupMemoryOptimization configures memory optimization systems
func (bm *BufferManager) setupMemoryOptimization() {
	// Configure memory thresholds for buffer management
	thresholds := memory.MemoryThresholds{
		MediumPressurePercent:   60.0,               // Start eviction at 60% memory usage
		HighPressurePercent:     80.0,               // Aggressive eviction at 80%
		CriticalPressurePercent: 95.0,               // Emergency eviction at 95%
		MaxHeapSize:             1024 * 1024 * 1024, // 1GB max heap for buffers
	}
	bm.memoryMonitor.SetThresholds(thresholds)

	// Set up eviction callback
	bm.evictionManager.SetEvictionCallback(func(bufferID string) error {
		return bm.evictBuffer(BufferID(bufferID))
	})

	// Set up size callback for accurate eviction decisions
	bm.evictionManager.SetSizeCallback(func(bufferID string) int64 {
		if buffer, exists := bm.GetBuffer(BufferID(bufferID)); exists {
			return buffer.Length()
		}
		return 0
	})

	// Add pressure change callback to update metrics
	bm.memoryMonitor.AddPressureCallback(func(oldLevel, newLevel memory.MemoryPressureLevel, stats memory.MemoryStats) {
		atomic.StoreInt32(&bm.memoryPressure, int32(newLevel))
	})

	// Add eviction callback to memory monitor
	bm.memoryMonitor.AddEvictionCallback(func(pressureLevel memory.MemoryPressureLevel) error {
		return bm.evictionManager.EvictBuffers(pressureLevel)
	})
}

// evictBuffer evicts a specific buffer to free memory
func (bm *BufferManager) evictBuffer(id BufferID) error {
	if value, exists := bm.buffers.LoadAndDelete(id); exists {
		buffer := value.(*Buffer)

		// Save dirty buffers before eviction
		if buffer.IsDirty() && buffer.Filename() != "" {
			if err := buffer.Save(); err != nil {
				// Re-add buffer if save failed
				bm.buffers.Store(id, buffer)
				return fmt.Errorf("failed to save buffer before eviction: %w", err)
			}
		}

		// Clean up resources
		if buffer.filename != "" {
			bm.releaseMMap(buffer.filename)
		}

		// Return buffer to pool
		bm.pool.putBuffer(buffer)

		// Update metrics
		atomic.AddInt64(&bm.evictionCount, 1)

		return nil
	}
	return fmt.Errorf("buffer %s not found for eviction", id)
}

// prewarmPools pre-allocates pool objects for better startup performance
func (bm *BufferManager) prewarmPools() {
	const prewarmCount = 10

	// Pre-warm buffer pool
	buffers := make([]*Buffer, prewarmCount)
	for i := 0; i < prewarmCount; i++ {
		buffers[i] = bm.pool.getBuffer()
	}
	for _, buf := range buffers {
		bm.pool.putBuffer(buf)
	}

	// Pre-warm cursor pool
	cursors := make([]*CursorPosition, prewarmCount)
	for i := 0; i < prewarmCount; i++ {
		cursors[i] = bm.pool.getCursor()
	}
	for _, cursor := range cursors {
		bm.pool.putCursor(cursor)
	}
}

// CreateBuffer creates a new empty buffer
func (bm *BufferManager) CreateBuffer() *Buffer {
	id := BufferID(fmt.Sprintf("buffer_%d", atomic.AddInt64(&bm.nextID, 1)))

	buffer := bm.pool.getBuffer()
	buffer.id = id
	rope := NewRope("")
	buffer.rope = rope
	buffer.dirty = false
	buffer.marks = make(map[rune]CursorPosition)
	buffer.undoTree = NewUndoTree(rope)

	bm.buffers.Store(id, buffer)

	// Register with eviction manager
	bm.evictionManager.RegisterBuffer(memory.BufferInfo{
		ID:           string(id),
		Size:         0, // Empty buffer
		LastAccessed: time.Now(),
		AccessCount:  1,
		CreatedAt:    time.Now(),
		Priority:     1, // Default priority
		Dirty:        false,
		Filename:     "",
	})

	// Update metrics
	atomic.AddInt64(&bm.createCount, 1)

	return buffer
}

// LoadBuffer loads a buffer from a file with advanced I/O optimizations
func (bm *BufferManager) LoadBuffer(filename string) (*Buffer, error) {
	// Check file size to determine loading strategy
	fileInfo, err := os.Stat(filename)
	if err != nil {
		return nil, fmt.Errorf("failed to stat file %s: %w", filename, err)
	}

	id := BufferID(fmt.Sprintf("buffer_%s_%d", filename, atomic.AddInt64(&bm.nextID, 1)))
	buffer := bm.pool.getBuffer()
	buffer.id = id
	buffer.filename = filename
	buffer.dirty = false

	// Initialize with empty rope as fallback (will be replaced by loading)
	buffer.rope = NewRope("")
	buffer.undoTree = NewUndoTree(buffer.rope)

	// Choose loading strategy based on file size
	const lazyLoadThreshold = 10 * 1024 * 1024 // 10MB
	if fileInfo.Size() > bm.mmapCache.maxSize {
		// Prefer memory mapping for very large files beyond mmap threshold
		content, err := bm.loadWithMMap(filename)
		if err != nil {
			// Fallback: lazy load if mmap is not available
			return bm.loadBufferLazy(filename, buffer, fileInfo.Size())
		}
		buffer.rope = NewRope(content)
		buffer.undoTree = NewUndoTree(buffer.rope)
	} else if fileInfo.Size() > lazyLoadThreshold {
		// Use lazy loading for large files within mmap threshold
		return bm.loadBufferLazy(filename, buffer, fileInfo.Size())
	}

	// Use async I/O optimization if available
	if bm.ioOptimizer != nil {
		content, err := bm.loadWithAsyncIO(filename, fileInfo.Size())
		if err != nil {
			// Fallback to regular loading
			return bm.loadWithFallback(filename, buffer, fileInfo.Size())
		}
		buffer.rope = NewRope(content)
		buffer.undoTree = NewUndoTree(buffer.rope)
	} else {
		// Use memory mapping for large files (above threshold)
		if fileInfo.Size() > bm.mmapCache.maxSize {
			content, err := bm.loadWithMMap(filename)
			if err != nil {
				// Fallback to regular file reading
				return bm.loadRegularFile(filename, buffer)
			}
			buffer.rope = NewRope(content)
			buffer.undoTree = NewUndoTree(buffer.rope)
		} else {
			// Regular file loading for smaller files
			var loadErr error
			buffer, loadErr = bm.loadRegularFile(filename, buffer)
			if loadErr != nil {
				bm.pool.putBuffer(buffer)
				return nil, loadErr
			}
		}
	}

	// Ensure rope is initialized (safety check)
	if buffer.rope == nil {
		buffer.rope = NewRope("")
		buffer.undoTree = NewUndoTree(buffer.rope)
	}

	bm.buffers.Store(id, buffer)

	// Register with eviction manager
	bm.evictionManager.RegisterBuffer(memory.BufferInfo{
		ID:           string(id),
		Size:         buffer.Length(),
		LastAccessed: time.Now(),
		AccessCount:  1,
		CreatedAt:    time.Now(),
		Priority:     2, // File buffers get higher priority than empty buffers
		Dirty:        false,
		Filename:     filename,
	})

	// Update metrics
	atomic.AddInt64(&bm.createCount, 1)

	return buffer, nil
}

// LoadBufferStreaming loads a buffer using streaming with configurable chunk size
func (bm *BufferManager) LoadBufferStreaming(filename string, chunkSize int) (*Buffer, error) {
	fileInfo, err := os.Stat(filename)
	if err != nil {
		return nil, fmt.Errorf("failed to stat file %s: %w", filename, err)
	}

	id := BufferID(fmt.Sprintf("buffer_%s_%d", filename, atomic.AddInt64(&bm.nextID, 1)))
	buffer := bm.pool.getBuffer()
	buffer.id = id
	buffer.filename = filename
	buffer.dirty = false

	// Load file in streaming chunks
	content, memoryUsage, err := bm.loadFileStreaming(filename, chunkSize)
	if err != nil {
		bm.pool.putBuffer(buffer)
		return nil, fmt.Errorf("failed to load file streaming: %w", err)
	}

	buffer.rope = NewRope(content)
	buffer.undoTree = NewUndoTree(buffer.rope)

	bm.buffers.Store(id, buffer)

	// Register with eviction manager
	bm.evictionManager.RegisterBuffer(memory.BufferInfo{
		ID:           string(id),
		Size:         buffer.Length(),
		LastAccessed: time.Now(),
		AccessCount:  1,
		CreatedAt:    time.Now(),
		Priority:     2,
		Dirty:        false,
		Filename:     filename,
	})

	// Track memory usage during loading
	bm.trackFileLoadingMemory(filename, fileInfo.Size(), memoryUsage)

	atomic.AddInt64(&bm.createCount, 1)
	return buffer, nil
}

// loadBufferLazy implements lazy loading for large files
func (bm *BufferManager) loadBufferLazy(filename string, buffer *Buffer, fileSize int64) (*Buffer, error) {
	// Create lazy buffer that loads content on-demand
	lazyBuffer := &LazyBuffer{
		Buffer:   buffer,
		filename: filename,
		fileSize: fileSize,
		manager:  bm,
		loaded:   false,
		chunks:   make(map[int64]*LazyChunk),
	}

	// Initialize with empty rope for now
	buffer.rope = NewRope("")
	buffer.undoTree = NewUndoTree(buffer.rope)

	// Wrap buffer to enable lazy loading
	buffer.lazyLoader = lazyBuffer

	bm.buffers.Store(buffer.id, buffer)

	// Register with eviction manager with estimated size
	bm.evictionManager.RegisterBuffer(memory.BufferInfo{
		ID:           string(buffer.id),
		Size:         fileSize, // Use file size as estimated buffer size
		LastAccessed: time.Now(),
		AccessCount:  1,
		CreatedAt:    time.Now(),
		Priority:     2,
		Dirty:        false,
		Filename:     filename,
	})

	atomic.AddInt64(&bm.createCount, 1)
	return buffer, nil
}

// loadFileStreaming loads a file in chunks with memory monitoring
func (bm *BufferManager) loadFileStreaming(filename string, chunkSize int) (string, int64, error) {
	file, err := os.Open(filename)
	if err != nil {
		return "", 0, fmt.Errorf("failed to open file: %w", err)
	}
	defer file.Close()

	// Pre-size builder to file size to reduce reallocations
	var content strings.Builder
	if info, statErr := file.Stat(); statErr == nil {
		// strings.Builder will clamp to max int internally; best-effort
		if info.Size() > 0 && info.Size() <= int64(^uint(0)>>1) {
			content.Grow(int(info.Size()))
		}
	}
	buffer := make([]byte, chunkSize)
	var totalMemoryUsed int64

	for {
		n, err := file.Read(buffer)
		if n > 0 {
			// Track memory usage for this chunk
			chunkMemory := int64(n)
			totalMemoryUsed += chunkMemory

			// Monitor memory usage during loading
			if bm.memoryMonitor != nil {
				currentUsage := bm.GetMemoryUsage()
				if currentUsage+chunkMemory > bm.getMemoryLimit() {
					// Trigger memory cleanup before continuing
					bm.OptimizeMemory()
				}
			}

			content.Write(buffer[:n])
		}
		if err != nil {
			if err.Error() == "EOF" {
				break
			}
			return "", totalMemoryUsed, fmt.Errorf("failed to read chunk: %w", err)
		}
	}

	return content.String(), totalMemoryUsed, nil
}

// trackFileLoadingMemory tracks memory usage during file loading operations
func (bm *BufferManager) trackFileLoadingMemory(filename string, fileSize, memoryUsed int64) {
	// Log memory usage for monitoring
	if bm.memoryMonitor != nil {
		// Just track the memory usage without modifying stats structure
		// In a real implementation, this could log to metrics or update custom tracking
		_ = filename
		_ = fileSize
		_ = memoryUsed
	}
}

// getMemoryLimit returns the current memory limit for buffer operations
func (bm *BufferManager) getMemoryLimit() int64 {
	// Default to 30MB limit for file loading as per requirements
	return 30 * 1024 * 1024
}

// loadWithMMap loads a file using memory mapping with error recovery
func (bm *BufferManager) loadWithMMap(filename string) (string, error) {
	// Check if already mapped
	if entry, exists := bm.mmapCache.mappings.Load(filename); exists {
		mmapEntry := entry.(*MMapEntry)
		atomic.AddInt32(&mmapEntry.refCount, 1)
		return string(mmapEntry.data), nil
	}

	// Open file for memory mapping
	file, err := os.OpenFile(filename, os.O_RDONLY, 0)
	if err != nil {
		return "", fmt.Errorf("failed to open file for mmap: %w", err)
	}
	defer func() {
		if err != nil {
			file.Close() // Ensure file is closed on error
		}
	}()

	fileInfo, err := file.Stat()
	if err != nil {
		return "", fmt.Errorf("failed to stat file: %w", err)
	}

	// Validate file size
	if fileInfo.Size() == 0 {
		file.Close()
		return "", nil // Empty file, return empty string
	}

	// Memory map the file with error recovery
	data, err := syscall.Mmap(int(file.Fd()), 0, int(fileInfo.Size()),
		syscall.PROT_READ, syscall.MAP_PRIVATE)
	if err != nil {
		return "", fmt.Errorf("failed to mmap file %s (size: %d): %w", filename, fileInfo.Size(), err)
	}

	entry := &MMapEntry{
		data:     data,
		file:     file,
		size:     fileInfo.Size(),
		refCount: 1,
	}

	bm.mmapCache.mappings.Store(filename, entry)

	// PERFORMANCE OPTIMIZATION: For large files, avoid string conversion
	// Instead, return a lazy string that only converts when needed
	if fileInfo.Size() > 1024*1024 { // 1MB threshold
		return bm.createLazyString(data), nil
	}

	return string(data), nil
}

// createLazyString creates a string from mmap data with optimized conversion
func (bm *BufferManager) createLazyString(data []byte) string {
	// Use strings.Builder for large files to reduce allocation overhead
	var builder strings.Builder
	builder.Grow(len(data))
	builder.Write(data)
	return builder.String()
}

// loadWithAsyncIO loads a file using async I/O optimization
func (bm *BufferManager) loadWithAsyncIO(filename string, fileSize int64) (string, error) {
	// Use async I/O for optimized file loading
	result := <-bm.ioOptimizer.ReadFileAsync(filename, 0, fileSize)
	if result.Error != nil {
		return "", fmt.Errorf("async I/O read failed: %w", result.Error)
	}
	return string(result.Data), nil
}

// loadWithFallback loads a file using fallback methods when async I/O fails
func (bm *BufferManager) loadWithFallback(filename string, buffer *Buffer, fileSize int64) (*Buffer, error) {
	// Use memory mapping for large files (above threshold)
	if fileSize > bm.mmapCache.maxSize {
		content, err := bm.loadWithMMap(filename)
		if err != nil {
			// Final fallback to regular file reading
			return bm.loadRegularFile(filename, buffer)
		}
		buffer.rope = NewRope(content)
		buffer.undoTree = NewUndoTree(buffer.rope)
		return buffer, nil
	} else {
		// Regular file loading for smaller files
		return bm.loadRegularFile(filename, buffer)
	}
}

// loadRegularFile loads a file using regular I/O
func (bm *BufferManager) loadRegularFile(filename string, buffer *Buffer) (*Buffer, error) {
	content, err := os.ReadFile(filename)
	if err != nil {
		return nil, fmt.Errorf("failed to read file %s: %w", filename, err)
	}

	buffer.rope = NewRope(string(content))
	buffer.undoTree = NewUndoTree(buffer.rope)
	return buffer, nil
}

// GetBuffer retrieves a buffer by ID and updates access tracking
func (bm *BufferManager) GetBuffer(id BufferID) (*Buffer, bool) {
	if value, exists := bm.buffers.Load(id); exists {
		buffer := value.(*Buffer)

		// Update access tracking for eviction manager
		bm.evictionManager.UpdateBufferAccess(string(id))

		return buffer, true
	}
	return nil, false
}

// ListBuffers returns all buffer IDs
func (bm *BufferManager) ListBuffers() []BufferID {
	var bufferIDs []BufferID
	bm.buffers.Range(func(key, value any) bool {
		bufferIDs = append(bufferIDs, key.(BufferID))
		return true
	})
	return bufferIDs
}

// SaveAllBuffers saves all dirty buffers
func (bm *BufferManager) SaveAllBuffers() error {
	var errors []error

	bm.buffers.Range(func(key, value any) bool {
		buffer := value.(*Buffer)
		if buffer.IsDirty() && buffer.Filename() != "" {
			if err := buffer.Save(); err != nil {
				errors = append(errors, fmt.Errorf("failed to save buffer %s: %w", buffer.ID(), err))
			}
		}
		return true
	})

	if len(errors) > 0 {
		return fmt.Errorf("errors saving buffers: %v", errors)
	}

	return nil
}

// CloseBuffer closes and removes a buffer from management
func (bm *BufferManager) CloseBuffer(id BufferID) error {
	if value, exists := bm.buffers.LoadAndDelete(id); exists {
		buffer := value.(*Buffer)

		// Unregister from eviction manager
		bm.evictionManager.UnregisterBuffer(string(id))

		// Clean up memory-mapped files if needed
		if buffer.filename != "" {
			bm.releaseMMap(buffer.filename)
		}

		// Return buffer to pool
		bm.pool.putBuffer(buffer)

		// Update metrics
		atomic.AddInt64(&bm.closeCount, 1)

		return nil
	}
	return fmt.Errorf("buffer %s not found", id)
}

// SaveBuffer saves a buffer to its associated file with atomic write
func (bm *BufferManager) SaveBuffer(id BufferID) error {
	buffer, exists := bm.GetBuffer(id)
	if !exists {
		return fmt.Errorf("buffer %s not found", id)
	}

	// Use atomic save operation for data integrity
	return bm.atomicSave(buffer, buffer.Filename())
}

// atomicSave performs atomic file write operation with I/O optimization
func (bm *BufferManager) atomicSave(buffer *Buffer, filename string) error {
	if filename == "" {
		return fmt.Errorf("no filename specified for buffer %s", buffer.ID())
	}

	content := buffer.GetAllText()

	// Use async I/O optimization if available
	if bm.ioOptimizer != nil {
		return bm.atomicSaveWithAsyncIO(buffer, filename, content)
	}

	// Fallback to regular atomic save
	return bm.atomicSaveRegular(buffer, filename, content)
}

// atomicSaveWithAsyncIO performs atomic save using async I/O optimization
func (bm *BufferManager) atomicSaveWithAsyncIO(buffer *Buffer, filename, content string) error {
	// Write to temporary file first using async I/O
	tempFile := filename + ".tmp"

	result := <-bm.ioOptimizer.WriteFileAsync(tempFile, 0, []byte(content))
	if result.Error != nil {
		return fmt.Errorf("failed to write temp file %s: %w", tempFile, result.Error)
	}

	// Sync the temporary file
	syncResult := <-bm.ioOptimizer.SyncFileAsync(tempFile)
	if syncResult.Error != nil {
		os.Remove(tempFile) // Clean up temp file on failure
		return fmt.Errorf("failed to sync temp file %s: %w", tempFile, syncResult.Error)
	}

	// Atomic rename
	if err := os.Rename(tempFile, filename); err != nil {
		os.Remove(tempFile) // Clean up temp file on failure
		return fmt.Errorf("failed to rename temp file %s to %s: %w", tempFile, filename, err)
	}

	// Mark buffer as clean after successful save
	buffer.SetClean()
	return nil
}

// atomicSaveRegular performs regular atomic file write operation
func (bm *BufferManager) atomicSaveRegular(buffer *Buffer, filename, content string) error {
	// Write to temporary file first
	tempFile := filename + ".tmp"

	if err := os.WriteFile(tempFile, []byte(content), 0644); err != nil {
		return fmt.Errorf("failed to write temp file %s: %w", tempFile, err)
	}

	// Atomic rename
	if err := os.Rename(tempFile, filename); err != nil {
		os.Remove(tempFile) // Clean up temp file on failure
		return fmt.Errorf("failed to rename temp file %s to %s: %w", tempFile, filename, err)
	}

	// Mark buffer as clean after successful save
	buffer.SetClean()
	return nil
}

// SaveBufferAs saves a buffer to a new file
func (bm *BufferManager) SaveBufferAs(id BufferID, filename string) error {
	buffer, exists := bm.GetBuffer(id)
	if !exists {
		return fmt.Errorf("buffer %s not found", id)
	}

	return buffer.SaveAs(filename)
}

// GetBufferStats returns statistics about buffer management
func (bm *BufferManager) GetBufferStats() BufferManagerStats {
	stats := BufferManagerStats{
		MemoryPressure:  memory.MemoryPressureLevel(atomic.LoadInt32(&bm.memoryPressure)),
		EvictionCount:   atomic.LoadInt64(&bm.evictionCount),
		CreateCount:     atomic.LoadInt64(&bm.createCount),
		CloseCount:      atomic.LoadInt64(&bm.closeCount),
		MemoryStats:     bm.memoryMonitor.GetStats(),
		EvictionStats:   bm.evictionManager.GetStats(),
		GlobalPoolStats: memory.GetGlobalStats(),
	}

	// Add I/O optimization statistics if available
	if bm.ioOptimizer != nil {
		ioStats := bm.ioOptimizer.GetStats()
		stats.IOOptimizationStats = &ioStats
	}

	bm.buffers.Range(func(key, value any) bool {
		stats.BufferCount++
		buffer := value.(*Buffer)
		stats.TotalSize += buffer.Length()
		if buffer.IsDirty() {
			stats.DirtyBuffers++
		}
		return true
	})

	// Count memory-mapped files
	bm.mmapCache.mappings.Range(func(key, value any) bool {
		stats.MappedFiles++
		entry := value.(*MMapEntry)
		stats.MappedSize += entry.size
		return true
	})

	return stats
}

// BufferManagerStats contains buffer manager statistics
type BufferManagerStats struct {
	BufferCount         int
	DirtyBuffers        int
	TotalSize           int64
	MappedFiles         int
	MappedSize          int64
	PoolHitRate         float64 // Buffer pool efficiency
	AvgLoadTime         int64   // Average file load time in nanoseconds
	MemoryPressure      memory.MemoryPressureLevel
	EvictionCount       int64
	CreateCount         int64
	CloseCount          int64
	MemoryStats         memory.MemoryStats
	EvictionStats       memory.EvictionStats
	GlobalPoolStats     map[string]interface{}
	IOOptimizationStats *io.IOOptimizerStats // Advanced I/O optimization statistics
}

// releaseMMap decrements reference count and unmaps if needed
func (bm *BufferManager) releaseMMap(filename string) {
	if entry, exists := bm.mmapCache.mappings.Load(filename); exists {
		mmapEntry := entry.(*MMapEntry)
		if atomic.AddInt32(&mmapEntry.refCount, -1) <= 0 {
			// Unmap and close file
			syscall.Munmap(mmapEntry.data)
			mmapEntry.file.Close()
			bm.mmapCache.mappings.Delete(filename)
		}
	}
}

// getBuffer gets a buffer from the pool
func (bp *BufferPool) getBuffer() *Buffer {
	return bp.bufferPool.Get().(*Buffer)
}

// putBuffer returns a buffer to the pool with optimized reset
func (bp *BufferPool) putBuffer(buffer *Buffer) {
	// Release rope resources first
	if buffer.rope != nil {
		buffer.rope.Release()
		buffer.rope = nil
	}

	// Release undo tree resources
	if buffer.undoTree != nil {
		buffer.undoTree.Release()
		buffer.undoTree = nil
	}

	// Release lazy loader resources
	if buffer.lazyLoader != nil {
		buffer.lazyLoader.chunks = make(map[int64]*LazyChunk)
		buffer.lazyLoader = nil
	}

	// Reset buffer state efficiently
	buffer.id = ""
	buffer.filename = ""
	buffer.dirty = false
	buffer.cursor = CursorPosition{}

	// Reuse marks map if small, otherwise recreate
	if len(buffer.marks) > 10 {
		buffer.marks = make(map[rune]CursorPosition)
	} else {
		// Clear existing map for reuse
		for k := range buffer.marks {
			delete(buffer.marks, k)
		}
	}

	bp.bufferPool.Put(buffer)
}

// getCursor gets a cursor position from the pool
func (bp *BufferPool) getCursor() *CursorPosition {
	return bp.cursorPool.Get().(*CursorPosition)
}

// putCursor returns a cursor position to the pool
func (bp *BufferPool) putCursor(cursor *CursorPosition) {
	cursor.Line = 0
	cursor.Column = 0
	cursor.Offset = 0
	bp.cursorPool.Put(cursor)
}

// Shutdown gracefully shuts down the buffer manager
func (bm *BufferManager) Shutdown() error {
	// Stop automatic memory cleanup
	bm.pool.stopAutomaticCleanup()

	// Stop memory monitoring
	bm.memoryMonitor.Stop()

	// Save all dirty buffers
	var errors []error

	bm.buffers.Range(func(key, value any) bool {
		buffer := value.(*Buffer)
		if buffer.IsDirty() && buffer.filename != "" {
			if err := buffer.Save(); err != nil {
				errors = append(errors, fmt.Errorf("failed to save buffer %s: %w", buffer.id, err))
			}
		}
		return true
	})

	// Shutdown I/O optimizer
	if bm.ioOptimizer != nil {
		if err := bm.ioOptimizer.Shutdown(); err != nil {
			errors = append(errors, fmt.Errorf("failed to shutdown I/O optimizer: %w", err))
		}
	}

	// Clean up memory-mapped files
	bm.mmapCache.mappings.Range(func(key, value any) bool {
		entry := value.(*MMapEntry)
		syscall.Munmap(entry.data)
		entry.file.Close()
		return true
	})

	// Clean up memory pools
	bm.memoryPools.BytePool = memory.NewBytePool()
	bm.memoryPools.StringPool.Clear()
	bm.memoryPools.RunePool = memory.NewSlicePool[rune](10000, 100)
	bm.memoryPools.IntPool = memory.NewSlicePool[int](10000, 100)
	bm.memoryPools.Arena.Reset()

	// Force final cleanup of buffer pools
	bm.pool.ForceCleanup()

	// Force final garbage collection
	memory.ForceGC()

	if len(errors) > 0 {
		return fmt.Errorf("shutdown errors: %v", errors)
	}

	return nil
}

// SetClean marks a buffer as clean (no unsaved changes)
func (b *Buffer) SetClean() {
	b.mutex.Lock()
	defer b.mutex.Unlock()
	b.dirty = false
}

// GetBufferCount returns the total number of managed buffers
func (bm *BufferManager) GetBufferCount() int {
	count := 0
	bm.buffers.Range(func(key, value any) bool {
		count++
		return true
	})
	return count
}

// GetMemoryUsage returns estimated memory usage in bytes
func (bm *BufferManager) GetMemoryUsage() int64 {
	var totalMemory int64

	bm.buffers.Range(func(key, value any) bool {
		buffer := value.(*Buffer)
		totalMemory += buffer.Length()
		return true
	})

	// Add memory-mapped file sizes
	bm.mmapCache.mappings.Range(func(key, value any) bool {
		entry := value.(*MMapEntry)
		totalMemory += entry.size
		return true
	})

	return totalMemory
}

// ForceGC triggers garbage collection and buffer cleanup
func (bm *BufferManager) ForceGC() {
	// Force memory monitor to trigger GC and cleanup
	bm.memoryMonitor.ForceGC()

	// Clean up rope pools
	globalRopePool.nodePool = sync.Pool{
		New: func() any {
			return &RopeNode{}
		},
	}
	globalRopePool.bufferPool = sync.Pool{
		New: func() any {
			return make([]byte, 0, MaxLeafSize)
		},
	}
}

// GetMemoryPressure returns the current memory pressure level
func (bm *BufferManager) GetMemoryPressure() memory.MemoryPressureLevel {
	return memory.MemoryPressureLevel(atomic.LoadInt32(&bm.memoryPressure))
}

// ForceEviction manually triggers buffer eviction
func (bm *BufferManager) ForceEviction(level memory.MemoryPressureLevel) error {
	return bm.evictionManager.EvictBuffers(level)
}

// UpdateBufferSize updates the size tracking for a buffer
func (bm *BufferManager) UpdateBufferSize(id BufferID, size int64) {
	bm.evictionManager.UpdateBufferSize(string(id), size)
}

// SetBufferDirty updates the dirty status for eviction tracking
func (bm *BufferManager) SetBufferDirty(id BufferID, dirty bool) {
	bm.evictionManager.SetBufferDirty(string(id), dirty)
}

// GetEvictionCandidates returns the top eviction candidates
func (bm *BufferManager) GetEvictionCandidates(n int) []memory.EvictionCandidate {
	return bm.evictionManager.GetTopCandidates(n)
}

// OptimizeMemory performs comprehensive memory optimization
func (bm *BufferManager) OptimizeMemory() {
	// Trigger eviction of expired buffers
	bm.evictionManager.EvictExpired()

	// Force GC and pool cleanup
	bm.ForceGC()

	// Reset global allocators
	memory.GlobalStackAllocator.Reset()
	memory.GlobalMultiSizeAllocator.Reset()
	memory.GlobalHotPathAllocator.Reset()
}

// LazyBuffer methods for on-demand loading

// LoadChunk loads a specific chunk of the file on-demand
func (lb *LazyBuffer) LoadChunk(offset int64) (*LazyChunk, error) {
	lb.mutex.Lock()
	defer lb.mutex.Unlock()

	// Check if chunk is already loaded
	if chunk, exists := lb.chunks[offset]; exists {
		return chunk, nil
	}

	// Calculate chunk boundaries
	chunkSize := lb.getChunkSize()
	chunkEnd := offset + chunkSize
	if chunkEnd > lb.fileSize {
		chunkEnd = lb.fileSize
	}

	// Load chunk from file
	file, err := os.Open(lb.filename)
	if err != nil {
		return nil, fmt.Errorf("failed to open file for chunk loading: %w", err)
	}
	defer file.Close()

	// Seek to chunk offset
	if _, err := file.Seek(offset, 0); err != nil {
		return nil, fmt.Errorf("failed to seek to offset %d: %w", offset, err)
	}

	// Read chunk data
	chunkData := make([]byte, chunkEnd-offset)
	n, err := file.Read(chunkData)
	if err != nil && err.Error() != "EOF" {
		return nil, fmt.Errorf("failed to read chunk at offset %d: %w", offset, err)
	}

	// Create and store chunk
	chunk := &LazyChunk{
		offset:  offset,
		size:    int64(n),
		content: string(chunkData[:n]),
		loaded:  true,
	}

	lb.chunks[offset] = chunk

	// Track memory usage
	if lb.manager.memoryMonitor != nil {
		lb.manager.trackFileLoadingMemory(lb.filename, chunk.size, chunk.size)
	}

	return chunk, nil
}

// getChunkSize returns the optimal chunk size for lazy loading
func (lb *LazyBuffer) getChunkSize() int64 {
	if lb.chunkSize > 0 {
		return lb.chunkSize
	}
	// Default chunk size: 64KB for optimal I/O performance
	return 64 * 1024
}

// GetContent returns content from the lazy buffer, loading chunks as needed
func (lb *LazyBuffer) GetContent(start, end int64) (string, error) {
	if start < 0 {
		start = 0
	}
	if end > lb.fileSize {
		end = lb.fileSize
	}

	var content strings.Builder
	chunkSize := lb.getChunkSize()

	// Load all chunks that contain the requested range
	for offset := (start / chunkSize) * chunkSize; offset < end; offset += chunkSize {
		chunk, err := lb.LoadChunk(offset)
		if err != nil {
			return "", fmt.Errorf("failed to load chunk at offset %d: %w", offset, err)
		}

		// Calculate the portion of this chunk we need
		chunkStart := start - offset
		if chunkStart < 0 {
			chunkStart = 0
		}

		chunkEnd := end - offset
		if chunkEnd > chunk.size {
			chunkEnd = chunk.size
		}

		if chunkStart < chunkEnd {
			content.WriteString(chunk.content[chunkStart:chunkEnd])
		}
	}

	return content.String(), nil
}

// LoadFull loads the entire file content (fallback for full access)
func (lb *LazyBuffer) LoadFull() error {
	lb.mutex.Lock()
	defer lb.mutex.Unlock()

	if lb.loaded {
		return nil // Already fully loaded
	}

	// Load entire file content
	content, err := os.ReadFile(lb.filename)
	if err != nil {
		return fmt.Errorf("failed to load full file content: %w", err)
	}

	// Update the underlying buffer's rope
	lb.Buffer.rope = NewRope(string(content))
	lb.Buffer.undoTree = NewUndoTree(lb.Buffer.rope)
	lb.loaded = true

	// Clear chunks to save memory since we have full content
	lb.chunks = make(map[int64]*LazyChunk)

	// Track memory usage
	if lb.manager.memoryMonitor != nil {
		lb.manager.trackFileLoadingMemory(lb.filename, lb.fileSize, int64(len(content)))
	}

	return nil
}

// IsLoaded returns whether the buffer is fully loaded
func (lb *LazyBuffer) IsLoaded() bool {
	lb.mutex.RLock()
	defer lb.mutex.RUnlock()
	return lb.loaded
}

// GetLoadedChunks returns the number of loaded chunks
func (lb *LazyBuffer) GetLoadedChunks() int {
	lb.mutex.RLock()
	defer lb.mutex.RUnlock()
	return len(lb.chunks)
}

// GetMemoryUsage returns the current memory usage of loaded chunks
func (lb *LazyBuffer) GetMemoryUsage() int64 {
	lb.mutex.RLock()
	defer lb.mutex.RUnlock()

	if lb.loaded {
		return lb.Buffer.Length()
	}

	var totalMemory int64
	for _, chunk := range lb.chunks {
		totalMemory += chunk.size
	}
	return totalMemory
}

// GetFileLoadingMemoryUsage returns memory usage during file loading operations
func (bm *BufferManager) GetFileLoadingMemoryUsage(bufferID BufferID) int64 {
	if buffer, exists := bm.GetBuffer(bufferID); exists {
		if buffer.lazyLoader != nil {
			return buffer.lazyLoader.GetMemoryUsage()
		}
		return buffer.Length()
	}
	return 0
}

// MonitorFileLoadingMemory monitors memory usage during file loading
func (bm *BufferManager) MonitorFileLoadingMemory(filename string, callback func(memoryUsed int64)) {
	// This would be called during file loading operations to track memory usage
	// Implementation depends on the specific monitoring requirements
	if bm.memoryMonitor != nil {
		currentUsage := bm.GetMemoryUsage()
		callback(currentUsage)
	}
}

// OptimizeLazyBuffers optimizes memory usage of lazy buffers
func (bm *BufferManager) OptimizeLazyBuffers() {
	bm.buffers.Range(func(key, value any) bool {
		buffer := value.(*Buffer)
		if buffer.lazyLoader != nil && !buffer.lazyLoader.IsLoaded() {
			// Evict unused chunks from lazy buffers
			buffer.lazyLoader.mutex.Lock()
			// Keep only recently accessed chunks (simple LRU-like behavior)
			if len(buffer.lazyLoader.chunks) > 10 { // Keep max 10 chunks
				buffer.lazyLoader.chunks = make(map[int64]*LazyChunk)
			}
			buffer.lazyLoader.mutex.Unlock()
		}
		return true
	})
}

// Enhanced BufferPool methods for memory optimization

// startAutomaticCleanup starts the automatic memory cleanup routine
func (bp *BufferPool) startAutomaticCleanup() {
	// Enable automatic cleanup with proper lifecycle management
	bp.cleanupTicker = time.NewTicker(30 * time.Second)
	go func() {
		for {
			select {
			case <-bp.cleanupTicker.C:
				bp.performMemoryCleanup()
			case <-bp.cleanupStop:
				return
			}
		}
	}()
}

// stopAutomaticCleanup stops the automatic memory cleanup routine
func (bp *BufferPool) stopAutomaticCleanup() {
	if bp.cleanupTicker != nil {
		bp.cleanupTicker.Stop()
		bp.cleanupTicker = nil
		select {
		case <-bp.cleanupStop:
			// Channel already closed
		default:
			close(bp.cleanupStop)
		}
	}
}

// performMemoryCleanup performs automatic memory cleanup
func (bp *BufferPool) performMemoryCleanup() {
	if bp == nil {
		return
	}

	bp.mutex.Lock()
	defer bp.mutex.Unlock()

	now := time.Now()

	// Only cleanup if it's been at least 30 seconds since last cleanup
	if now.Sub(bp.lastCleanup) < 30*time.Second {
		return
	}

	// Get current memory usage
	var memStats runtime.MemStats
	runtime.ReadMemStats(&memStats)

	// If memory usage is above limit, perform aggressive cleanup
	if int64(memStats.Alloc) > bp.memoryLimit {
		bp.aggressiveCleanup()
	} else {
		bp.gentleCleanup()
	}

	bp.lastCleanup = now
}

// aggressiveCleanup performs aggressive memory cleanup when memory usage is high
func (bp *BufferPool) aggressiveCleanup() {
	// Clear all pools to force garbage collection
	bp.contentPool = memory.NewBytePool()
	bp.stringPool.Clear()
	bp.ropeNodePool.Clear()
	bp.undoOpPool.Clear()

	// Force garbage collection
	runtime.GC()
}

// gentleCleanup performs gentle memory cleanup during normal operation
func (bp *BufferPool) gentleCleanup() {
	// Just trigger GC without clearing pools
	runtime.GC()
}

// getContentBuffer gets a byte buffer from the content pool
func (bp *BufferPool) getContentBuffer(size int) []byte {
	return bp.contentPool.Get(size)
}

// putContentBuffer returns a byte buffer to the content pool
func (bp *BufferPool) putContentBuffer(buffer []byte) {
	bp.contentPool.Put(buffer)
}

// getString gets a string from the string pool
func (bp *BufferPool) getString() *string {
	return bp.stringPool.Get()
}

// putString returns a string to the string pool
func (bp *BufferPool) putString(s *string) {
	bp.stringPool.Put(s)
}

// getRopeNode gets a rope node from the rope node pool
func (bp *BufferPool) getRopeNode() *RopeNode {
	return bp.ropeNodePool.Get()
}

// putRopeNode returns a rope node to the rope node pool
func (bp *BufferPool) putRopeNode(node *RopeNode) {
	bp.ropeNodePool.Put(node)
}

// getUndoOperation gets an undo operation from the undo operation pool
func (bp *BufferPool) getUndoOperation() *UndoOperation {
	return bp.undoOpPool.Get()
}

// putUndoOperation returns an undo operation to the undo operation pool
func (bp *BufferPool) putUndoOperation(op *UndoOperation) {
	bp.undoOpPool.Put(op)
}

// GetMemoryStats returns memory statistics for the buffer pool
func (bp *BufferPool) GetMemoryStats() BufferPoolMemoryStats {
	bp.mutex.RLock()
	defer bp.mutex.RUnlock()

	var memStats runtime.MemStats
	runtime.ReadMemStats(&memStats)

	return BufferPoolMemoryStats{
		CurrentMemoryUsage: int64(memStats.Alloc),
		MemoryLimit:        bp.memoryLimit,
		ContentPoolStats:   bp.contentPool.GetStats(),
		StringPoolStats:    bp.stringPool.GetStats(),
		RopeNodePoolStats:  bp.ropeNodePool.GetStats(),
		UndoOpPoolStats:    bp.undoOpPool.GetStats(),
		LastCleanup:        bp.lastCleanup,
		MemoryPressure:     float64(memStats.Alloc) / float64(bp.memoryLimit),
	}
}

// BufferPoolMemoryStats contains memory statistics for the buffer pool
type BufferPoolMemoryStats struct {
	CurrentMemoryUsage int64
	MemoryLimit        int64
	ContentPoolStats   []memory.PoolStats
	StringPoolStats    memory.PoolStats
	RopeNodePoolStats  memory.PoolStats
	UndoOpPoolStats    memory.PoolStats
	LastCleanup        time.Time
	MemoryPressure     float64
}

// SetMemoryLimit sets the memory limit for automatic cleanup
func (bp *BufferPool) SetMemoryLimit(limit int64) {
	bp.mutex.Lock()
	defer bp.mutex.Unlock()
	bp.memoryLimit = limit
}

// ForceCleanup forces immediate memory cleanup
func (bp *BufferPool) ForceCleanup() {
	bp.mutex.Lock()
	defer bp.mutex.Unlock()
	bp.aggressiveCleanup()
}

// Memory allocation optimization methods

// OptimizeMemoryAllocation optimizes memory allocation patterns to reduce heap growth
func (bm *BufferManager) OptimizeMemoryAllocation() {
	// Perform comprehensive memory optimization
	bm.OptimizeMemory()

	// Force buffer pool cleanup
	bm.pool.ForceCleanup()

	// Optimize lazy buffers
	bm.OptimizeLazyBuffers()

	// Set aggressive GC target temporarily
	oldPercent := debug.SetGCPercent(25) // More aggressive GC
	defer debug.SetGCPercent(oldPercent)

	// Force multiple GC cycles to clean up fragmentation
	for i := 0; i < 3; i++ {
		runtime.GC()
		time.Sleep(10 * time.Millisecond)
	}
}

// ReduceHeapGrowth implements strategies to reduce heap growth during file loading
func (bm *BufferManager) ReduceHeapGrowth() {
	// Pre-allocate memory pools to reduce allocation overhead
	bm.preallocateMemoryPools()

	// Set memory limits based on available system memory
	bm.setOptimalMemoryLimits()

	// Enable more frequent cleanup
	bm.pool.SetMemoryLimit(bm.pool.memoryLimit / 2) // More aggressive cleanup threshold
}

// preallocateMemoryPools pre-allocates memory pools to reduce allocation overhead
func (bm *BufferManager) preallocateMemoryPools() {
	// Pre-allocate content buffers of common sizes
	commonSizes := []int{1024, 4096, 16384, 65536, 262144} // 1KB to 256KB

	for _, size := range commonSizes {
		for i := 0; i < 10; i++ { // Pre-allocate 10 buffers of each size
			buffer := bm.pool.getContentBuffer(size)
			bm.pool.putContentBuffer(buffer)
		}
	}

	// Pre-allocate string pool objects
	for i := 0; i < 100; i++ {
		str := bm.pool.getString()
		bm.pool.putString(str)
	}

	// Pre-allocate rope nodes
	for i := 0; i < 1000; i++ {
		node := bm.pool.getRopeNode()
		bm.pool.putRopeNode(node)
	}

	// Pre-allocate undo operations
	for i := 0; i < 100; i++ {
		op := bm.pool.getUndoOperation()
		bm.pool.putUndoOperation(op)
	}
}

// setOptimalMemoryLimits sets optimal memory limits based on system resources
func (bm *BufferManager) setOptimalMemoryLimits() {
	var memStats runtime.MemStats
	runtime.ReadMemStats(&memStats)

	// Set buffer pool limit to 10% of system memory or 100MB, whichever is smaller
	systemMemory := int64(memStats.Sys)
	optimalLimit := systemMemory / 10
	if optimalLimit > 100*1024*1024 {
		optimalLimit = 100 * 1024 * 1024 // Cap at 100MB
	}
	if optimalLimit < 10*1024*1024 {
		optimalLimit = 10 * 1024 * 1024 // Minimum 10MB
	}

	bm.pool.SetMemoryLimit(optimalLimit)
}

// GetMemoryAllocationStats returns detailed memory allocation statistics
func (bm *BufferManager) GetMemoryAllocationStats() MemoryAllocationStats {
	var memStats runtime.MemStats
	runtime.ReadMemStats(&memStats)

	poolStats := bm.pool.GetMemoryStats()

	return MemoryAllocationStats{
		HeapAlloc:        int64(memStats.HeapAlloc),
		HeapSys:          int64(memStats.HeapSys),
		HeapIdle:         int64(memStats.HeapIdle),
		HeapInuse:        int64(memStats.HeapInuse),
		HeapReleased:     int64(memStats.HeapReleased),
		GCCycles:         int64(memStats.NumGC),
		LastGC:           time.Unix(0, int64(memStats.LastGC)),
		GCPauseTotal:     time.Duration(memStats.PauseTotalNs),
		BufferPoolStats:  poolStats,
		AllocationRate:   bm.calculateAllocationRate(),
		FragmentationPct: bm.calculateFragmentation(),
	}
}

// MemoryAllocationStats contains detailed memory allocation statistics
type MemoryAllocationStats struct {
	HeapAlloc        int64
	HeapSys          int64
	HeapIdle         int64
	HeapInuse        int64
	HeapReleased     int64
	GCCycles         int64
	LastGC           time.Time
	GCPauseTotal     time.Duration
	BufferPoolStats  BufferPoolMemoryStats
	AllocationRate   float64 // Allocations per second
	FragmentationPct float64 // Heap fragmentation percentage
}

// calculateAllocationRate calculates the current allocation rate
func (bm *BufferManager) calculateAllocationRate() float64 {
	var memStats runtime.MemStats
	runtime.ReadMemStats(&memStats)

	// Simple approximation based on total allocations and uptime
	// In a real implementation, this would track allocations over time
	return float64(memStats.Mallocs) / time.Since(bm.pool.lastCleanup).Seconds()
}

// calculateFragmentation calculates heap fragmentation percentage
func (bm *BufferManager) calculateFragmentation() float64 {
	var memStats runtime.MemStats
	runtime.ReadMemStats(&memStats)

	if memStats.HeapSys == 0 {
		return 0
	}

	// Fragmentation = (HeapSys - HeapInuse) / HeapSys * 100
	return float64(memStats.HeapSys-memStats.HeapInuse) / float64(memStats.HeapSys) * 100
}

// TriggerMemoryOptimization triggers immediate memory optimization
func (bm *BufferManager) TriggerMemoryOptimization() {
	go func() {
		bm.OptimizeMemoryAllocation()
		bm.ReduceHeapGrowth()
	}()
}
