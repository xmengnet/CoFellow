package statediagram

import "testing"

func mustParse(t *testing.T, src string) *Diagram {
	t.Helper()
	d, err := Parse(src)
	if err != nil {
		t.Fatalf("Parse: %v\n%s", err, src)
	}
	return d
}

func TestParse_SimpleTransitions(t *testing.T) {
	d := mustParse(t, `stateDiagram-v2
    [*] --> Still
    Still --> Moving
    Moving --> Still
    Moving --> [*]
`)
	if len(d.States) != 4 { // Still, Moving and the two [*] pseudo states
		t.Fatalf("states = %d: %+v", len(d.States), d.States)
	}
	start := d.State("root_start")
	if start == nil || start.Type != StateStart {
		t.Fatalf("start = %+v", start)
	}
	end := d.State("root_end")
	if end == nil || end.Type != StateEnd {
		t.Fatalf("end = %+v", end)
	}
	if len(d.Transitions) != 4 {
		t.Fatalf("transitions = %d", len(d.Transitions))
	}
	if tr := d.Transitions[0]; tr.From != "root_start" || tr.To != "Still" {
		t.Errorf("transition 0 = %+v", tr)
	}
	if tr := d.Transitions[3]; tr.From != "Moving" || tr.To != "root_end" {
		t.Errorf("transition 3 = %+v", tr)
	}
}

func TestParse_TransitionLabel(t *testing.T) {
	d := mustParse(t, `stateDiagram-v2
    A --> B : event
    B --> C: compact label
`)
	if d.Transitions[0].Label != "event" {
		t.Errorf("label = %q", d.Transitions[0].Label)
	}
	if d.Transitions[1].Label != "compact label" {
		t.Errorf("label = %q", d.Transitions[1].Label)
	}
}

func TestParse_StateDescriptionAndID(t *testing.T) {
	d := mustParse(t, `stateDiagram-v2
    state "This is a state description" as s2
    state "Another long name" as s3
    s2 --> s3
`)
	s2 := d.State("s2")
	if s2 == nil {
		t.Fatal("s2 missing")
	}
	if got := s2.Label(); got != "This is a state description" {
		t.Errorf("label = %q", got)
	}
	if got := d.State("s3").Label(); got != "Another long name" {
		t.Errorf("label = %q", got)
	}
}

func TestParse_DescriptionStatement(t *testing.T) {
	d := mustParse(t, `stateDiagram-v2
    Still
    Still : stopped
`)
	if got := d.State("Still").Label(); got != "stopped" {
		t.Errorf("label = %q", got)
	}
}

func TestParse_CompositeStates(t *testing.T) {
	d := mustParse(t, `stateDiagram-v2
    [*] --> First
    state First {
        [*] --> second
        second --> [*]
    }
    First --> Second
`)
	first := d.State("First")
	if first == nil || first.Type != StateGroup {
		t.Fatalf("First = %+v", first)
	}
	second := d.State("second")
	if second == nil || second.Parent != "First" {
		t.Fatalf("second = %+v", second)
	}
	if s := d.State("First_start"); s == nil || s.Type != StateStart || s.Parent != "First" {
		t.Fatalf("First_start = %+v", s)
	}
	if s := d.State("First_end"); s == nil || s.Type != StateEnd {
		t.Fatalf("First_end = %+v", s)
	}
	if len(d.Transitions) != 4 {
		t.Fatalf("transitions = %d", len(d.Transitions))
	}
}

func TestParse_NestedComposite(t *testing.T) {
	d := mustParse(t, `stateDiagram-v2
    state Outer {
        state Inner {
            [*] --> a
        }
        b --> Inner
    }
`)
	outer := d.State("Outer")
	inner := d.State("Inner")
	if outer == nil || inner == nil {
		t.Fatalf("states = %+v", d.States)
	}
	if inner.Parent != "Outer" {
		t.Errorf("Inner parent = %q", inner.Parent)
	}
	if a := d.State("a"); a == nil || a.Parent != "Inner" {
		t.Errorf("a = %+v", a)
	}
}

func TestParse_ConcurrentRegions(t *testing.T) {
	d := mustParse(t, `stateDiagram-v2
    state Active {
        [*] --> NumLockOff
        NumLockOff --> NumLockOn : press
        --
        [*] --> CapsLockOff
        CapsLockOff --> CapsLockOn : press
    }
`)
	active := d.State("Active")
	if active == nil {
		t.Fatal("Active missing")
	}
	var regions []*Region
	for _, r := range d.Regions {
		if r.Parent == "Active" {
			regions = append(regions, r)
		}
	}
	if len(regions) != 2 {
		t.Fatalf("regions = %d: %+v", len(regions), d.Regions)
	}
	if len(regions[0].States) == 0 || len(regions[1].States) == 0 {
		t.Fatalf("regions empty: %+v / %+v", regions[0], regions[1])
	}
	if d.State("NumLockOff").Region != 0 || d.State("CapsLockOff").Region != 1 {
		t.Errorf("region indexes wrong: %d / %d",
			d.State("NumLockOff").Region, d.State("CapsLockOff").Region)
	}
}

