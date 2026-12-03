package resilience

import "slices"

// overlapGuard removes text a resumed stream repeats from the end of the
// broken answer. Armed with that answer's tail, it holds incoming text
// only while it could still be a repeat, then releases everything after
// the longest repeated run. Runs shorter than min are kept: a short match
// is more likely coincidence than a replay, and dropping it would lose
// text.
type overlapGuard struct {
	tail    []rune
	pending []rune
	min     int
	armed   bool
	dropped int
}

// arm compares the next text against the last window runes of emitted.
func (g *overlapGuard) arm(emitted string, window, minimum int) {
	tail := []rune(emitted)
	if len(tail) > window {
		tail = tail[len(tail)-window:]
	}
	*g = overlapGuard{tail: tail, min: minimum, armed: len(tail) >= minimum}
}

// feed takes the next delta and returns the text that can be shown now.
func (g *overlapGuard) feed(s string) string {
	if !g.armed {
		return s
	}
	g.pending = append(g.pending, []rune(s)...)
	if g.undecided() {
		return ""
	}
	return g.resolve()
}

// flush releases held text when the stream moves on or ends.
func (g *overlapGuard) flush() string {
	if !g.armed {
		return ""
	}
	return g.resolve()
}

// undecided reports whether the held text is still a prefix of some
// repeat at least min long that has not fully arrived yet.
func (g *overlapGuard) undecided() bool {
	n := len(g.pending)
	for l := max(g.min, n+1); l <= len(g.tail); l++ {
		start := len(g.tail) - l
		if slices.Equal(g.tail[start:start+n], g.pending) {
			return true
		}
	}
	return false
}

// resolve drops the longest repeat and disarms the guard.
func (g *overlapGuard) resolve() string {
	n := len(g.pending)
	for l := min(n, len(g.tail)); l >= g.min; l-- {
		if slices.Equal(g.tail[len(g.tail)-l:], g.pending[:l]) {
			g.dropped = l
			break
		}
	}
	out := string(g.pending[g.dropped:])
	g.armed, g.pending, g.tail = false, nil, nil
	return out
}
