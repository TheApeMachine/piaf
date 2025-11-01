// Package buffer provides high-performance rope data structure implementation
package buffer

import (
	"strings"
	"sync"
	"sync/atomic"
)

const (
	// MaxLeafSize defines the maximum size of a leaf node for optimal performance
	MaxLeafSize = 1024
	// MinLeafSize defines the minimum size before rebalancing
	MinLeafSize = 512
	// RebalanceThreshold defines when to trigger rebalancing
	RebalanceThreshold = 1.5
)

// RopeNode represents a node in the rope data structure
type RopeNode struct {
	isLeaf   bool
	length   int64
	weight   int64     // Cached weight for O(1) operations
	content  []byte    // For leaf nodes only
	left     *RopeNode // For internal nodes
	right    *RopeNode // For internal nodes
	refCount int32     // Reference count for copy-on-write
}

// Rope represents the main rope data structure with memory pooling
type Rope struct {
	root   *RopeNode
	length int64
	pool   *RopePool
}

// RopePool manages memory pools for rope nodes and buffers
type RopePool struct {
	nodePool   sync.Pool
	bufferPool sync.Pool
	maxNodes   int64
	nodeCount  int64
}

// Global rope pool for maximum performance
var globalRopePool = NewRopePool()

// NewRopePool creates a new rope pool with optimized allocation
func NewRopePool() *RopePool {
	pool := &RopePool{
		maxNodes: 10000, // Configurable limit
	}

	pool.nodePool = sync.Pool{
		New: func() any {
			return &RopeNode{}
		},
	}

	pool.bufferPool = sync.Pool{
		New: func() any {
			return make([]byte, 0, MaxLeafSize)
		},
	}

	return pool
}

// getNode retrieves a node from the pool with atomic reference counting
func (p *RopePool) getNode() *RopeNode {
	node := p.nodePool.Get().(*RopeNode)
	// Reset node state efficiently
	*node = RopeNode{refCount: 1}
	atomic.AddInt64(&p.nodeCount, 1)
	return node
}

// putNode returns a node to the pool with reference counting
func (p *RopePool) putNode(node *RopeNode) {
	if node == nil {
		return
	}

	// Use atomic operations for reference counting
	if atomic.AddInt32(&node.refCount, -1) > 0 {
		return // Still referenced elsewhere
	}

	// Return content buffer to pool before clearing
	if node.content != nil && cap(node.content) > 0 {
		p.putBuffer(node.content)
	}

	// Clear references to prevent memory leaks
	node.left = nil
	node.right = nil
	node.content = nil
	node.isLeaf = false
	node.length = 0
	node.weight = 0

	atomic.AddInt64(&p.nodeCount, -1)
	p.nodePool.Put(node)
}

// getBuffer retrieves a buffer from the pool
func (p *RopePool) getBuffer(size int) []byte {
	buf := p.bufferPool.Get().([]byte)
	if cap(buf) < size {
		return make([]byte, 0, size)
	}
	return buf[:0]
}

// putBuffer returns a buffer to the pool
func (p *RopePool) putBuffer(buf []byte) {
	if cap(buf) <= MaxLeafSize*2 {
		p.bufferPool.Put(buf)
	}
}

// NewRope creates a new rope with the given content using the global pool
func NewRope(content string) *Rope {
	rope := &Rope{
		pool:   globalRopePool,
		length: int64(len(content)),
	}

	if len(content) == 0 {
		return rope
	}

	rope.root = rope.buildFromString(content)
	return rope
}

// NewRopeWithPool creates a new rope with a specific pool (for testing)
func NewRopeWithPool(content string, pool *RopePool) *Rope {
	rope := &Rope{
		pool:   pool,
		length: int64(len(content)),
	}

	if len(content) == 0 {
		return rope
	}

	rope.root = rope.buildFromString(content)
	return rope
}

