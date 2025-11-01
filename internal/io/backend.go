// Package io provides I/O backend implementations including regular I/O and io_uring support
package io

import (
	"fmt"
	"io"
	"os"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
)

// RegularIOBackend implements the IOBackend interface using standard Go I/O
type RegularIOBackend struct {
	operationsCompleted int64
	totalLatency        int64
	errorCount          int64
	openFiles           map[string]*os.File
	filesMutex          sync.RWMutex
}

// NewRegularIOBackend creates a new regular I/O backend
func NewRegularIOBackend() *RegularIOBackend {
	return &RegularIOBackend{
		openFiles: make(map[string]*os.File),
	}
}

// Read performs a read operation using standard I/O
func (rio *RegularIOBackend) Read(filename string, offset, size int64) ([]byte, error) {
	start := time.Now()
	defer func() {
		atomic.AddInt64(&rio.operationsCompleted, 1)
		atomic.AddInt64(&rio.totalLatency, int64(time.Since(start)))
	}()

	file, err := rio.getOrOpenFile(filename, os.O_RDONLY)
	if err != nil {
		atomic.AddInt64(&rio.errorCount, 1)
		return nil, fmt.Errorf("failed to open file for reading: %w", err)
	}

	// Seek to offset
	if _, err := file.Seek(offset, 0); err != nil {
		atomic.AddInt64(&rio.errorCount, 1)
		return nil, fmt.Errorf("failed to seek to offset %d: %w", offset, err)
	}

	// Read data
	data := make([]byte, size)
	bytesRead, err := file.Read(data)
	if err != nil && err != io.EOF {
		atomic.AddInt64(&rio.errorCount, 1)
		return nil, fmt.Errorf("failed to read data: %w", err)
	}

	// Return only the bytes that were actually read
	return data[:bytesRead], nil
}

// Write performs a write operation using standard I/O
func (rio *RegularIOBackend) Write(filename string, offset int64, data []byte) error {
	start := time.Now()
	defer func() {
		atomic.AddInt64(&rio.operationsCompleted, 1)
		atomic.AddInt64(&rio.totalLatency, int64(time.Since(start)))
	}()

	file, err := rio.getOrOpenFile(filename, os.O_WRONLY|os.O_CREATE)
	if err != nil {
		atomic.AddInt64(&rio.errorCount, 1)
		return fmt.Errorf("failed to open file for writing: %w", err)
	}

	// Seek to offset
	if _, err := file.Seek(offset, 0); err != nil {
		atomic.AddInt64(&rio.errorCount, 1)
		return fmt.Errorf("failed to seek to offset %d: %w", offset, err)
	}

	// Write data
	bytesWritten, err := file.Write(data)
	if err != nil {
		atomic.AddInt64(&rio.errorCount, 1)
		return fmt.Errorf("failed to write data: %w", err)
	}

	if bytesWritten != len(data) {
		atomic.AddInt64(&rio.errorCount, 1)
		return fmt.Errorf("incomplete write: wrote %d bytes, expected %d", bytesWritten, len(data))
	}

	return nil
}

// Sync performs a sync operation using standard I/O
func (rio *RegularIOBackend) Sync(filename string) error {
	start := time.Now()
	defer func() {
		atomic.AddInt64(&rio.operationsCompleted, 1)
		atomic.AddInt64(&rio.totalLatency, int64(time.Since(start)))
	}()

	rio.filesMutex.RLock()
	file, exists := rio.openFiles[filename]
	rio.filesMutex.RUnlock()

	if !exists {
		// File not open, nothing to sync
		return nil
	}

	if err := file.Sync(); err != nil {
		atomic.AddInt64(&rio.errorCount, 1)
		return fmt.Errorf("failed to sync file: %w", err)
	}

	return nil
}

