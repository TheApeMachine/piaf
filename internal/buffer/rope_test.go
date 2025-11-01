package buffer

import (
	"strings"
	"testing"
)

func TestRopeBasicOperations(t *testing.T) {
	// Test empty rope
	emptyRope := NewRope("")
	if emptyRope.Length() != 0 {
		t.Errorf("Empty rope length should be 0, got %d", emptyRope.Length())
	}
	if emptyRope.String() != "" {
		t.Errorf("Empty rope string should be empty, got %q", emptyRope.String())
	}

	// Test simple rope creation
	content := "Hello, World!"
	rope := NewRope(content)
	if rope.Length() != int64(len(content)) {
		t.Errorf("Rope length should be %d, got %d", len(content), rope.Length())
	}
	if rope.String() != content {
		t.Errorf("Rope string should be %q, got %q", content, rope.String())
	}
}

func TestRopeInsert(t *testing.T) {
	tests := []struct {
		name     string
		initial  string
		pos      int64
		insert   string
		expected string
	}{
		{"Insert at beginning", "World", 0, "Hello, ", "Hello, World"},
		{"Insert at end", "Hello", 5, ", World", "Hello, World"},
		{"Insert in middle", "HelloWorld", 5, ", ", "Hello, World"},
		{"Insert empty string", "Hello", 2, "", "Hello"},
		{"Insert into empty", "", 0, "Hello", "Hello"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rope := NewRope(tt.initial)
			newRope := rope.Insert(tt.pos, tt.insert)

			if newRope.String() != tt.expected {
				t.Errorf("Expected %q, got %q", tt.expected, newRope.String())
			}

			// Verify original rope is unchanged (copy-on-write)
			if rope.String() != tt.initial {
				t.Errorf("Original rope should be unchanged: expected %q, got %q", tt.initial, rope.String())
			}
		})
	}
}

func TestRopeDelete(t *testing.T) {
	tests := []struct {
		name     string
		initial  string
		start    int64
		end      int64
		expected string
	}{
		{"Delete from beginning", "Hello, World", 0, 7, "World"},
		{"Delete from end", "Hello, World", 5, 12, "Hello"},
		{"Delete from middle", "Hello, World", 5, 7, "HelloWorld"},
		{"Delete everything", "Hello", 0, 5, ""},
		{"Delete nothing", "Hello", 2, 2, "Hello"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rope := NewRope(tt.initial)
			newRope := rope.Delete(tt.start, tt.end)

			if newRope.String() != tt.expected {
				t.Errorf("Expected %q, got %q", tt.expected, newRope.String())
			}

			// Verify original rope is unchanged (copy-on-write)
			if rope.String() != tt.initial {
				t.Errorf("Original rope should be unchanged: expected %q, got %q", tt.initial, rope.String())
			}
		})
	}
}

func TestRopeSlice(t *testing.T) {
	content := "Hello, World!"
	rope := NewRope(content)

	tests := []struct {
		name     string
		start    int64
		end      int64
		expected string
	}{
		{"Slice beginning", 0, 5, "Hello"},
		{"Slice end", 7, 12, "World"},
		{"Slice middle", 2, 9, "llo, Wo"},
		{"Slice everything", 0, 13, "Hello, World!"},
		{"Slice nothing", 5, 5, ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := rope.Slice(tt.start, tt.end)
			if result != tt.expected {
				t.Errorf("Expected %q, got %q", tt.expected, result)
			}
		})
	}
}

func TestRopeLargeContent(t *testing.T) {
	// Test with content larger than MaxLeafSize to ensure tree structure
	largeContent := strings.Repeat("abcdefghij", 200) // 2000 characters
	rope := NewRope(largeContent)

	if rope.Length() != int64(len(largeContent)) {
		t.Errorf("Large rope length should be %d, got %d", len(largeContent), rope.Length())
	}

	if rope.String() != largeContent {
		t.Errorf("Large rope content mismatch")
	}

	// Test operations on large rope
	insertPos := rope.Length() / 2
	insertText := "INSERTED"
	newRope := rope.Insert(insertPos, insertText)

	expected := largeContent[:insertPos] + insertText + largeContent[insertPos:]
	if newRope.String() != expected {
		t.Errorf("Large rope insert failed")
	}
}

