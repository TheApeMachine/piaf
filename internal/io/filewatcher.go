// Package io provides optimized file watching for configuration changes
package io

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fsnotify/fsnotify"
)

// FileWatcher provides optimized file watching with debouncing and batching
type FileWatcher struct {
	watcher   *fsnotify.Watcher
	callbacks map[string][]FileChangeCallback
	debouncer *ChangeDebouncer
	mutex     sync.RWMutex
	ctx       context.Context
	cancel    context.CancelFunc

	// Statistics
	eventsReceived    int64
	eventsProcessed   int64
	callbacksExecuted int64

	// Configuration
	config FileWatcherConfig
}

// FileWatcherConfig contains configuration for file watching
type FileWatcherConfig struct {
	DebounceDelay  time.Duration // Delay before processing file changes
	BatchSize      int           // Maximum number of events to batch
	MaxCallbacks   int           // Maximum number of callbacks per file
	WatchRecursive bool          // Watch directories recursively
	IgnorePatterns []string      // Patterns to ignore
	BufferSize     int           // Event buffer size
}

// FileChangeCallback represents a callback function for file changes
type FileChangeCallback func(event FileChangeEvent) error

// FileChangeEvent represents a file change event
type FileChangeEvent struct {
	Filename  string
	Operation FileOperation
	Timestamp time.Time
	Size      int64
	IsDir     bool
}

// FileOperation represents the type of file operation
type FileOperation int

const (
	FileCreated FileOperation = iota
	FileModified
	FileDeleted
	FileRenamed
	FileChmod
)

// ChangeDebouncer batches and debounces file change events
type ChangeDebouncer struct {
	events    map[string]*DebouncedEvent
	mutex     sync.Mutex
	delay     time.Duration
	batchSize int
}

// DebouncedEvent represents a debounced file change event
type DebouncedEvent struct {
	event     FileChangeEvent
	timer     *time.Timer
	callbacks []FileChangeCallback
}

// FileWatcherStats contains file watcher statistics
type FileWatcherStats struct {
	EventsReceived     int64
	EventsProcessed    int64
	CallbacksExecuted  int64
	WatchedFiles       int
	ActiveCallbacks    int
	DebounceQueueSize  int
	AverageProcessTime time.Duration
}

// NewFileWatcher creates a new optimized file watcher
func NewFileWatcher(config FileWatcherConfig) (*FileWatcher, error) {
	// Set reasonable defaults
	if config.DebounceDelay == 0 {
		config.DebounceDelay = 100 * time.Millisecond
	}
	if config.BatchSize == 0 {
		config.BatchSize = 10
	}
	if config.MaxCallbacks == 0 {
		config.MaxCallbacks = 100
	}
	if config.BufferSize == 0 {
		config.BufferSize = 1000
	}

	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, fmt.Errorf("failed to create fsnotify watcher: %w", err)
	}

	ctx, cancel := context.WithCancel(context.Background())

	fw := &FileWatcher{
		watcher:   watcher,
		callbacks: make(map[string][]FileChangeCallback),
		debouncer: NewChangeDebouncer(config.DebounceDelay, config.BatchSize),
		ctx:       ctx,
		cancel:    cancel,
		config:    config,
	}

	// Start event processing goroutine
	go fw.processEvents()

	return fw, nil
}

// WatchFile adds a file to the watch list with a callback
func (fw *FileWatcher) WatchFile(filename string, callback FileChangeCallback) error {
	fw.mutex.Lock()
	defer fw.mutex.Unlock()

	// Check callback limit
	if len(fw.callbacks[filename]) >= fw.config.MaxCallbacks {
		return fmt.Errorf("maximum callbacks reached for file %s", filename)
	}

	// Add callback
	fw.callbacks[filename] = append(fw.callbacks[filename], callback)

	// Add to fsnotify watcher if not already watched
	if len(fw.callbacks[filename]) == 1 {
		if err := fw.watcher.Add(filename); err != nil {
			// Remove callback if watch failed
			fw.callbacks[filename] = fw.callbacks[filename][:len(fw.callbacks[filename])-1]
			if len(fw.callbacks[filename]) == 0 {
				delete(fw.callbacks, filename)
			}
			return fmt.Errorf("failed to watch file %s: %w", filename, err)
		}

		// Watch parent directory if watching recursively
		if fw.config.WatchRecursive {
			dir := filepath.Dir(filename)
			if err := fw.watcher.Add(dir); err != nil {
				// Non-fatal error, continue
			}
		}
	}

	return nil
}

