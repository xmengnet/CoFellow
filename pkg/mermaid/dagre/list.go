package dagre

import "liyp.cc/cofellow/pkg/mermaid/graph/data"

// Ported from src/dagre/data/list.js. The list itself is shared with the graph
// package (dagre only needs it for the greedy feedback arc set), so this file
// just re-exports it under the dagre namespace.

// List is dagre's doubly linked list.
type List[T comparable] = data.List[T]

// NewList returns an empty list.
func NewList[T comparable]() *List[T] { return data.New[T]() }
