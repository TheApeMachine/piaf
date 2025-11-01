// Package io provides write coalescing for optimized batch write operations
package io

import (
	"fmt"
	"os"
	"sort"
	"sync"
	"time"
)

// WriteCoalescer batches and coalesces write operations for improved I/O performance
type WriteCoalescer struct {
	buffers    map[string]*WriteBuffer
	mutex      sync.RWMutex
	maxSize    int64
	flushTimer *time.Timer
	flushDelay time.Duration

	// Statistics
	coalescedWrites int64
	flushCount      int64
	bytesCoalesced  int64

	// Configuration
	config WriteCoalescerConfig
}

// WriteCoalescerConfig contains configuration for write coalescing
type WriteCoalescerConfig struct {
	MaxBufferSize   int64         // Maximum buffer size per file
	FlushDelay      time.Duration // Delay before auto-flush
	MaxPendingFiles int           // Maximum number of files with pending writes
	CoalesceWindow  int64         // Window size for coalescing adjacent writes
}

// WriteBuffer represents a buffer for coalescing writes to a single file
type WriteBuffer struct {
	filename   string
	segments   []*WriteSegment
	totalSize  int64
	lastWrite  time.Time
	pendingOps []*PendingWrite
	mutex      sync.Mutex
}

// WriteSegment represents a contiguous segment of data to be written
type WriteSegment struct {
	offset int64
	data   []byte
}

// PendingWrite represents a write operation waiting for coalescing
type PendingWrite struct {
	offset int64
	data   []byte
	result chan IOResult
	added  time.Time
}

// WriteCoalescerStats contains write coalescer statistics
type WriteCoalescerStats struct {
	CoalescedWrites  int64
	FlushCount       int64
	BytesCoalesced   int64
	PendingFiles     int
	TotalBufferSize  int64
	AvgCoalesceRatio float64
	AvgFlushSize     int64
}

// NewWriteCoalescer creates a new write coalescer with specified configuration
func NewWriteCoalescer(maxSize int64) *WriteCoalescer {
	config := WriteCoalescerConfig{
		MaxBufferSize:   maxSize / 10, // 10% of total size per file
		FlushDelay:      100 * time.Millisecond,
		MaxPendingFiles: 100,
		CoalesceWindow:  64 * 1024, // 64KB coalescing window
	}

	wc := &WriteCoalescer{
		buffers:    make(map[string]*WriteBuffer),
		maxSize:    maxSize,
		flushDelay: config.FlushDelay,
		config:     config,
	}

	// Start periodic flush timer
	wc.startFlushTimer()

	return wc
}

// TryCoalesce attempts to coalesce a write operation with existing buffers
func (wc *WriteCoalescer) TryCoalesce(filename string, offset int64, data []byte, result chan IOResult) bool {
	wc.mutex.Lock()
	defer wc.mutex.Unlock()

	// Get or create buffer for this file
	buffer, exists := wc.buffers[filename]
	if !exists {
		// Check if we've reached the maximum number of pending files
		if len(wc.buffers) >= wc.config.MaxPendingFiles {
			return false // Don't coalesce, write immediately
		}

		buffer = &WriteBuffer{
			filename:   filename,
			segments:   make([]*WriteSegment, 0),
			pendingOps: make([]*PendingWrite, 0),
			lastWrite:  time.Now(),
		}
		wc.buffers[filename] = buffer
	}

	buffer.mutex.Lock()
	defer buffer.mutex.Unlock()

	// Check if buffer would exceed size limit
	if buffer.totalSize+int64(len(data)) > wc.config.MaxBufferSize {
		// Flush this buffer and don't coalesce
		go wc.flushBuffer(filename, buffer)
		return false
	}

	// Add to pending operations
	pendingWrite := &PendingWrite{
		offset: offset,
		data:   make([]byte, len(data)),
		result: result,
		added:  time.Now(),
	}
	copy(pendingWrite.data, data)

	buffer.pendingOps = append(buffer.pendingOps, pendingWrite)
	buffer.totalSize += int64(len(data))
	buffer.lastWrite = time.Now()

	wc.coalescedWrites++
	wc.bytesCoalesced += int64(len(data))

	// Try to coalesce immediately if we have adjacent writes
	wc.tryImmediateCoalesce(buffer)

	return true
}