// WatchDirectory adds a directory to the watch list with a callback
func (fw *FileWatcher) WatchDirectory(dirname string, callback FileChangeCallback) error {
	fw.mutex.Lock()
	defer fw.mutex.Unlock()

	// Add callback
	fw.callbacks[dirname] = append(fw.callbacks[dirname], callback)

	// Add to fsnotify watcher if not already watched
	if len(fw.callbacks[dirname]) == 1 {
		if err := fw.watcher.Add(dirname); err != nil {
			// Remove callback if watch failed
			fw.callbacks[dirname] = fw.callbacks[dirname][:len(fw.callbacks[dirname])-1]
			if len(fw.callbacks[dirname]) == 0 {
				delete(fw.callbacks, dirname)
			}
			return fmt.Errorf("failed to watch directory %s: %w", dirname, err)
		}
	}

	return nil
}

// UnwatchFile removes a file from the watch list
func (fw *FileWatcher) UnwatchFile(filename string, callback FileChangeCallback) error {
	fw.mutex.Lock()
	defer fw.mutex.Unlock()

	callbacks, exists := fw.callbacks[filename]
	if !exists {
		return fmt.Errorf("file %s is not being watched", filename)
	}

	// Remove specific callback
	for i, cb := range callbacks {
		if fmt.Sprintf("%p", cb) == fmt.Sprintf("%p", callback) {
			fw.callbacks[filename] = append(callbacks[:i], callbacks[i+1:]...)
			break
		}
	}

	// Remove from fsnotify watcher if no more callbacks
	if len(fw.callbacks[filename]) == 0 {
		delete(fw.callbacks, filename)
		if err := fw.watcher.Remove(filename); err != nil {
			return fmt.Errorf("failed to unwatch file %s: %w", filename, err)
		}
	}

	return nil
}

// processEvents processes file system events from fsnotify
func (fw *FileWatcher) processEvents() {
	for {
		select {
		case event, ok := <-fw.watcher.Events:
			if !ok {
				return
			}

			atomic.AddInt64(&fw.eventsReceived, 1)

			// Skip ignored patterns
			if fw.shouldIgnore(event.Name) {
				continue
			}

			// Convert fsnotify event to our event type
			changeEvent := fw.convertEvent(event)

			// Get callbacks for this file
			fw.mutex.RLock()
			callbacks := make([]FileChangeCallback, len(fw.callbacks[event.Name]))
			copy(callbacks, fw.callbacks[event.Name])

			// Also check for directory callbacks
			dir := filepath.Dir(event.Name)
			if dirCallbacks, exists := fw.callbacks[dir]; exists {
				callbacks = append(callbacks, dirCallbacks...)
			}
			fw.mutex.RUnlock()

			if len(callbacks) > 0 {
				// Debounce the event
				fw.debouncer.AddEvent(changeEvent, callbacks)
				atomic.AddInt64(&fw.eventsProcessed, 1)
			}

		case err, ok := <-fw.watcher.Errors:
			if !ok {
				return
			}

			// Log error (in a real implementation, this would use proper logging)
			fmt.Printf("File watcher error: %v\n", err)

		case <-fw.ctx.Done():
			return
		}
	}
}

// convertEvent converts fsnotify.Event to FileChangeEvent
func (fw *FileWatcher) convertEvent(event fsnotify.Event) FileChangeEvent {
	var operation FileOperation

	switch {
	case event.Op&fsnotify.Create == fsnotify.Create:
		operation = FileCreated
	case event.Op&fsnotify.Write == fsnotify.Write:
		operation = FileModified
	case event.Op&fsnotify.Remove == fsnotify.Remove:
		operation = FileDeleted
	case event.Op&fsnotify.Rename == fsnotify.Rename:
		operation = FileRenamed
	case event.Op&fsnotify.Chmod == fsnotify.Chmod:
		operation = FileChmod
	default:
		operation = FileModified
	}

	// Get file info if possible
	var size int64
	var isDir bool
	if info, err := os.Stat(event.Name); err == nil {
		size = info.Size()
		isDir = info.IsDir()
	}

	return FileChangeEvent{
		Filename:  event.Name,
		Operation: operation,
		Timestamp: time.Now(),
		Size:      size,
		IsDir:     isDir,
	}
}

