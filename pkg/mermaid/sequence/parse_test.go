package sequence

import (
	"errors"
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

func TestParse_Participants_OrderAndAliases(t *testing.T) {
	d := mustParse(t, `sequenceDiagram
	participant Alice
	actor Bob as Robert
	participant C
	participant Alice as "Alice Smith"
`)
	if got, want := len(d.Participants), 3; got != want {
		t.Fatalf("participants = %d, want %d", got, want)
	}
	wantIDs := []string{"Alice", "Bob", "C"}
	for i, id := range wantIDs {
		if d.Participants[i].ID != id {
			t.Errorf("participant %d = %q, want %q", i, d.Participants[i].ID, id)
		}
	}
	if d.Participants[1].Kind != KindActor {
		t.Errorf("Bob kind = %v, want KindActor", d.Participants[1].Kind)
	}
	if d.Participants[1].Label != "Robert" {
		t.Errorf("Bob label = %q, want %q", d.Participants[1].Label, "Robert")
	}
	// A later "participant X as Y" updates the label in place.
	if d.Participants[0].Label != "Alice Smith" {
		t.Errorf("Alice label = %q, want %q", d.Participants[0].Label, "Alice Smith")
	}
}

func TestParse_Participants_ImplicitFromMessages(t *testing.T) {
	d := mustParse(t, "sequenceDiagram\n Alice->>Bob: hi\n")
	if len(d.Participants) != 2 {
		t.Fatalf("participants = %d, want 2", len(d.Participants))
	}
	if d.Participants[0].ID != "Alice" || d.Participants[1].ID != "Bob" {
		t.Fatalf("order = %q, %q", d.Participants[0].ID, d.Participants[1].ID)
	}
}

func TestParse_Messages_ArrowKinds(t *testing.T) {
	cases := []struct {
		src  string
		kind ArrowKind
	}{
		{"A->>B: t", ArrowSolid},
		{"A-->>B: t", ArrowDotted},
		{"A->B: t", ArrowSolidOpen},
		{"A-->B: t", ArrowDottedOpen},
		{"A-xB: t", ArrowSolidCross},
		{"A--xB: t", ArrowDottedCross},
		{"A-)B: t", ArrowSolidPoint},
		{"A--)B: t", ArrowDottedPoint},
		{"A<<->>B: t", ArrowBidirectional},
		{"A<<-->>B: t", ArrowBidirectionalDotted},
	}
	for _, c := range cases {
		d := mustParse(t, "sequenceDiagram\n"+c.src+"\n")
		if len(d.Messages) != 1 {
			t.Fatalf("%s: messages = %d", c.src, len(d.Messages))
		}
		m := d.Messages[0]
		if m.Kind != c.kind {
			t.Errorf("%s: kind = %v, want %v", c.src, m.Kind, c.kind)
		}
		if m.From != "A" || m.To != "B" || m.Text != "t" {
			t.Errorf("%s: message = %+v", c.src, m)
		}
	}
}

func TestParse_Messages_TextAndWrapping(t *testing.T) {
	d := mustParse(t, `sequenceDiagram
	A->>B: one<br/>two
	B->>A: :wrap: a long message
	C->>A: :nowrap: keep
	`)
	if got := d.Messages[0].Text; got != "one\ntwo" {
		t.Errorf("line break text = %q", got)
	}
	if d.Messages[0].Wrap {
		t.Error("first message should not be marked wrap")
	}
	if !d.Messages[1].Wrap {
		t.Error(":wrap: message should be marked wrap")
	}
	if got := d.Messages[1].Text; got != "a long message" {
		t.Errorf("wrapped text = %q", got)
	}
	if got := d.Messages[2].Text; got != "keep" {
		t.Errorf("nowrap text = %q", got)
	}
	if d.Messages[2].Wrap {
		t.Error(":nowrap: message should not be marked wrap")
	}
}

func TestParse_Messages_ActivationShorthand(t *testing.T) {
	d := mustParse(t, `sequenceDiagram
	A->>+B: start
	B-->>-A: done
	`)
	if !d.Messages[0].Activate || !d.Messages[1].Deactivate {
		t.Fatalf("first message flags = %+v", d.Messages[0])
	}
	if len(d.Messages) != 2 {
		t.Fatalf("messages = %d, want 2", len(d.Messages))
	}
	// "+" activates B, "-" deactivates the sender of the second message (B).
	var acts []Activation
	walkItems(d.Items, func(it Item) {
		if a, ok := it.(*Activation); ok {
			acts = append(acts, *a)
		}
	})
	if len(acts) != 2 {
		t.Fatalf("activations = %d, want 2", len(acts))
	}
	if acts[0].Kind != Activate || acts[0].Actor != "B" {
		t.Errorf("activation 0 = %+v", acts[0])
	}
	if acts[1].Kind != Deactivate || acts[1].Actor != "B" {
		t.Errorf("activation 1 = %+v", acts[1])
	}
}

func TestParse_Notes_Placements(t *testing.T) {
	d := mustParse(t, `sequenceDiagram
	participant A
	participant B
	Note left of A: left text
	note right of B: right text
	Note over A,B: over both
	Note over A: over one
	`)
	if len(d.Notes) != 4 {
		t.Fatalf("notes = %d, want 4", len(d.Notes))
	}
	if d.Notes[0].Placement != NoteLeftOf || d.Notes[0].Actors[0] != "A" {
		t.Errorf("note 0 = %+v", d.Notes[0])
	}
	if d.Notes[1].Placement != NoteRightOf {
		t.Errorf("note 1 placement = %v", d.Notes[1].Placement)
	}
	if len(d.Notes[2].Actors) != 2 || d.Notes[2].Actors[0] != "A" || d.Notes[2].Actors[1] != "B" {
		t.Errorf("note 2 actors = %v", d.Notes[2].Actors)
	}
	if got := d.Notes[3].Text; got != "over one" {
		t.Errorf("note 3 text = %q", got)
	}
}

func TestParse_Blocks_NestingAndSections(t *testing.T) {
	d := mustParse(t, `sequenceDiagram
	loop Outer
		A->>B: one
		alt ok
			B->>A: yes
		else nope
			B->>A: no
		end
	end
	par left
		A->>B: l
	and right
		A->>B: r
	end
	opt maybe
		A->>B: m
	end
	rect rgb(200,220,255)
		A->>B: tinted
	end
	`)
	if len(d.Blocks) != 5 {
		t.Fatalf("blocks = %d, want 5", len(d.Blocks))
	}
	outer, alt := d.Blocks[0], d.Blocks[1]
	if outer.Kind != BlockLoop || outer.Label != "Outer" {
		t.Fatalf("outer = %+v", outer)
	}
	if alt.Kind != BlockAlt || alt.Label != "ok" || len(alt.Sections) != 1 {
		t.Fatalf("alt = %+v", alt)
	}
	if alt.Sections[0].Label != "nope" {
		t.Errorf("section = %q, want nope", alt.Sections[0].Label)
	}
	// The alt lives inside the loop.
	found := false
	for _, it := range outer.Items {
		if it == alt {
			found = true
		}
	}
	if !found {
		t.Error("alt block is not nested inside the loop")
	}
	par := d.Blocks[2]
	if par.Kind != BlockPar || len(par.Sections) != 1 {
		t.Fatalf("par = %+v", par)
	}
	if d.Blocks[4].Kind != BlockRect || d.Blocks[4].Fill != "rgb(200,220,255)" {
		t.Fatalf("rect = %+v", d.Blocks[4])
	}
}

func TestParse_Activation_Explicit(t *testing.T) {
	d := mustParse(t, `sequenceDiagram
	activate A
	A->>B: go
	deactivate A
	`)
	var kinds []ActivationKind
	walkItems(d.Items, func(it Item) {
		if a, ok := it.(*Activation); ok {
			kinds = append(kinds, a.Kind)
		}
	})
	if len(kinds) != 2 || kinds[0] != Activate || kinds[1] != Deactivate {
		t.Fatalf("activations = %v", kinds)
	}
}

func TestParse_Autonumber(t *testing.T) {
	d := mustParse(t, `sequenceDiagram
	autonumber
	A->>B: one
	autonumber 10 5
	A->>B: two
	autonumber off
	A->>B: three
	`)
	if !d.Autonumber {
		t.Error("Autonumber should be true")
	}
	if d.AutonumberStart != 10 || d.AutonumberStep != 5 {
		t.Errorf("autonumber = %v/%v, want 10/5", d.AutonumberStart, d.AutonumberStep)
	}
	var nums []*Numbering
	walkItems(d.Items, func(it Item) {
		if n, ok := it.(*Numbering); ok {
			nums = append(nums, n)
		}
	})
	if len(nums) != 3 {
		t.Fatalf("numbering statements = %d, want 3", len(nums))
	}
	if !nums[0].On || nums[2].On {
		t.Errorf("numbering on flags = %v %v", nums[0].On, nums[2].On)
	}
}

func TestParse_Title(t *testing.T) {
	for _, src := range []string{"sequenceDiagram\n title Demo\nA->>B: x\n", "sequenceDiagram\n title: Demo\nA->>B: x\n"} {
		d := mustParse(t, src)
		if d.Title != "Demo" {
			t.Errorf("%q: title = %q, want Demo", src, d.Title)
		}
	}
}

func TestParse_BigMessageText(t *testing.T) {
	d := mustParse(t, "sequenceDiagram\nA->>B: hello: with colon and #hash\n")
	if got := d.Messages[0].Text; got != "hello: with colon and #hash" {
		t.Errorf("text = %q", got)
	}
	// A ';' ends a statement, exactly like mermaid's lexer.
	d = mustParse(t, "sequenceDiagram\nA->>B: one; B->>A: two\n")
	if got, want := len(d.Messages), 2; got != want {
		t.Fatalf("messages after ';' = %d, want %d", got, want)
	}
}

func TestParse_CommentsAndSeparators(t *testing.T) {
	d := mustParse(t, `%%{init: {"theme":"dark"}}%%
sequenceDiagram
%% a comment
participant A # trailing comment
A->>B: hi; B->>A: ho
`)
	if len(d.Participants) != 2 {
		t.Fatalf("participants = %d, want 2", len(d.Participants))
	}
	if len(d.Messages) != 2 {
		t.Fatalf("messages = %d, want 2", len(d.Messages))
	}
}

func TestParse_FrontMatterAndEntities(t *testing.T) {
	d := mustParse(t, `---
config:
  theme: default
---
sequenceDiagram
	A->>B: I #9829; you!
	B->>A: x &hearts; y
`)
	if len(d.Messages) != 2 {
		t.Fatalf("messages = %d, want 2", len(d.Messages))
	}
	if got := d.Messages[0].Text; got != "I ♥ you!" {
		t.Errorf("numeric entity = %q", got)
	}
	if got := d.Messages[1].Text; got != "x ♥ y" {
		t.Errorf("named entity = %q", got)
	}
}

func TestParse_PercentComment(t *testing.T) {
	d := mustParse(t, "sequenceDiagram\n%%comment without space\nA->>B: x\n")
	if len(d.Messages) != 1 {
		t.Fatalf("messages = %d, want 1", len(d.Messages))
	}
}

func TestParse_BoxGroups(t *testing.T) {
	d := mustParse(t, `sequenceDiagram
	box rgb(230,240,255) Services
	participant API
	participant DB
	end
	participant Client
	`)
	if len(d.Groups) != 1 {
		t.Fatalf("groups = %d, want 1", len(d.Groups))
	}
	g := d.Groups[0]
	if g.Label != "Services" || g.Fill != "rgb(230,240,255)" {
		t.Errorf("group = %+v", g)
	}
	if d.Participants[0].Group != g || d.Participants[1].Group != g {
		t.Error("API and DB should belong to the group")
	}
	if d.Participants[2].Group != nil {
		t.Error("Client should not belong to the group")
	}
}

func TestParse_CreateDestroy(t *testing.T) {
	d := mustParse(t, `sequenceDiagram
	participant A
	create participant B
	A->>B: born
	destroy B
	B-->>A: dies
	`)
	if len(d.Participants) != 2 {
		t.Fatalf("participants = %d, want 2", len(d.Participants))
	}
	if !d.Participants[1].Created {
		t.Error("B should be marked created")
	}
	if !d.Participants[1].Destroyed {
		t.Error("B should be marked destroyed")
	}
}

func TestParse_Errors(t *testing.T) {
	cases := []struct {
		name string
		src  string
		line int
		want string
	}{
		{"unknown statement", "sequenceDiagram\nnonsense here\n", 2, "unrecognised statement"},
		{"unclosed loop", "sequenceDiagram\nloop forever\nA->>B: x\n", 2, "unclosed loop"},
		{"end without block", "sequenceDiagram\nA->>B: x\nend\n", 3, "without a matching"},
		{"else outside alt", "sequenceDiagram\nelse nope\n", 2, "only valid inside alt"},
		{"and outside par", "sequenceDiagram\nand b\n", 2, "only valid inside par"},
		{"option outside critical", "sequenceDiagram\noption c\n", 2, "only valid inside critical"},
		{"deactivate inactive", "sequenceDiagram\ndeactivate A\n", 2, "not active"},
		{"note without placement", "sequenceDiagram\nnote A: x\n", 2, "left of"},
		{"message without sender", "sequenceDiagram\n->>B: x\n", 2, "missing its sender"},
		{"bad arrow", "sequenceDiagram\nA-->>>B: x\n", 2, "invalid receiver"},
		{"unsupported arrow", "sequenceDiagram\nA--B: x\n", 2, "unrecognised arrow"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := Parse(c.src)
			if err == nil {
				t.Fatal("Parse() = nil error, want failure")
			}
			var pe *ParseError
			if !errors.As(err, &pe) {
				t.Fatalf("error type = %T, want *ParseError", err)
			}
			if pe.Line != c.line {
				t.Errorf("line = %d, want %d (%v)", pe.Line, c.line, err)
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Errorf("error = %q, want it to contain %q", err, c.want)
			}
		})
	}
}

func TestParse_NoPanicOnJunk(t *testing.T) {
	junk := []string{
		"", "\n\n\n", "sequenceDiagram", "sequenceDiagram\n\n\nend",
		"sequenceDiagram\nloop\nend",
		"sequenceDiagram\nrect\nend",
		"sequenceDiagram\nA->>A: self",
		"sequenceDiagram\nNote over A,B,C: too many",
	}
	for _, src := range junk {
		if _, err := Parse(src); err != nil {
			var pe *ParseError
			if !errors.As(err, &pe) {
				t.Fatalf("%q: error type = %T", src, err)
			}
		}
	}
}
