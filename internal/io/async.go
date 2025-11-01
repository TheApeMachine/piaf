// Package io provides advanced I/O optimizations including async I/O, io_uring support, and read-ahead systems
package io

import (
	"context"
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
)

// AsyncIOManager manages asynchronous I/O operations with goroutine pools
type AsyncIOManager struct {
	readPool  *WorkerPool
	writePool *WorkerPool
	readAhead *ReadAheadCache
	writeCoal *WriteCoalescer
	ioRing    IOBackend // Interface for io_uring or fallback

	// Performance metrics
	readOps     int64
	writeOps    int64
	cacheHits   int64
	cacheMisses int64

	// Configuration
	config AsyncIOConfig
	ctx    context.Context
	cancel context.CancelFunc
}

// AsyncIOConfig contains configuration for async I/O operations
type AsyncIOConfig struct {
	ReadWorkers      int           // Number of read worker goroutines
	WriteWorkers     int           // Number of write worker goroutines
	ReadAheadSize    int64         // Size of read-ahead buffer in bytes
	WriteCoalesceMB  int           // Write coalescing buffer size in MB
	IOTimeout        time.Duration // Timeout for I/O operations
	EnableIOUring    bool          // Enable io_uring on Linux (when available)
	MaxConcurrentOps int           // Maximum concurrent I/O operations
	BufferPoolSize   int           // Size of I/O buffer pool
}

// IORequest represents an asynchronous I/O request
type IORequest struct {
	Type     IOType
	Filename string
	Offset   int64
	Size     int64
	Data     []byte
	Result   chan IOResult
	Priority int
	Created  time.Time
}

// IOResult represents the result of an I/O operation
type IOResult struct {
	Data     []byte
	BytesRW  int64
	Error    error
	Duration time.Duration
	Cached   bool
}

// IOType represents the type of I/O operation
type IOType int

const (
	IORead IOType = iota
	IOWrite
	IOSync
	IOReadAhead
)

// WorkerPool manages a pool of worker goroutines for I/O operations
type WorkerPool struct {
	workers    int
	requests   chan *IORequest
	wg         sync.WaitGroup
	ctx        context.Context
	cancel     context.CancelFunc
	backend    IOBackend
	bufferPool *sync.Pool
}

// IOBackend interface for different I/O implementations (io_uring, regular I/O)
type IOBackend interface {
	Read(filename string, offset, size int64) ([]byte, error)
	Write(filename string, offset int64, data []byte) error
	Sync(filename string) error
	Close() error
	SupportsAsync() bool
	GetStats() IOBackendStats
}

// IOBackendStats contains backend-specific statistics
type IOBackendStats struct {
	OperationsCompleted int64
	AverageLatency      time.Duration
	ErrorCount          int64
	BackendType         string
}

// NewAsyncIOManager creates a new async I/O manager with optimized settings
func NewAsyncIOManager(config AsyncIOConfig) *AsyncIOManager {
	ctx, cancel := context.WithCancel(context.Background())

	// Set reasonable defaults if not provided
	if config.ReadWorkers == 0 {
		config.ReadWorkers = runtime.NumCPU()
	}
	if config.WriteWorkers == 0 {
		config.WriteWorkers = runtime.NumCPU() / 2
	}
	if config.ReadAheadSize == 0 {
		config.ReadAheadSize = 64 * 1024 * 1024 // 64MB default
	}
	if config.WriteCoalesceMB == 0 {
		config.WriteCoalesceMB = 16 // 16MB default
	}
	if config.IOTimeout == 0 {
		config.IOTimeout = 30 * time.Second
	}
	if config.MaxConcurrentOps == 0 {
		config.MaxConcurrentOps = 1000
	}
	if config.BufferPoolSize == 0 {
		config.BufferPoolSize = 100
	}

	// Create I/O backend (io_uring on Linux, fallback otherwise)
	var backend IOBackend
	if config.EnableIOUring && runtime.GOOS == "linux" {
		if uring, err := NewIOUringBackend(); err == nil {
			backend = uring
		} else {
			// Fallback to regular I/O
			backend = NewRegularIOBackend()
		}
	} else {
		backend = NewRegularIOBackend()
	}

	manager := &AsyncIOManager{
		config:    config,
		ctx:       ctx,
		cancel:    cancel,
		readAhead: NewReadAheadCache(config.ReadAheadSize),
		writeCoal: NewWriteCoalescer(int64(config.WriteCoalesceMB) * 1024 * 1024),
		ioRing:    backend,
	}

	// Create worker pools
	manager.readPool = NewWorkerPool(config.ReadWorkers, config.MaxConcurrentOps, ctx, backend)
	manager.writePool = NewWorkerPool(config.WriteWorkers, config.MaxConcurrentOps, ctx, backend)

	return manager
}

