package classdiagram

import (
	"strings"
	"testing"
)

func mustParse(t *testing.T, src string) *Diagram {
	t.Helper()
	d, err := Parse(src)
	if err != nil {
		t.Fatalf("Parse: %v\n%s", err, src)
	}
	return d
}

func TestParse_Classes_MembersAndMethods(t *testing.T) {
	d := mustParse(t, `classDiagram
    class Animal {
      +int age
      -String name
      #bool alive
      ~int legs
      +eat(String food) bool
      -sleep()
      +makeSound()$
      +staticInit()$
    }
`)
	c := d.Class("Animal")
	if c == nil {
		t.Fatal("class Animal not found")
	}
	if len(c.Members) != 4 {
		t.Fatalf("members = %d, want 4: %+v", len(c.Members), c.Members)
	}
	want := []string{"+int age", "-String name", "#bool alive", "~int legs"}
	for i, m := range c.Members {
		if got := m.Display(); got != want[i] {
			t.Errorf("member %d = %q, want %q", i, got, want[i])
		}
	}
	if len(c.Methods) != 4 {
		t.Fatalf("methods = %d, want 4: %+v", len(c.Methods), c.Methods)
	}
	wantMethods := []string{"+eat(String food) : bool", "-sleep()", "+makeSound()", "+staticInit()"}
	for i, m := range c.Methods {
		if got := m.Display(); got != wantMethods[i] {
			t.Errorf("method %d = %q, want %q", i, got, wantMethods[i])
		}
	}
	if c.Methods[3].Classifier != "$" {
		t.Errorf("staticInit classifier = %q", c.Methods[3].Classifier)
	}
	if c.Methods[1].Visibility != VisibilityPrivate {
		t.Errorf("sleep visibility = %q", c.Methods[1].Visibility)
	}
}

func TestParse_ClassLabelAndGeneric(t *testing.T) {
	d := mustParse(t, `classDiagram
    class Stack~T~ {
      +push(T item)
      +T pop()
    }
    class Shape["A geometric shape"] {
      +area() double
    }
`)
	stack := d.Class("Stack")
	if stack == nil {
		t.Fatal("Stack not found")
	}
	if stack.Type != "T" {
		t.Errorf("type = %q", stack.Type)
	}
	if got := stack.Title(); got != "Stack<T>" {
		t.Errorf("title = %q", got)
	}
	if len(stack.Methods) != 2 {
		t.Fatalf("methods = %d", len(stack.Methods))
	}
	if got := stack.Methods[1].Display(); got != "+T pop()" {
		t.Errorf("method = %q", got)
	}
	shape := d.Class("Shape")
	if shape == nil {
		t.Fatal("Shape not found")
	}
	if shape.Label != "A geometric shape" {
		t.Errorf("label = %q", shape.Label)
	}
}

func TestParse_Relations_AllMarkers(t *testing.T) {
	d := mustParse(t, `classDiagram
    Animal <|-- Duck
    Animal <|.. Fish
    Animal *-- Leg
    Animal o-- Tail
    Animal --> Owner
    Animal ..> Food
    Animal ..|> Alive
    Animal --|> Base
    Animal "1" --> "0..*" Group : belongs to
    Animal -- Group2
`)
	want := []struct {
		id1, id2 string
		t1, t2   RelationType
		line     LineType
		card1    string
		card2    string
		title    string
	}{
		{"Animal", "Duck", RelExtension, RelNone, LineSolid, "", "", ""},
		{"Animal", "Fish", RelExtension, RelNone, LineDotted, "", "", ""},
		{"Animal", "Leg", RelComposition, RelNone, LineSolid, "", "", ""},
		{"Animal", "Tail", RelAggregation, RelNone, LineSolid, "", "", ""},
		{"Animal", "Owner", RelNone, RelDependency, LineSolid, "", "", ""},
		{"Animal", "Food", RelNone, RelDependency, LineDotted, "", "", ""},
		{"Animal", "Alive", RelNone, RelExtension, LineDotted, "", "", ""},
		{"Animal", "Base", RelNone, RelExtension, LineSolid, "", "", ""},
		{"Animal", "Group", RelNone, RelDependency, LineSolid, "1", "0..*", "belongs to"},
		{"Animal", "Group2", RelNone, RelNone, LineSolid, "", "", ""},
	}
	if len(d.Relations) != len(want) {
		t.Fatalf("relations = %d, want %d", len(d.Relations), len(want))
	}
	for i, w := range want {
		r := d.Relations[i]
		if r.ID1 != w.id1 || r.ID2 != w.id2 {
			t.Errorf("relation %d ids = %s->%s, want %s->%s", i, r.ID1, r.ID2, w.id1, w.id2)
		}
		if r.Type1 != w.t1 || r.Type2 != w.t2 || r.Line != w.line {
			t.Errorf("relation %d = %+v, want %+v", i, r, w)
		}
		if r.Cardinality1 != w.card1 || r.Cardinality2 != w.card2 || r.Title != w.title {
			t.Errorf("relation %d label = %q/%q/%q, want %q/%q/%q", i,
				r.Cardinality1, r.Cardinality2, r.Title, w.card1, w.card2, w.title)
		}
	}
	// Relation endpoints are implicitly declared as classes.
	for _, id := range []string{"Duck", "Fish", "Leg", "Tail", "Owner", "Food", "Group"} {
		if d.Class(id) == nil {
			t.Errorf("implicit class %q missing", id)
		}
	}
}

