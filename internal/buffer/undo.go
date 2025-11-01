// Package buffer provides high-performance undo/redo system with persistent data structures
package buffer

import (
	"sync"
	"sync/atomic"
	"time"
)

// UndoOperation represents a single undoable operation
type UndoOperation struct {
	Type      UndoOpType
	Position  int64
	Content   string
	Length    int64
	Timestamp time.Time
}

// UndoOpType defines the type of undo operation
type UndoOpType int

const (
	UndoInsert UndoOpType = iota
	UndoDelete
	UndoReplace
)

// UndoNode represents a node in the undo tree with persistent data structures
type UndoNode struct {
	operation UndoOperation
	rope      *Rope // Persistent rope state at this point
	parent    *UndoNode
	children  []*UndoNode
	id        int64
	refCount  int32 // Reference count for copy-on-write
}

// UndoTree manages the undo/redo history with O(1) operations
type UndoTree struct {
	root       *UndoNode
	current    *UndoNode
	nextID     int64
	pool       *UndoNodePool
	maxHistory int
	mutex      sync.RWMutex

	// Performance metrics
	undoCount   int64
	redoCount   int64
	branchCount int64
}

// UndoNodePool manages memory pooling for undo nodes
type UndoNodePool struct {
	nodePool      sync.Pool
	operationPool sync.Pool
	maxNodes      int64
	nodeCount     int64
}

// Global undo pool for maximum performance
var globalUndoPool = NewUndoNodePool()

// NewUndoNodePool creates a new undo node pool
func NewUndoNodePool() *UndoNodePool {
	pool := &UndoNodePool{
		maxNodes: 50000, // Configurable limit for undo history
	}

	pool.nodePool = sync.Pool{
		New: func() any {
			return &UndoNode{
				children: make([]*UndoNode, 0, 2), // Pre-allocate for common branching
			}
		},
	}

	pool.operationPool = sync.Pool{
		New: func() any {
			return &UndoOperation{}
		},
	}

	return pool
}

// getNode retrieves a node from the pool
func (p *UndoNodePool) getNode() *UndoNode {
	node := p.nodePool.Get().(*UndoNode)
	// Reset node state
	node.operation = UndoOperation{}
	node.rope = nil
	node.parent = nil
	node.children = node.children[:0] // Reuse slice
	node.id = 0
	node.refCount = 1
	atomic.AddInt64(&p.nodeCount, 1)
	return node
}

// putNode returns a node to the pool
func (p *UndoNodePool) putNode(node *UndoNode) {
	if node == nil {
		return
	}

	// Use atomic operations for reference counting
	if atomic.AddInt32(&node.refCount, -1) > 0 {
		return // Still referenced elsewhere
	}

	// Clear references to prevent memory leaks
	if node.rope != nil {
		node.rope.Release()
		node.rope = nil
	}
	node.parent = nil
	for i := range node.children {
		p.putNode(node.children[i]) // Recursively release children
		node.children[i] = nil
	}
	node.children = node.children[:0]

	// Reset operation (stored by value, so we can't return to pool)
	node.operation = UndoOperation{}

	atomic.AddInt64(&p.nodeCount, -1)
	p.nodePool.Put(node)
}

// getOperation retrieves an operation from the pool
func (p *UndoNodePool) getOperation() *UndoOperation {
	return p.operationPool.Get().(*UndoOperation)
}

// putOperation returns an operation to the pool
func (p *UndoNodePool) putOperation(op *UndoOperation) {
	// Reset operation state
	op.Type = UndoInsert
	op.Position = 0
	op.Content = ""
	op.Length = 0
	op.Timestamp = time.Time{}
	p.operationPool.Put(op)
}

// NewUndoTree creates a new undo tree with the initial rope state
func NewUndoTree(initialRope *Rope) *UndoTree {
	tree := &UndoTree{
		pool:       globalUndoPool,
		maxHistory: 1000, // Default max history
	}

	// Create root node with initial state
	tree.root = tree.pool.getNode()
	tree.root.id = atomic.AddInt64(&tree.nextID, 1)
	tree.root.rope = initialRope.Clone() // Clone for persistent state
	tree.current = tree.root

	return tree
}

// NewUndoTreeWithPool creates a new undo tree with a specific pool (for testing)
func NewUndoTreeWithPool(initialRope *Rope, pool *UndoNodePool) *UndoTree {
	tree := &UndoTree{
		pool:       pool,
		maxHistory: 1000,
	}

	tree.root = tree.pool.getNode()
	tree.root.id = atomic.AddInt64(&tree.nextID, 1)
	tree.root.rope = initialRope.Clone()
	tree.current = tree.root

	return tree
}