// ReadAsync performs asynchronous file read with read-ahead optimization
func (aim *AsyncIOManager) ReadAsync(filename string, offset, size int64) <-chan IOResult {
	result := make(chan IOResult, 1)

	// Check read-ahead cache first
	if data, hit := aim.readAhead.Get(filename, offset, size); hit {
		atomic.AddInt64(&aim.cacheHits, 1)
		result <- IOResult{
			Data:     data,
			BytesRW:  int64(len(data)),
			Error:    nil,
			Duration: 0,
			Cached:   true,
		}
		close(result)
		return result
	}

	atomic.AddInt64(&aim.cacheMisses, 1)

	// Create I/O request
	request := &IORequest{
		Type:     IORead,
		Filename: filename,
		Offset:   offset,
		Size:     size,
		Result:   result,
		Priority: 1,
		Created:  time.Now(),
	}

	// Submit to read pool
	select {
	case aim.readPool.requests <- request:
		atomic.AddInt64(&aim.readOps, 1)

		// Trigger read-ahead for sequential access patterns
		go aim.triggerReadAhead(filename, offset, size)

	case <-aim.ctx.Done():
		result <- IOResult{Error: fmt.Errorf("I/O manager shutting down")}
		close(result)
	default:
		result <- IOResult{Error: fmt.Errorf("read queue full")}
		close(result)
	}

	return result
}

// WriteAsync performs asynchronous file write with coalescing optimization
func (aim *AsyncIOManager) WriteAsync(filename string, offset int64, data []byte) <-chan IOResult {
	result := make(chan IOResult, 1)

	// Try write coalescing first
	if aim.writeCoal.TryCoalesce(filename, offset, data, result) {
		atomic.AddInt64(&aim.writeOps, 1) // Count coalesced writes too
		return result
	}

	// Create I/O request for immediate write
	request := &IORequest{
		Type:     IOWrite,
		Filename: filename,
		Offset:   offset,
		Data:     make([]byte, len(data)),
		Result:   result,
		Priority: 2, // Higher priority for writes
		Created:  time.Now(),
	}
	copy(request.Data, data)

	// Submit to write pool
	select {
	case aim.writePool.requests <- request:
		atomic.AddInt64(&aim.writeOps, 1)
	case <-aim.ctx.Done():
		result <- IOResult{Error: fmt.Errorf("I/O manager shutting down")}
		close(result)
	default:
		result <- IOResult{Error: fmt.Errorf("write queue full")}
		close(result)
	}

	return result
}

// SyncAsync performs asynchronous file sync
func (aim *AsyncIOManager) SyncAsync(filename string) <-chan IOResult {
	result := make(chan IOResult, 1)

	// Flush any pending writes for this file first
	aim.writeCoal.FlushFile(filename)

	request := &IORequest{
		Type:     IOSync,
		Filename: filename,
		Result:   result,
		Priority: 3, // Highest priority for sync operations
		Created:  time.Now(),
	}

	// Submit to write pool (sync operations go through write pool)
	select {
	case aim.writePool.requests <- request:
	case <-aim.ctx.Done():
		result <- IOResult{Error: fmt.Errorf("I/O manager shutting down")}
		close(result)
	default:
		result <- IOResult{Error: fmt.Errorf("sync queue full")}
		close(result)
	}

	return result
}

// triggerReadAhead triggers read-ahead for sequential access patterns
func (aim *AsyncIOManager) triggerReadAhead(filename string, offset, size int64) {
	// Simple sequential read-ahead strategy
	readAheadOffset := offset + size
	readAheadSize := size * 2 // Read ahead 2x the requested size

	if readAheadSize > aim.config.ReadAheadSize {
		readAheadSize = aim.config.ReadAheadSize
	}

	// Check if read-ahead data is already cached
	if _, hit := aim.readAhead.Get(filename, readAheadOffset, readAheadSize); hit {
		return
	}

	// Create read-ahead request with lower priority
	request := &IORequest{
		Type:     IOReadAhead,
		Filename: filename,
		Offset:   readAheadOffset,
		Size:     readAheadSize,
		Result:   make(chan IOResult, 1),
		Priority: 0, // Lowest priority
		Created:  time.Now(),
	}

	// Submit to read pool (non-blocking)
	select {
	case aim.readPool.requests <- request:
		// Handle read-ahead result asynchronously
		go func() {
			result := <-request.Result
			if result.Error == nil {
				aim.readAhead.Put(filename, readAheadOffset, result.Data)
			}
		}()
	default:
		// Read-ahead queue full, skip
	}
}