// tryImmediateCoalesce attempts to coalesce adjacent writes immediately
func (wc *WriteCoalescer) tryImmediateCoalesce(buffer *WriteBuffer) {
	if len(buffer.pendingOps) < 2 {
		return
	}

	// Sort pending operations by offset
	sort.Slice(buffer.pendingOps, func(i, j int) bool {
		return buffer.pendingOps[i].offset < buffer.pendingOps[j].offset
	})

	// Look for adjacent writes that can be coalesced
	coalesced := make([]*PendingWrite, 0)
	var currentSegment *WriteSegment

	for _, op := range buffer.pendingOps {
		if currentSegment == nil {
			// Start new segment
			currentSegment = &WriteSegment{
				offset: op.offset,
				data:   make([]byte, len(op.data)),
			}
			copy(currentSegment.data, op.data)
			coalesced = append(coalesced, op)
		} else {
			// Check if this write is adjacent to current segment
			segmentEnd := currentSegment.offset + int64(len(currentSegment.data))
			if op.offset <= segmentEnd+wc.config.CoalesceWindow {
				// Coalesce with current segment
				gap := op.offset - segmentEnd
				if gap > 0 {
					// Fill gap with zeros
					currentSegment.data = append(currentSegment.data, make([]byte, gap)...)
				}
				currentSegment.data = append(currentSegment.data, op.data...)
				coalesced = append(coalesced, op)
			} else {
				// Finish current segment and start new one
				buffer.segments = append(buffer.segments, currentSegment)
				currentSegment = &WriteSegment{
					offset: op.offset,
					data:   make([]byte, len(op.data)),
				}
				copy(currentSegment.data, op.data)
				coalesced = append(coalesced, op)
			}
		}
	}

	// Add final segment
	if currentSegment != nil {
		buffer.segments = append(buffer.segments, currentSegment)
	}

	// Keep pending operations for result notification, but clear the list
	// The operations will be notified when the buffer is flushed
}

// FlushFile flushes all pending writes for a specific file
func (wc *WriteCoalescer) FlushFile(filename string) {
	wc.mutex.RLock()
	buffer, exists := wc.buffers[filename]
	wc.mutex.RUnlock()

	if exists {
		wc.flushBuffer(filename, buffer)
	}
}

// FlushAll flushes all pending writes for all files
func (wc *WriteCoalescer) FlushAll() {
	wc.mutex.RLock()
	buffers := make(map[string]*WriteBuffer)
	for filename, buffer := range wc.buffers {
		buffers[filename] = buffer
	}
	wc.mutex.RUnlock()

	// Flush all buffers concurrently
	var wg sync.WaitGroup
	for filename, buffer := range buffers {
		wg.Add(1)
		go func(fn string, buf *WriteBuffer) {
			defer wg.Done()
			wc.flushBuffer(fn, buf)
		}(filename, buffer)
	}
	wg.Wait()
}

// flushBuffer flushes a specific write buffer
func (wc *WriteCoalescer) flushBuffer(filename string, buffer *WriteBuffer) {
	buffer.mutex.Lock()
	defer buffer.mutex.Unlock()

	// Coalesce any remaining pending operations
	wc.tryImmediateCoalesce(buffer)

	// If no segments were created but we have pending operations,
	// create segments from pending operations directly
	if len(buffer.segments) == 0 && len(buffer.pendingOps) > 0 {
		for _, op := range buffer.pendingOps {
			segment := &WriteSegment{
				offset: op.offset,
				data:   make([]byte, len(op.data)),
			}
			copy(segment.data, op.data)
			buffer.segments = append(buffer.segments, segment)
		}
	}

	if len(buffer.segments) == 0 {
		return
	}

	// Perform actual write operations for each segment
	var writeErrors []error
	totalBytesWritten := int64(0)

	for _, segment := range buffer.segments {
		// This would use the actual I/O backend to write the segment
		err := wc.writeSegment(filename, segment)
		if err != nil {
			writeErrors = append(writeErrors, err)
		} else {
			totalBytesWritten += int64(len(segment.data))
		}
	}

	// Notify all pending operations of completion
	var finalError error
	if len(writeErrors) > 0 {
		finalError = fmt.Errorf("write errors: %v", writeErrors)
	}

	for _, op := range buffer.pendingOps {
		result := IOResult{
			BytesRW:  int64(len(op.data)),
			Error:    finalError,
			Duration: time.Since(op.added),
			Cached:   false,
		}

		select {
		case op.result <- result:
		default:
			// Channel might be closed, ignore
		}
		close(op.result)
	}

	// Clear buffer
	buffer.segments = buffer.segments[:0]
	buffer.pendingOps = buffer.pendingOps[:0]
	buffer.totalSize = 0

	// Remove from buffers map
	wc.mutex.Lock()
	delete(wc.buffers, filename)
	wc.mutex.Unlock()

	wc.flushCount++
}