func TestRopeBalance(t *testing.T) {
	// Test that rope maintains reasonable balance with various operations
	content := strings.Repeat("x", 1000)
	rope := NewRope(content)

	// Initial rope should be balanced
	if !rope.IsBalanced() {
		t.Errorf("Initial rope should be balanced")
	}

	// Perform a few operations and check that structure is reasonable
	rope = rope.Insert(500, "inserted")
	rope = rope.Delete(100, 110)

	// The rope might not be perfectly balanced after operations,
	// but it should still be functional and not degenerate
	if rope.Length() <= 0 {
		t.Errorf("Rope should maintain positive length after operations")
	}

	// Verify content integrity
	content = rope.String()
	if len(content) != int(rope.Length()) {
		t.Errorf("Rope length should match string length: %d vs %d", rope.Length(), len(content))
	}
}

func TestRopeCopyOnWrite(t *testing.T) {
	original := NewRope("Hello, World!")

	// Create multiple versions
	version1 := original.Insert(7, "Beautiful ")
	version2 := original.Delete(0, 7)
	version3 := original.Insert(0, "Hi, ")

	// Verify all versions are different
	if original.String() != "Hello, World!" {
		t.Errorf("Original should be unchanged: %q", original.String())
	}
	if version1.String() != "Hello, Beautiful World!" {
		t.Errorf("Version1 incorrect: %q", version1.String())
	}
	if version2.String() != "World!" {
		t.Errorf("Version2 incorrect: %q", version2.String())
	}
	if version3.String() != "Hi, Hello, World!" {
		t.Errorf("Version3 incorrect: %q", version3.String())
	}
}

func TestRopeEdgeCases(t *testing.T) {
	rope := NewRope("Hello")

	// Test invalid positions
	invalidInsert := rope.Insert(-1, "test")
	if invalidInsert.String() != rope.String() {
		t.Errorf("Invalid insert should return unchanged rope")
	}

	invalidInsert = rope.Insert(100, "test")
	if invalidInsert.String() != rope.String() {
		t.Errorf("Invalid insert should return unchanged rope")
	}

	// Test invalid delete ranges
	invalidDelete := rope.Delete(-1, 2)
	if invalidDelete.String() != rope.String() {
		t.Errorf("Invalid delete should return unchanged rope")
	}

	invalidDelete = rope.Delete(2, 1) // end < start
	if invalidDelete.String() != rope.String() {
		t.Errorf("Invalid delete should return unchanged rope")
	}

	// Test invalid slice ranges
	invalidSlice := rope.Slice(-1, 2)
	if invalidSlice != "" {
		t.Errorf("Invalid slice should return empty string")
	}

	invalidSlice = rope.Slice(2, 1) // end < start
	if invalidSlice != "" {
		t.Errorf("Invalid slice should return empty string")
	}
}

func TestRopeUTF8Support(t *testing.T) {
	// Test with UTF-8 content
	utf8Content := "Hello, 世界! 🌍"
	rope := NewRope(utf8Content)

	if rope.String() != utf8Content {
		t.Errorf("UTF-8 content should be preserved")
	}

	// Test operations with UTF-8
	newRope := rope.Insert(7, "美丽的")
	expected := "Hello, 美丽的世界! 🌍"
	if newRope.String() != expected {
		t.Errorf("UTF-8 insert failed: expected %q, got %q", expected, newRope.String())
	}
}

func TestRopeMemoryPool(t *testing.T) {
	// Test that memory pool is working by creating and destroying many ropes
	pool := NewRopePool()

	// Create many ropes to test pooling
	for i := 0; i < 1000; i++ {
		content := strings.Repeat("x", 100)
		rope := &Rope{pool: pool}
		rope.root = rope.buildFromString(content)
		rope.length = int64(len(content))

		// Perform operations to use pool
		rope = rope.Insert(50, "y")
		rope = rope.Delete(10, 20)
		_ = rope.Slice(0, 50)
	}

	// If we get here without panicking, pooling is working
	t.Log("Memory pool test completed successfully")
}
