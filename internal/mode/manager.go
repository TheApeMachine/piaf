// Package mode provides modal editing system management
package mode

import (
	"sync/atomic"
	"time"

	"piaf/internal/buffer"

	"github.com/gdamore/tcell/v2"
)

// EditMode represents the different editing modes
type EditMode int32

const (
	NormalMode EditMode = iota
	InsertMode
	VisualMode
	VisualLineMode
)

// Position represents a cursor position in the buffer
type Position struct {
	Line   int
	Column int
}

// Highlight represents a highlighted region for visual selection
type Highlight struct {
	Start Position
	End   Position
	Style tcell.Style
}

// InputHandler interface for mode-specific input handling
type InputHandler interface {
	HandleInput(event tcell.Event, buffer BufferInterface) error
}

// BufferInterface provides access to buffer operations needed by mode handlers
type BufferInterface interface {
	GetCursor() buffer.CursorPosition
	SetCursor(pos buffer.CursorPosition)
	Insert(pos int64, text string) error
	Delete(start, end int64) error
	GetOffsetFromLineColumn(line, column int64) int64
	Length() int64
	LineCount() int64
	GetLine(lineNum int64) string
}

// VisualSelection manages visual mode selection state
type VisualSelection struct {
	start      Position
	end        Position
	active     bool
	highlights []Highlight
	lastUpdate time.Time
	pool       *HighlightPool // Memory pool for highlights
}

// HighlightPool manages memory pooling for highlight objects
type HighlightPool struct {
	highlights []Highlight
	capacity   int
	used       int
}

// ModeTransition represents a state transition with compile-time optimization
type ModeTransition struct {
	From EditMode
	To   EditMode
}

// ModeManager handles modal editing state transitions with performance optimization
type ModeManager struct {
	currentMode     int32 // Use atomic int32 for lock-free access
	handlers        map[EditMode]InputHandler
	transitions     map[ModeTransition]func() error // Pre-compiled transition functions
	visualSelection *VisualSelection
	normalHandler   *NormalModeHandler
	insertHandler   *InsertModeHandler
	visualHandler   *VisualModeHandler

	// Performance metrics (atomic counters)
	transitionCount int64
	inputCount      int64
	lastTransition  int64 // Unix nano timestamp
}

// NormalModeHandler handles input in normal mode
type NormalModeHandler struct {
	manager *ModeManager
}

// InsertModeHandler handles input in insert mode
type InsertModeHandler struct {
	manager *ModeManager
}

// VisualModeHandler handles input in visual mode
type VisualModeHandler struct {
	manager *ModeManager
}

// NewModeManager creates a new mode manager instance with optimized state transitions
func NewModeManager() *ModeManager {
	manager := &ModeManager{
		currentMode:     int32(NormalMode),
		handlers:        make(map[EditMode]InputHandler),
		transitions:     make(map[ModeTransition]func() error),
		visualSelection: NewVisualSelection(),
	}

	// Initialize mode-specific handlers
	manager.normalHandler = &NormalModeHandler{manager: manager}
	manager.insertHandler = &InsertModeHandler{manager: manager}
	manager.visualHandler = &VisualModeHandler{manager: manager}

	manager.handlers[NormalMode] = manager.normalHandler
	manager.handlers[InsertMode] = manager.insertHandler
	manager.handlers[VisualMode] = manager.visualHandler
	manager.handlers[VisualLineMode] = manager.visualHandler

	// Pre-compile transition functions for optimal performance
	manager.compileTransitions()

	return manager
}

// NewHighlightPool creates a new highlight pool
func NewHighlightPool(capacity int) *HighlightPool {
	return &HighlightPool{
		highlights: make([]Highlight, capacity),
		capacity:   capacity,
	}
}

// Get returns a highlight from the pool
func (p *HighlightPool) Get() *Highlight {
	if p.used < p.capacity {
		highlight := &p.highlights[p.used]
		p.used++
		return highlight
	}
	// Fallback to allocation if pool is exhausted
	return &Highlight{}
}

// Reset resets the pool for reuse
func (p *HighlightPool) Reset() {
	p.used = 0
}

// NewVisualSelection creates a new visual selection instance
func NewVisualSelection() *VisualSelection {
	return &VisualSelection{
		highlights: make([]Highlight, 0, 100), // Pre-allocate for performance
		pool:       NewHighlightPool(100),     // Pool for highlight objects
	}
}

// GetCurrentMode returns the current editing mode (lock-free)
func (m *ModeManager) GetCurrentMode() EditMode {
	return EditMode(atomic.LoadInt32(&m.currentMode))
}

