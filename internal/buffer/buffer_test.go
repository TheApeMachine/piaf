package buffer

import (
	"os"
	"runtime"
	"testing"
	"time"
)

func TestBufferBasicOperations(t *testing.T) {
	buffer := NewBuffer()

	// Test initial state
	if buffer.Length() != 0 {
		t.Errorf("New buffer should have length 0, got %d", buffer.Length())
	}

	if buffer.IsDirty() {
		t.Errorf("New buffer should not be dirty")
	}

	// Test insert
	err := buffer.Insert(0, "Hello, World!")
	if err != nil {
		t.Errorf("Insert failed: %v", err)
	}

	if buffer.Length() != 13 {
		t.Errorf("Buffer length should be 13, got %d", buffer.Length())
	}

	if !buffer.IsDirty() {
		t.Errorf("Buffer should be dirty after insert")
	}

	// Test get text
	text := buffer.GetAllText()
	if text != "Hello, World!" {
		t.Errorf("Expected 'Hello, World!', got '%s'", text)
	}

	// Test partial text
	partial := buffer.GetText(0, 5)
	if partial != "Hello" {
		t.Errorf("Expected 'Hello', got '%s'", partial)
	}
}

func TestBufferFileOperations(t *testing.T) {
	// Create a temporary file
	tmpfile, err := os.CreateTemp("", "buffer_test")
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(tmpfile.Name())

	content := "Test file content"
	if _, err := tmpfile.Write([]byte(content)); err != nil {
		t.Fatal(err)
	}
	tmpfile.Close()

	// Test loading from file
	buffer, err := NewBufferFromFile(tmpfile.Name())
	if err != nil {
		t.Errorf("Failed to load buffer from file: %v", err)
	}

	if buffer.GetAllText() != content {
		t.Errorf("Expected '%s', got '%s'", content, buffer.GetAllText())
	}

	if buffer.Filename() != tmpfile.Name() {
		t.Errorf("Expected filename '%s', got '%s'", tmpfile.Name(), buffer.Filename())
	}

	// Test modification and save
	err = buffer.Insert(buffer.Length(), " - modified")
	if err != nil {
		t.Errorf("Insert failed: %v", err)
	}

	err = buffer.Save()
	if err != nil {
		t.Errorf("Save failed: %v", err)
	}

	if buffer.IsDirty() {
		t.Errorf("Buffer should not be dirty after save")
	}

	// Verify file was saved
	savedContent, err := os.ReadFile(tmpfile.Name())
	if err != nil {
		t.Fatal(err)
	}

	expected := content + " - modified"
	if string(savedContent) != expected {
		t.Errorf("Expected saved content '%s', got '%s'", expected, string(savedContent))
	}
}

func TestBufferCursorAndMarks(t *testing.T) {
	buffer := NewBuffer()
	buffer.Insert(0, "Line 1\nLine 2\nLine 3")

	// Test cursor operations
	pos := CursorPosition{Line: 1, Column: 5, Offset: 5}
	buffer.SetCursor(pos)

	cursor := buffer.GetCursor()
	if cursor != pos {
		t.Errorf("Expected cursor %+v, got %+v", pos, cursor)
	}

	// Test marks
	markPos := CursorPosition{Line: 2, Column: 0, Offset: 14}
	buffer.SetMark('a', markPos)

	retrievedPos, exists := buffer.GetMark('a')
	if !exists {
		t.Errorf("Mark 'a' should exist")
	}

	if retrievedPos != markPos {
		t.Errorf("Expected mark position %+v, got %+v", markPos, retrievedPos)
	}

	// Test non-existent mark
	_, exists = buffer.GetMark('z')
	if exists {
		t.Errorf("Mark 'z' should not exist")
	}
}

func TestBufferConcurrency(t *testing.T) {
	buffer := NewBuffer()
	buffer.Insert(0, "Initial content")

	// Test concurrent reads and writes
	done := make(chan bool, 2)

	// Writer goroutine
	go func() {
		for i := 0; i < 100; i++ {
			buffer.Insert(buffer.Length(), "x")
			time.Sleep(time.Microsecond)
		}
		done <- true
	}()

	// Reader goroutine
	go func() {
		for i := 0; i < 100; i++ {
			_ = buffer.GetAllText()
			_ = buffer.Length()
			time.Sleep(time.Microsecond)
		}
		done <- true
	}()

	// Wait for both goroutines
	<-done
	<-done

	// Verify final state
	if buffer.Length() < 15 { // Initial content + some x's
		t.Errorf("Buffer should have grown, length: %d", buffer.Length())
	}
}

