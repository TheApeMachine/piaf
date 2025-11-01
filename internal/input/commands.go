// Package input provides Ex command parsing and execution
package input

import (
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"piaf/internal/buffer"
)

// ExCommand represents a parsed Ex command
type ExCommand struct {
	Name      string
	Args      []string
	Range     *CommandRange
	Modifiers []string
}

// CommandRange represents a range specification for Ex commands
type CommandRange struct {
	Start int
	End   int
	Type  RangeType
}

// RangeType represents the type of range specification
type RangeType int

const (
	NoRange RangeType = iota
	LineRange
	VisualRange
	AllLines
)

// ExCommandHandler represents a function that handles an Ex command
type ExCommandHandler func(cmd *ExCommand, context *CommandContext) error

// CommandContext provides context for command execution
type CommandContext struct {
	BufferManager interface{} // concrete usage via type assertions
	CurrentBuffer interface{}
	OutputWriter  func(string)
	ErrorWriter   func(string)
}

// ExCommandParser handles parsing and execution of Ex commands
type ExCommandParser struct {
	commands map[string]ExCommandHandler
	aliases  map[string]string
	mutex    sync.RWMutex
	pool     sync.Pool // Pool for ExCommand objects
	// Optional callback to update the editor's current buffer when commands open/switch buffers
	setCurrentBuffer func(*buffer.Buffer)
}

// NewExCommandParser creates a new Ex command parser with built-in commands
func NewExCommandParser() *ExCommandParser {
	parser := &ExCommandParser{
		commands: make(map[string]ExCommandHandler),
		aliases:  make(map[string]string),
		pool: sync.Pool{
			New: func() any {
				return &ExCommand{
					Args: make([]string, 0, 4), // Pre-allocate for common case
				}
			},
		},
	}

	// Register built-in commands
	parser.registerBuiltinCommands()
	return parser
}

// SetCurrentBufferSetter sets a callback to switch the editor's current buffer
func (p *ExCommandParser) SetCurrentBufferSetter(setter func(*buffer.Buffer)) {
	p.mutex.Lock()
	defer p.mutex.Unlock()
	p.setCurrentBuffer = setter
}

// registerBuiltinCommands registers the core Ex commands
func (p *ExCommandParser) registerBuiltinCommands() {
	// File operations - register main commands first
	p.RegisterCommand("edit", p.handleEdit)
	p.RegisterCommand("write", p.handleWrite)
	p.RegisterCommand("quit", p.handleQuit)
	p.RegisterCommand("wq", p.handleWriteQuit)

	// Buffer operations
	p.RegisterCommand("ls", p.handleListBuffers)
	p.RegisterCommand("buffers", p.handleListBuffers)

	// Additional useful commands
	p.RegisterCommand("qa", p.handleQuitAll)
	p.RegisterCommand("wqa", p.handleWriteQuitAll)

	// Register force quit command
	p.RegisterCommand("quit!", p.handleQuitForce)

	// Register aliases after main commands
	p.RegisterAlias("e", "edit")
	p.RegisterAlias("w", "write")
	p.RegisterAlias("q", "quit")
	p.RegisterAlias("q!", "quit!")
	p.RegisterAlias("x", "wq")
	// Provide :Ex alias to list buffers like vim netrw placeholder
	p.RegisterAlias("Ex", "buffers")
}

// RegisterCommand registers a new Ex command handler
func (p *ExCommandParser) RegisterCommand(name string, handler ExCommandHandler) {
	p.mutex.Lock()
	defer p.mutex.Unlock()
	p.commands[name] = handler
}

// RegisterAlias registers a command alias
func (p *ExCommandParser) RegisterAlias(alias, command string) {
	p.mutex.Lock()
	defer p.mutex.Unlock()
	p.aliases[alias] = command
}

