package world

import "unicode/utf8"

// segKind is what a piece of an agent's log is.
type segKind uint8

const (
	segText segKind = iota
	segThinking
	segNote
	segTool
	segSaid
	segHeard
)

// streamed reports whether deltas of the kind join the previous piece;
// other kinds are whole lines.
func (k segKind) streamed() bool { return k == segText || k == segThinking }

type segment struct {
	kind segKind
	text []byte
}

// log is what one agent said, thought and did, newest last, capped in
// bytes so a thousand chatty agents stay bounded.
type log struct {
	segs    []segment
	size    int
	version uint64
}

// write appends text, joining a streamed run, and drops the oldest text
// past limit bytes.
func (l *log) write(kind segKind, text string, limit int) {
	if text == "" {
		return
	}
	l.version++
	if n := len(l.segs); n > 0 && kind.streamed() && l.segs[n-1].kind == kind {
		l.segs[n-1].text = append(l.segs[n-1].text, text...)
	} else {
		l.segs = append(l.segs, segment{kind: kind, text: []byte(text)})
	}
	l.size += len(text)
	for l.size > limit && len(l.segs) > 0 {
		over := l.size - limit
		first := &l.segs[0]
		for over < len(first.text) && !utf8.RuneStart(first.text[over]) {
			over++
		}
		if over < len(first.text) && len(l.segs) == 1 {
			first.text = first.text[over:]
			l.size -= over
			break
		}
		l.size -= len(first.text)
		l.segs = l.segs[1:]
	}
}