func TestBufferPerformance(t *testing.T) {
	buffer := NewBuffer()

	// Test insert performance
	start := time.Now()
	for i := 0; i < 1000; i++ {
		buffer.Insert(buffer.Length(), "test ")
	}
	insertDuration := time.Since(start)

	avgInsert := insertDuration / 1000
	if avgInsert > time.Millisecond {
		t.Errorf("Insert too slow: %v (target: < 1ms)", avgInsert)
	}

	// Test read performance
	start = time.Now()
	for i := 0; i < 1000; i++ {
		_ = buffer.GetText(0, 100)
	}
	readDuration := time.Since(start)

	avgRead := readDuration / 1000
	if avgRead > time.Millisecond {
		t.Errorf("Read too slow: %v (target: < 1ms)", avgRead)
	}

	t.Logf("Performance results:")
	t.Logf("  Average insert: %v", avgInsert)
	t.Logf("  Average read:   %v", avgRead)
}
func TestBufferCursorPositionTracking(t *testing.T) {
	buffer := NewBuffer()
	content := "Line 1\nLine 2\nLine 3\nLine 4"
	buffer.Insert(0, content)

	// Test cursor position calculation from offset
	testCases := []struct {
		offset         int64
		expectedLine   int64
		expectedColumn int64
	}{
		{0, 0, 0},  // Start of first line
		{3, 0, 3},  // Middle of first line
		{6, 0, 6},  // End of first line (before newline)
		{7, 1, 0},  // Start of second line
		{10, 1, 3}, // Middle of second line
		{14, 2, 0}, // Start of third line
		{21, 3, 0}, // Start of fourth line
		{27, 3, 6}, // End of content
	}

	for _, tc := range testCases {
		buffer.UpdateCursorFromOffset(tc.offset)
		cursor := buffer.GetCursor()

		if cursor.Line != tc.expectedLine {
			t.Errorf("Offset %d: expected line %d, got %d", tc.offset, tc.expectedLine, cursor.Line)
		}
		if cursor.Column != tc.expectedColumn {
			t.Errorf("Offset %d: expected column %d, got %d", tc.offset, tc.expectedColumn, cursor.Column)
		}
		if cursor.Offset != tc.offset {
			t.Errorf("Offset %d: expected offset %d, got %d", tc.offset, tc.offset, cursor.Offset)
		}
	}
}

func TestBufferLineOperations(t *testing.T) {
	buffer := NewBuffer()
	content := "First line\nSecond line\nThird line\nFourth line"
	buffer.Insert(0, content)

	// Test line count
	lineCount := buffer.GetLineCount()
	expectedLines := int64(4)
	if lineCount != expectedLines {
		t.Errorf("Expected %d lines, got %d", expectedLines, lineCount)
	}

	// Test getting specific lines
	testCases := []struct {
		lineNum  int64
		expected string
	}{
		{0, "First line"},
		{1, "Second line"},
		{2, "Third line"},
		{3, "Fourth line"},
		{4, ""},  // Beyond end
		{-1, ""}, // Negative
	}

	for _, tc := range testCases {
		line := buffer.GetLine(tc.lineNum)
		if line != tc.expected {
			t.Errorf("Line %d: expected '%s', got '%s'", tc.lineNum, tc.expected, line)
		}
	}
}

func TestBufferOffsetConversion(t *testing.T) {
	buffer := NewBuffer()
	content := "Line 1\nLine 2\nLine 3"
	buffer.Insert(0, content)

	// Test converting line/column to offset
	testCases := []struct {
		line           int64
		column         int64
		expectedOffset int64
	}{
		{0, 0, 0},  // Start of first line
		{0, 3, 3},  // Middle of first line
		{1, 0, 7},  // Start of second line
		{1, 3, 10}, // Middle of second line
		{2, 0, 14}, // Start of third line
		{2, 6, 20}, // End of content
	}

	for _, tc := range testCases {
		offset := buffer.GetOffsetFromLineColumn(tc.line, tc.column)
		if offset != tc.expectedOffset {
			t.Errorf("Line %d, Column %d: expected offset %d, got %d",
				tc.line, tc.column, tc.expectedOffset, offset)
		}
	}
}