// ParseCommand parses an Ex command string with efficient string processing
func (p *ExCommandParser) ParseCommand(input string) (*ExCommand, error) {
	if len(input) == 0 {
		return nil, fmt.Errorf("empty command")
	}

	// Remove leading colon if present
	if input[0] == ':' {
		input = input[1:]
	}

	// Trim whitespace
	input = strings.TrimSpace(input)
	if len(input) == 0 {
		return nil, fmt.Errorf("empty command")
	}

	cmd := p.pool.Get().(*ExCommand)
	cmd.Args = cmd.Args[:0] // Reset slice but keep capacity
	cmd.Range = nil
	cmd.Modifiers = cmd.Modifiers[:0]

	// Parse range if present (simplified for core functionality)
	input, cmdRange := p.parseRange(input)
	cmd.Range = cmdRange

	// Split command and arguments efficiently
	parts := strings.Fields(input)
	if len(parts) == 0 {
		p.pool.Put(cmd)
		return nil, fmt.Errorf("no command specified")
	}

	cmd.Name = parts[0]
	if len(parts) > 1 {
		cmd.Args = append(cmd.Args, parts[1:]...)
	}

	// Resolve aliases
	p.mutex.RLock()
	if alias, exists := p.aliases[cmd.Name]; exists {
		cmd.Name = alias
	}
	p.mutex.RUnlock()

	return cmd, nil
}

// parseRange parses range specifications (simplified implementation)
func (p *ExCommandParser) parseRange(input string) (string, *CommandRange) {
	// Handle common cases: %, 1,$ etc.
	if strings.HasPrefix(input, "%") {
		return input[1:], &CommandRange{Type: AllLines}
	}

	// For now, return input as-is (full range parsing would be more complex)
	return input, nil
}

// ExecuteCommand executes a parsed Ex command
func (p *ExCommandParser) ExecuteCommand(cmd *ExCommand, context *CommandContext) error {
	if cmd == nil {
		return fmt.Errorf("nil command")
	}

	p.mutex.RLock()
	handler, exists := p.commands[cmd.Name]
	p.mutex.RUnlock()

	if !exists {
		return fmt.Errorf("unknown command: %s", cmd.Name)
	}

	// Execute command with error recovery
	defer func() {
		// Return command object to pool
		p.pool.Put(cmd)
	}()

	return handler(cmd, context)
}

// Built-in command handlers

// BufferLoader interface for loading buffers (works with both real and mock managers)
type BufferLoader interface {
	LoadBuffer(filename string) (interface{}, error)
}

// handleEdit handles the :e[dit] command
func (p *ExCommandParser) handleEdit(cmd *ExCommand, context *CommandContext) error {
	if len(cmd.Args) == 0 {
		return fmt.Errorf("no filename specified")
	}

	filename := cmd.Args[0]

	// Validate filename
	if filename == "" {
		return fmt.Errorf("empty filename")
	}

	// Check if file exists (optional warning)
	if _, err := os.Stat(filename); os.IsNotExist(err) {
		context.OutputWriter(fmt.Sprintf("New file: %s", filename))
	}

	// Use BufferLoader interface to work with both real and mock buffer managers
	if bm, ok := context.BufferManager.(BufferLoader); ok && bm != nil {
		buf, err := bm.LoadBuffer(filename)
		if err != nil {
			return fmt.Errorf("failed to open file %s: %w", filename, err)
		}
		// Switch current buffer via callback if provided (for real buffer managers)
		if p.setCurrentBuffer != nil {
			if realBuf, ok := buf.(*buffer.Buffer); ok {
				p.setCurrentBuffer(realBuf)
			}
		}
		context.CurrentBuffer = buf
		context.OutputWriter(fmt.Sprintf("Opened: %s", filename))
		return nil
	}

	return fmt.Errorf("buffer manager not available")
}

// handleWrite handles the :w[rite] command
func (p *ExCommandParser) handleWrite(cmd *ExCommand, context *CommandContext) error {
	// Use type assertion for buffer operations
	if currentBuffer, ok := context.CurrentBuffer.(interface {
		Save() error
		Filename() string
		SaveAs(string) error
	}); ok {
		// If filename provided, save as new file
		if len(cmd.Args) > 0 {
			filename := cmd.Args[0]
			if err := currentBuffer.SaveAs(filename); err != nil {
				return fmt.Errorf("failed to save file as %s: %w", filename, err)
			}
			context.OutputWriter(fmt.Sprintf("Saved as: %s", filename))
			return nil
		}

		// Save to current filename
		if err := currentBuffer.Save(); err != nil {
			return fmt.Errorf("failed to save file: %w", err)
		}

		filename := currentBuffer.Filename()
		if filename != "" {
			context.OutputWriter(fmt.Sprintf("Saved: %s", filename))
		} else {
			context.OutputWriter("Buffer saved")
		}
		return nil
	}

	return fmt.Errorf("no buffer to save")
}

