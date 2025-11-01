package input

import (
	"testing"
)

// MockBuffer implements the buffer interface for testing
type MockBuffer struct {
	filename string
	content  string
	dirty    bool
}

func (m *MockBuffer) Save() error {
	m.dirty = false
	return nil
}

func (m *MockBuffer) SaveAs(filename string) error {
	m.filename = filename
	m.dirty = false
	return nil
}

func (m *MockBuffer) Filename() string {
	return m.filename
}

func (m *MockBuffer) IsDirty() bool {
	return m.dirty
}

// MockBufferManager implements the buffer manager interface for testing
type MockBufferManager struct {
	buffers map[string]*MockBuffer
}

func (m *MockBufferManager) LoadBuffer(filename string) (interface{}, error) {
	buffer := &MockBuffer{
		filename: filename,
		content:  "test content",
		dirty:    false,
	}
	m.buffers[filename] = buffer
	return buffer, nil
}

func (m *MockBufferManager) ListBuffers() []interface{} {
	var buffers []interface{}
	for id := range m.buffers {
		buffers = append(buffers, id)
	}
	return buffers
}

func (m *MockBufferManager) GetBufferStats() interface{} {
	return map[string]int{"count": len(m.buffers)}
}

func (m *MockBufferManager) SaveAllBuffers() error {
	for _, buffer := range m.buffers {
		buffer.Save()
	}
	return nil
}

func TestExCommandParser_ParseCommand(t *testing.T) {
	parser := NewExCommandParser()

	tests := []struct {
		input    string
		expected string
		hasError bool
	}{
		{":w", "write", false}, // w is an alias for write
		{":write test.txt", "write", false},
		{":q", "quit", false}, // q is an alias for quit
		{":wq", "wq", false},
		{":e file.txt", "edit", false}, // e is an alias for edit
		{":ls", "ls", false},
		{"", "", true},
		{":", "", true},
	}

	for _, test := range tests {
		cmd, err := parser.ParseCommand(test.input)

		if test.hasError {
			if err == nil {
				t.Errorf("Expected error for input %q, but got none", test.input)
			}
			continue
		}

		if err != nil {
			t.Errorf("Unexpected error for input %q: %v", test.input, err)
			continue
		}

		if cmd.Name != test.expected {
			t.Errorf("Expected command name %q for input %q, got %q", test.expected, test.input, cmd.Name)
		}
	}
}

func TestExCommandParser_ExecuteCommands(t *testing.T) {
	parser := NewExCommandParser()

	// Create mock buffer manager and buffer
	bufferManager := &MockBufferManager{
		buffers: make(map[string]*MockBuffer),
	}

	buffer := &MockBuffer{
		filename: "test.txt",
		content:  "test content",
		dirty:    true,
	}

	var output []string
	var errors []string

	context := &CommandContext{
		BufferManager: bufferManager,
		CurrentBuffer: buffer,
		OutputWriter:  func(msg string) { output = append(output, msg) },
		ErrorWriter:   func(msg string) { errors = append(errors, msg) },
	}

	// Test write command
	cmd, err := parser.ParseCommand(":w")
	if err != nil {
		t.Fatalf("Failed to parse write command: %v", err)
	}

	err = parser.ExecuteCommand(cmd, context)
	if err != nil {
		t.Errorf("Failed to execute write command: %v", err)
	}

	if buffer.IsDirty() {
		t.Error("Buffer should not be dirty after save")
	}

	// Test edit command
	cmd, err = parser.ParseCommand(":e newfile.txt")
	if err != nil {
		t.Fatalf("Failed to parse edit command: %v", err)
	}

	err = parser.ExecuteCommand(cmd, context)
	if err != nil {
		t.Errorf("Failed to execute edit command: %v", err)
	}

	if len(bufferManager.buffers) == 0 {
		t.Error("Buffer manager should have loaded a buffer")
	}

	// Test list buffers command
	cmd, err = parser.ParseCommand(":ls")
	if err != nil {
		t.Fatalf("Failed to parse ls command: %v", err)
	}

	err = parser.ExecuteCommand(cmd, context)
	if err != nil {
		t.Errorf("Failed to execute ls command: %v", err)
	}

	// Check that output was generated
	if len(output) == 0 {
		t.Error("Expected output from ls command")
	}
}

