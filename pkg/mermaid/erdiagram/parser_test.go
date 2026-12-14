package erdiagram

import (
	"strings"
	"testing"
)

func mustParse(t *testing.T, src string) *Diagram {
	t.Helper()
	d, err := Parse(src)
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	return d
}

func entityNames(d *Diagram) []string {
	out := make([]string, 0, len(d.Entities))
	for _, e := range d.Entities {
		out = append(out, e.ID)
	}
	return out
}

// docsBasic is the first example of the Mermaid ER documentation.
const docsBasic = `erDiagram
    CUSTOMER ||--o{ ORDER : places
    ORDER ||--|{ LINE-ITEM : contains
    CUSTOMER }|..|{ DELIVERY-ADDRESS : uses
`

func TestParse_DocsBasicExample(t *testing.T) {
	d := mustParse(t, docsBasic)
	got := strings.Join(entityNames(d), ",")
	if want := "CUSTOMER,ORDER,LINE-ITEM,DELIVERY-ADDRESS"; got != want {
		t.Fatalf("entities = %q, want %q", got, want)
	}
	if len(d.Relations) != 3 {
		t.Fatalf("relations = %d, want 3", len(d.Relations))
	}
	r := d.Relations[0]
	if r.EntityA != "CUSTOMER" || r.EntityB != "ORDER" || r.RoleA != "places" {
		t.Fatalf("relation[0] = %+v", r)
	}
	if r.Spec.CardA != ZeroOrMore || r.Spec.CardB != OnlyOne || r.Spec.RelType != Identifying {
		t.Fatalf("relation[0] spec = %+v", r.Spec)
	}
	// `}|..|{` is a non identifying relationship between two mandatory sides.
	r = d.Relations[2]
	if r.Spec.CardA != OneOrMore || r.Spec.CardB != OneOrMore || r.Spec.RelType != NonIdentifying {
		t.Fatalf("relation[2] spec = %+v", r.Spec)
	}
}

// docsAttributes is the attribute example of the documentation.
const docsAttributes = `erDiagram
    CUSTOMER ||--o{ ORDER : places
    CUSTOMER {
        string name
        string custNumber
        string sector
    }
    ORDER ||--|{ LINE-ITEM : contains
    ORDER {
        int orderNumber
        string deliveryAddress
    }
    LINE-ITEM {
        string productCode
        int quantity
        float pricePerUnit
    }
`

func TestParse_DocsAttributeExample(t *testing.T) {
	d := mustParse(t, docsAttributes)
	c := d.EntityByID("CUSTOMER")
	if c == nil || len(c.Attributes) != 3 {
		t.Fatalf("CUSTOMER = %+v", c)
	}
	want := []Attribute{
		{Type: "string", Name: "name"},
		{Type: "string", Name: "custNumber"},
		{Type: "string", Name: "sector"},
	}
	for i, w := range want {
		if c.Attributes[i].Type != w.Type || c.Attributes[i].Name != w.Name {
			t.Fatalf("CUSTOMER attribute %d = %+v, want %+v", i, c.Attributes[i], w)
		}
	}
	li := d.EntityByID("LINE-ITEM")
	if li == nil || len(li.Attributes) != 3 || li.Attributes[2].Type != "float" {
		t.Fatalf("LINE-ITEM = %+v", li)
	}
}

// docsKeys is the keys and comments example of the documentation.
const docsKeys = `erDiagram
    CAR ||--o{ NAMED-DRIVER : allows
    CAR {
        string registrationNumber PK
        string make
        string model
        string[] parts
    }
    PERSON ||--o{ NAMED-DRIVER : is
    PERSON {
        string driversLicense PK "The license #"
        string(99) firstName "Only 99 characters are allowed"
        string lastName
        string phone UK
        int age
    }
`

func TestParse_DocsKeysAndComments(t *testing.T) {
	d := mustParse(t, docsKeys)
	car := d.EntityByID("CAR")
	if car == nil || len(car.Attributes) != 4 {
		t.Fatalf("CAR = %+v", car)
	}
	if got := car.Attributes[0].Keys; len(got) != 1 || got[0] != "PK" {
		t.Fatalf("CAR.registrationNumber keys = %v", got)
	}
	if got := car.Attributes[3].Type; got != "string[]" {
		t.Fatalf("CAR.parts type = %q", got)
	}
	p := d.EntityByID("PERSON")
	if p.Attributes[0].Comment != "The license #" {
		t.Fatalf("comment = %q", p.Attributes[0].Comment)
	}
	if p.Attributes[1].Type != "string(99)" || p.Attributes[1].Comment != "Only 99 characters are allowed" {
		t.Fatalf("string(99) row = %+v", p.Attributes[1])
	}
	if got := p.Attributes[3].Keys; len(got) != 1 || got[0] != "UK" {
		t.Fatalf("phone keys = %v", got)
	}
}