// shouldIgnore checks if a file should be ignored based on patterns
func (fw *FileWatcher) shouldIgnore(filename string) bool {
	for _, pattern := range fw.config.IgnorePatterns {
		if matched, _ := filepath.Match(pattern, filepath.Base(filename)); matched {
			return true
		}
	}
	return false
}

// GetStats returns comprehensive file watcher statistics
func (fw *FileWatcher) GetStats() FileWatcherStats {
	fw.mutex.RLock()
	watchedFiles := len(fw.callbacks)
	activeCallbacks := 0
	for _, callbacks := range fw.callbacks {
		activeCallbacks += len(callbacks)
	}
	fw.mutex.RUnlock()

	return FileWatcherStats{
		EventsReceived:     atomic.LoadInt64(&fw.eventsReceived),
		EventsProcessed:    atomic.LoadInt64(&fw.eventsProcessed),
		CallbacksExecuted:  atomic.LoadInt64(&fw.callbacksExecuted),
		WatchedFiles:       watchedFiles,
		ActiveCallbacks:    activeCallbacks,
		DebounceQueueSize:  fw.debouncer.GetQueueSize(),
		AverageProcessTime: 0, // Would be calculated from timing data
	}
}

// Shutdown gracefully shuts down the file watcher
func (fw *FileWatcher) Shutdown() error {
	fw.cancel()

	// Close fsnotify watcher
	if err := fw.watcher.Close(); err != nil {
		return fmt.Errorf("failed to close file watcher: %w", err)
	}

	// Shutdown debouncer
	fw.debouncer.Shutdown()

	return nil
}

// NewChangeDebouncer creates a new change debouncer
func NewChangeDebouncer(delay time.Duration, batchSize int) *ChangeDebouncer {
	return &ChangeDebouncer{
		events:    make(map[string]*DebouncedEvent),
		delay:     delay,
		batchSize: batchSize,
	}
}

// AddEvent adds an event to the debouncer
func (cd *ChangeDebouncer) AddEvent(event FileChangeEvent, callbacks []FileChangeCallback) {
	cd.mutex.Lock()
	defer cd.mutex.Unlock()

	key := event.Filename

	// Cancel existing timer if present
	if existing, exists := cd.events[key]; exists {
		existing.timer.Stop()
	}

	// Create new debounced event
	debouncedEvent := &DebouncedEvent{
		event:     event,
		callbacks: make([]FileChangeCallback, len(callbacks)),
	}
	copy(debouncedEvent.callbacks, callbacks)

	// Set timer to process event after delay
	debouncedEvent.timer = time.AfterFunc(cd.delay, func() {
		cd.processEvent(key, debouncedEvent)
	})

	cd.events[key] = debouncedEvent
}

// processEvent processes a debounced event
func (cd *ChangeDebouncer) processEvent(key string, debouncedEvent *DebouncedEvent) {
	cd.mutex.Lock()
	delete(cd.events, key)
	cd.mutex.Unlock()

	// Execute all callbacks for this event
	for _, callback := range debouncedEvent.callbacks {
		go func(cb FileChangeCallback) {
			defer func() {
				if r := recover(); r != nil {
					fmt.Printf("File change callback panicked: %v\n", r)
				}
			}()

			if err := cb(debouncedEvent.event); err != nil {
				fmt.Printf("File change callback error: %v\n", err)
			}
		}(callback)
	}
}

// GetQueueSize returns the current debounce queue size
func (cd *ChangeDebouncer) GetQueueSize() int {
	cd.mutex.Lock()
	defer cd.mutex.Unlock()
	return len(cd.events)
}

// Shutdown gracefully shuts down the debouncer
func (cd *ChangeDebouncer) Shutdown() {
	cd.mutex.Lock()
	defer cd.mutex.Unlock()

	// Cancel all pending timers
	for _, event := range cd.events {
		event.timer.Stop()
	}

	cd.events = make(map[string]*DebouncedEvent)
}

// String returns a string representation of the file operation
func (op FileOperation) String() string {
	switch op {
	case FileCreated:
		return "created"
	case FileModified:
		return "modified"
	case FileDeleted:
		return "deleted"
	case FileRenamed:
		return "renamed"
	case FileChmod:
		return "chmod"
	default:
		return "unknown"
	}
}