func TestParse_Relations_WithoutSpaces(t *testing.T) {
	d := mustParse(t, `classDiagram
    Foo<|--Bar
    Baz-->Qux
`)
	if len(d.Relations) != 2 {
		t.Fatalf("relations = %d", len(d.Relations))
	}
	if d.Relations[0].ID1 != "Foo" || d.Relations[0].ID2 != "Bar" || d.Relations[0].Type1 != RelExtension {
		t.Errorf("first = %+v", d.Relations[0])
	}
	if d.Relations[1].ID1 != "Baz" || d.Relations[1].ID2 != "Qux" {
		t.Errorf("second = %+v", d.Relations[1])
	}
}

func TestParse_AnnotationsAndEnum(t *testing.T) {
	d := mustParse(t, `classDiagram
    class Shape {
      <<interface>>
      +area() double
    }
    class Color {
      <<enumeration>>
      RED
      GREEN
      BLUE
    }
    <<abstract>> Base
    Shape <|-- Base
`)
	shape := d.Class("Shape")
	if len(shape.Annotations) != 1 || shape.Annotations[0] != "interface" {
		t.Fatalf("annotations = %v", shape.Annotations)
	}
	color := d.Class("Color")
	if len(color.Annotations) != 1 || color.Annotations[0] != "enumeration" {
		t.Fatalf("annotations = %v", color.Annotations)
	}
	if len(color.Members) != 3 {
		t.Fatalf("enum members = %d", len(color.Members))
	}
	base := d.Class("Base")
	if base == nil || len(base.Annotations) != 1 || base.Annotations[0] != "abstract" {
		t.Fatalf("Base annotation missing: %+v", base)
	}
}

func TestParse_Namespaces(t *testing.T) {
	d := mustParse(t, `classDiagram
    namespace Company.Project {
      class User {
        +login(username: String, password: String)
        +logout()
      }
    }
    namespace Company.Project.Module {
      class Admin {
        +addUser(user: User)
      }
    }
    namespace Auth["Authentication Service"] {
      class UserService
    }
`)
	user := d.Class("User")
	if user == nil || user.Namespace != "Company.Project" {
		t.Fatalf("User namespace = %q", user.Namespace)
	}
	if len(user.Methods) != 2 {
		t.Errorf("User methods = %d", len(user.Methods))
	}
	admin := d.Class("Admin")
	if admin == nil || admin.Namespace != "Company.Project.Module" {
		t.Fatalf("Admin namespace = %q", admin.Namespace)
	}
	// Ancestors are auto-created and not explicit.
	var company, project *Namespace
	for _, ns := range d.Namespaces {
		switch ns.ID {
		case "Company":
			company = ns
		case "Company.Project":
			project = ns
		case "Auth":
			if ns.Label != "Authentication Service" {
				t.Errorf("Auth label = %q", ns.Label)
			}
			if ns.Parent != "" {
				t.Errorf("Auth parent = %q", ns.Parent)
			}
		}
	}
	if company == nil || company.Explicit {
		t.Fatalf("Company namespace = %+v", company)
	}
	if project == nil || !project.Explicit {
		t.Fatalf("Company.Project namespace = %+v", project)
	}
}

func TestParse_InlineNamespaceAndClass(t *testing.T) {
	d := mustParse(t, `classDiagram
namespace Namespace1 { class Class1 }
namespace Namespace2 {
  class Class2
}
`)
	if d.Class("Class1") == nil || d.Class("Class1").Namespace != "Namespace1" {
		t.Fatalf("Class1 = %+v", d.Class("Class1"))
	}
	if d.Class("Class2") == nil || d.Class("Class2").Namespace != "Namespace2" {
		t.Fatalf("Class2 = %+v", d.Class("Class2"))
	}
}

func TestParse_ClassDefStyleCssClass(t *testing.T) {
	d := mustParse(t, `classDiagram
    class Animal
    class Dog
    classDef header fill:#f9f,stroke:#333,stroke-width:4px
    classDef warn fill:#f00
    style Animal fill:#bbf,color:#fff
    cssClass "Dog" header
`)
	animal := d.Class("Animal")
	styles := d.StyleOf(animal)
	if styles["fill"] != "#bbf" || styles["color"] != "#fff" {
		t.Fatalf("Animal styles = %v", styles)
	}
	dog := d.Class("Dog")
	if len(dog.CssClasses) != 1 || dog.CssClasses[0] != "header" {
		t.Fatalf("Dog cssClasses = %v", dog.CssClasses)
	}
	dogStyles := d.StyleOf(dog)
	if dogStyles["fill"] != "#f9f" || dogStyles["stroke-width"] != "4px" {
		t.Fatalf("Dog styles = %v", dogStyles)
	}
	if _, ok := d.StyleClasses["warn"]; !ok {
		t.Fatal("warn classDef missing")
	}
}