func TestCommandProcessor_CommandMode(t *testing.T) {
	bufferManager := &MockBufferManager{
		buffers: make(map[string]*MockBuffer),
	}

	buffer := &MockBuffer{
		filename: "test.txt",
		content:  "test content",
		dirty:    false,
	}

	processor := NewCommandProcessor(bufferManager, buffer)

	// Test entering command mode
	if processor.IsInCommandMode() {
		t.Error("Should not be in command mode initially")
	}

	processor.StartCommandMode()
	if !processor.IsInCommandMode() {
		t.Error("Should be in command mode after StartCommandMode")
	}

	// Test command buffer
	commandBuffer := processor.GetCommandBuffer()
	if commandBuffer != ":" {
		t.Errorf("Expected command buffer to be ':', got %q", commandBuffer)
	}

	// Test adding characters
	processor.ProcessCommandInput('w')
	commandBuffer = processor.GetCommandBuffer()
	if commandBuffer != ":w" {
		t.Errorf("Expected command buffer to be ':w', got %q", commandBuffer)
	}

	// Test backspace
	processor.ProcessCommandInput('\b')
	commandBuffer = processor.GetCommandBuffer()
	if commandBuffer != ":" {
		t.Errorf("Expected command buffer to be ':', got %q", commandBuffer)
	}

	// Test escape (cancel command)
	processor.ProcessCommandInput('w')
	processor.ProcessCommandInput(27) // Escape
	if processor.IsInCommandMode() {
		t.Error("Should not be in command mode after escape")
	}
}

func TestCommandProcessor_ExecuteCommand(t *testing.T) {
	bufferManager := &MockBufferManager{
		buffers: make(map[string]*MockBuffer),
	}

	buffer := &MockBuffer{
		filename: "test.txt",
		content:  "test content",
		dirty:    true,
	}

	var output []string
	processor := NewCommandProcessor(bufferManager, buffer)
	processor.SetOutputWriter(func(msg string) { output = append(output, msg) })

	// Test executing a write command
	processor.StartCommandMode()
	processor.ProcessCommandInput('w')
	processor.ProcessCommandInput('\n') // Enter

	if processor.IsInCommandMode() {
		t.Error("Should not be in command mode after executing command")
	}

	if buffer.IsDirty() {
		t.Error("Buffer should not be dirty after save command")
	}

	if len(output) == 0 {
		t.Error("Expected output from write command")
	}
}

func TestCommandProcessor_ValidateCommand(t *testing.T) {
	processor := NewCommandProcessor(nil, nil)

	tests := []struct {
		command string
		valid   bool
	}{
		{":w", true},
		{":write", true},
		{":q", true},
		{":quit", true},
		{":wq", true},
		{":ls", true},
		{":invalid", false},
		{":xyz", false},
	}

	for _, test := range tests {
		err := processor.ValidateCommand(test.command)

		if test.valid && err != nil {
			t.Errorf("Expected command %q to be valid, got error: %v", test.command, err)
		}

		if !test.valid && err == nil {
			t.Errorf("Expected command %q to be invalid, but got no error", test.command)
		}
	}
}

func TestCommandProcessor_GetAvailableCommands(t *testing.T) {
	processor := NewCommandProcessor(nil, nil)

	commands := processor.GetAvailableCommands()

	expectedCommands := []string{"edit", "write", "quit", "wq", "ls", "buffers", "qa", "wqa"}

	for _, expected := range expectedCommands {
		found := false
		for _, cmd := range commands {
			if cmd == expected {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("Expected command %q not found in available commands", expected)
		}
	}
}

func TestExCommandParser_Aliases(t *testing.T) {
	parser := NewExCommandParser()

	// Test that aliases work
	cmd1, err := parser.ParseCommand(":e test.txt")
	if err != nil {
		t.Fatalf("Failed to parse :e command: %v", err)
	}

	cmd2, err := parser.ParseCommand(":edit test.txt")
	if err != nil {
		t.Fatalf("Failed to parse :edit command: %v", err)
	}

	// Both should resolve to the same command name
	if cmd1.Name != cmd2.Name {
		t.Errorf("Expected :e and :edit to resolve to same command, got %q and %q", cmd1.Name, cmd2.Name)
	}
}

func TestExCommandParser_Performance(t *testing.T) {
	parser := NewExCommandParser()

	// Test that command parsing is fast
	const iterations = 1000

	commands := []string{":w", ":q", ":wq", ":e test.txt", ":ls"}

	for i := 0; i < iterations; i++ {
		for _, cmdStr := range commands {
			cmd, err := parser.ParseCommand(cmdStr)
			if err != nil {
				t.Fatalf("Failed to parse command %q: %v", cmdStr, err)
			}

			// Return to pool
			parser.pool.Put(cmd)
		}
	}
}
