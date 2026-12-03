package tui

import (
	"testing"
)

func TestEditorMotion(t *testing.T) {
	var e Editor
	e.SetValue("hello world\nsecond line")
	if e.Down() {
		t.Fatal("cursor at end is on the last line")
	}
	if !e.Up() || e.cur != len("hello world") {
		t.Fatalf("up keeps column clamped to line end: %d", e.cur)
	}
	if e.Up() {
		t.Fatal("first line cannot move up")
	}
	e.Home()
	e.WordRight()
	if e.cur != len("hello") {
		t.Fatalf("word right: %d", e.cur)
	}
	e.End()
	e.DeleteWord()
	if e.Value() != "hello \nsecond line" {
		t.Fatalf("delete word: %q", e.Value())
	}
	e.Backspace()
	e.Insert("!")
	if e.Value() != "hello!\nsecond line" {
		t.Fatalf("edit: %q", e.Value())
	}
	e.Home()
	e.Delete()
	e.WordLeft()
	if e.Value() != "ello!\nsecond line" || e.cur != 0 {
		t.Fatalf("delete at home: %q %d", e.Value(), e.cur)
	}
}

func TestEditorWrapKeepsCaretRow(t *testing.T) {
	k := testKit(t)
	var e Editor
	e.SetValue("abcdefghij")
	v := editorView{prefix: "> ", cont: "  ", caretOn: true, maxRows: 2}
	if rows := e.rows(4); len(rows) != 4 {
		t.Fatalf("10 runes in rows of 3 → 4 rows, got %d", len(rows))
	}
	lines := e.Render(k, 6, v)
	if len(lines) != 2 {
		t.Fatalf("max rows: %d", len(lines))
	}
	for range 10 {
		e.Left()
	}
	if lines := e.Render(k, 6, v); len(lines) != 2 {
		t.Fatalf("scrolled prompt: %d", len(lines))
	}
}

func TestEditorWideRunes(t *testing.T) {
	var e Editor
	e.SetValue("日本語日本語")
	for _, r := range e.rows(5) { // 4 usable cells: two wide runes per row
		if r.end-r.start > 2 {
			t.Fatalf("row %+v overflows", r)
		}
	}
}