// writeSegment writes a single segment to the file
func (wc *WriteCoalescer) writeSegment(filename string, segment *WriteSegment) error {
	// This is a placeholder - in the actual implementation, this would use
	// the I/O backend to perform the write operation

	// For now, simulate a write operation
	file, err := os.OpenFile(filename, os.O_WRONLY|os.O_CREATE, 0644)
	if err != nil {
		return fmt.Errorf("failed to open file for writing: %w", err)
	}
	defer file.Close()

	// Seek to offset
	if _, err := file.Seek(segment.offset, 0); err != nil {
		return fmt.Errorf("failed to seek to offset %d: %w", segment.offset, err)
	}

	// Write data
	bytesWritten, err := file.Write(segment.data)
	if err != nil {
		return fmt.Errorf("failed to write data: %w", err)
	}

	if int64(bytesWritten) != int64(len(segment.data)) {
		return fmt.Errorf("incomplete write: wrote %d bytes, expected %d", bytesWritten, len(segment.data))
	}

	return nil
}

// startFlushTimer starts the periodic flush timer
func (wc *WriteCoalescer) startFlushTimer() {
	wc.flushTimer = time.AfterFunc(wc.flushDelay, func() {
		wc.periodicFlush()
		wc.startFlushTimer() // Restart timer
	})
}

// periodicFlush performs periodic flushing of old buffers
func (wc *WriteCoalescer) periodicFlush() {
	wc.mutex.RLock()
	var oldBuffers []string
	cutoff := time.Now().Add(-wc.flushDelay)

	for filename, buffer := range wc.buffers {
		buffer.mutex.Lock()
		if buffer.lastWrite.Before(cutoff) && len(buffer.pendingOps) > 0 {
			oldBuffers = append(oldBuffers, filename)
		}
		buffer.mutex.Unlock()
	}
	wc.mutex.RUnlock()

	// Flush old buffers
	for _, filename := range oldBuffers {
		wc.FlushFile(filename)
	}
}

// GetStats returns comprehensive write coalescer statistics
func (wc *WriteCoalescer) GetStats() WriteCoalescerStats {
	wc.mutex.RLock()
	defer wc.mutex.RUnlock()

	var totalBufferSize int64
	for _, buffer := range wc.buffers {
		buffer.mutex.Lock()
		totalBufferSize += buffer.totalSize
		buffer.mutex.Unlock()
	}

	var avgCoalesceRatio float64
	if wc.flushCount > 0 {
		avgCoalesceRatio = float64(wc.coalescedWrites) / float64(wc.flushCount)
	}

	var avgFlushSize int64
	if wc.flushCount > 0 {
		avgFlushSize = wc.bytesCoalesced / wc.flushCount
	}

	return WriteCoalescerStats{
		CoalescedWrites:  wc.coalescedWrites,
		FlushCount:       wc.flushCount,
		BytesCoalesced:   wc.bytesCoalesced,
		PendingFiles:     len(wc.buffers),
		TotalBufferSize:  totalBufferSize,
		AvgCoalesceRatio: avgCoalesceRatio,
		AvgFlushSize:     avgFlushSize,
	}
}

// Shutdown gracefully shuts down the write coalescer
func (wc *WriteCoalescer) Shutdown() {
	// Stop flush timer
	if wc.flushTimer != nil {
		wc.flushTimer.Stop()
	}

	// Flush all pending writes
	wc.FlushAll()
}

// SetFlushDelay changes the flush delay for periodic flushing
func (wc *WriteCoalescer) SetFlushDelay(delay time.Duration) {
	wc.mutex.Lock()
	defer wc.mutex.Unlock()

	wc.flushDelay = delay
	wc.config.FlushDelay = delay

	// Restart timer with new delay
	if wc.flushTimer != nil {
		wc.flushTimer.Stop()
	}
	wc.startFlushTimer()
}

// GetPendingFiles returns the list of files with pending writes
func (wc *WriteCoalescer) GetPendingFiles() []string {
	wc.mutex.RLock()
	defer wc.mutex.RUnlock()

	files := make([]string, 0, len(wc.buffers))
	for filename := range wc.buffers {
		files = append(files, filename)
	}

	return files
}

// GetBufferSize returns the current buffer size for a specific file
func (wc *WriteCoalescer) GetBufferSize(filename string) int64 {
	wc.mutex.RLock()
	buffer, exists := wc.buffers[filename]
	wc.mutex.RUnlock()

	if !exists {
		return 0
	}

	buffer.mutex.Lock()
	defer buffer.mutex.Unlock()
	return buffer.totalSize
}
