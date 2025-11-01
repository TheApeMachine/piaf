// Package render provides terminal and GPU-accelerated rendering
package render

import (
	"fmt"
	"piaf/internal/buffer"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gdamore/tcell/v2"
)

// Viewport represents the visible area of the buffer
type Viewport struct {
	StartLine   int64 // First visible line (0-based)
	EndLine     int64 // Last visible line (0-based)
	StartColumn int64 // First visible column (0-based)
	EndColumn   int64 // Last visible column (0-based)
	Width       int   // Terminal width
	Height      int   // Terminal height
}

// Rect represents a rectangular area for dirty tracking
type Rect struct {
	X, Y, Width, Height int
}

// CellData represents the content of a terminal cell
type CellData struct {
	Rune  rune
	Style tcell.Style
}

// RenderBuffer represents a screen buffer for double buffering
type RenderBuffer struct {
	cells  [][]CellData // 2D array of terminal cells
	width  int
	height int
	dirty  [][]bool // Dirty tracking per cell
}

// GPURenderer interface for optional GPU acceleration
type GPURenderer interface {
	RenderText(text []rune, style tcell.Style, pos Position) error
	Present() error
	IsAvailable() bool
	Initialize() error
	GetStats() GPUStats
	GetMemoryUsage() MemoryUsage
	Shutdown() error
}

// Position represents a screen position
type Position struct {
	X, Y int
}

// GPUStats tracks GPU rendering performance (imported from gpu.go)
type GPUStats struct {
	GlyphCacheHits   int64
	GlyphCacheMisses int64
	TextureUploads   int64
	RenderCalls      int64
	GPUMemoryUsed    int64 // Bytes
}

// MemoryUsage tracks different types of GPU memory usage (imported from gpu.go)
type MemoryUsage struct {
	GlyphCacheMemory   int64 // Atomic counter for glyph cache memory
	VertexBufferMemory int64 // Atomic counter for vertex buffer memory
	TextureMemory      int64 // Atomic counter for texture memory
	TotalMemory        int64 // Atomic counter for total GPU memory
}

// RenderStats tracks rendering performance metrics
type RenderStats struct {
	FrameCount       int64         // Total frames rendered
	LastFrameTime    time.Duration // Time to render last frame
	AverageFrameTime time.Duration // Average frame time
	DirtyRectCount   int64         // Number of dirty rectangles
	ViewportMisses   int64         // Viewport cache misses
}

// Renderer manages display output with optional GPU acceleration
type Renderer struct {
	screen      tcell.Screen
	gpu         GPURenderer         // Optional GPU acceleration
	gpuManager  *GPURendererManager // Manages GPU fallback logic
	viewport    Viewport
	dirtyRects  []Rect
	frontBuffer *RenderBuffer
	backBuffer  *RenderBuffer
	bufferMutex sync.RWMutex
	stats       RenderStats
	initialized bool

	// Performance optimization pools
	rectPool   sync.Pool
	cellPool   sync.Pool
	bufferPool sync.Pool // Pool for render buffers

	// Configuration
	enableGPU     bool
	maxDirtyRects int
	hybridMode    bool // Use both GPU and terminal rendering

	// Atomic counters for performance tracking
	frameCounter int64
	renderTime   int64 // Nanoseconds

	// Cache for frequently used styles to avoid allocations
	styleCache map[tcell.Style]tcell.Style
	styleMutex sync.RWMutex

	// GPU performance thresholds
	gpuThreshold int // Minimum characters to use GPU rendering
}

// NewRenderer creates a new renderer instance with performance optimizations
func NewRenderer() *Renderer {
	r := &Renderer{
		maxDirtyRects: 100,                                   // Limit dirty rectangles for performance
		enableGPU:     false,                                 // Default to terminal rendering
		hybridMode:    true,                                  // Enable hybrid GPU/terminal rendering
		gpuThreshold:  50,                                    // Use GPU for 50+ characters
		styleCache:    make(map[tcell.Style]tcell.Style, 64), // Pre-allocate style cache
		rectPool: sync.Pool{
			New: func() any {
				return make([]Rect, 0, 10)
			},
		},
		cellPool: sync.Pool{
			New: func() any {
				return make([]CellData, 0, 100)
			},
		},
		bufferPool: sync.Pool{
			New: func() any {
				return &RenderBuffer{}
			},
		},
	}

	// Initialize GPU renderer manager
	r.gpuManager = NewGPURendererManager()

	return r
}

