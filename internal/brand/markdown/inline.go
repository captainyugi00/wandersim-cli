package markdown

import (
	"strings"

	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
)

// span is a run of text in one style: inline marks, or a syntax tone
// when toned is set.
type span struct {
	text  string
	mark  kit.Mark
	tone  kit.Tone
	toned bool
}

func (s span) paint(k *kit.Kit) string {
	if s.toned {
		return k.Paint(s.tone, s.text)
	}
	return k.Marked(s.mark, s.text)
}

func (s span) same(o span) bool { return s.mark == o.mark && s.tone == o.tone && s.toned == o.toned }

// inline parses the inline markdown of one paragraph into spans, every
// span carrying base. open says the text is still streaming: an
// emphasis, code span or link that has opened but not closed is then
// drawn as if it closed at the end, and its markers stay hidden, so a
// half-typed answer never shows raw markers that a later token would
// hide again.
func inline(text string, base kit.Mark, open bool) []span {
	p := parser{open: open}
	p.run(text, base)
	return p.out
}

type parser struct {
	open bool
	out  []span
}

func (p *parser) add(s string, m kit.Mark) {
	if s == "" {
		return
	}
	if n := len(p.out); n > 0 && !p.out[n-1].toned && p.out[n-1].mark == m {
		p.out[n-1].text += s
		return
	}
	p.out = append(p.out, span{text: s, mark: m})
}

// delims are the paired emphasis markers, longest first.
var delims = []struct {
	marker string
	mark   kit.Mark
}{
	{"**", kit.MarkStrong},
	{"__", kit.MarkStrong},
	{"~~", kit.MarkStrike},
	{"*", kit.MarkEmphasis},
	{"_", kit.MarkEmphasis},
}

// linkTail is what follows a link's text: "](".
const linkTail = "]("

// autolinkSchemes start the targets of <...> autolinks.
var autolinkSchemes = []string{"http://", "https://", "mailto:"}

func (p *parser) run(s string, m kit.Mark) {
	plain := 0
	for i := 0; i < len(s); {
		c := s[i]
		if c == '\\' && i+1 < len(s) && isPunct(s[i+1]) {
			p.add(s[plain:i], m)
			p.add(s[i+1:i+2], m)
			i += 2
			plain = i
			continue
		}
		try := p.construct(c)
		if try == nil {
			i++
			continue
		}
		// Text before a construct goes first, so spans stay in order.
		p.add(s[plain:i], m)
		plain = i
		if end, ok := try(s, i, m); ok {
			i, plain = end, end
			continue
		}
		i++
	}
	p.add(s[plain:], m)
}

// construct returns the parser for an inline construct starting with c.
func (p *parser) construct(c byte) func(string, int, kit.Mark) (int, bool) {
	switch c {
	case '`':
		return p.code
	case '[':
		return p.link
	case '<':
		return p.autolink
	case '*', '_', '~':
		return p.emphasis
	}
	return nil
}

// code parses a code span opening at i. It returns the index after it.
func (p *parser) code(s string, i int, m kit.Mark) (int, bool) {
	n := runLen(s, i, '`')
	ticks := s[i : i+n]
	for j := i + n; j < len(s); {
		k := strings.Index(s[j:], ticks)
		if k < 0 {
			break
		}
		at := j + k
		if runLen(s, at, '`') == n {
			p.add(trimCode(s[i+n:at]), m|kit.MarkCode)
			return at + n, true
		}
		j = at + runLen(s, at, '`')
	}
	if p.open {
		p.add(s[i+n:], m|kit.MarkCode)
		return len(s), true
	}
	return 0, false
}

// trimCode strips one space from each side of a code span that has
// both, as CommonMark does.
func trimCode(s string) string {
	if len(s) >= 2 && s[0] == ' ' && s[len(s)-1] == ' ' && strings.TrimSpace(s) != "" {
		return s[1 : len(s)-1]
	}
	return s
}

// link parses [text](url) at i: the text as a link, then the url muted
// when it adds anything.
func (p *parser) link(s string, i int, m kit.Mark) (int, bool) {
	mid := matchBracket(s, i)
	if mid < 0 {
		return 0, false
	}
	label := s[i+1 : mid]
	if !strings.HasPrefix(s[mid:], linkTail) {
		return 0, false
	}
	urlStart := mid + len(linkTail)
	end := strings.IndexByte(s[urlStart:], ')')
	if end < 0 {
		if !p.open {
			return 0, false
		}
		p.run(label, m|kit.MarkLink)
		return len(s), true
	}
	url := s[urlStart : urlStart+end]
	p.run(label, m|kit.MarkLink)
	if url != "" && url != label {
		p.add(" ("+url+")", m|kit.MarkMuted)
	}
	return urlStart + end + 1, true
}

// matchBracket finds the "]" closing the "[" at i, or -1.
func matchBracket(s string, i int) int {
	depth := 0
	for j := i; j < len(s); j++ {
		switch s[j] {
		case '\\':
			j++
		case '[':
			depth++
		case ']':
			depth--
			if depth == 0 {
				return j
			}
		}
	}
	return -1
}

// autolink parses <scheme:...>.
func (p *parser) autolink(s string, i int, m kit.Mark) (int, bool) {
	end := strings.IndexByte(s[i:], '>')
	if end < 0 {
		return 0, false
	}
	target := s[i+1 : i+end]
	for _, scheme := range autolinkSchemes {
		if strings.HasPrefix(target, scheme) && !strings.ContainsAny(target, " <") {
			p.add(target, m|kit.MarkLink)
			return i + end + 1, true
		}
	}
	return 0, false
}

// emphasis parses a delimited run at i: **strong**, *em*, ~~strike~~.
func (p *parser) emphasis(s string, i int, m kit.Mark) (int, bool) {
	for _, d := range delims {
		if !strings.HasPrefix(s[i:], d.marker) {
			continue
		}
		start := i + len(d.marker)
		// A lone "~" is text, and "_" inside a word (snake_case) is too.
		if d.marker[0] == '_' && i > 0 && isWord(rune(s[i-1])) {
			return 0, false
		}
		if start == len(s) {
			// A marker at the very end may be the start of a pair.
			return len(s), p.open
		}
		if s[start] == ' ' {
			return 0, false
		}
		if end := closer(s, start, d.marker); end >= 0 {
			p.run(s[start:end], m|d.mark)
			return end + len(d.marker), true
		}
		if p.open {
			p.run(s[start:], m|d.mark)
			return len(s), true
		}
		return 0, false
	}
	return 0, false
}

// closer finds marker closing a run that opened before from: preceded by
// a non-space, and for "_" not followed by a word character.
func closer(s string, from int, marker string) int {
	for j := from + 1; j+len(marker) <= len(s); j++ {
		if s[j:j+len(marker)] != marker || s[j-1] == ' ' {
			continue
		}
		after := j + len(marker)
		if len(marker) == 1 && after < len(s) && s[after] == marker[0] {
			// Part of a longer run: "**" is not a closing "*".
			j++
			continue
		}
		if marker[0] == '_' && after < len(s) && isWord(rune(s[after])) {
			continue
		}
		return j
	}
	return -1
}

func runLen(s string, i int, c byte) int {
	n := 0
	for i+n < len(s) && s[i+n] == c {
		n++
	}
	return n
}

func isPunct(c byte) bool { return strings.IndexByte("!\"#$%&'()*+,-./:;<=>?@[\\]^_`{|}~", c) >= 0 }