func TestParse_ForkJoinChoice(t *testing.T) {
	d := mustParse(t, `stateDiagram-v2
    state fork_state <<fork>>
    [*] --> fork_state
    fork_state --> A
    state join_state <<join>>
    A --> join_state
    state choice1 <<choice>>
    A --> choice1
    state fork2[[fork]]
`)
	if s := d.State("fork_state"); s == nil || s.Type != StateFork {
		t.Fatalf("fork_state = %+v", s)
	}
	if s := d.State("join_state"); s == nil || s.Type != StateJoin {
		t.Fatalf("join_state = %+v", s)
	}
	if s := d.State("choice1"); s == nil || s.Type != StateChoice {
		t.Fatalf("choice1 = %+v", s)
	}
	if s := d.State("fork2"); s == nil || s.Type != StateFork {
		t.Fatalf("fork2 = %+v", s)
	}
}

func TestParse_Notes(t *testing.T) {
	d := mustParse(t, `stateDiagram-v2
    State1 --> State2
    note left of State1 : a left note
    note right of State2
        a multi line
        right note
    end note
    note "floating note" as N1
`)
	if len(d.Notes) != 3 {
		t.Fatalf("notes = %d: %+v", len(d.Notes), d.Notes)
	}
	if d.Notes[0].Position != NoteLeft || d.Notes[0].Target != "State1" || d.Notes[0].Text != "a left note" {
		t.Errorf("note0 = %+v", d.Notes[0])
	}
	if d.Notes[1].Position != NoteRight || d.Notes[1].Target != "State2" {
		t.Errorf("note1 = %+v", d.Notes[1])
	}
	if d.Notes[1].Text != "a multi line\nright note" {
		t.Errorf("note1 text = %q", d.Notes[1].Text)
	}
	if d.Notes[2].ID != "N1" || d.Notes[2].Text != "floating note" {
		t.Errorf("note2 = %+v", d.Notes[2])
	}
}

func TestParse_DirectionAndClasses(t *testing.T) {
	d := mustParse(t, `stateDiagram-v2
    direction LR
    classDef notMoving fill:white
    classDef moving fill:green
    class Still
    class Moving
    style Moving fill:#f00
    class Still notMoving
    class Moving moving
    accTitle: My title
    accDescr: My description
    Still --> Moving
`)
	if d.Direction != "LR" {
		t.Errorf("direction = %q", d.Direction)
	}
	still := d.State("Still")
	if len(still.Classes) != 1 || still.Classes[0] != "notMoving" {
		t.Fatalf("Still classes = %v", still.Classes)
	}
	if got := d.StyleOf(still)["fill"]; got != "white" {
		t.Errorf("Still fill = %q", got)
	}
	moving := d.State("Moving")
	styles := d.StyleOf(moving)
	if styles["fill"] != "#f00" {
		t.Errorf("Moving fill = %q (styles %v)", styles["fill"], styles)
	}
	if d.Title != "My title" || d.Description != "My description" {
		t.Errorf("acc = %q / %q", d.Title, d.Description)
	}
}

func TestParse_StateIDWithStyleSeparator(t *testing.T) {
	d := mustParse(t, `stateDiagram-v2
    A:::someClass --> B
    classDef someClass fill:#f00
`)
	a := d.State("A")
	if a == nil {
		t.Fatalf("states = %+v", d.States)
	}
	if len(a.Classes) != 1 || a.Classes[0] != "someClass" {
		t.Errorf("A classes = %v", a.Classes)
	}
}

func TestParse_Comments(t *testing.T) {
	d := mustParse(t, `%% leading comment
stateDiagram-v2
    %% a comment
    [*] --> A
    A --> [*] %% trailing comment
`)
	if len(d.Transitions) != 2 {
		t.Fatalf("transitions = %d", len(d.Transitions))
	}
}

func TestParse_MissingHeader(t *testing.T) {
	if _, err := Parse("A --> B\n"); err == nil {
		t.Fatal("expected an error for a missing header")
	} else if !contains(err.Error(), "line 1") {
		t.Errorf("error without line number: %v", err)
	}
}

func TestParse_Errors(t *testing.T) {
	cases := []string{
		"stateDiagram-v2\n}\n",
		"stateDiagram-v2\n--\n",
		"stateDiagram-v2\ndirection sideways\n",
		"stateDiagram-v2\ntotally bogus { \n",
	}
	for _, src := range cases {
		if _, err := Parse(src); err == nil {
			t.Errorf("Parse(%q) = nil error", src)
		}
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

func TestParse_MalformedNeverPanics(t *testing.T) {
	inputs := []string{
		"",
		"stateDiagram",
		"stateDiagram-v2\nstate",
		"stateDiagram-v2\nstate A {",
		"stateDiagram-v2\n[*] -->",
		"stateDiagram-v2\n--> [*]",
		"stateDiagram-v2\nnote left of",
		"stateDiagram-v2\nnote left of A",
		"stateDiagram-v2\nclassDef",
		"stateDiagram-v2\nclass",
		"stateDiagram-v2\nstyle",
		"stateDiagram-v2\n--",
		"stateDiagram-v2\n}}}",
		"stateDiagram-v2\nstate \"x",
		"stateDiagram-v2\nA --> B : ",
		"stateDiagram-v2\naccDescr\n",
	}
	for _, src := range inputs {
		if _, err := Parse(src); err != nil && !contains(err.Error(), "line ") {
			t.Errorf("Parse(%q) error without a line number: %v", src, err)
		}
	}
}
