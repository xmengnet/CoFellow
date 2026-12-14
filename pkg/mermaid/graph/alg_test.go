package graph

import (
	"reflect"
	"testing"
)

func TestDfs_PreorderAndPostorder(t *testing.T) {
	g := New()
	g.SetEdge("a", "b", nil)
	g.SetEdge("a", "c", nil)
	g.SetEdge("b", "d", nil)

	pre, err := Preorder(g, []string{"a"})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"a", "b", "d", "c"}; !reflect.DeepEqual(pre, want) {
		t.Fatalf("Preorder = %v, want %v", pre, want)
	}
	post, err := Postorder(g, []string{"a"})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"d", "b", "c", "a"}; !reflect.DeepEqual(post, want) {
		t.Fatalf("Postorder = %v, want %v", post, want)
	}
}

func TestDfs_UnknownStartNode(t *testing.T) {
	g := New()
	if _, err := Preorder(g, []string{"nope"}); err == nil {
		t.Fatal("expected an error for an unknown start node")
	}
}

func TestTarjan_StronglyConnectedComponents(t *testing.T) {
	g := New()
	g.SetPath([]string{"a", "b", "c", "a"})
	g.SetEdge("c", "d", nil)
	cmpts := Tarjan(g)
	if len(cmpts) != 2 {
		t.Fatalf("components = %v", cmpts)
	}
	// Tarjan emits a component once its root's lowlink equals its index, so the
	// single node d comes before the [a b c] cycle.
	if len(cmpts[0]) != 1 || len(cmpts[1]) != 3 {
		t.Fatalf("components = %v", cmpts)
	}
}

func TestFindCycles_And_IsAcyclic(t *testing.T) {
	acyclic := New()
	acyclic.SetPath([]string{"a", "b", "c"})
	if cycles := FindCycles(acyclic); len(cycles) != 0 {
		t.Fatalf("cycles = %v", cycles)
	}
	if !IsAcyclic(acyclic) {
		t.Fatal("chain should be acyclic")
	}

	cyclic := New()
	cyclic.SetPath([]string{"a", "b", "c", "a"})
	if cycles := FindCycles(cyclic); len(cycles) != 1 || len(cycles[0]) != 3 {
		t.Fatalf("cycles = %v", cycles)
	}
	if IsAcyclic(cyclic) {
		t.Fatal("cycle should not be acyclic")
	}

	selfLoop := New()
	selfLoop.SetEdge("a", "a", nil)
	if cycles := FindCycles(selfLoop); len(cycles) != 1 {
		t.Fatalf("self loop cycles = %v", cycles)
	}
}

func TestTopsort_OrdersDependencies(t *testing.T) {
	g := New()
	g.SetEdge("a", "b", nil)
	g.SetEdge("a", "c", nil)
	g.SetEdge("b", "d", nil)
	order, err := Topsort(g)
	if err != nil {
		t.Fatal(err)
	}
	pos := map[string]int{}
	for i, v := range order {
		pos[v] = i
	}
	if len(order) != 4 || pos["a"] > pos["b"] || pos["b"] > pos["d"] || pos["a"] > pos["c"] {
		t.Fatalf("topsort = %v", order)
	}
}