// Initialize sets up the renderer with the terminal screen
func (r *Renderer) Initialize(screen tcell.Screen) error {
	if r.initialized {
		return fmt.Errorf("renderer already initialized")
	}

	r.screen = screen

	// Get initial screen dimensions
	width, height := screen.Size()
	r.viewport.Width = width
	r.viewport.Height = height
	r.viewport.StartLine = 0   // Start from first line
	r.viewport.StartColumn = 0 // Start from first column
	r.viewport.EndColumn = int64(width - 1)
	r.viewport.EndLine = int64(height - 1)

	// Initialize double buffers
	r.frontBuffer = r.createRenderBuffer(width, height)
	r.backBuffer = r.createRenderBuffer(width, height)

	// Initialize GPU renderer if enabled and available
	if r.enableGPU {
		if r.gpu != nil {
			if err := r.gpu.Initialize(); err != nil {
				// Fall back to terminal rendering
				r.enableGPU = false
			}
		} else if r.gpuManager != nil {
			if err := r.gpuManager.Initialize(); err != nil {
				// GPU not available, continue with terminal rendering
				r.enableGPU = false
			} else {
				r.gpu = r.gpuManager // Use GPU manager as renderer
			}
		}
	}

	r.initialized = true
	return nil
}

// createRenderBuffer creates a new render buffer with the specified dimensions using optimized allocation
func (r *Renderer) createRenderBuffer(width, height int) *RenderBuffer {
	// Try to get from pool first
	buffer := r.bufferPool.Get().(*RenderBuffer)

	// Resize if needed or initialize
	if buffer.width != width || buffer.height != height || buffer.cells == nil {
		buffer.width = width
		buffer.height = height

		// Allocate in bulk for better performance
		totalCells := width * height
		cellData := make([]CellData, totalCells)
		dirtyData := make([]bool, totalCells)

		// Create slices pointing to the bulk allocation
		buffer.cells = make([][]CellData, height)
		buffer.dirty = make([][]bool, height)

		for i := range height {
			start := i * width
			end := start + width
			buffer.cells[i] = cellData[start:end]
			buffer.dirty[i] = dirtyData[start:end]
		}
	}

	return buffer
}

// SetViewport updates the viewport for efficient rendering of large files
func (r *Renderer) SetViewport(startLine, startColumn int64) {
	r.bufferMutex.Lock()
	defer r.bufferMutex.Unlock()

	oldStart := r.viewport.StartLine
	r.viewport.StartLine = startLine
	r.viewport.StartColumn = startColumn
	r.viewport.EndLine = startLine + int64(r.viewport.Height) - 1
	r.viewport.EndColumn = startColumn + int64(r.viewport.Width) - 1

	// Mark entire screen as dirty if viewport changed significantly
	if oldStart != startLine {
		r.markScreenDirty()
	}
}

// RenderBuffer renders the content of a buffer to the screen
func (r *Renderer) RenderBuffer(buf *buffer.Buffer, cursorPos buffer.CursorPosition) error {
	if !r.initialized {
		return fmt.Errorf("renderer not initialized")
	}

	startTime := time.Now()
	defer func() {
		renderTime := time.Since(startTime)
		atomic.StoreInt64(&r.renderTime, renderTime.Nanoseconds())
		atomic.AddInt64(&r.frameCounter, 1)
		r.updateStats(renderTime)
	}()

	r.bufferMutex.Lock()
	defer r.bufferMutex.Unlock()

	// Clear back buffer
	r.clearBuffer(r.backBuffer)

	// Render buffer content to back buffer using viewport
	if err := r.renderBufferContent(buf, r.backBuffer); err != nil {
		return fmt.Errorf("failed to render buffer content: %w", err)
	}

	// Render cursor
	r.renderCursor(cursorPos, r.backBuffer)

	// Swap buffers and present
	r.swapBuffers()

	// Present to screen using dirty rectangle optimization
	return r.presentToScreen()
}

