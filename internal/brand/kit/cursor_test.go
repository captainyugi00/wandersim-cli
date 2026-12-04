package kit

import "testing"

func TestCursorMoves(t *testing.T) {
	tests := []struct {
		name      string
		c         Cursor
		move      func(c *Cursor)
		sel       int
		first, to int
	}{
		{"step wraps down", Cursor{Sel: 9, N: 10, Rows: 4}, func(c *Cursor) { c.Step(1) }, 0, 0, 4},
		{"step wraps up", Cursor{Sel: 0, N: 10, Rows: 4}, func(c *Cursor) { c.Step(-1) }, 9, 6, 10},
		{"jump clamps", Cursor{Sel: 8, N: 10, Rows: 4}, func(c *Cursor) { c.Jump(c.PageSize()) }, 9, 6, 10},
		{"jump back a page", Cursor{Sel: 9, N: 10, Rows: 4}, func(c *Cursor) { c.Jump(-c.PageSize()) }, 5, 3, 7},
		{"page of a short list is the list", Cursor{Sel: 0, N: 3}, func(c *Cursor) { c.Jump(c.PageSize()) }, 2, 0, 3},
		{"last", Cursor{N: 10, Rows: 4}, (*Cursor).Last, 9, 6, 10},
		{"first", Cursor{Sel: 7, N: 10, Rows: 4}, (*Cursor).First, 0, 0, 4},
		{"clamp after shrink", Cursor{Sel: 7, N: 3, Rows: 4}, (*Cursor).Clamp, 2, 0, 3},
		{"empty stays put", Cursor{}, func(c *Cursor) { c.Step(1); c.Jump(1) }, 0, 0, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := tt.c
			tt.move(&c)
			first, last := c.Window()
			if c.Sel != tt.sel || first != tt.first || last != tt.to {
				t.Fatalf("sel %d window [%d,%d), want %d [%d,%d)", c.Sel, first, last, tt.sel, tt.first, tt.to)
			}
			if c.N > 0 && (c.Sel < first || c.Sel >= last) {
				t.Fatal("the selection must stay in the window")
			}
		})
	}
}

func TestPosition(t *testing.T) {
	k := newKit(t, "mono", true)
	if got := k.Position(Cursor{Sel: 2, N: 42, Rows: 8}); got != "3/42" {
		t.Fatalf("position = %q", got)
	}
	if got := k.Position(Cursor{Sel: 2, N: 8, Rows: 8}); got != "" {
		t.Fatalf("a list that fits has no position: %q", got)
	}
}