// docsAliases is the alias example of the documentation.
const docsAliases = `erDiagram
    p[Person] {
        string firstName
        string lastName
    }
    a["Customer Account"] {
        string email
    }
    p ||--o| a : has
`

func TestParse_DocsAliases(t *testing.T) {
	d := mustParse(t, docsAliases)
	p := d.EntityByID("p")
	if p == nil {
		t.Fatalf("entity p missing: %v", entityNames(d))
	}
	if p.Label() != "Person" {
		t.Fatalf("p label = %q", p.Label())
	}
	a := d.EntityByID("a")
	if a.Label() != "Customer Account" {
		t.Fatalf("a label = %q", a.Label())
	}
	if len(d.Relations) != 1 || d.Relations[0].RoleA != "has" {
		t.Fatalf("relations = %+v", d.Relations)
	}
	if d.Relations[0].Spec.CardA != ZeroOrOne || d.Relations[0].Spec.CardB != OnlyOne {
		t.Fatalf("spec = %+v", d.Relations[0].Spec)
	}
}

func TestParse_AliasBeforeAndAfterRelationship(t *testing.T) {
	for _, src := range []string{
		"erDiagram\nfoo ||--o| bar : rel\nfoo[batman]\n",
		"erDiagram\nfoo[batman]\nfoo ||--o| bar : rel\n",
	} {
		d := mustParse(t, src)
		if got := d.EntityByID("foo").Label(); got != "batman" {
			t.Fatalf("%q: foo label = %q", src, got)
		}
		if got := d.EntityByID("bar").Alias; got != "" {
			t.Fatalf("%q: bar alias = %q, want empty", src, got)
		}
	}
}

func TestParse_DocsDirection(t *testing.T) {
	for _, dir := range []Direction{TB, BT, LR, RL} {
		d := mustParse(t, "erDiagram\ndirection "+string(dir)+"\nA ||--|| B : has\n")
		if d.Direction != dir {
			t.Fatalf("direction = %q, want %q", d.Direction, dir)
		}
	}
	if d := mustParse(t, "erDiagram\nA ||--|| B : has\n"); d.Direction != TB {
		t.Fatalf("default direction = %q, want TB", d.Direction)
	}
	if _, err := Parse("erDiagram\ndirection XY\n"); err == nil {
		t.Fatal("expected an error for an unknown direction")
	}
}

func TestParse_DocsStylesAndClasses(t *testing.T) {
	src := `erDiagram
    direction TB
    CAR:::someclass {
        string registrationNumber
        string make
        string model
    }
    PERSON:::someclass {
        string firstName
        string lastName
        int age
    }
    HOUSE:::someclass

    classDef someclass fill:#f96
`
	d := mustParse(t, src)
	for _, id := range []string{"CAR", "PERSON", "HOUSE"} {
		e := d.EntityByID(id)
		if e == nil {
			t.Fatalf("entity %s missing", id)
		}
		if len(e.Classes) != 1 || e.Classes[0] != "someclass" {
			t.Fatalf("%s classes = %v", id, e.Classes)
		}
		if e.Styles["fill"] != "#f96" {
			t.Fatalf("%s styles = %v", id, e.Styles)
		}
	}

	styled := mustParse(t, "erDiagram\nid1||--||id2 : label\nstyle id1 fill:#f9f,stroke:#333,stroke-width:4px\n")
	if got := styled.EntityByID("id1").Styles["stroke-width"]; got != "4px" {
		t.Fatalf("stroke-width = %q", got)
	}
}

func TestParse_CardinalityCombinations(t *testing.T) {
	cases := []struct {
		op           string
		left, right  Cardinality
		identifyLine Identification
	}{
		{"||--o{", OnlyOne, ZeroOrMore, Identifying},
		{"|o--o|", ZeroOrOne, ZeroOrOne, Identifying},
		{"}o--o{", ZeroOrMore, ZeroOrMore, Identifying},
		{"||--|{", OnlyOne, OneOrMore, Identifying},
		{"}|--||", OneOrMore, OnlyOne, Identifying},
		{"||..o{", OnlyOne, ZeroOrMore, NonIdentifying},
		{"}o..o|", ZeroOrMore, ZeroOrOne, NonIdentifying},
		{"||-.|{", OnlyOne, OneOrMore, NonIdentifying},
		{"||.-o{", OnlyOne, ZeroOrMore, NonIdentifying},
	}
	for _, c := range cases {
		d := mustParse(t, "erDiagram\nA "+c.op+" B : rel\n")
		if len(d.Relations) != 1 {
			t.Fatalf("%s: relations = %d", c.op, len(d.Relations))
		}
		got := d.Relations[0].Spec
		// CardB is the symbol next to A, CardA the symbol next to B.
		if got.CardB != c.left || got.CardA != c.right || got.RelType != c.identifyLine {
			t.Fatalf("%s: spec = %+v, want left %s right %s line %s",
				c.op, got, c.left, c.right, c.identifyLine)
		}
	}
}