// buildFromString constructs a balanced rope from a string
func (r *Rope) buildFromString(content string) *RopeNode {
	if len(content) <= MaxLeafSize {
		node := r.pool.getNode()
		node.isLeaf = true
		node.length = int64(len(content))
		node.weight = node.length

		// Use buffer pool for content allocation
		buf := r.pool.getBuffer(len(content))
		node.content = buf[:len(content)]
		copy(node.content, content)
		return node
	}

	// Split content for balanced tree
	mid := len(content) / 2
	// Find a good split point (avoid splitting UTF-8 characters)
	for mid < len(content) && (content[mid]&0xC0) == 0x80 {
		mid++
	}

	left := r.buildFromString(content[:mid])
	right := r.buildFromString(content[mid:])

	return r.createInternalNode(left, right)
}

// createInternalNode creates an internal node with proper weight calculation
func (r *Rope) createInternalNode(left, right *RopeNode) *RopeNode {
	node := r.pool.getNode()
	node.isLeaf = false
	node.left = left
	node.right = right
	node.weight = left.length
	node.length = left.length + right.length
	return node
}

// Length returns the total length of the rope
func (r *Rope) Length() int64 {
	return r.length
}

// String converts the rope to a string (for debugging/testing)
func (r *Rope) String() string {
	if r.root == nil {
		return ""
	}

	var builder strings.Builder
	builder.Grow(int(r.length))
	r.collectString(r.root, &builder)
	return builder.String()
}

// collectString recursively collects string content
func (r *Rope) collectString(node *RopeNode, builder *strings.Builder) {
	if node == nil {
		return
	}

	if node.isLeaf {
		builder.Write(node.content)
		return
	}

	r.collectString(node.left, builder)
	r.collectString(node.right, builder)
}

// Insert inserts text at the specified position with copy-on-write semantics
func (r *Rope) Insert(pos int64, text string) *Rope {
	if pos < 0 || pos > r.length {
		return r // Invalid position, return unchanged
	}

	if len(text) == 0 {
		return r
	}

	newRope := &Rope{
		pool:   r.pool,
		length: r.length + int64(len(text)),
	}

	if r.root == nil {
		newRope.root = r.buildFromString(text)
		return newRope
	}

	// Create text node directly instead of full rope
	textNode := r.buildFromString(text)

	switch {
	case pos == 0:
		// Insert at beginning
		newRope.root = r.createInternalNode(textNode, r.copyNode(r.root))
	case pos == r.length:
		// Insert at end
		newRope.root = r.createInternalNode(r.copyNode(r.root), textNode)
	default:
		// Split and insert in middle
		left, right := r.split(pos)
		if left.root == nil {
			newRope.root = r.createInternalNode(textNode, right.root)
		} else if right.root == nil {
			newRope.root = r.createInternalNode(left.root, textNode)
		} else {
			leftText := r.createInternalNode(left.root, textNode)
			newRope.root = r.createInternalNode(leftText, right.root)
		}
	}

	return newRope
}

// Delete removes text from start to end position with copy-on-write semantics
func (r *Rope) Delete(start, end int64) *Rope {
	if start < 0 || end > r.length || start >= end {
		return r // Invalid range, return unchanged
	}

	newRope := &Rope{
		pool:   r.pool,
		length: r.length - (end - start),
	}

	if start == 0 && end == r.length {
		// Delete everything
		return newRope
	}

	if start == 0 {
		// Delete from beginning
		_, right := r.split(end)
		newRope.root = right.root
	} else if end == r.length {
		// Delete to end
		left, _ := r.split(start)
		newRope.root = left.root
	} else {
		// Delete from middle
		left, temp := r.split(start)
		_, right := temp.split(end - start)
		if left.root != nil && right.root != nil {
			newRope.root = r.createInternalNode(left.root, right.root)
		} else if left.root != nil {
			newRope.root = left.root
		} else {
			newRope.root = right.root
		}
	}

	return newRope
}

// Slice returns a substring from start to end position
func (r *Rope) Slice(start, end int64) string {
	if start < 0 || end > r.length || start >= end || r.root == nil {
		return ""
	}

	var builder strings.Builder
	builder.Grow(int(end - start))
	r.sliceRecursive(r.root, 0, start, end, &builder)
	return builder.String()
}