// renderBufferContent renders the visible portion of the buffer
func (r *Renderer) renderBufferContent(buf *buffer.Buffer, renderBuf *RenderBuffer) error {
	// Get buffer content for the visible viewport
	totalLines := buf.LineCount()
	clearCell := CellData{
		Rune:  ' ',
		Style: tcell.StyleDefault,
	}

	for line := r.viewport.StartLine; line <= r.viewport.EndLine && line < totalLines; line++ {
		screenY := int(line - r.viewport.StartLine)
		if screenY >= renderBuf.height {
			break
		}

		// Get line content
		lineContent := buf.GetLine(line)

		// Render characters within the viewport
		lineLen := int64(len(lineContent))

		// Render actual content
		for col := r.viewport.StartColumn; col < r.viewport.EndColumn && col < lineLen; col++ {
			screenX := int(col - r.viewport.StartColumn)
			if screenX >= renderBuf.width {
				break
			}

			// Convert int64 to int for string indexing and ensure bounds check
			colIdx := int(col)
			if colIdx >= len(lineContent) {
				break
			}
			char := lineContent[colIdx]
			style := r.getCachedStyle(tcell.StyleDefault)

			// Set cell content
			renderBuf.cells[screenY][screenX] = CellData{
				Rune:  rune(char),
				Style: style,
			}

			// Mark as dirty for efficient updates
			renderBuf.dirty[screenY][screenX] = true
		}

		// Clear any trailing characters beyond the end of the line within the viewport
		// This ensures old characters are removed when text gets shorter
		// We only clear from the actual end of the line content (relative to viewport start)
		// to the end of the visible width, ensuring we don't clear beyond what's visible
		lineEndBufferCol := lineLen
		lineEndScreenX := int(lineEndBufferCol - r.viewport.StartColumn)

		// Only clear if the line end is within the visible viewport
		if lineEndScreenX >= 0 && lineEndScreenX < renderBuf.width {
			// Clear from end of line to end of visible width
			for x := lineEndScreenX; x < renderBuf.width; x++ {
				renderBuf.cells[screenY][x] = clearCell
				renderBuf.dirty[screenY][x] = true
			}
		} else if lineEndBufferCol < r.viewport.StartColumn {
			// Line is completely before the viewport start, clear entire visible row
			for x := 0; x < renderBuf.width; x++ {
				renderBuf.cells[screenY][x] = clearCell
				renderBuf.dirty[screenY][x] = true
			}
		}
	}

	// Clear any remaining lines in the viewport that are beyond the buffer
	for line := totalLines; line <= r.viewport.EndLine; line++ {
		screenY := int(line - r.viewport.StartLine)
		if screenY >= renderBuf.height {
			break
		}
		// Clear entire line
		for x := 0; x < renderBuf.width; x++ {
			renderBuf.cells[screenY][x] = clearCell
			renderBuf.dirty[screenY][x] = true
		}
	}

	return nil
}

// renderCursor renders the cursor at the specified position
func (r *Renderer) renderCursor(cursorPos buffer.CursorPosition, renderBuf *RenderBuffer) {
	// Convert buffer position to screen position
	screenX := int(cursorPos.Column - r.viewport.StartColumn)
	screenY := int(cursorPos.Line - r.viewport.StartLine)

	// Only render if cursor is within viewport
	if screenX >= 0 && screenX < renderBuf.width && screenY >= 0 && screenY < renderBuf.height {
		// Apply cursor style (reverse video)
		cell := &renderBuf.cells[screenY][screenX]
		cell.Style = cell.Style.Reverse(true)
		renderBuf.dirty[screenY][screenX] = true
	}
}

// clearBuffer clears the render buffer using optimized bulk operations
func (r *Renderer) clearBuffer(renderBuf *RenderBuffer) {
	clearCell := CellData{
		Rune:  ' ',
		Style: tcell.StyleDefault,
	}

	// Use range-based loops for better performance
	for y := range renderBuf.height {
		// Bulk clear operations are more cache-friendly
		for x := range renderBuf.width {
			renderBuf.cells[y][x] = clearCell
			renderBuf.dirty[y][x] = false
		}
	}
}

// swapBuffers swaps front and back buffers for double buffering
func (r *Renderer) swapBuffers() {
	r.frontBuffer, r.backBuffer = r.backBuffer, r.frontBuffer
}

