// Package buffer provides high-performance text buffer management using rope data structures
package buffer

import (
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"time"
)

// BufferID represents a unique buffer identifier
type BufferID string

// CursorPosition represents a cursor position in the buffer
type CursorPosition struct {
	Line   int64
	Column int64
	Offset int64
}

// Buffer represents a text buffer with rope-based storage and undo system
type Buffer struct {
	id       BufferID
	rope     *Rope
	filename string
	dirty    bool
	created  time.Time
	modified time.Time
	cursor   CursorPosition
	marks    map[rune]CursorPosition
	mutex    sync.RWMutex

	// Undo/redo system
	undoTree *UndoTree

	// Lazy loading support
	lazyLoader *LazyBuffer

	// Performance metrics
	insertCount int64
	deleteCount int64
	readCount   int64
}

// NewBuffer creates a new buffer instance
func NewBuffer() *Buffer {
	rope := NewRope("")
	return &Buffer{
		id:       BufferID(fmt.Sprintf("buffer_%d", time.Now().UnixNano())),
		rope:     rope,
		created:  time.Now(),
		modified: time.Now(),
		marks:    make(map[rune]CursorPosition),
		undoTree: NewUndoTree(rope),
	}
}

// NewBufferFromFile creates a buffer from a file
func NewBufferFromFile(filename string) (*Buffer, error) {
	content, err := os.ReadFile(filename)
	if err != nil {
		return nil, fmt.Errorf("failed to read file %s: %w", filename, err)
	}

	rope := NewRope(string(content))
	buffer := &Buffer{
		id:       BufferID(fmt.Sprintf("buffer_%s_%d", filename, time.Now().UnixNano())),
		rope:     rope,
		filename: filename,
		created:  time.Now(),
		modified: time.Now(),
		marks:    make(map[rune]CursorPosition),
		undoTree: NewUndoTree(rope),
	}

	return buffer, nil
}

// ID returns the buffer ID
func (b *Buffer) ID() BufferID {
	b.mutex.RLock()
	defer b.mutex.RUnlock()
	return b.id
}

// Length returns the total length of the buffer
func (b *Buffer) Length() int64 {
	b.mutex.RLock()
	defer b.mutex.RUnlock()

	// Handle lazy loading if present
	if b.lazyLoader != nil && !b.lazyLoader.IsLoaded() {
		// Return file size for lazy buffers
		return b.lazyLoader.fileSize
	}

	return b.rope.Length()
}

// Insert inserts text at the specified position with undo tracking
func (b *Buffer) Insert(pos int64, text string) error {
	b.mutex.Lock()
	defer b.mutex.Unlock()

	// Get undo operation from pool (reuse)
	undoOpPtr := b.undoTree.pool.getOperation()
	undoOp := *undoOpPtr
	undoOp.Type = UndoInsert
	undoOp.Position = pos
	undoOp.Content = text
	undoOp.Length = int64(len(text))
	undoOp.Timestamp = time.Now()

	// Perform the operation
	newRope := b.rope.Insert(pos, text)
	b.rope = newRope
	b.dirty = true
	b.modified = time.Now()

	// Add to undo tree (takes operation by value)
	b.undoTree.AddOperation(undoOp, newRope)

	// Return operation pointer to pool after copying
	b.undoTree.pool.putOperation(undoOpPtr)

	// Update metrics
	atomic.AddInt64(&b.insertCount, 1)

	return nil
}

// Delete removes text from start to end position with undo tracking
func (b *Buffer) Delete(start, end int64) error {
	b.mutex.Lock()
	defer b.mutex.Unlock()

	// Get the content being deleted for undo
	deletedContent := b.rope.Slice(start, end)

	// Get undo operation from pool (reuse)
	undoOpPtr := b.undoTree.pool.getOperation()
	undoOp := *undoOpPtr
	undoOp.Type = UndoDelete
	undoOp.Position = start
	undoOp.Content = deletedContent
	undoOp.Length = end - start
	undoOp.Timestamp = time.Now()

	// Perform the operation
	newRope := b.rope.Delete(start, end)
	b.rope = newRope
	b.dirty = true
	b.modified = time.Now()

	// Add to undo tree (takes operation by value)
	b.undoTree.AddOperation(undoOp, newRope)

	// Return operation pointer to pool after copying
	b.undoTree.pool.putOperation(undoOpPtr)

	// Update metrics
	atomic.AddInt64(&b.deleteCount, 1)

	return nil
}