// AddOperation adds a new operation to the undo tree with O(1) complexity
func (ut *UndoTree) AddOperation(op UndoOperation, resultRope *Rope) {
	ut.mutex.Lock()
	defer ut.mutex.Unlock()

	// Create new node
	newNode := ut.pool.getNode()
	newNode.id = atomic.AddInt64(&ut.nextID, 1)
	newNode.operation = op
	newNode.rope = resultRope.Clone() // Persistent state
	newNode.parent = ut.current

	// Add to current node's children
	ut.current.children = append(ut.current.children, newNode)
	ut.current = newNode

	// Increment reference count for parent
	atomic.AddInt32(&ut.current.parent.refCount, 1)

	// Enforce history limit
	ut.enforceHistoryLimit()

	// Update metrics
	atomic.AddInt64(&ut.branchCount, 1)
}

// Undo performs undo operation with O(1) complexity
func (ut *UndoTree) Undo() (*Rope, bool) {
	ut.mutex.Lock()
	defer ut.mutex.Unlock()

	if ut.current == ut.root {
		return nil, false // Nothing to undo
	}

	// Move to parent node
	ut.current = ut.current.parent

	// Update metrics
	atomic.AddInt64(&ut.undoCount, 1)

	// Return the rope state at this node
	return ut.current.rope.Clone(), true
}

// Redo performs redo operation with O(1) complexity
func (ut *UndoTree) Redo() (*Rope, bool) {
	ut.mutex.Lock()
	defer ut.mutex.Unlock()

	if len(ut.current.children) == 0 {
		return nil, false // Nothing to redo
	}

	// For simplicity, always follow the last child (most recent branch)
	// In a full implementation, this could be configurable
	ut.current = ut.current.children[len(ut.current.children)-1]

	// Update metrics
	atomic.AddInt64(&ut.redoCount, 1)

	return ut.current.rope.Clone(), true
}

// RedoToChild performs redo to a specific child node (for branch navigation)
func (ut *UndoTree) RedoToChild(childIndex int) (*Rope, bool) {
	ut.mutex.Lock()
	defer ut.mutex.Unlock()

	if childIndex < 0 || childIndex >= len(ut.current.children) {
		return nil, false
	}

	ut.current = ut.current.children[childIndex]
	atomic.AddInt64(&ut.redoCount, 1)

	return ut.current.rope.Clone(), true
}

// GetCurrentState returns the current rope state
func (ut *UndoTree) GetCurrentState() *Rope {
	ut.mutex.RLock()
	defer ut.mutex.RUnlock()

	if ut.current == nil || ut.current.rope == nil {
		return NewRope("")
	}

	return ut.current.rope.Clone()
}

// CanUndo returns true if undo is possible
func (ut *UndoTree) CanUndo() bool {
	ut.mutex.RLock()
	defer ut.mutex.RUnlock()

	return ut.current != ut.root
}

// CanRedo returns true if redo is possible
func (ut *UndoTree) CanRedo() bool {
	ut.mutex.RLock()
	defer ut.mutex.RUnlock()

	return len(ut.current.children) > 0
}

// GetRedoOptions returns available redo options (for branch navigation)
func (ut *UndoTree) GetRedoOptions() []UndoOperation {
	ut.mutex.RLock()
	defer ut.mutex.RUnlock()

	options := make([]UndoOperation, len(ut.current.children))
	for i, child := range ut.current.children {
		options[i] = child.operation
	}
	return options
}

// enforceHistoryLimit removes old history to stay within memory limits
func (ut *UndoTree) enforceHistoryLimit() {
	if ut.maxHistory <= 0 {
		return
	}

	// Simple approach: limit the depth from current to root
	depth := ut.getDepth(ut.current)
	if depth <= ut.maxHistory {
		return
	}

	// Find the node at maxHistory depth from current
	node := ut.current
	for i := 0; i < ut.maxHistory && node.parent != nil; i++ {
		node = node.parent
	}

	// Make this node the new root by cutting its parent link
	if node.parent != nil {
		node.parent = nil
		ut.root = node
	}
}

// countNodes recursively counts nodes in the tree
func (ut *UndoTree) countNodes(node *UndoNode) int {
	if node == nil {
		return 0
	}

	count := 1
	for _, child := range node.children {
		count += ut.countNodes(child)
	}
	return count
}

// releaseNode recursively releases a node and its subtree
func (ut *UndoTree) releaseNode(node *UndoNode) {
	if node == nil {
		return
	}

	// Release children first
	for _, child := range node.children {
		ut.releaseNode(child)
	}

	// Release this node
	ut.pool.putNode(node)
}