// releaseRenderBuffer returns a render buffer to the pool for reuse
func (r *Renderer) releaseRenderBuffer(buffer *RenderBuffer) {
	if buffer != nil {
		// Clear the buffer before returning to pool
		r.bulkClearDirty(buffer)
		r.bufferPool.Put(buffer)
	}
}

// presentToScreen presents the front buffer to the terminal using dirty rectangles
func (r *Renderer) presentToScreen() error {
	// Use hybrid rendering if enabled and GPU is available
	if r.enableGPU && r.gpu != nil && r.gpu.IsAvailable() {
		if r.hybridMode {
			return r.presentWithHybridRendering()
		} else {
			return r.presentWithGPU()
		}
	}

	// Terminal rendering with dirty rectangle optimization
	dirtyRects := r.calculateDirtyRects()

	for _, rect := range dirtyRects {
		for y := rect.Y; y < rect.Y+rect.Height && y < r.frontBuffer.height; y++ {
			for x := rect.X; x < rect.X+rect.Width && x < r.frontBuffer.width; x++ {
				if r.frontBuffer.dirty[y][x] {
					cell := r.frontBuffer.cells[y][x]
					r.screen.SetContent(x, y, cell.Rune, nil, cell.Style)
				}
			}
		}
	}

	r.screen.Show()
	return nil
}

// presentWithGPU presents using GPU acceleration
func (r *Renderer) presentWithGPU() error {
	// Render text using GPU
	for y := 0; y < r.frontBuffer.height; y++ {
		for x := 0; x < r.frontBuffer.width; x++ {
			if r.frontBuffer.dirty[y][x] {
				cell := r.frontBuffer.cells[y][x]
				err := r.gpu.RenderText([]rune{cell.Rune}, cell.Style, Position{X: x, Y: y})
				if err != nil {
					// Fall back to terminal rendering on GPU error
					r.screen.SetContent(x, y, cell.Rune, nil, cell.Style)
				}
			}
		}
	}

	// Present GPU buffer
	if err := r.gpu.Present(); err != nil {
		// Fall back to terminal present
		r.screen.Show()
	}

	return nil
}

// presentWithHybridRendering uses both GPU and terminal rendering for optimal performance
func (r *Renderer) presentWithHybridRendering() error {
	dirtyRects := r.calculateDirtyRects()

	// Decide which regions to render with GPU vs terminal
	for _, rect := range dirtyRects {
		charCount := rect.Width * rect.Height

		// Use GPU for large regions, terminal for small ones
		if charCount >= r.gpuThreshold {
			if err := r.renderRectWithGPU(rect); err != nil {
				// Fall back to terminal rendering for this rect
				r.renderRectWithTerminal(rect)
			}
		} else {
			r.renderRectWithTerminal(rect)
		}
	}

	// Present both GPU and terminal buffers
	if r.gpu != nil && r.gpu.IsAvailable() {
		if err := r.gpu.Present(); err != nil {
			// GPU present failed, terminal will handle it
		}
	}

	r.screen.Show()
	return nil
}

// renderRectWithGPU renders a rectangular region using GPU acceleration
func (r *Renderer) renderRectWithGPU(rect Rect) error {
	for y := rect.Y; y < rect.Y+rect.Height && y < r.frontBuffer.height; y++ {
		// Collect characters in this row for batch rendering
		var rowText []rune
		var rowStyles []tcell.Style
		startX := rect.X

		for x := rect.X; x < rect.X+rect.Width && x < r.frontBuffer.width; x++ {
			if r.frontBuffer.dirty[y][x] {
				cell := r.frontBuffer.cells[y][x]
				rowText = append(rowText, cell.Rune)
				rowStyles = append(rowStyles, cell.Style)
			}
		}

		// Render the entire row at once for better GPU batching
		if len(rowText) > 0 {
			// For simplicity, use the first style for the entire row
			// A more sophisticated implementation would handle style changes
			style := rowStyles[0]
			if err := r.gpu.RenderText(rowText, style, Position{X: startX, Y: y}); err != nil {
				return err
			}
		}
	}

	return nil
}