// GetText returns the text content from start to end position
func (b *Buffer) GetText(start, end int64) string {
	b.mutex.RLock()
	defer b.mutex.RUnlock()

	// Handle lazy loading if present
	if b.lazyLoader != nil && !b.lazyLoader.IsLoaded() {
		content, err := b.lazyLoader.GetContent(start, end)
		if err != nil {
			// Fallback to loading full content
			if loadErr := b.lazyLoader.LoadFull(); loadErr != nil {
				// Return empty string if both lazy and full loading fail
				return ""
			}
		} else {
			// Update metrics
			atomic.AddInt64(&b.readCount, 1)
			return content
		}
	}

	if start < 0 {
		start = 0
	}
	if end > b.rope.Length() {
		end = b.rope.Length()
	}

	// Update metrics
	atomic.AddInt64(&b.readCount, 1)

	return b.rope.Slice(start, end)
}

// GetAllText returns the entire buffer content
func (b *Buffer) GetAllText() string {
	b.mutex.RLock()
	defer b.mutex.RUnlock()

	// Handle lazy loading if present
	if b.lazyLoader != nil && !b.lazyLoader.IsLoaded() {
		// Force full loading for GetAllText
		if err := b.lazyLoader.LoadFull(); err != nil {
			// Return empty string if loading fails
			return ""
		}
	}

	// Update metrics
	atomic.AddInt64(&b.readCount, 1)

	return b.rope.String()
}

// IsDirty returns whether the buffer has unsaved changes
func (b *Buffer) IsDirty() bool {
	b.mutex.RLock()
	defer b.mutex.RUnlock()
	return b.dirty
}

// Filename returns the buffer's filename
func (b *Buffer) Filename() string {
	b.mutex.RLock()
	defer b.mutex.RUnlock()
	return b.filename
}

// SetFilename sets the buffer's filename
func (b *Buffer) SetFilename(filename string) {
	b.mutex.Lock()
	defer b.mutex.Unlock()
	b.filename = filename
}

// Save saves the buffer to its associated file
func (b *Buffer) Save() error {
	b.mutex.Lock()
	defer b.mutex.Unlock()

	if b.filename == "" {
		return fmt.Errorf("no filename set for buffer")
	}

	content := b.rope.String()
	err := os.WriteFile(b.filename, []byte(content), 0644)
	if err != nil {
		return fmt.Errorf("failed to save file %s: %w", b.filename, err)
	}

	b.dirty = false
	return nil
}

// SaveAs saves the buffer to a new file
func (b *Buffer) SaveAs(filename string) error {
	b.mutex.Lock()
	defer b.mutex.Unlock()

	content := b.rope.String()
	err := os.WriteFile(filename, []byte(content), 0644)
	if err != nil {
		return fmt.Errorf("failed to save file %s: %w", filename, err)
	}

	b.filename = filename
	b.dirty = false
	return nil
}

// GetCursor returns the current cursor position
func (b *Buffer) GetCursor() CursorPosition {
	b.mutex.RLock()
	defer b.mutex.RUnlock()
	return b.cursor
}

// SetCursor sets the cursor position
func (b *Buffer) SetCursor(pos CursorPosition) {
	b.mutex.Lock()
	defer b.mutex.Unlock()
	b.cursor = pos
}

// SetMark sets a mark at the current cursor position
func (b *Buffer) SetMark(mark rune, pos CursorPosition) {
	b.mutex.Lock()
	defer b.mutex.Unlock()
	b.marks[mark] = pos
}