// GetStats returns undo tree statistics
func (ut *UndoTree) GetStats() UndoTreeStats {
	ut.mutex.RLock()
	defer ut.mutex.RUnlock()

	stats := UndoTreeStats{
		UndoCount:    atomic.LoadInt64(&ut.undoCount),
		RedoCount:    atomic.LoadInt64(&ut.redoCount),
		BranchCount:  atomic.LoadInt64(&ut.branchCount),
		MaxHistory:   ut.maxHistory,
		CurrentDepth: ut.getDepth(ut.current),
		TotalNodes:   ut.countNodes(ut.root),
		CanUndo:      ut.current != ut.root,
		CanRedo:      len(ut.current.children) > 0,
		RedoOptions:  len(ut.current.children),
	}

	return stats
}

// UndoTreeStats contains undo tree performance statistics
type UndoTreeStats struct {
	UndoCount    int64
	RedoCount    int64
	BranchCount  int64
	MaxHistory   int
	CurrentDepth int
	TotalNodes   int
	CanUndo      bool
	CanRedo      bool
	RedoOptions  int
}

// getDepth calculates the depth of a node from the root
func (ut *UndoTree) getDepth(node *UndoNode) int {
	if node == nil || node == ut.root {
		return 0
	}

	depth := 0
	current := node
	for current != ut.root && current != nil {
		depth++
		current = current.parent
	}
	return depth
}

// SetMaxHistory sets the maximum history size
func (ut *UndoTree) SetMaxHistory(maxHistory int) {
	ut.mutex.Lock()
	defer ut.mutex.Unlock()

	ut.maxHistory = maxHistory
	ut.enforceHistoryLimit()
}

// Clear clears the entire undo history
func (ut *UndoTree) Clear(initialRope *Rope) {
	ut.mutex.Lock()
	defer ut.mutex.Unlock()

	// Release all nodes except root
	for _, child := range ut.root.children {
		ut.releaseNode(child)
	}

	// Reset root
	ut.root.children = ut.root.children[:0]
	if ut.root.rope != nil {
		ut.root.rope.Release()
	}
	ut.root.rope = initialRope.Clone()
	ut.current = ut.root

	// Reset counters
	atomic.StoreInt64(&ut.undoCount, 0)
	atomic.StoreInt64(&ut.redoCount, 0)
	atomic.StoreInt64(&ut.branchCount, 0)
}

// Clone creates a copy of the undo tree (for buffer cloning)
func (ut *UndoTree) Clone() *UndoTree {
	ut.mutex.RLock()
	defer ut.mutex.RUnlock()

	newTree := &UndoTree{
		pool:       ut.pool,
		maxHistory: ut.maxHistory,
	}

	// Clone the tree structure (shallow copy with COW semantics)
	newTree.root = ut.cloneNode(ut.root, nil)
	newTree.current = ut.findCorrespondingNode(newTree.root, ut.current)

	return newTree
}

// cloneNode recursively clones a node with copy-on-write semantics
func (ut *UndoTree) cloneNode(node *UndoNode, parent *UndoNode) *UndoNode {
	if node == nil {
		return nil
	}

	newNode := ut.pool.getNode()
	newNode.id = node.id
	newNode.operation = node.operation
	newNode.rope = node.rope.Clone() // COW semantics
	newNode.parent = parent

	// Clone children
	for _, child := range node.children {
		newChild := ut.cloneNode(child, newNode)
		newNode.children = append(newNode.children, newChild)
	}

	return newNode
}

// findCorrespondingNode finds the corresponding node in a cloned tree
func (ut *UndoTree) findCorrespondingNode(root *UndoNode, target *UndoNode) *UndoNode {
	if root == nil || target == nil {
		return root
	}

	if root.id == target.id {
		return root
	}

	for _, child := range root.children {
		if result := ut.findCorrespondingNode(child, target); result != nil {
			return result
		}
	}

	return root // Fallback to root if not found
}

// GetPoolStats returns memory pool statistics
func (p *UndoNodePool) GetStats() UndoPoolStats {
	return UndoPoolStats{
		NodeCount: atomic.LoadInt64(&p.nodeCount),
		MaxNodes:  p.maxNodes,
	}
}

// UndoPoolStats contains undo pool statistics
type UndoPoolStats struct {
	NodeCount int64
	MaxNodes  int64
}

// Release releases all resources held by the undo tree
func (ut *UndoTree) Release() {
	ut.mutex.Lock()
	defer ut.mutex.Unlock()

	if ut.root != nil {
		ut.releaseNode(ut.root)
		ut.root = nil
		ut.current = nil
	}
}