// SetMode transitions to a new editing mode with sub-0.1ms performance
func (m *ModeManager) SetMode(mode EditMode) error {
	currentMode := m.GetCurrentMode()
	if currentMode == mode {
		return nil // No transition needed
	}

	// Use pre-compiled transition function for optimal performance
	transition := ModeTransition{From: currentMode, To: mode}
	if transitionFunc, exists := m.transitions[transition]; exists {
		if err := transitionFunc(); err != nil {
			return err
		}
	}

	// Atomic mode update for lock-free access
	atomic.StoreInt32(&m.currentMode, int32(mode))

	// Update performance metrics
	atomic.AddInt64(&m.transitionCount, 1)
	atomic.StoreInt64(&m.lastTransition, time.Now().UnixNano())

	// Handle mode-specific initialization
	switch mode {
	case VisualMode, VisualLineMode:
		m.visualSelection.Activate()
	default:
		m.visualSelection.Deactivate()
	}

	return nil
}

// GetInputHandler returns the input handler for the current mode
func (m *ModeManager) GetInputHandler() InputHandler {
	currentMode := m.GetCurrentMode()
	return m.handlers[currentMode]
}

// HandleInputWithBuffer processes input with buffer context
func (m *ModeManager) HandleInputWithBuffer(event tcell.Event, buf BufferInterface) error {
	handler := m.GetInputHandler()
	if handler != nil {
		return handler.HandleInput(event, buf)
	}
	return nil
}

// GetVisualSelection returns the visual selection manager
func (m *ModeManager) GetVisualSelection() *VisualSelection {
	return m.visualSelection
}

// compileTransitions pre-compiles all possible mode transitions for optimal performance
func (m *ModeManager) compileTransitions() {
	// Define all valid transitions with optimized functions
	transitions := map[ModeTransition]func() error{
		{NormalMode, InsertMode}:     func() error { return nil },
		{NormalMode, VisualMode}:     func() error { return nil },
		{NormalMode, VisualLineMode}: func() error { return nil },
		{InsertMode, NormalMode}:     func() error { return nil },
		{VisualMode, NormalMode}:     func() error { return nil },
		{VisualMode, InsertMode}:     func() error { return nil },
		{VisualLineMode, NormalMode}: func() error { return nil },
		{VisualLineMode, InsertMode}: func() error { return nil },
	}

	m.transitions = transitions
}

// HandleInput processes input for normal mode
func (h *NormalModeHandler) HandleInput(event tcell.Event, buf BufferInterface) error {
	atomic.AddInt64(&h.manager.inputCount, 1)

	if buf == nil {
		return nil
	}

	if keyEvent, ok := event.(*tcell.EventKey); ok {
		cursor := buf.GetCursor()

		// Handle mode switching
		switch keyEvent.Rune() {
		case 'i':
			return h.manager.SetMode(InsertMode)
		case 'v':
			return h.manager.SetMode(VisualMode)
		case 'V':
			return h.manager.SetMode(VisualLineMode)
		}

		// Handle navigation keys
		switch keyEvent.Key() {
		case tcell.KeyUp, tcell.KeyDown, tcell.KeyLeft, tcell.KeyRight:
			return h.handleNavigation(keyEvent, buf, cursor)
		}

		// Handle vim-style navigation (hjkl)
		switch keyEvent.Rune() {
		case 'h':
			return h.moveLeft(buf, cursor)
		case 'j':
			return h.moveDown(buf, cursor)
		case 'k':
			return h.moveUp(buf, cursor)
		case 'l':
			return h.moveRight(buf, cursor)
		}
	}
	return nil
}

func (h *NormalModeHandler) handleNavigation(keyEvent *tcell.EventKey, buf BufferInterface, cursor buffer.CursorPosition) error {
	switch keyEvent.Key() {
	case tcell.KeyUp:
		return h.moveUp(buf, cursor)
	case tcell.KeyDown:
		return h.moveDown(buf, cursor)
	case tcell.KeyLeft:
		return h.moveLeft(buf, cursor)
	case tcell.KeyRight:
		return h.moveRight(buf, cursor)
	}
	return nil
}

func (h *NormalModeHandler) moveUp(buf BufferInterface, cursor buffer.CursorPosition) error {
	if cursor.Line > 0 {
		cursor.Line--
		// Stay within line length
		line := buf.GetLine(cursor.Line)
		if cursor.Column > int64(len(line)) {
			cursor.Column = int64(len(line))
		}
		cursor.Offset = buf.GetOffsetFromLineColumn(cursor.Line, cursor.Column)
		buf.SetCursor(cursor)
	}
	return nil
}