func TestParse_CardinalityWordAliases(t *testing.T) {
	cases := []struct {
		op    string
		left  Cardinality
		right Cardinality
	}{
		{"one or zero to zero or many", ZeroOrOne, ZeroOrMore},
		{"one or many to zero or one", OneOrMore, ZeroOrOne},
		{"zero or more to zero or many", ZeroOrMore, ZeroOrMore},
		{"many(0) to many(1)", ZeroOrMore, OneOrMore},
		{"only one to 1+", OnlyOne, OneOrMore},
		{"0+ to 1", ZeroOrMore, OnlyOne},
		{"many to one", ZeroOrMore, OnlyOne},
	}
	for _, c := range cases {
		d := mustParse(t, "erDiagram\nA "+c.op+" B : has\n")
		got := d.Relations[0].Spec
		if got.CardB != c.left || got.CardA != c.right {
			t.Fatalf("%s: spec = %+v, want left %s right %s", c.op, got, c.left, c.right)
		}
	}
}

func TestParse_AttributeKeysCommentsAndEscapes(t *testing.T) {
	src := "erDiagram\nHOTEL {\n" +
		"int customer_number PK, FK \"comment1\"\n" +
		"datetime customer_status_start_datetime PK,UK, FK\n" +
		"datetime customer_status_end_datetime PK , UK \"comment3\"\n" +
		"string customer_firstname\n" +
		"string `geo.accuracy` UK \"the comment\"\n" +
		"`my.type` address\n" +
		"string? alias\n" +
		"type~T~ generic\n" +
		"varchar(5) postal_code \"Five digits\"\n" +
		"}\n"
	d := mustParse(t, src)
	e := d.EntityByID("HOTEL")
	if e == nil || len(e.Attributes) != 9 {
		t.Fatalf("attributes = %+v", e)
	}
	keys := func(i int) string { return strings.Join(e.Attributes[i].Keys, ",") }
	if got := keys(0); got != "PK,FK" {
		t.Fatalf("attr0 keys = %q", got)
	}
	if e.Attributes[0].Comment != "comment1" {
		t.Fatalf("attr0 comment = %q", e.Attributes[0].Comment)
	}
	if got := keys(1); got != "PK,UK,FK" {
		t.Fatalf("attr1 keys = %q", got)
	}
	if got := keys(2); got != "PK,UK" {
		t.Fatalf("attr2 keys = %q", got)
	}
	if e.Attributes[2].Comment != "comment3" {
		t.Fatalf("attr2 comment = %q", e.Attributes[2].Comment)
	}
	if len(e.Attributes[3].Keys) != 0 || e.Attributes[3].Comment != "" {
		t.Fatalf("attr3 = %+v", e.Attributes[3])
	}
	if e.Attributes[4].Name != "geo.accuracy" || e.Attributes[4].Comment != "the comment" {
		t.Fatalf("attr4 = %+v", e.Attributes[4])
	}
	if e.Attributes[5].Type != "my.type" || e.Attributes[5].Name != "address" {
		t.Fatalf("attr5 = %+v", e.Attributes[5])
	}
	if e.Attributes[6].Type != "string?" {
		t.Fatalf("attr6 type = %q", e.Attributes[6].Type)
	}
	if e.Attributes[7].Type != "type<T>" {
		t.Fatalf("attr7 type = %q", e.Attributes[7].Type)
	}
	if e.Attributes[8].Type != "varchar(5)" || e.Attributes[8].Comment != "Five digits" {
		t.Fatalf("attr8 = %+v", e.Attributes[8])
	}
}

func TestParse_EntitiesAndBlocks(t *testing.T) {
	cases := []struct {
		name string
		src  string
		ok   bool
	}{
		{"stand alone entities", "erDiagram\nISLAND\nMAINLAND\n", true},
		{"empty block", "erDiagram\nBOOK {}\n", true},
		{"block split in two", "erDiagram\nBOOK {\nstring title\n}\nBOOK {\nstring author\n}\n", true},
		{"block right after name", "erDiagram\nBOOK{\nstring title\n}\n", true},
		{"entity names with dash", "erDiagram\nDUCK-BILLED_PLATYPUS\n", true},
		{"quoted entity name", "erDiagram\n\"Customer Domain\"\n", true},
		{"comment lines", "erDiagram\n%% a comment\nCAR ||--o{ DRIVER : has\n", true},
		{"blank name", "erDiagram\n\"\"\n", false},
		{"percent in name", "erDiagram\n\"Blo%rf\"\n", false},
		{"backslash in name", "erDiagram\n\"Blo\\rf\"\n", false},
		{"missing name", "erDiagram\nstring name\n", false},
		{"leading digit attribute", "erDiagram\nBOOK {\n1string title\n}\n", false},
		{"unterminated block", "erDiagram\nBOOK {\nstring title\n", false},
		{"missing header", "CAR ||--o{ DRIVER : has\n", false},
		{"two statements on one line", "erDiagram\nCAR DRIVER\n", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := Parse(c.src)
			if c.ok && err != nil {
				t.Fatalf("Parse() error = %v", err)
			}
			if !c.ok && err == nil {
				t.Fatal("Parse() succeeded, want error")
			}
			if err != nil && !strings.Contains(err.Error(), "line ") {
				t.Fatalf("error %q has no line number", err)
			}
		})
	}
}