// sliceRecursive recursively extracts a slice from the rope
func (r *Rope) sliceRecursive(node *RopeNode, nodeStart, start, end int64, builder *strings.Builder) {
	if node == nil || nodeStart >= end || nodeStart+node.length <= start {
		return
	}

	if node.isLeaf {
		leafStart := max(0, start-nodeStart)
		leafEnd := min(node.length, end-nodeStart)
		if leafStart < leafEnd {
			builder.Write(node.content[leafStart:leafEnd])
		}
		return
	}

	// Traverse internal node
	r.sliceRecursive(node.left, nodeStart, start, end, builder)
	r.sliceRecursive(node.right, nodeStart+node.weight, start, end, builder)
}

// split splits the rope at the given position, returning two new ropes
func (r *Rope) split(pos int64) (*Rope, *Rope) {
	if pos <= 0 {
		return &Rope{pool: r.pool}, &Rope{root: r.copyNode(r.root), length: r.length, pool: r.pool}
	}
	if pos >= r.length {
		return &Rope{root: r.copyNode(r.root), length: r.length, pool: r.pool}, &Rope{pool: r.pool}
	}

	left, right := r.splitNode(r.root, pos)

	leftRope := &Rope{pool: r.pool}
	rightRope := &Rope{pool: r.pool}

	if left != nil {
		leftRope.root = left
		leftRope.length = r.calculateLength(left)
	}

	if right != nil {
		rightRope.root = right
		rightRope.length = r.calculateLength(right)
	}

	return leftRope, rightRope
}

// splitNode recursively splits a node at the given position
func (r *Rope) splitNode(node *RopeNode, pos int64) (*RopeNode, *RopeNode) {
	if node == nil {
		return nil, nil
	}

	if node.isLeaf {
		if pos <= 0 {
			return nil, r.copyNode(node)
		}
		if pos >= node.length {
			return r.copyNode(node), nil
		}

		// Split leaf node
		leftNode := r.pool.getNode()
		leftNode.isLeaf = true
		leftNode.content = make([]byte, pos)
		copy(leftNode.content, node.content[:pos])
		leftNode.length = pos
		leftNode.weight = pos

		rightNode := r.pool.getNode()
		rightNode.isLeaf = true
		rightNode.content = make([]byte, node.length-pos)
		copy(rightNode.content, node.content[pos:])
		rightNode.length = node.length - pos
		rightNode.weight = node.length - pos

		return leftNode, rightNode
	}

	// Internal node
	if pos <= node.weight {
		// Split in left subtree
		leftLeft, leftRight := r.splitNode(node.left, pos)
		var rightNode *RopeNode
		if leftRight != nil {
			rightNode = r.createInternalNode(leftRight, r.copyNode(node.right))
		} else {
			rightNode = r.copyNode(node.right)
		}
		return leftLeft, rightNode
	} else {
		// Split in right subtree
		rightLeft, rightRight := r.splitNode(node.right, pos-node.weight)
		var leftNode *RopeNode
		if rightLeft != nil {
			leftNode = r.createInternalNode(r.copyNode(node.left), rightLeft)
		} else {
			leftNode = r.copyNode(node.left)
		}
		return leftNode, rightRight
	}
}

// copyNode creates a copy of a node with proper copy-on-write semantics
func (r *Rope) copyNode(node *RopeNode) *RopeNode {
	if node == nil {
		return nil
	}

	// Increment reference count for shared nodes
	atomic.AddInt32(&node.refCount, 1)
	return node
}

// calculateLength calculates the total length of a subtree
func (r *Rope) calculateLength(node *RopeNode) int64 {
	if node == nil {
		return 0
	}
	return node.length
}