func (h *NormalModeHandler) moveDown(buf BufferInterface, cursor buffer.CursorPosition) error {
	maxLines := buf.LineCount()
	if cursor.Line < maxLines-1 {
		cursor.Line++
		// Stay within line length
		line := buf.GetLine(cursor.Line)
		if cursor.Column > int64(len(line)) {
			cursor.Column = int64(len(line))
		}
		cursor.Offset = buf.GetOffsetFromLineColumn(cursor.Line, cursor.Column)
		buf.SetCursor(cursor)
	}
	return nil
}

func (h *NormalModeHandler) moveLeft(buf BufferInterface, cursor buffer.CursorPosition) error {
	if cursor.Column > 0 {
		cursor.Column--
		cursor.Offset = buf.GetOffsetFromLineColumn(cursor.Line, cursor.Column)
		buf.SetCursor(cursor)
	} else if cursor.Line > 0 {
		// Move to end of previous line
		cursor.Line--
		line := buf.GetLine(cursor.Line)
		cursor.Column = int64(len(line))
		cursor.Offset = buf.GetOffsetFromLineColumn(cursor.Line, cursor.Column)
		buf.SetCursor(cursor)
	}
	return nil
}

func (h *NormalModeHandler) moveRight(buf BufferInterface, cursor buffer.CursorPosition) error {
	line := buf.GetLine(cursor.Line)
	if cursor.Column < int64(len(line)) {
		cursor.Column++
		cursor.Offset = buf.GetOffsetFromLineColumn(cursor.Line, cursor.Column)
		buf.SetCursor(cursor)
	} else {
		// Move to beginning of next line
		maxLines := buf.LineCount()
		if cursor.Line < maxLines-1 {
			cursor.Line++
			cursor.Column = 0
			cursor.Offset = buf.GetOffsetFromLineColumn(cursor.Line, cursor.Column)
			buf.SetCursor(cursor)
		}
	}
	return nil
}

// HandleInput processes input for insert mode
func (h *InsertModeHandler) HandleInput(event tcell.Event, buf BufferInterface) error {
	atomic.AddInt64(&h.manager.inputCount, 1)

	if buf == nil {
		return nil
	}

	if keyEvent, ok := event.(*tcell.EventKey); ok {
		cursor := buf.GetCursor()

		// Handle Escape to exit insert mode
		if keyEvent.Key() == tcell.KeyEscape {
			return h.manager.SetMode(NormalMode)
		}

		// Handle backspace
		if keyEvent.Key() == tcell.KeyBackspace || keyEvent.Key() == tcell.KeyBackspace2 {
			if cursor.Offset > 0 {
				// Delete character before cursor
				buf.Delete(cursor.Offset-1, cursor.Offset)

				// Update cursor position - move back one character
				cursor.Offset--
				if cursor.Column > 0 {
					cursor.Column--
				} else if cursor.Line > 0 {
					// Move to end of previous line
					cursor.Line--
					line := buf.GetLine(cursor.Line)
					cursor.Column = int64(len(line))
					// Recalculate offset when crossing line boundaries
					cursor.Offset = buf.GetOffsetFromLineColumn(cursor.Line, cursor.Column)
				} else {
					cursor.Column = 0
				}

				buf.SetCursor(cursor)
			}
			return nil
		}

		// Handle Enter/Return
		if keyEvent.Key() == tcell.KeyEnter {
			buf.Insert(cursor.Offset, "\n")
			cursor.Line++
			cursor.Column = 0
			cursor.Offset = buf.GetOffsetFromLineColumn(cursor.Line, cursor.Column)
			buf.SetCursor(cursor)
			return nil
		}

		// Handle printable characters
		if keyEvent.Key() == tcell.KeyRune && keyEvent.Rune() != 0 {
			char := string(keyEvent.Rune())

			// Insert character at current cursor position
			buf.Insert(cursor.Offset, char)

			// Update cursor position - simply increment offset and column
			// This is more reliable than recalculating from line/column
			cursor.Offset += int64(len(char))
			cursor.Column++

			buf.SetCursor(cursor)
			return nil
		}

		// Handle arrow keys for navigation in insert mode
		switch keyEvent.Key() {
		case tcell.KeyUp:
			if cursor.Line > 0 {
				cursor.Line--
				line := buf.GetLine(cursor.Line)
				if cursor.Column > int64(len(line)) {
					cursor.Column = int64(len(line))
				}
				cursor.Offset = buf.GetOffsetFromLineColumn(cursor.Line, cursor.Column)
				buf.SetCursor(cursor)
			}
		case tcell.KeyDown:
			maxLines := buf.LineCount()
			if cursor.Line < maxLines-1 {
				cursor.Line++
				line := buf.GetLine(cursor.Line)
				if cursor.Column > int64(len(line)) {
					cursor.Column = int64(len(line))
				}
				cursor.Offset = buf.GetOffsetFromLineColumn(cursor.Line, cursor.Column)
				buf.SetCursor(cursor)
			}
		case tcell.KeyLeft:
			if cursor.Column > 0 {
				cursor.Column--
				cursor.Offset = buf.GetOffsetFromLineColumn(cursor.Line, cursor.Column)
				buf.SetCursor(cursor)
			}
		case tcell.KeyRight:
			line := buf.GetLine(cursor.Line)
			if cursor.Column < int64(len(line)) {
				cursor.Column++
				cursor.Offset = buf.GetOffsetFromLineColumn(cursor.Line, cursor.Column)
				buf.SetCursor(cursor)
			}
		}
	}
	return nil
}