func TestParse_ErrorLineNumbers(t *testing.T) {
	_, err := Parse("erDiagram\nCAR ||--o{ DRIVER : has\nBOOK {\nstring title\n")
	if err == nil {
		t.Fatal("want error")
	}
	if !strings.Contains(err.Error(), "line 3") {
		t.Fatalf("error = %v, want line 3", err)
	}
	_, err = Parse("erDiagram\nA ||--o{ : has\n")
	if err == nil || !strings.Contains(err.Error(), "line 2") {
		t.Fatalf("error = %v, want line 2", err)
	}
}

func TestParse_RecursiveAndDuplicateEntities(t *testing.T) {
	d := mustParse(t, "erDiagram\nNODE ||--o{ NODE : \"leads to\"\n")
	if len(d.Entities) != 1 || len(d.Relations) != 1 {
		t.Fatalf("entities = %d relations = %d", len(d.Entities), len(d.Relations))
	}
	if d.Relations[0].RoleA != "leads to" {
		t.Fatalf("role = %q", d.Relations[0].RoleA)
	}

	d = mustParse(t, "erDiagram\nCAR ||--o{ DRIVER : \"insured for\"\nDRIVER ||--|| LICENSE : has\n")
	if len(d.Entities) != 3 {
		t.Fatalf("entities = %v", entityNames(d))
	}

	d = mustParse(t, "erDiagram\nCAR ||--o{ PERSON : \"insured for\"\nCAR }o--|| PERSON : \"owned by\"\n")
	if len(d.Entities) != 2 || len(d.Relations) != 2 {
		t.Fatalf("entities = %d relations = %d", len(d.Entities), len(d.Relations))
	}
}

func TestParse_AccessibilityAndTitle(t *testing.T) {
	d := mustParse(t, "erDiagram\naccTitle: graph title\naccDescr: this graph is about stuff\nTEACHER }o--o{ STUDENT : \"is teacher of\"\n")
	if d.Title != "graph title" || d.Description != "this graph is about stuff" {
		t.Fatalf("title = %q description = %q", d.Title, d.Description)
	}
	d = mustParse(t, "erDiagram\naccDescr { this graph is\nabout\nstuff\n}\n")
	if d.Description != "this graph is\nabout\nstuff" {
		t.Fatalf("description = %q", d.Description)
	}
	d = mustParse(t, "erDiagram\ntitle: Order example\nCUSTOMER ||--o{ ORDER : places\n")
	if d.Title != "Order example" {
		t.Fatalf("title = %q", d.Title)
	}
	// `title` alone is still an entity name, as upstream has no title token.
	d = mustParse(t, "erDiagram\ntitle\n")
	if d.EntityByID("title") == nil {
		t.Fatalf("entities = %v", entityNames(d))
	}
}

func TestParse_AsAliasExtension(t *testing.T) {
	d := mustParse(t, "erDiagram\nEntity as E\n")
	e := d.EntityByID("Entity")
	if e == nil || e.Label() != "E" {
		t.Fatalf("entity = %+v", e)
	}
}

func TestParse_SubgraphIsReported(t *testing.T) {
	_, err := Parse("erDiagram\nsubgraph title1\nCUSTOMER\nend\n")
	if err == nil || !strings.Contains(err.Error(), "subgraph") {
		t.Fatalf("error = %v, want a subgraph message", err)
	}
}

func TestParse_FrontMatter(t *testing.T) {
	src := `---
title: Order example
config:
  theme: default
---
erDiagram
    CUSTOMER ||--o{ ORDER : places
`
	d := mustParse(t, src)
	if d.Title != "Order example" {
		t.Fatalf("title = %q", d.Title)
	}
	if len(d.Entities) != 2 {
		t.Fatalf("entities = %v", entityNames(d))
	}
	// Line numbers must still point at the author's line, not at the
	// diagram body: the broken block starts on line 9, its bad row on line 10.
	_, err := Parse(src + "BROKEN {\nstring\n}\n")
	if err == nil || !strings.Contains(err.Error(), "line 10") {
		t.Fatalf("error = %v, want line 10", err)
	}
}
