package domain

import "testing"

func TestContext(t *testing.T) {
	u := func(s string) Message { return Message{Role: RoleUser, Text: s} }
	clear := Message{Role: RoleSystem, Mark: MarkClear}
	compact := Message{Role: RoleSystem, Mark: MarkCompact, Text: "summary"}
	tests := []struct {
		name string
		in   []Message
		want []string
	}{
		{"no marks", []Message{u("a"), u("b")}, []string{"a", "b"}},
		{"clear drops before and itself", []Message{u("a"), clear, u("b")}, []string{"b"}},
		{"compact keeps its summary", []Message{u("a"), compact, u("b")}, []string{"summary", "b"}},
		{"last boundary wins", []Message{u("a"), compact, u("b"), clear, u("c")}, []string{"c"}},
		{"clear at the end", []Message{u("a"), clear}, nil},
	}
	for _, tt := range tests {
		got := Context(tt.in)
		if len(got) != len(tt.want) {
			t.Fatalf("%s: %+v", tt.name, got)
		}
		for i, m := range got {
			if m.Text != tt.want[i] {
				t.Errorf("%s: %d = %q", tt.name, i, m.Text)
			}
		}
	}
}

func TestFootprint(t *testing.T) {
	r := Request{
		System:   "12345678",
		Tools:    []ToolSpec{{Name: "grep", Description: "find"}},
		Messages: []Message{{Text: "abcd"}, {ToolResult: &ToolResult{Content: "abcdabcd"}}},
	}
	f := r.Footprint()
	if f.System == 0 || f.Tools == 0 || f.Messages == 0 || f.Total() != f.System+f.Tools+f.Messages {
		t.Fatalf("%+v", f)
	}
}