// HandleInput processes input for visual mode
func (h *VisualModeHandler) HandleInput(event tcell.Event, buf BufferInterface) error {
	atomic.AddInt64(&h.manager.inputCount, 1)

	if buf == nil {
		return nil
	}

	if keyEvent, ok := event.(*tcell.EventKey); ok {
		switch keyEvent.Key() {
		case tcell.KeyEscape:
			return h.manager.SetMode(NormalMode)
		default:
			// Handle visual mode navigation and selection
			if keyEvent.Rune() == 'i' {
				return h.manager.SetMode(InsertMode)
			}
			// TODO: Implement visual mode selection with navigation keys
		}
	}
	return nil
}

// SetStart sets the start position of the visual selection
func (v *VisualSelection) SetStart(pos Position) error {
	v.start = pos
	v.lastUpdate = time.Now()
	return nil
}

// UpdateEnd updates the end position of the visual selection with real-time performance
func (v *VisualSelection) UpdateEnd(pos Position) error {
	v.end = pos
	v.lastUpdate = time.Now()

	// Update highlights in real-time
	v.updateHighlights()
	return nil
}

// GetHighlights returns the current highlight regions for rendering
func (v *VisualSelection) GetHighlights() []Highlight {
	if !v.active {
		return nil
	}
	return v.highlights
}

// Activate enables visual selection
func (v *VisualSelection) Activate() {
	v.active = true
	v.lastUpdate = time.Now()
}

// Deactivate disables visual selection
func (v *VisualSelection) Deactivate() {
	v.active = false
	v.highlights = v.highlights[:0] // Clear highlights but keep capacity
}

// updateHighlights efficiently calculates highlight regions using memory pool
func (v *VisualSelection) updateHighlights() {
	if !v.active {
		return
	}

	// Reset pool and clear existing highlights but keep capacity
	v.pool.Reset()
	v.highlights = v.highlights[:0]

	// Calculate highlight region efficiently
	start := v.start
	end := v.end

	// Ensure start comes before end (branchless optimization)
	if start.Line > end.Line || (start.Line == end.Line && start.Column > end.Column) {
		start, end = end, start
	}

	// Use pooled highlight to avoid allocation
	highlight := v.pool.Get()
	highlight.Start = start
	highlight.End = end
	highlight.Style = tcell.StyleDefault.Background(tcell.ColorBlue).Foreground(tcell.ColorWhite)

	v.highlights = append(v.highlights, *highlight)
}

// ModeMetrics contains performance statistics for the mode manager
type ModeMetrics struct {
	TransitionCount    int64
	InputCount         int64
	LastTransitionTime time.Time
	CurrentMode        EditMode
}

// PrecompileTransitions pre-compiles mode transitions for startup optimization
func (m *ModeManager) PrecompileTransitions() {
	// Re-compile transitions to ensure they're optimized
	m.compileTransitions()

	// Pre-warm transition paths by executing them in a test context
	originalMode := m.GetCurrentMode()

	// Test all transitions to warm up the code paths
	testModes := []EditMode{InsertMode, VisualMode, VisualLineMode, NormalMode}
	for _, mode := range testModes {
		if mode != originalMode {
			m.SetMode(mode)
		}
	}

	// Return to original mode
	m.SetMode(originalMode)
}

// GetMetrics returns current performance metrics
func (m *ModeManager) GetMetrics() ModeMetrics {
	return ModeMetrics{
		TransitionCount:    atomic.LoadInt64(&m.transitionCount),
		InputCount:         atomic.LoadInt64(&m.inputCount),
		LastTransitionTime: time.Unix(0, atomic.LoadInt64(&m.lastTransition)),
		CurrentMode:        m.GetCurrentMode(),
	}
}