// GetMark returns the position of a mark
func (b *Buffer) GetMark(mark rune) (CursorPosition, bool) {
	b.mutex.RLock()
	defer b.mutex.RUnlock()
	pos, exists := b.marks[mark]
	return pos, exists
}

// UpdateCursorFromOffset updates cursor position based on byte offset
func (b *Buffer) UpdateCursorFromOffset(offset int64) {
	b.mutex.Lock()
	defer b.mutex.Unlock()

	if offset < 0 {
		offset = 0
	}
	if offset > b.rope.Length() {
		offset = b.rope.Length()
	}

	// Calculate line and column from offset
	line, column := b.calculateLineColumn(offset)

	b.cursor = CursorPosition{
		Line:   line,
		Column: column,
		Offset: offset,
	}
}

// calculateLineColumn efficiently calculates line and column from offset
func (b *Buffer) calculateLineColumn(offset int64) (int64, int64) {
	if offset == 0 {
		return 0, 0
	}

	// Get text up to offset for line counting
	text := b.rope.Slice(0, offset)

	var line, column int64
	for i, char := range text {
		if char == '\n' {
			line++
			column = 0
		} else {
			column++
		}

		if int64(i) >= offset-1 {
			break
		}
	}

	return line, column
}

// GetOffsetFromLineColumn converts line/column to offset
func (b *Buffer) GetOffsetFromLineColumn(line, column int64) int64 {
	b.mutex.RLock()
	defer b.mutex.RUnlock()

	if line < 0 {
		return 0
	}

	var currentLine, offset int64
	text := b.rope.String()

	for i, char := range text {
		if currentLine == line {
			if column <= 0 {
				return offset
			}
			column--
		}

		offset = int64(i + 1)
		if char == '\n' {
			currentLine++
			if currentLine > line {
				return offset - 1 // Return position before newline
			}
		}
	}

	return offset
}

// GetLineCount returns the total number of lines in the buffer
func (b *Buffer) GetLineCount() int64 {
	b.mutex.RLock()
	defer b.mutex.RUnlock()

	text := b.rope.String()
	var lines int64 = 1 // At least one line

	for _, char := range text {
		if char == '\n' {
			lines++
		}
	}

	return lines
}

// LineCount returns the total number of lines in the buffer (alias for GetLineCount)
func (b *Buffer) LineCount() int64 {
	return b.GetLineCount()
}

// GetLine returns the content of a specific line
func (b *Buffer) GetLine(lineNum int64) string {
	b.mutex.RLock()
	defer b.mutex.RUnlock()

	if lineNum < 0 {
		return ""
	}

	// Handle nil rope (shouldn't happen, but be defensive)
	if b.rope == nil {
		return ""
	}

	text := b.rope.String()

	// Handle empty buffer - return empty string for any line number > 0
	if len(text) == 0 {
		if lineNum == 0 {
			return ""
		}
		return ""
	}

	var currentLine int64
	lineStart := 0

	// Find the start of the target line
	for i, char := range text {
		if currentLine == lineNum {
			lineStart = i
			break
		}
		if char == '\n' {
			currentLine++
			if currentLine == lineNum {
				lineStart = i + 1
				break
			}
		}
	}

	// If we didn't find the line, return empty
	if currentLine != lineNum {
		return ""
	}

	// Find the end of the line
	lineEnd := len(text)
	for i := lineStart; i < len(text); i++ {
		if text[i] == '\n' {
			lineEnd = i
			break
		}
	}

	return text[lineStart:lineEnd]
}

// Undo performs undo operation with O(1) complexity
func (b *Buffer) Undo() bool {
	b.mutex.Lock()
	defer b.mutex.Unlock()

	if newRope, success := b.undoTree.Undo(); success {
		b.rope = newRope
		b.dirty = true
		b.modified = time.Now()
		return true
	}
	return false
}

// Redo performs redo operation with O(1) complexity
func (b *Buffer) Redo() bool {
	b.mutex.Lock()
	defer b.mutex.Unlock()

	if newRope, success := b.undoTree.Redo(); success {
		b.rope = newRope
		b.dirty = true
		b.modified = time.Now()
		return true
	}
	return false
}

