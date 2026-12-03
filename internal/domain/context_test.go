package domain

import (
	"strings"
	"testing"
)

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

func TestContextRewind(t *testing.T) {
	m := func(id, text string) Message { return Message{ID: MessageID(id), Role: RoleUser, Text: text} }
	rewind := func(to string) Message { return Message{Role: RoleSystem, Mark: MarkRewind, Target: MessageID(to)} }
	clear := Message{Role: RoleSystem, Mark: MarkClear}
	compact := Message{Role: RoleSystem, Mark: MarkCompact, Text: "summary"}
	tests := []struct {
		name string
		in   []Message
		want []string
	}{
		{"back before a turn", []Message{m("1", "a"), m("2", "b"), m("3", "c"), rewind("2"), m("4", "d")}, []string{"a", "d"}},
		{"to the first turn", []Message{m("1", "a"), m("2", "b"), rewind("1")}, nil},
		{"undoes a clear made after the target", []Message{m("1", "a"), m("2", "b"), clear, m("3", "c"), rewind("2")}, []string{"a"}},
		{"keeps a compaction made before the target", []Message{m("1", "a"), compact, m("2", "b"), m("3", "c"), rewind("3")}, []string{"summary", "b"}},
		{"rewinds twice", []Message{m("1", "a"), m("2", "b"), rewind("2"), m("3", "c"), m("4", "d"), rewind("4")}, []string{"a", "c"}},
		{"unknown target changes nothing", []Message{m("1", "a"), rewind("9"), m("2", "b")}, []string{"a", "b"}},
	}
	for _, tt := range tests {
		got := Context(tt.in)
		texts := make([]string, 0, len(got))
		for _, g := range got {
			texts = append(texts, g.Text)
		}
		if len(texts) != len(tt.want) || (len(texts) > 0 && strings.Join(texts, ",") != strings.Join(tt.want, ",")) {
			t.Errorf("%s: %q, want %q", tt.name, texts, tt.want)
		}
	}
}
