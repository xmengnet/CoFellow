package data

import (
	"reflect"
	"testing"
)

func TestList_EnqueueDequeueIsFIFO(t *testing.T) {
	l := New[string]()
	l.Enqueue(NewElement("a"))
	l.Enqueue(NewElement("b"))
	l.Enqueue(NewElement("c"))
	if l.Len() != 3 {
		t.Fatalf("Len = %d", l.Len())
	}
	var got []string
	for !l.Empty() {
		e, ok := l.Dequeue()
		if !ok {
			t.Fatal("Dequeue reported empty while not empty")
		}
		got = append(got, e.Value)
	}
	if want := []string{"a", "b", "c"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("Dequeue order = %v, want %v", got, want)
	}
	if _, ok := l.Dequeue(); ok {
		t.Fatal("Dequeue on an empty list must report false")
	}
	if !l.Empty() || l.Len() != 0 {
		t.Fatal("list should be empty")
	}
}

func TestList_EnqueueMovesExistingEntry(t *testing.T) {
	l := New[string]()
	a, b := NewElement("a"), NewElement("b")
	l.Enqueue(a)
	l.Enqueue(b)
	// Re-enqueueing "a" unlinks it first, so it ends up at the front and the
	// list still holds two entries.
	l.Enqueue(a)
	if l.Len() != 2 {
		t.Fatalf("Len = %d, want 2", l.Len())
	}
	if got := l.Values(); !reflect.DeepEqual(got, []string{"b", "a"}) {
		t.Fatalf("Values = %v, want [b a]", got)
	}
}

func TestList_MovesBetweenLists(t *testing.T) {
	// This is the property dagre's greedy feedback arc set relies on: moving an
	// element to another list removes it from the first one.
	first := New[string]()
	second := New[string]()
	a := NewElement("a")
	first.Enqueue(a)
	second.Enqueue(a)
	if first.Len() != 0 {
		t.Fatalf("first list len = %d, want 0", first.Len())
	}
	if got := second.Values(); !reflect.DeepEqual(got, []string{"a"}) {
		t.Fatalf("second = %v", got)
	}
	if e, ok := second.Dequeue(); !ok || e.Value != "a" {
		t.Fatalf("dequeue = %v %v", e, ok)
	}
	if a.Linked() {
		t.Fatal("dequeued element must not be linked")
	}
}

func TestList_Remove(t *testing.T) {
	l := New[int]()
	a, b := NewElement(1), NewElement(2)
	l.Enqueue(a)
	l.Enqueue(b)
	if b.Linked() != true {
		t.Fatal("b should be linked")
	}
	l.Remove(b)
	if l.Len() != 1 {
		t.Fatalf("Remove failed: %v len=%d", l.Values(), l.Len())
	}
	l.Remove(NewElement(42)) // no-op
}

func TestList_String(t *testing.T) {
	l := New[string]()
	l.Enqueue(NewElement("a"))
	l.Enqueue(NewElement("b"))
	if got := l.String(); got != "[a, b]" {
		t.Fatalf("String = %q", got)
	}
}