// handleQuit handles the :q[uit] command
func (p *ExCommandParser) handleQuit(cmd *ExCommand, context *CommandContext) error {
	// Check for unsaved changes
	if currentBuffer, ok := context.CurrentBuffer.(interface {
		IsDirty() bool
		Filename() string
	}); ok {
		if currentBuffer.IsDirty() {
			filename := currentBuffer.Filename()
			if filename != "" {
				return fmt.Errorf("unsaved changes in %s (use :q! to force quit)", filename)
			}
			return fmt.Errorf("unsaved changes in buffer (use :q! to force quit)")
		}
	}

	// Signal application to quit
	os.Exit(0)
	return nil
}

// handleQuitForce handles the :q![uit!] command (force quit without saving)
func (p *ExCommandParser) handleQuitForce(cmd *ExCommand, context *CommandContext) error {
	// Force quit without checking for unsaved changes
	os.Exit(0)
	return nil
}

// handleWriteQuit handles the :wq command
func (p *ExCommandParser) handleWriteQuit(cmd *ExCommand, context *CommandContext) error {
	// First save the file
	if err := p.handleWrite(cmd, context); err != nil {
		return err
	}

	// Then quit
	return p.handleQuit(cmd, context)
}

// handleListBuffers handles the :ls and :buffers commands
func (p *ExCommandParser) handleListBuffers(cmd *ExCommand, context *CommandContext) error {
	if bufferManager, ok := context.BufferManager.(interface {
		ListBuffers() []interface{}
		GetBufferStats() interface{}
	}); ok {
		buffers := bufferManager.ListBuffers()

		if len(buffers) == 0 {
			context.OutputWriter("No buffers")
			return nil
		}

		context.OutputWriter("Buffer list:")
		for i, bufferID := range buffers {
			// Format buffer information
			context.OutputWriter(fmt.Sprintf("  %d: %v", i+1, bufferID))
		}

		// Show buffer statistics if available
		if stats := bufferManager.GetBufferStats(); stats != nil {
			context.OutputWriter(fmt.Sprintf("Total buffers: %d", len(buffers)))
		}

		return nil
	}

	return fmt.Errorf("buffer manager not available")
}

// handleQuitAll handles the :qa command
func (p *ExCommandParser) handleQuitAll(cmd *ExCommand, context *CommandContext) error {
	// Check for unsaved changes in all buffers
	if bufferManager, ok := context.BufferManager.(interface {
		GetBufferStats() interface{}
	}); ok {
		// In a full implementation, we would check all buffers for unsaved changes
		_ = bufferManager // Use the variable to avoid unused variable error

		// For now, just quit (in a real implementation, check all buffers)
		context.OutputWriter("Quitting all buffers...")
		os.Exit(0)
		return nil
	}

	os.Exit(0)
	return nil
}

// handleWriteQuitAll handles the :wqa command
func (p *ExCommandParser) handleWriteQuitAll(cmd *ExCommand, context *CommandContext) error {
	// Save all buffers then quit
	if bufferManager, ok := context.BufferManager.(interface {
		SaveAllBuffers() error
	}); ok {
		if err := bufferManager.SaveAllBuffers(); err != nil {
			return fmt.Errorf("failed to save all buffers: %w", err)
		}
	}

	context.OutputWriter("Saved all buffers, quitting...")
	os.Exit(0)
	return nil
}

// CommandProcessor integrates Ex commands with the input system
type CommandProcessor struct {
	parser        *ExCommandParser
	context       *CommandContext
	commandBuffer strings.Builder
	inCommandMode bool
	mutex         sync.RWMutex
}

// NewCommandProcessor creates a new command processor
func NewCommandProcessor(bufferManager, currentBuffer interface{}) *CommandProcessor {
	processor := &CommandProcessor{
		parser: NewExCommandParser(),
		context: &CommandContext{
			BufferManager: bufferManager,
			CurrentBuffer: currentBuffer,
			OutputWriter:  func(msg string) { fmt.Println(msg) },
			ErrorWriter:   func(msg string) { fmt.Fprintf(os.Stderr, "Error: %s\n", msg) },
		},
	}

	// Bridge parser buffer switching to command processor context by default
	processor.parser.SetCurrentBufferSetter(func(b *buffer.Buffer) {
		processor.context.CurrentBuffer = b
	})

	return processor
}