// renderRectWithTerminal renders a rectangular region using terminal rendering
func (r *Renderer) renderRectWithTerminal(rect Rect) {
	for y := rect.Y; y < rect.Y+rect.Height && y < r.frontBuffer.height; y++ {
		for x := rect.X; x < rect.X+rect.Width && x < r.frontBuffer.width; x++ {
			if r.frontBuffer.dirty[y][x] {
				cell := r.frontBuffer.cells[y][x]
				r.screen.SetContent(x, y, cell.Rune, nil, cell.Style)
			}
		}
	}
}

// calculateDirtyRects calculates minimal dirty rectangles for efficient updates
func (r *Renderer) calculateDirtyRects() []Rect {
	rects := r.rectPool.Get().([]Rect)
	rects = rects[:0] // Reset slice but keep capacity

	// Simple implementation: find contiguous dirty regions
	for y := range r.frontBuffer.height {
		x := 0
		for x < r.frontBuffer.width {
			if r.frontBuffer.dirty[y][x] {
				// Found start of dirty region
				startX := x

				// Find end of dirty region in this row
				for x < r.frontBuffer.width && r.frontBuffer.dirty[y][x] {
					x++
				}

				// Add rectangle for this dirty region
				rect := Rect{
					X:      startX,
					Y:      y,
					Width:  x - startX,
					Height: 1,
				}

				rects = append(rects, rect)

				// Limit number of dirty rectangles for performance
				if len(rects) >= r.maxDirtyRects {
					// Return pooled slice and create new one for full screen
					r.rectPool.Put(rects)
					return []Rect{{X: 0, Y: 0, Width: r.frontBuffer.width, Height: r.frontBuffer.height}}
				}
			} else {
				x++
			}
		}
	}

	atomic.AddInt64(&r.stats.DirtyRectCount, int64(len(rects)))

	// Create a copy to return, put original back in pool
	result := make([]Rect, len(rects))
	copy(result, rects)
	r.rectPool.Put(rects)
	return result
}

// markScreenDirty marks the entire screen as dirty using optimized bulk operations
func (r *Renderer) markScreenDirty() {
	if r.backBuffer == nil {
		return // No buffer to mark dirty
	}

	// Use range-based loops for better performance
	for y := range r.backBuffer.height {
		for x := range r.backBuffer.width {
			r.backBuffer.dirty[y][x] = true
		}
	}
}

// HandleResize handles terminal resize events
func (r *Renderer) HandleResize(width, height int) error {
	r.bufferMutex.Lock()
	defer r.bufferMutex.Unlock()

	// Update viewport
	r.viewport.Width = width
	r.viewport.Height = height
	r.viewport.EndColumn = int64(width - 1)
	r.viewport.EndLine = r.viewport.StartLine + int64(height) - 1

	// Recreate render buffers
	r.frontBuffer = r.createRenderBuffer(width, height)
	r.backBuffer = r.createRenderBuffer(width, height)

	// Mark entire screen as dirty
	r.markScreenDirty()

	return nil
}

// SetGPURenderer sets the GPU renderer for acceleration
func (r *Renderer) SetGPURenderer(gpu GPURenderer) {
	r.gpu = gpu
}

// EnableGPU enables or disables GPU acceleration
func (r *Renderer) EnableGPU(enable bool) {
	r.enableGPU = enable
}

// SetHybridMode enables or disables hybrid GPU/terminal rendering
func (r *Renderer) SetHybridMode(enable bool) {
	r.hybridMode = enable
}

// SetGPUThreshold sets the minimum number of characters to use GPU rendering
func (r *Renderer) SetGPUThreshold(threshold int) {
	r.gpuThreshold = threshold
}

// GetGPUStats returns GPU rendering statistics if available
func (r *Renderer) GetGPUStats() (GPUStats, bool) {
	if r.gpu == nil {
		return GPUStats{}, false
	}

	// Try to get stats from OpenGL renderer
	if glRenderer, ok := r.gpu.(*OpenGLRenderer); ok {
		return glRenderer.GetStats(), true
	}

	// Try to get stats from GPU manager
	if r.gpuManager != nil {
		if glRenderer, ok := r.gpuManager.getActiveRenderer().(*OpenGLRenderer); ok {
			return glRenderer.GetStats(), true
		}
	}

	return GPUStats{}, false
}