// Close closes all open files and cleans up resources
func (rio *RegularIOBackend) Close() error {
	rio.filesMutex.Lock()
	defer rio.filesMutex.Unlock()

	var errors []error
	for filename, file := range rio.openFiles {
		if err := file.Close(); err != nil {
			errors = append(errors, fmt.Errorf("failed to close file %s: %w", filename, err))
		}
	}

	rio.openFiles = make(map[string]*os.File)

	if len(errors) > 0 {
		return fmt.Errorf("errors closing files: %v", errors)
	}

	return nil
}

// SupportsAsync returns false for regular I/O backend
func (rio *RegularIOBackend) SupportsAsync() bool {
	return false
}

// GetStats returns statistics for the regular I/O backend
func (rio *RegularIOBackend) GetStats() IOBackendStats {
	ops := atomic.LoadInt64(&rio.operationsCompleted)
	totalLat := atomic.LoadInt64(&rio.totalLatency)

	var avgLatency time.Duration
	if ops > 0 {
		avgLatency = time.Duration(totalLat / ops)
	}

	return IOBackendStats{
		OperationsCompleted: ops,
		AverageLatency:      avgLatency,
		ErrorCount:          atomic.LoadInt64(&rio.errorCount),
		BackendType:         "regular",
	}
}

// getOrOpenFile gets an existing open file or opens a new one
func (rio *RegularIOBackend) getOrOpenFile(filename string, flags int) (*os.File, error) {
	rio.filesMutex.RLock()
	file, exists := rio.openFiles[filename]
	rio.filesMutex.RUnlock()

	if exists {
		return file, nil
	}

	// Open new file
	newFile, err := os.OpenFile(filename, flags, 0644)
	if err != nil {
		return nil, err
	}

	rio.filesMutex.Lock()
	rio.openFiles[filename] = newFile
	rio.filesMutex.Unlock()

	return newFile, nil
}

// IOUringBackend implements the IOBackend interface using io_uring (Linux only)
type IOUringBackend struct {
	operationsCompleted int64
	totalLatency        int64
	errorCount          int64

	// io_uring specific fields would go here
	// For now, this is a placeholder implementation
	fallback *RegularIOBackend
}

// NewIOUringBackend creates a new io_uring backend (Linux only)
func NewIOUringBackend() (*IOUringBackend, error) {
	if runtime.GOOS != "linux" {
		return nil, fmt.Errorf("io_uring is only supported on Linux")
	}

	// In a real implementation, this would initialize io_uring
	// For now, we'll use a fallback to regular I/O
	fallback := NewRegularIOBackend()

	return &IOUringBackend{
		fallback: fallback,
	}, nil
}

// Read performs a read operation using io_uring
func (iub *IOUringBackend) Read(filename string, offset, size int64) ([]byte, error) {
	start := time.Now()
	defer func() {
		atomic.AddInt64(&iub.operationsCompleted, 1)
		atomic.AddInt64(&iub.totalLatency, int64(time.Since(start)))
	}()

	// In a real implementation, this would use io_uring
	// For now, fallback to regular I/O
	data, err := iub.fallback.Read(filename, offset, size)
	if err != nil {
		atomic.AddInt64(&iub.errorCount, 1)
	}
	return data, err
}

// Write performs a write operation using io_uring
func (iub *IOUringBackend) Write(filename string, offset int64, data []byte) error {
	start := time.Now()
	defer func() {
		atomic.AddInt64(&iub.operationsCompleted, 1)
		atomic.AddInt64(&iub.totalLatency, int64(time.Since(start)))
	}()

	// In a real implementation, this would use io_uring
	// For now, fallback to regular I/O
	err := iub.fallback.Write(filename, offset, data)
	if err != nil {
		atomic.AddInt64(&iub.errorCount, 1)
	}
	return err
}

// Sync performs a sync operation using io_uring
func (iub *IOUringBackend) Sync(filename string) error {
	start := time.Now()
	defer func() {
		atomic.AddInt64(&iub.operationsCompleted, 1)
		atomic.AddInt64(&iub.totalLatency, int64(time.Since(start)))
	}()

	// In a real implementation, this would use io_uring
	// For now, fallback to regular I/O
	err := iub.fallback.Sync(filename)
	if err != nil {
		atomic.AddInt64(&iub.errorCount, 1)
	}
	return err
}

