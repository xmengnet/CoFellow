// Package data holds the small data structures dagre needs (the doubly linked
// list from dagre's src/dagre/data/list.js).
package data

import (
	"fmt"
	"strings"
)

// Element is one entry of a List. Links live on the element (like the `_next`/
// `_prev` properties of the JavaScript entries), so an element can be moved
// from one list to another: enqueueing it elsewhere unlinks it from the list it
// was in, exactly like upstream.
type Element[T any] struct {
	Value T
	prev  *Element[T]
	next  *Element[T]
}

// NewElement wraps v in an element that is not in any list yet.
func NewElement[T any](v T) *Element[T] { return &Element[T]{Value: v} }

// Linked reports whether the element is currently part of a list.
func (e *Element[T]) Linked() bool { return e != nil && e.prev != nil && e.next != nil }

// List is a doubly linked list with O(1) enqueue/dequeue, following
// src/dagre/data/list.js: Enqueue prepends, Dequeue removes from the tail, so
// entries come out in enqueue order (FIFO).
type List[T any] struct {
	// The length is not tracked: an element can be moved between lists, and a
	// shared counter would have to reach into the list it is leaving (the JS
	// implementation has no size at all). Len walks the list instead.
	sentinel *Element[T]
}

// New returns an empty list.
func New[T any]() *List[T] {
	sentinel := &Element[T]{}
	sentinel.prev = sentinel
	sentinel.next = sentinel
	return &List[T]{sentinel: sentinel}
}

// Len returns the number of entries.
func (l *List[T]) Len() int {
	n := 0
	for curr := l.sentinel.next; curr != l.sentinel; curr = curr.next {
		n++
	}
	return n
}

// Empty reports whether the list holds no entries.
func (l *List[T]) Empty() bool { return l.sentinel.next == l.sentinel }

// Enqueue adds e at the front of the list, first unlinking it when it is
// already linked somewhere.
func (l *List[T]) Enqueue(e *Element[T]) {
	if e.Linked() {
		unlink(e)
	}
	sentinel := l.sentinel
	e.next = sentinel.next
	sentinel.next.prev = e
	sentinel.next = e
	e.prev = sentinel
}

// Dequeue removes and returns the last entry of the list.
func (l *List[T]) Dequeue() (*Element[T], bool) {
	sentinel := l.sentinel
	entry := sentinel.prev
	if entry == sentinel {
		return nil, false
	}
	unlink(entry)
	return entry, true
}

// Remove unlinks e if it is in a list.
func (l *List[T]) Remove(e *Element[T]) {
	if !e.Linked() {
		return
	}
	unlink(e)
}

func unlink[T any](e *Element[T]) {
	e.prev.next = e.next
	e.next.prev = e.prev
	e.prev = nil
	e.next = nil
}

// Values returns the entries from tail to head, i.e. in dequeue order; that is
// the order dagre's List#toString prints them in.
func (l *List[T]) Values() []T {
	var out []T
	for curr := l.sentinel.prev; curr != l.sentinel; curr = curr.prev {
		out = append(out, curr.Value)
	}
	return out
}

// String renders the list like `List#toString` in dagre.
func (l *List[T]) String() string {
	parts := make([]string, 0, l.Len())
	for _, v := range l.Values() {
		parts = append(parts, fmt.Sprintf("%v", v))
	}
	return "[" + strings.Join(parts, ", ") + "]"
}