func TestBufferMetrics(t *testing.T) {
	buffer := NewBuffer()

	// Initial metrics should be zero
	metrics := buffer.GetMetrics()
	if metrics.InsertCount != 0 || metrics.DeleteCount != 0 || metrics.ReadCount != 0 {
		t.Errorf("Initial metrics should be zero, got %+v", metrics)
	}

	// Perform operations and check metrics
	buffer.Insert(0, "test")
	buffer.Insert(4, " content")
	buffer.GetAllText()
	buffer.GetText(0, 4)
	buffer.Delete(0, 4)

	metrics = buffer.GetMetrics()
	if metrics.InsertCount != 2 {
		t.Errorf("Expected 2 inserts, got %d", metrics.InsertCount)
	}
	if metrics.DeleteCount != 1 {
		t.Errorf("Expected 1 delete, got %d", metrics.DeleteCount)
	}
	if metrics.ReadCount != 2 {
		t.Errorf("Expected 2 reads, got %d", metrics.ReadCount)
	}
}

func TestBufferLargeContentHandling(t *testing.T) {
	buffer := NewBuffer()

	// Test with large content (1MB)
	largeContent := make([]byte, 1024*1024)
	for i := range largeContent {
		largeContent[i] = byte('A' + (i % 26))
	}

	start := time.Now()
	err := buffer.Insert(0, string(largeContent))
	insertTime := time.Since(start)

	if err != nil {
		t.Errorf("Insert large content failed: %v", err)
	}

	if insertTime > 100*time.Millisecond {
		t.Errorf("Large content insert too slow: %v (target: < 100ms)", insertTime)
	}

	// Test reading large content
	start = time.Now()
	content := buffer.GetAllText()
	readTime := time.Since(start)

	if len(content) != len(largeContent) {
		t.Errorf("Content length mismatch: expected %d, got %d", len(largeContent), len(content))
	}

	if readTime > 50*time.Millisecond {
		t.Errorf("Large content read too slow: %v (target: < 50ms)", readTime)
	}

	t.Logf("Large content performance:")
	t.Logf("  Insert 1MB: %v", insertTime)
	t.Logf("  Read 1MB:   %v", readTime)
}

func TestBufferMemoryEfficiency(t *testing.T) {
	// Test that buffer operations don't cause excessive memory allocation
	runtime.GC()
	var m1 runtime.MemStats
	runtime.ReadMemStats(&m1)

	buffer := NewBuffer()

	// Perform many small operations
	for i := 0; i < 1000; i++ {
		buffer.Insert(buffer.Length(), "x")
		if i%100 == 0 {
			_ = buffer.GetAllText()
		}
	}

	runtime.GC()
	var m2 runtime.MemStats
	runtime.ReadMemStats(&m2)

	allocatedMemory := m2.Alloc - m1.Alloc

	// Memory usage should be reasonable (less than 1MB for this test)
	if allocatedMemory > 1024*1024 {
		t.Errorf("Excessive memory allocation: %d bytes (target: < 1MB)", allocatedMemory)
	}

	t.Logf("Memory allocated for 1000 operations: %d KB", allocatedMemory/1024)
}

func TestBufferEdgeCases(t *testing.T) {
	buffer := NewBuffer()

	// Test operations on empty buffer
	if buffer.Length() != 0 {
		t.Error("Empty buffer should have length 0")
	}

	text := buffer.GetAllText()
	if text != "" {
		t.Errorf("Empty buffer should return empty string, got '%s'", text)
	}

	// Test invalid positions
	err := buffer.Insert(-1, "test")
	if err != nil {
		t.Errorf("Insert at negative position should not error, got: %v", err)
	}

	err = buffer.Delete(-1, 5)
	if err != nil {
		t.Errorf("Delete with negative start should not error, got: %v", err)
	}

	// Test boundary conditions
	buffer.Insert(0, "test")

	// Insert at end
	err = buffer.Insert(buffer.Length(), " end")
	if err != nil {
		t.Errorf("Insert at end failed: %v", err)
	}

	// Delete beyond end
	err = buffer.Delete(0, buffer.Length()+10)
	if err != nil {
		t.Errorf("Delete beyond end should not error, got: %v", err)
	}
}