// Close closes the io_uring backend and cleans up resources
func (iub *IOUringBackend) Close() error {
	// In a real implementation, this would clean up io_uring resources
	return iub.fallback.Close()
}

// SupportsAsync returns true for io_uring backend
func (iub *IOUringBackend) SupportsAsync() bool {
	return true
}

// GetStats returns statistics for the io_uring backend
func (iub *IOUringBackend) GetStats() IOBackendStats {
	ops := atomic.LoadInt64(&iub.operationsCompleted)
	totalLat := atomic.LoadInt64(&iub.totalLatency)

	var avgLatency time.Duration
	if ops > 0 {
		avgLatency = time.Duration(totalLat / ops)
	}

	return IOBackendStats{
		OperationsCompleted: ops,
		AverageLatency:      avgLatency,
		ErrorCount:          atomic.LoadInt64(&iub.errorCount),
		BackendType:         "io_uring",
	}
}

// DirectIOBackend implements direct I/O for bypassing OS page cache
type DirectIOBackend struct {
	operationsCompleted int64
	totalLatency        int64
	errorCount          int64

	// Direct I/O requires aligned buffers and specific flags
	alignment int
	fallback  *RegularIOBackend
}

// NewDirectIOBackend creates a new direct I/O backend
func NewDirectIOBackend() *DirectIOBackend {
	return &DirectIOBackend{
		alignment: 4096, // 4KB alignment for most systems
		fallback:  NewRegularIOBackend(),
	}
}

// Read performs a direct I/O read operation
func (dio *DirectIOBackend) Read(filename string, offset, size int64) ([]byte, error) {
	start := time.Now()
	defer func() {
		atomic.AddInt64(&dio.operationsCompleted, 1)
		atomic.AddInt64(&dio.totalLatency, int64(time.Since(start)))
	}()

	// For now, fallback to regular I/O
	// In a real implementation, this would use O_DIRECT flag and aligned buffers
	data, err := dio.fallback.Read(filename, offset, size)
	if err != nil {
		atomic.AddInt64(&dio.errorCount, 1)
	}
	return data, err
}

// Write performs a direct I/O write operation
func (dio *DirectIOBackend) Write(filename string, offset int64, data []byte) error {
	start := time.Now()
	defer func() {
		atomic.AddInt64(&dio.operationsCompleted, 1)
		atomic.AddInt64(&dio.totalLatency, int64(time.Since(start)))
	}()

	// For now, fallback to regular I/O
	// In a real implementation, this would use O_DIRECT flag and aligned buffers
	err := dio.fallback.Write(filename, offset, data)
	if err != nil {
		atomic.AddInt64(&dio.errorCount, 1)
	}
	return err
}

// Sync performs a direct I/O sync operation
func (dio *DirectIOBackend) Sync(filename string) error {
	start := time.Now()
	defer func() {
		atomic.AddInt64(&dio.operationsCompleted, 1)
		atomic.AddInt64(&dio.totalLatency, int64(time.Since(start)))
	}()

	err := dio.fallback.Sync(filename)
	if err != nil {
		atomic.AddInt64(&dio.errorCount, 1)
	}
	return err
}

// Close closes the direct I/O backend
func (dio *DirectIOBackend) Close() error {
	return dio.fallback.Close()
}

// SupportsAsync returns false for direct I/O backend
func (dio *DirectIOBackend) SupportsAsync() bool {
	return false
}

// GetStats returns statistics for the direct I/O backend
func (dio *DirectIOBackend) GetStats() IOBackendStats {
	ops := atomic.LoadInt64(&dio.operationsCompleted)
	totalLat := atomic.LoadInt64(&dio.totalLatency)

	var avgLatency time.Duration
	if ops > 0 {
		avgLatency = time.Duration(totalLat / ops)
	}

	return IOBackendStats{
		OperationsCompleted: ops,
		AverageLatency:      avgLatency,
		ErrorCount:          atomic.LoadInt64(&dio.errorCount),
		BackendType:         "direct_io",
	}
}