// StartCommandMode enters Ex command mode
func (cp *CommandProcessor) StartCommandMode() {
	cp.mutex.Lock()
	defer cp.mutex.Unlock()

	cp.inCommandMode = true
	cp.commandBuffer.Reset()
	cp.commandBuffer.WriteByte(':') // Show the colon prompt
}

// ProcessCommandInput processes input while in command mode
func (cp *CommandProcessor) ProcessCommandInput(key rune) error {
	cp.mutex.Lock()
	defer cp.mutex.Unlock()

	if !cp.inCommandMode {
		return fmt.Errorf("not in command mode")
	}

	switch key {
	case '\r', '\n': // Enter key
		// Execute the command
		commandText := cp.commandBuffer.String()
		cp.inCommandMode = false
		cp.commandBuffer.Reset()

		// Parse and execute command
		return cp.executeCommandText(commandText)

	case '\b', 127: // Backspace
		// Remove last character
		if cp.commandBuffer.Len() > 1 { // Keep the ':'
			str := cp.commandBuffer.String()
			cp.commandBuffer.Reset()
			cp.commandBuffer.WriteString(str[:len(str)-1])
		}

	case 27: // Escape
		// Cancel command mode
		cp.inCommandMode = false
		cp.commandBuffer.Reset()

	default:
		// Add character to command buffer
		cp.commandBuffer.WriteRune(key)
	}

	return nil
}

// executeCommandText parses and executes a command string
func (cp *CommandProcessor) executeCommandText(commandText string) error {
	start := time.Now()

	cmd, err := cp.parser.ParseCommand(commandText)
	if err != nil {
		cp.context.ErrorWriter(fmt.Sprintf("Parse error: %v", err))
		return err
	}

	err = cp.parser.ExecuteCommand(cmd, cp.context)
	if err != nil {
		cp.context.ErrorWriter(fmt.Sprintf("Command error: %v", err))
		return err
	}

	// Log execution time for performance monitoring
	duration := time.Since(start)
	if duration > time.Millisecond {
		cp.context.OutputWriter(fmt.Sprintf("Command executed in %v", duration))
	}

	return nil
}

// IsInCommandMode returns true if currently in command mode
func (cp *CommandProcessor) IsInCommandMode() bool {
	cp.mutex.RLock()
	defer cp.mutex.RUnlock()
	return cp.inCommandMode
}

// GetCommandBuffer returns the current command buffer content
func (cp *CommandProcessor) GetCommandBuffer() string {
	cp.mutex.RLock()
	defer cp.mutex.RUnlock()
	return cp.commandBuffer.String()
}

// UpdateContext updates the command context (for buffer changes, etc.)
func (cp *CommandProcessor) UpdateContext(bufferManager, currentBuffer interface{}) {
	cp.mutex.Lock()
	defer cp.mutex.Unlock()

	cp.context.BufferManager = bufferManager
	cp.context.CurrentBuffer = currentBuffer
}

// SetOutputWriter sets the output writer for command feedback
func (cp *CommandProcessor) SetOutputWriter(writer func(string)) {
	cp.mutex.Lock()
	defer cp.mutex.Unlock()
	cp.context.OutputWriter = writer
}

// SetErrorWriter sets the error writer for command errors
func (cp *CommandProcessor) SetErrorWriter(writer func(string)) {
	cp.mutex.Lock()
	defer cp.mutex.Unlock()
	cp.context.ErrorWriter = writer
}

// GetAvailableCommands returns a list of available commands
func (cp *CommandProcessor) GetAvailableCommands() []string {
	cp.parser.mutex.RLock()
	defer cp.parser.mutex.RUnlock()

	commands := make([]string, 0, len(cp.parser.commands))
	for cmd := range cp.parser.commands {
		commands = append(commands, cmd)
	}

	return commands
}

// ValidateCommand checks if a command exists without executing it
func (cp *CommandProcessor) ValidateCommand(commandText string) error {
	cmd, err := cp.parser.ParseCommand(commandText)
	if err != nil {
		return err
	}

	cp.parser.mutex.RLock()
	_, exists := cp.parser.commands[cmd.Name]
	cp.parser.mutex.RUnlock()

	if !exists {
		return fmt.Errorf("unknown command: %s", cmd.Name)
	}

	return nil
}