// GetStats returns comprehensive I/O statistics
func (aim *AsyncIOManager) GetStats() AsyncIOStats {
	readStats := aim.readPool.GetStats()
	writeStats := aim.writePool.GetStats()
	cacheStats := aim.readAhead.GetStats()
	coalescerStats := aim.writeCoal.GetStats()
	backendStats := aim.ioRing.GetStats()

	return AsyncIOStats{
		ReadOperations:  atomic.LoadInt64(&aim.readOps),
		WriteOperations: atomic.LoadInt64(&aim.writeOps),
		CacheHits:       atomic.LoadInt64(&aim.cacheHits),
		CacheMisses:     atomic.LoadInt64(&aim.cacheMisses),
		CacheHitRatio:   float64(atomic.LoadInt64(&aim.cacheHits)) / float64(atomic.LoadInt64(&aim.cacheHits)+atomic.LoadInt64(&aim.cacheMisses)),
		ReadPoolStats:   readStats,
		WritePoolStats:  writeStats,
		CacheStats:      cacheStats,
		CoalescerStats:  coalescerStats,
		BackendStats:    backendStats,
		BackendType:     backendStats.BackendType,
	}
}

// AsyncIOStats contains comprehensive async I/O statistics
type AsyncIOStats struct {
	ReadOperations  int64
	WriteOperations int64
	CacheHits       int64
	CacheMisses     int64
	CacheHitRatio   float64
	ReadPoolStats   WorkerPoolStats
	WritePoolStats  WorkerPoolStats
	CacheStats      ReadAheadStats
	CoalescerStats  WriteCoalescerStats
	BackendStats    IOBackendStats
	BackendType     string
}

// Shutdown gracefully shuts down the async I/O manager
func (aim *AsyncIOManager) Shutdown() error {
	// Cancel context to stop all workers
	aim.cancel()

	// Flush any pending writes
	aim.writeCoal.FlushAll()

	// Wait for worker pools to finish
	aim.readPool.Shutdown()
	aim.writePool.Shutdown()

	// Close I/O backend
	if err := aim.ioRing.Close(); err != nil {
		return fmt.Errorf("failed to close I/O backend: %w", err)
	}

	return nil
}

// NewWorkerPool creates a new worker pool for I/O operations
func NewWorkerPool(workers, queueSize int, ctx context.Context, backend IOBackend) *WorkerPool {
	poolCtx, cancel := context.WithCancel(ctx)

	pool := &WorkerPool{
		workers:  workers,
		requests: make(chan *IORequest, queueSize),
		ctx:      poolCtx,
		cancel:   cancel,
		backend:  backend,
		bufferPool: &sync.Pool{
			New: func() interface{} {
				return make([]byte, 64*1024) // 64KB buffers
			},
		},
	}

	// Start worker goroutines
	for i := 0; i < workers; i++ {
		pool.wg.Add(1)
		go pool.worker(i)
	}

	return pool
}

// worker processes I/O requests in a worker goroutine
func (wp *WorkerPool) worker(_ int) {
	defer wp.wg.Done()

	for {
		select {
		case request := <-wp.requests:
			wp.processRequest(request)
		case <-wp.ctx.Done():
			return
		}
	}
}

// processRequest processes a single I/O request
func (wp *WorkerPool) processRequest(request *IORequest) {
	start := time.Now()
	var result IOResult

	switch request.Type {
	case IORead, IOReadAhead:
		data, err := wp.backend.Read(request.Filename, request.Offset, request.Size)
		result = IOResult{
			Data:     data,
			BytesRW:  int64(len(data)),
			Error:    err,
			Duration: time.Since(start),
			Cached:   false,
		}

	case IOWrite:
		err := wp.backend.Write(request.Filename, request.Offset, request.Data)
		result = IOResult{
			BytesRW:  int64(len(request.Data)),
			Error:    err,
			Duration: time.Since(start),
			Cached:   false,
		}

	case IOSync:
		err := wp.backend.Sync(request.Filename)
		result = IOResult{
			Error:    err,
			Duration: time.Since(start),
			Cached:   false,
		}
	}

	// Send result back
	select {
	case request.Result <- result:
	case <-wp.ctx.Done():
	}
	close(request.Result)
}

// GetStats returns worker pool statistics
func (wp *WorkerPool) GetStats() WorkerPoolStats {
	return WorkerPoolStats{
		Workers:     wp.workers,
		QueueLength: len(wp.requests),
		QueueCap:    cap(wp.requests),
	}
}

// WorkerPoolStats contains worker pool statistics
type WorkerPoolStats struct {
	Workers     int
	QueueLength int
	QueueCap    int
}

// Shutdown gracefully shuts down the worker pool
func (wp *WorkerPool) Shutdown() {
	wp.cancel()
	wp.wg.Wait()
	close(wp.requests)
}