// CanUndo returns true if undo is possible
func (b *Buffer) CanUndo() bool {
	b.mutex.RLock()
	defer b.mutex.RUnlock()
	return b.undoTree.CanUndo()
}

// CanRedo returns true if redo is possible
func (b *Buffer) CanRedo() bool {
	b.mutex.RLock()
	defer b.mutex.RUnlock()
	return b.undoTree.CanRedo()
}

// GetUndoStats returns undo system statistics
func (b *Buffer) GetUndoStats() UndoTreeStats {
	b.mutex.RLock()
	defer b.mutex.RUnlock()
	return b.undoTree.GetStats()
}

// SetMaxUndoHistory sets the maximum undo history size
func (b *Buffer) SetMaxUndoHistory(maxHistory int) {
	b.mutex.Lock()
	defer b.mutex.Unlock()
	b.undoTree.SetMaxHistory(maxHistory)
}

// ClearUndoHistory clears the undo history
func (b *Buffer) ClearUndoHistory() {
	b.mutex.Lock()
	defer b.mutex.Unlock()
	b.undoTree.Clear(b.rope)
}

// GetMetrics returns buffer performance metrics
func (b *Buffer) GetMetrics() BufferMetrics {
	undoStats := b.GetUndoStats()
	return BufferMetrics{
		InsertCount: atomic.LoadInt64(&b.insertCount),
		DeleteCount: atomic.LoadInt64(&b.deleteCount),
		ReadCount:   atomic.LoadInt64(&b.readCount),
		UndoCount:   undoStats.UndoCount,
		RedoCount:   undoStats.RedoCount,
		UndoDepth:   undoStats.CurrentDepth,
		CanUndo:     undoStats.CanUndo,
		CanRedo:     undoStats.CanRedo,
	}
}

// BufferMetrics contains buffer performance statistics
type BufferMetrics struct {
	InsertCount int64
	DeleteCount int64
	ReadCount   int64
	UndoCount   int64
	RedoCount   int64
	UndoDepth   int
	CanUndo     bool
	CanRedo     bool
}

// LoadContent loads content into the buffer, replacing existing content
func (b *Buffer) LoadContent(content string) error {
	b.mutex.Lock()
	defer b.mutex.Unlock()

	// Create new rope with content
	b.rope = NewRope(content)
	b.dirty = true
	b.modified = time.Now()

	// Reset undo tree with new content
	b.undoTree = NewUndoTree(b.rope)

	// Reset cursor to beginning
	b.cursor = CursorPosition{Line: 0, Column: 0, Offset: 0}

	return nil
}

// LoadFromFile loads content from a file into the buffer
func (b *Buffer) LoadFromFile(filename string) error {
	content, err := os.ReadFile(filename)
	if err != nil {
		return fmt.Errorf("failed to read file %s: %w", filename, err)
	}

	b.mutex.Lock()
	defer b.mutex.Unlock()

	// Load content and set filename
	b.rope = NewRope(string(content))
	b.filename = filename
	b.dirty = false // File just loaded, not dirty
	b.modified = time.Now()

	// Reset undo tree with new content
	b.undoTree = NewUndoTree(b.rope)

	// Reset cursor to beginning
	b.cursor = CursorPosition{Line: 0, Column: 0, Offset: 0}

	return nil
}

// SaveToFile saves the buffer content to a specific file
func (b *Buffer) SaveToFile(filename string) error {
	b.mutex.Lock()
	defer b.mutex.Unlock()

	content := b.rope.String()
	err := os.WriteFile(filename, []byte(content), 0644)
	if err != nil {
		return fmt.Errorf("failed to save file %s: %w", filename, err)
	}

	// Update filename if different and mark as clean
	b.filename = filename
	b.dirty = false

	return nil
}

// Slice returns a substring from the buffer (alias for GetText)
func (b *Buffer) Slice(start, end int64) string {
	return b.GetText(start, end)
}