// IsGPUAvailable returns whether GPU acceleration is currently available
func (r *Renderer) IsGPUAvailable() bool {
	return r.enableGPU && r.gpu != nil && r.gpu.IsAvailable()
}

// GetStats returns rendering performance statistics
func (r *Renderer) GetStats() RenderStats {
	return RenderStats{
		FrameCount:       atomic.LoadInt64(&r.frameCounter),
		LastFrameTime:    time.Duration(atomic.LoadInt64(&r.renderTime)),
		AverageFrameTime: r.stats.AverageFrameTime,
		DirtyRectCount:   atomic.LoadInt64(&r.stats.DirtyRectCount),
		ViewportMisses:   atomic.LoadInt64(&r.stats.ViewportMisses),
	}
}

// updateStats updates performance statistics
func (r *Renderer) updateStats(frameTime time.Duration) {
	frameCount := atomic.LoadInt64(&r.frameCounter)

	// Calculate rolling average frame time
	if frameCount == 1 {
		r.stats.AverageFrameTime = frameTime
	} else {
		// Exponential moving average with alpha = 0.1
		alpha := 0.1
		r.stats.AverageFrameTime = time.Duration(float64(r.stats.AverageFrameTime)*(1-alpha) + float64(frameTime)*alpha)
	}

	r.stats.LastFrameTime = frameTime
}

// getCachedStyle returns a cached style to avoid repeated allocations
func (r *Renderer) getCachedStyle(style tcell.Style) tcell.Style {
	r.styleMutex.RLock()
	cached, exists := r.styleCache[style]
	r.styleMutex.RUnlock()

	if exists {
		return cached
	}

	// Cache miss - add to cache
	r.styleMutex.Lock()
	r.styleCache[style] = style
	r.styleMutex.Unlock()

	return style
}

// optimizeRenderBuffer applies performance optimizations to render buffer
func (r *Renderer) optimizeRenderBuffer(renderBuf *RenderBuffer) {
	// Pre-allocate slices to avoid repeated allocations
	if cap(renderBuf.cells) < renderBuf.height {
		renderBuf.cells = make([][]CellData, renderBuf.height)
	}
	if cap(renderBuf.dirty) < renderBuf.height {
		renderBuf.dirty = make([][]bool, renderBuf.height)
	}
}

// bulkClearDirty efficiently clears dirty flags using optimized operations
func (r *Renderer) bulkClearDirty(renderBuf *RenderBuffer) {
	// Use range-based loops for better cache locality
	for y := range renderBuf.height {
		dirtyRow := renderBuf.dirty[y]
		for x := range len(dirtyRow) {
			dirtyRow[x] = false
		}
	}
}

// WarmUp performs initial setup and optimization for faster startup
func (r *Renderer) WarmUp() {
	if !r.initialized {
		return
	}

	// Pre-allocate common data structures
	r.bufferMutex.Lock()
	defer r.bufferMutex.Unlock()

	// Pre-populate style cache with common styles
	commonStyles := []tcell.Style{
		tcell.StyleDefault,
		tcell.StyleDefault.Reverse(true),
		tcell.StyleDefault.Bold(true),
		tcell.StyleDefault.Italic(true),
	}

	for _, style := range commonStyles {
		r.getCachedStyle(style)
	}

	// Pre-allocate dirty rectangles
	if len(r.dirtyRects) == 0 {
		r.dirtyRects = make([]Rect, 0, r.maxDirtyRects)
	}

	// Initialize GPU if available
	if r.enableGPU && r.gpu != nil {
		r.gpu.Initialize()
	}
}

// Shutdown gracefully shuts down the renderer
func (r *Renderer) Shutdown() error {
	var err error

	// Shutdown GPU renderer
	if r.gpu != nil {
		if shutdownErr := r.gpu.Shutdown(); shutdownErr != nil {
			err = shutdownErr
		}
	}

	// Shutdown GPU manager
	if r.gpuManager != nil {
		if shutdownErr := r.gpuManager.Shutdown(); shutdownErr != nil {
			err = shutdownErr
		}
	}

	// Clear caches to prevent memory leaks
	r.styleMutex.Lock()
	r.styleCache = make(map[tcell.Style]tcell.Style)
	r.styleMutex.Unlock()

	r.initialized = false
	return err
}