func TestParse_NotesAndComments(t *testing.T) {
	d := mustParse(t, `%% a leading comment
classDiagram
    %%{init: {'theme':'forest'}}%%
    class Something {
      int id
      string name
    }
    note for Something "This is a keyword: class. It truly is."
    note "floating note"
`)
	if len(d.Notes) != 2 {
		t.Fatalf("notes = %d", len(d.Notes))
	}
	if d.Notes[0].Class != "Something" || d.Notes[0].Text != "This is a keyword: class. It truly is." {
		t.Errorf("note0 = %+v", d.Notes[0])
	}
	if d.Notes[1].Class != "" {
		t.Errorf("note1 = %+v", d.Notes[1])
	}
	if len(d.Class("Something").Members) != 2 {
		t.Errorf("members = %d", len(d.Class("Something").Members))
	}
}

func TestParse_DirectionAndAccessibility(t *testing.T) {
	d := mustParse(t, `classDiagram
    direction LR
    accTitle: My Title
    accDescr: My Description
    class A
`)
	if d.Direction != "LR" {
		t.Errorf("direction = %q", d.Direction)
	}
	if d.Title != "My Title" || d.Description != "My Description" {
		t.Errorf("acc = %q / %q", d.Title, d.Description)
	}
}

func TestParse_MembersOutsideBody(t *testing.T) {
	d := mustParse(t, `classDiagram
    class Student
    Student : +String name
    Student : +study() void
`)
	s := d.Class("Student")
	if s == nil || len(s.Members) != 1 || len(s.Methods) != 1 {
		t.Fatalf("Student = %+v", s)
	}
	if got := s.Methods[0].Display(); got != "+study() : void" {
		t.Errorf("method = %q", got)
	}
}

func TestParse_LollipopRelation(t *testing.T) {
	d := mustParse(t, `classDiagram
    Class01 ()-- Class02
`)
	if len(d.Relations) != 1 {
		t.Fatalf("relations = %d", len(d.Relations))
	}
	if d.Relations[0].Type1 != RelLollipop {
		t.Fatalf("relation = %+v", d.Relations[0])
	}
	if d.Class(d.Relations[0].ID1) == nil {
		t.Fatalf("lollipop interface class missing: %+v", d.Classes)
	}
}

func TestParse_Errors_ReportLine(t *testing.T) {
	cases := []struct {
		src  string
		want string
	}{
		{"classDiagram\n}\n", "line 2"},
		{"classDiagram\nclass A[\"unterminated\n", "line 2"},
		{"classDiagram\ndirection sideways\n", "line 2"},
		{"classDiagram\nsrc nonsense here\n", "line 2"},
	}
	for _, c := range cases {
		_, err := Parse(c.src)
		if err == nil {
			t.Fatalf("Parse(%q) = nil error", c.src)
		}
		if !contains(err.Error(), c.want) {
			t.Errorf("error %q does not mention %q", err, c.want)
		}
	}
}

func contains(s, sub string) bool {
	return len(sub) == 0 || len(s) >= len(sub) && indexOf(s, sub) >= 0
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}

func TestParseGenericTypes(t *testing.T) {
	cases := map[string]string{
		"List~int~":         "List<int>",
		"Map~K, V~":         "Map<K, V>",
		"Array~Array~int~~": "Array<Array<int>>",
		"plain":             "plain",
	}
	for in, want := range cases {
		if got := ParseGenericTypes(in); got != want {
			t.Errorf("ParseGenericTypes(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestParse_MalformedNeverPanics(t *testing.T) {
	inputs := []string{
		"",
		"classDiagram",
		"classDiagram\nclass",
		"classDiagram\nclass A {",
		"classDiagram\nclass A { }",
		"classDiagram\nA <|--",
		"classDiagram\n<|-- B",
		"classDiagram\nA --> B :",
		"classDiagram\nnamespace",
		"classDiagram\nnamespace A {",
		"classDiagram\nclass A[\"x\"",
		"classDiagram\nclassDef",
		"classDiagram\nstyle",
		"classDiagram\nnote",
		"classDiagram\nnote for A",
		"classDiagram\n:::",
		"classDiagram\n}}}\n",
		"classDiagram\nclass A~T\n",
		"classDiagram\nA \"1\" --> \"\" B\n",
		"classDiagram\naccTitle:\n",
	}
	for _, src := range inputs {
		if _, err := Parse(src); err != nil && !strings.Contains(err.Error(), "line ") {
			t.Errorf("Parse(%q) error without a line number: %v", src, err)
		}
	}
}