// Helper functions
func max(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

func min(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}

// IsBalanced checks if the rope is balanced (for testing/debugging)
func (r *Rope) IsBalanced() bool {
	if r.root == nil {
		return true
	}
	return r.isNodeBalanced(r.root)
}

// isNodeBalanced recursively checks if a node is balanced
func (r *Rope) isNodeBalanced(node *RopeNode) bool {
	if node == nil || node.isLeaf {
		return true
	}

	leftHeight := r.getHeight(node.left)
	rightHeight := r.getHeight(node.right)

	// For rope data structures, we use a more relaxed balance criterion
	// Allow height difference up to 2 for better performance
	if abs(leftHeight-rightHeight) > 2 {
		return false
	}

	return r.isNodeBalanced(node.left) && r.isNodeBalanced(node.right)
}

// getHeight calculates the height of a subtree
func (r *Rope) getHeight(node *RopeNode) int {
	if node == nil {
		return 0
	}
	if node.isLeaf {
		return 1
	}

	leftHeight := r.getHeight(node.left)
	rightHeight := r.getHeight(node.right)

	if leftHeight > rightHeight {
		return leftHeight + 1
	}
	return rightHeight + 1
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

// Rebalance rebalances the rope tree for optimal performance
func (r *Rope) Rebalance() *Rope {
	if r.root == nil || r.IsBalanced() {
		return r
	}

	// Convert to string and rebuild - simple but effective
	content := r.String()
	return NewRopeWithPool(content, r.pool)
}

// Concat concatenates two ropes efficiently
func (r *Rope) Concat(other *Rope) *Rope {
	if r.root == nil {
		return other
	}
	if other.root == nil {
		return r
	}

	newRope := &Rope{
		pool:   r.pool,
		length: r.length + other.length,
		root:   r.createInternalNode(r.copyNode(r.root), r.copyNode(other.root)),
	}

	// Rebalance if the tree becomes too unbalanced
	leftHeight := r.getHeight(newRope.root.left)
	rightHeight := r.getHeight(newRope.root.right)
	if abs(leftHeight-rightHeight) > 2 {
		return newRope.Rebalance()
	}

	return newRope
}

// Clone creates a shallow copy of the rope (shares nodes via COW)
func (r *Rope) Clone() *Rope {
	return &Rope{
		pool:   r.pool,
		length: r.length,
		root:   r.copyNode(r.root),
	}
}

// Release decrements reference counts and cleans up nodes
func (r *Rope) Release() {
	if r.root == nil {
		return
	}

	// Use iterative approach to prevent stack overflow on deep trees
	stack := []*RopeNode{r.root}
	r.root = nil // Clear root immediately

	for len(stack) > 0 {
		// Pop node from stack
		node := stack[len(stack)-1]
		stack = stack[:len(stack)-1]

		if node == nil {
			continue
		}

		// Add children to stack before releasing this node
		if !node.isLeaf {
			if node.left != nil {
				stack = append(stack, node.left)
			}
			if node.right != nil {
				stack = append(stack, node.right)
			}
		}

		// Return node to pool (handles reference counting and buffer cleanup)
		r.pool.putNode(node)
	}
}

// Stats returns rope statistics for debugging and monitoring
func (r *Rope) Stats() RopeStats {
	if r.root == nil {
		return RopeStats{}
	}

	stats := RopeStats{}
	r.collectStats(r.root, &stats)
	stats.Height = r.getHeight(r.root)
	stats.IsBalanced = r.IsBalanced()
	return stats
}

// RopeStats contains rope performance statistics
type RopeStats struct {
	NodeCount     int
	LeafCount     int
	InternalCount int
	Height        int
	IsBalanced    bool
	TotalBytes    int64
}

// collectStats recursively collects statistics
func (r *Rope) collectStats(node *RopeNode, stats *RopeStats) {
	if node == nil {
		return
	}

	stats.NodeCount++
	if node.isLeaf {
		stats.LeafCount++
		stats.TotalBytes += int64(len(node.content))
	} else {
		stats.InternalCount++
		r.collectStats(node.left, stats)
		r.collectStats(node.right, stats)
	}
}

// GetPoolStats returns memory pool statistics
func (p *RopePool) GetStats() PoolStats {
	return PoolStats{
		NodeCount: atomic.LoadInt64(&p.nodeCount),
		MaxNodes:  p.maxNodes,
	}
}

// PoolStats contains memory pool statistics
type PoolStats struct {
	NodeCount int64
	MaxNodes  int64
}
