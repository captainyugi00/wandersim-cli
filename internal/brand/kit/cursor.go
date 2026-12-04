package kit

import "strconv"

// Cursor is the selection in a list that may be longer than the rows it
// shows. The window of shown rows follows the selection, so every item
// is reachable by moving the cursor alone. Lists (pickers, the command
// palette) share it, so they scroll the same way.
type Cursor struct {
	// Sel is the selected item.
	Sel int
	// N is how many items the list has.
	N int
	// Rows caps how many items show; zero shows them all.
	Rows int
}

// Step moves the selection by delta, wrapping at the ends: up from the
// first item selects the last.
func (c *Cursor) Step(delta int) {
	if c.N == 0 {
		return
	}
	c.Sel = ((c.Sel+delta)%c.N + c.N) % c.N
}

// Jump moves the selection by delta, stopping at the ends. It reports
// whether the selection moved.
func (c *Cursor) Jump(delta int) bool {
	if c.N == 0 {
		return false
	}
	before := c.Sel
	c.Sel = min(c.N-1, max(0, c.Sel+delta))
	return c.Sel != before
}

// PageSize is how far a page moves: the rows shown, or the whole list when
// it shows everything.
func (c *Cursor) PageSize() int {
	if c.Rows <= 0 {
		return max(1, c.N)
	}
	return c.Rows
}

// First selects the first item.
func (c *Cursor) First() { c.Sel = 0 }

// Last selects the last item.
func (c *Cursor) Last() { c.Sel = max(0, c.N-1) }

// Clamp keeps the selection on an item after the list changed.
func (c *Cursor) Clamp() { c.Sel = min(c.Sel, max(0, c.N-1)) }

// Window returns the first and last+1 item indexes to show, keeping the
// selection near the middle.
func (c Cursor) Window() (first, last int) {
	if c.Rows <= 0 || c.N <= c.Rows {
		return 0, c.N
	}
	first = min(max(0, c.Sel-c.Rows/2), c.N-c.Rows)
	return first, first + c.Rows
}

// Overflows reports whether some items do not show.
func (c Cursor) Overflows() bool { return c.Rows > 0 && c.N > c.Rows }

// Position renders where the selection is, "3/42", for a list that
// overflows; it is empty when every item shows.
func (k *Kit) Position(c Cursor) string {
	if !c.Overflows() {
		return ""
	}
	return strconv.Itoa(c.Sel+1) + k.g.Of + strconv.Itoa(c.N)
}
