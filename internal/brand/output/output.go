// Package output shows what commands and tools wrote, under their
// calls: cleaned of anything that could drive the terminal, bounded,
// and painted in the kit's tones, stderr in the error style. The
// transcript, the thread list and the /agents focus view all show
// output through it, so output reads the same everywhere.
package output

import (
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

// Options bound how output is cleaned.
type Options struct {
	// TabWidth is the distance between tab stops; tabs expand to spaces.
	TabWidth int
	// MaxLineRunes cuts a longer line, ending it with Ellipsis.
	MaxLineRunes int
	Ellipsis     string
}

// Line is one cleaned line of output.
type Line struct {
	Text string
	// Err marks a line written to stderr, or a failure.
	Err bool
	// Note marks a quiet line about the output, such as that there is
	// none; it shows dim.
	Note bool
}

// Count is how many lines text has. Trailing line breaks end the last
// line rather than add empty ones.
func Count(text string) int {
	text = trimEnd(text)
	if text == "" {
		return 0
	}
	return strings.Count(text, "\n") + 1
}

// Head cleans the first n lines of text; stderr marks the byte ranges
// of text written to stderr, in order. It reads only those lines.
func Head(text string, stderr []domain.Span, n int, o Options) []Line {
	text = trimEnd(text)
	if text == "" || n <= 0 {
		return nil
	}
	out := make([]Line, 0, min(n, Count(text)))
	for start := 0; len(out) < n; {
		end := strings.IndexByte(text[start:], '\n')
		if end < 0 {
			end = len(text)
		} else {
			end += start
		}
		out = append(out, line(text, start, end, stderr, o))
		if end >= len(text) {
			break
		}
		start = end + 1
	}
	return out
}

// Tail cleans the last n lines of text, as Head does the first. It
// reads only those lines.
func Tail(text string, stderr []domain.Span, n int, o Options) []Line {
	text = trimEnd(text)
	if text == "" || n <= 0 {
		return nil
	}
	start := len(text)
	for i := 0; i < n && start > 0; i++ {
		start = strings.LastIndexByte(text[:start-1], '\n') + 1
		if start == 0 {
			break
		}
	}
	return Head(text[start:], shift(stderr, start), n, o)
}

// shift moves spans back by off bytes, dropping those before it.
func shift(spans []domain.Span, off int) []domain.Span {
	if off == 0 || len(spans) == 0 {
		return spans
	}
	out := make([]domain.Span, 0, len(spans))
	for _, s := range spans {
		if s.To > off {
			out = append(out, domain.Span{From: max(0, s.From-off), To: s.To - off})
		}
	}
	return out
}

// trimEnd drops the line breaks that end text.
func trimEnd(text string) string { return strings.TrimRight(text, "\r\n") }

// line cleans text[start:end]; it is stderr's when its first byte is.
func line(text string, start, end int, stderr []domain.Span, o Options) Line {
	return Line{Text: Clean(text[start:end], o), Err: within(stderr, start)}
}

// within reports whether byte at is in one of the ordered spans.
func within(spans []domain.Span, at int) bool {
	i := sort.Search(len(spans), func(i int) bool { return spans[i].To > at })
	return i < len(spans) && spans[i].From <= at
}

// Clean makes one line of output safe and plain: it drops escape
// sequences and every other control character, so output can never
// move the cursor, retitle the window or rewrite the screen; a carriage
// return keeps only what was written after it, as a terminal shows a
// progress line; bidirectional overrides go, so text reads in the order
// it was written; invalid UTF-8 becomes U+FFFD; tabs expand; and the
// line is cut to MaxLineRunes.
func Clean(s string, o Options) string {
	// A CRLF line ends in the carriage return; it ends the line, it does
	// not start it over.
	s = strings.TrimRight(stripEscapes(s), "\r")
	if i := strings.LastIndexByte(s, '\r'); i >= 0 {
		s = s[i+1:]
	}
	var b strings.Builder
	b.Grow(len(s))
	col := 0
	for i, r := range s {
		if o.MaxLineRunes > 0 && col >= o.MaxLineRunes {
			if strings.TrimSpace(s[i:]) != "" {
				b.WriteString(o.Ellipsis)
			}
			break
		}
		switch {
		case r == '\t':
			n := max(1, o.TabWidth-col%max(1, o.TabWidth))
			b.WriteString(strings.Repeat(" ", n))
			col += n
		case r == utf8.RuneError:
			b.WriteRune(utf8.RuneError)
			col++
		case unicode.IsControl(r), unicode.Is(unicode.Bidi_Control, r):
		default:
			b.WriteRune(r)
			col++
		}
	}
	return b.String()
}

// Escape sequence bytes.
const (
	esc = 0x1b
	bel = 0x07
	// C1 controls as UTF-8: CSI, OSC and the string introducers.
	c1Lead = 0xc2
	c1CSI  = 0x9b
	c1OSC  = 0x9d
	c1DCS  = 0x90
	c1SOS  = 0x98
	c1PM   = 0x9e
	c1APC  = 0x9f
	c1ST   = 0x9c
	// CSI final bytes.
	finalFrom = 0x40
	finalTo   = 0x7e
)

// stripEscapes drops ANSI escape sequences: CSI, OSC and the string
// sequences (DCS, SOS, PM, APC) whole, and any other escape with the
// bytes it introduces, in their 7-bit and C1 forms. An unfinished
// sequence runs to the end of the line.
func stripEscapes(s string) string {
	if strings.IndexByte(s, esc) < 0 && strings.IndexByte(s, c1Lead) < 0 {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		kind, n := introducer(s[i:])
		switch kind {
		case seqNone:
			b.WriteByte(s[i])
			i++
			continue
		case seqCSI:
			i = skipCSI(s, i+n)
		case seqString:
			i = skipString(s, i+n)
		case seqShort:
			i = skipShort(s, i+n)
		}
	}
	return b.String()
}

type seqKind uint8

const (
	seqNone seqKind = iota
	seqCSI
	seqString
	seqShort
)

// introducer reads the start of an escape sequence: its kind and how
// many bytes introduce it.
func introducer(s string) (seqKind, int) {
	if len(s) < 2 {
		if len(s) == 1 && s[0] == esc {
			return seqShort, 1
		}
		return seqNone, 0
	}
	switch {
	case s[0] == esc && s[1] == '[':
		return seqCSI, 2
	case s[0] == esc && strings.IndexByte("]PX^_", s[1]) >= 0:
		return seqString, 2
	case s[0] == esc:
		return seqShort, 1
	case s[0] == c1Lead && s[1] == c1CSI:
		return seqCSI, 2
	case s[0] == c1Lead && (s[1] == c1OSC || s[1] == c1DCS || s[1] == c1SOS || s[1] == c1PM || s[1] == c1APC):
		return seqString, 2
	}
	return seqNone, 0
}

// skipCSI skips a CSI sequence's parameters to its final byte.
func skipCSI(s string, i int) int {
	for ; i < len(s); i++ {
		if c := s[i]; c >= finalFrom && c <= finalTo {
			return i + 1
		}
	}
	return i
}

// skipString skips a string sequence to its terminator: BEL, ESC \ or
// C1 ST.
func skipString(s string, i int) int {
	for ; i < len(s); i++ {
		switch {
		case s[i] == bel:
			return i + 1
		case s[i] == esc && i+1 < len(s) && s[i+1] == '\\':
			return i + 2
		case s[i] == c1Lead && i+1 < len(s) && s[i+1] == c1ST:
			return i + 2
		}
	}
	return i
}

// skipShort skips an escape's intermediate bytes and its final byte.
func skipShort(s string, i int) int {
	for i < len(s) && s[i] >= ' ' && s[i] <= '/' {
		i++
	}
	if i < len(s) && s[i] >= '0' && s[i] <= '~' {
		i++
	}
	return i
}

// Shape is how lines show under a call.
type Shape struct {
	// Lead starts the first row and Indent every other: the gutter,
	// styled. Gutter gives the usual one.
	Lead, Indent string
	// More is a marker for lines not shown, such as "… +12 lines";
	// empty shows none. It goes where they are: above the lines when
	// Above is set, below them otherwise.
	More  string
	Above bool
	// Wrap wraps long lines; otherwise they are cut to the width.
	Wrap bool
}

// Gutter is the usual lead and indent of output under a call.
func Gutter(k *kit.Kit) (lead, indent string) {
	const pad = "  "
	lead = pad + k.Paint(kit.ToneDim, k.Glyphs().Output) + pad
	return lead, strings.Repeat(" ", kit.Width(lead))
}

// Render paints lines width cells wide: stderr's in the danger tone,
// the rest muted, with the marker dim.
func Render(k *kit.Kit, lines []Line, width int, s Shape) []string {
	out := make([]string, 0, len(lines)+1)
	add := func(text string, tone kit.Tone) {
		lead := s.Indent
		if len(out) == 0 {
			lead = s.Lead
		}
		if s.Wrap {
			out = append(out, k.Wrap(text, width, tone, lead, s.Indent)...)
			return
		}
		out = append(out, k.Truncate(lead+k.Paint(tone, text), width))
	}
	if s.More != "" && s.Above {
		add(s.More, kit.ToneDim)
	}
	for _, l := range lines {
		tone := kit.ToneMuted
		switch {
		case l.Err:
			tone = kit.ToneDanger
		case l.Note:
			tone = kit.ToneDim
		}
		add(l.Text, tone)
	}
	if s.More != "" && !s.Above {
		add(s.More, kit.ToneDim)
	}
	return out
}
