package kit

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"charm.land/lipgloss/v2"
)

// WorkingText is the working line's copy (text.json "working"). Count
// formats take a glyph and a compact count; state formats are complete
// phrases.
type WorkingText struct {
	// Verbs are picked from per turn, shown with the ellipsis glyph.
	Verbs []string `json:"verbs"`
	// Detail wraps the parenthetical: "(%s)".
	Detail string `json:"detail"`
	// In, Out and Thinking format a token count: "%s %s in".
	In  string `json:"in"`
	Out string `json:"out"`
	// Cached follows In with the cached part of the input: "(%s cached)".
	Cached   string `json:"cached"`
	Thinking string `json:"thinking"`
	// The state the turn is in.
	StateThinking    string `json:"state_thinking"`
	StateWriting     string `json:"state_writing"`
	StateRunning     string `json:"state_running"`
	StateRunningMany string `json:"state_running_many"`
	StateRetrying    string `json:"state_retrying"`
	// StateUpstream is StateRetrying for an overloaded or unreachable
	// upstream (429, 502, 503).
	StateUpstream   string `json:"state_upstream"`
	StatePermission string `json:"state_permission"`
}

// WorkingMotion paces the working line (ui.working).
type WorkingMotion struct {
	// Glyph is how long each spinner glyph shows.
	Glyph time.Duration
	// Shimmer is how long the bright band rests on each letter; Band is
	// how many letters it spans.
	Shimmer time.Duration
	Band    int
	// Animate is ui.animations: off, the glyph stands and nothing
	// shimmers.
	Animate bool
}

// Working is what one frame of the working line shows.
type Working struct {
	Verb    string
	Elapsed time.Duration
	// Tokens of the turn so far, by kind.
	In, Cached, Out, Thinking int64
	// State is the phrase for what the turn does now.
	State string
}

// detailParts bounds the parenthetical's parts: elapsed, in, out,
// thinking and the state.
const detailParts = 5

// workingParts are the parenthetical's optional token parts, in the
// order a narrow line drops them.
const (
	partCached = iota
	partThinking
	partIn
	partCount
)

// GlyphStep is the spinner glyph shown after elapsed: the glyphs play
// forwards then backwards, one per interval, so the motion is calm and
// independent of the frame rate.
func GlyphStep(elapsed, interval time.Duration, n int) int {
	if n <= 1 || interval <= 0 {
		return max(0, n-1)
	}
	period := 2*n - 2
	i := int((elapsed / interval) % time.Duration(period))
	if i >= n {
		i = period - i
	}
	return i
}

// ShimmerStep is where the shimmer band ends after elapsed, in letters
// of a verb of n letters: it sweeps across, then rests off the word for
// as long as the band is wide before it comes round again.
func ShimmerStep(elapsed, interval time.Duration, n, band int) int {
	if interval <= 0 || band <= 0 {
		return -1
	}
	cycle := n + 2*band
	return int((elapsed / interval) % time.Duration(cycle))
}

// WorkingLine renders the working line: the spinner glyph, the verb
// with its shimmer and ellipsis, then elapsed time, token counts and
// state in parentheses, all in the primary tone. Parts that do not fit
// width drop: the cached tokens first, then thinking, then input.
func (k *Kit) WorkingLine(w Working, m WorkingMotion, t WorkingText, width int) string {
	g := k.g.Working
	glyph := ""
	if n := len(g.Spinner); n > 0 {
		i := n - 1
		if m.Animate {
			i = GlyphStep(w.Elapsed, m.Glyph, n)
		}
		glyph = g.Spinner[i]
	}
	head := glyph + " "
	verb := w.Verb + k.g.Ellipsis
	sep := " " + k.g.Separator + " "

	var drop [partCount]bool
	detail := k.workingDetail(w, t, sep, drop)
	fixed := Width(head) + Width(verb) + 1
	fits := fixed+Width(detail) <= width
	for _, p := range [...]int{partCached, partThinking, partIn} {
		if fits {
			break
		}
		drop[p] = true
		detail = k.workingDetail(w, t, sep, drop)
		fits = fixed+Width(detail) <= width
	}

	band := -1
	if m.Animate {
		band = ShimmerStep(w.Elapsed, m.Shimmer, utf8.RuneCountInString(w.Verb), m.Band)
	}
	var b strings.Builder
	b.Grow(len(head) + len(verb) + len(detail) + 4*sgrMax)
	b.WriteString(k.sgr.primaryOn)
	b.WriteString(head)
	lo, hi := max(0, band-m.Band), band
	if band < 0 {
		lo, hi = 0, 0
	}
	i := 0
	bright := false
	for _, r := range w.Verb {
		on := i >= lo && i < hi
		if on != bright {
			if on {
				b.WriteString(k.sgr.off)
				b.WriteString(k.sgr.strongOn)
			} else {
				b.WriteString(k.sgr.off)
				b.WriteString(k.sgr.primaryOn)
			}
			bright = on
		}
		b.WriteRune(r)
		i++
	}
	if bright {
		b.WriteString(k.sgr.off)
		b.WriteString(k.sgr.primaryOn)
	}
	b.WriteString(k.g.Ellipsis)
	b.WriteByte(' ')
	b.WriteString(detail)
	b.WriteString(k.sgr.off)
	if fits {
		return b.String()
	}
	return k.Truncate(b.String(), width)
}

// workingDetail is the parenthetical: elapsed, the token counts not
// dropped, and the state.
func (k *Kit) workingDetail(w Working, t WorkingText, sep string, drop [partCount]bool) string {
	g := k.g.Working
	parts := make([]string, 0, detailParts)
	parts = append(parts, Span(w.Elapsed))
	if w.In > 0 && !drop[partIn] {
		in := fmt.Sprintf(t.In, g.In, Count(w.In))
		if w.Cached > 0 && !drop[partCached] {
			in += " " + fmt.Sprintf(t.Cached, Count(w.Cached))
		}
		parts = append(parts, in)
	}
	parts = append(parts, fmt.Sprintf(t.Out, g.Out, Count(w.Out)))
	if w.Thinking > 0 && !drop[partThinking] {
		parts = append(parts, fmt.Sprintf(t.Thinking, g.Thinking, Count(w.Thinking)))
	}
	if w.State != "" {
		parts = append(parts, w.State)
	}
	return fmt.Sprintf(t.Detail, strings.Join(parts, sep))
}

// sgrMax bounds one SGR sequence's length, for sizing the line.
const sgrMax = 24

// sgr holds the escape sequences that open the working line's styles
// and reset them, cut once from the styles so the line, redrawn every
// frame, is written without restyling.
type sgr struct {
	primaryOn, strongOn, off string
}

// sgrMarker is a private-use rune no theme styles differently, used to
// cut a style's opening and closing sequences.
const sgrMarker = ""

func cutSGR(st lipgloss.Style) (on, off string) {
	on, off, _ = strings.Cut(st.Render(sgrMarker), sgrMarker)
	return on, off
}

func (k *Kit) buildSGR() {
	var off string
	k.sgr.primaryOn, off = cutSGR(k.s.primary)
	k.sgr.strongOn, _ = cutSGR(k.s.strong)
	k.sgr.off = off
}
