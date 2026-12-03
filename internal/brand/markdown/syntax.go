package markdown

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
)

// SyntaxFile is the highlighting lexicon, relative to the asset root.
const SyntaxFile = "syntax.json"

// language is one entry of the lexicon.
type language struct {
	Names        []string `json:"names"`
	Keywords     []string `json:"keywords"`
	Types        []string `json:"types"`
	LineComment  []string `json:"line_comment"`
	BlockComment []string `json:"block_comment"`
	Quotes       []string `json:"quotes"`
}

// lang is a language ready for highlighting.
type lang struct {
	words      map[string]kit.Tone
	line       []string
	open, shut string
	quotes     string
}

// Lexicon knows how to highlight the code blocks of answers, and what to
// title a block that names no language.
type Lexicon struct {
	codeTitle string
	langs     map[string]*lang
}

// lexiconFile is the decoded syntax file.
type lexiconFile struct {
	CodeTitle string     `json:"code_title"`
	Languages []language `json:"languages"`
}

// blockCommentParts is the number of markers of a block comment: open
// and close.
const blockCommentParts = 2

// LoadLexicon decodes the lexicon from fsys.
func LoadLexicon(fsys fs.FS) (*Lexicon, error) {
	raw, err := fs.ReadFile(fsys, SyntaxFile)
	if err != nil {
		return nil, fmt.Errorf("markdown: %w", err)
	}
	var f lexiconFile
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		return nil, fmt.Errorf("markdown: %s: %w", SyntaxFile, err)
	}
	if f.CodeTitle == "" {
		return nil, fmt.Errorf("markdown: %s: empty code_title", SyntaxFile)
	}
	lx := &Lexicon{codeTitle: f.CodeTitle, langs: map[string]*lang{}}
	for _, l := range f.Languages {
		if len(l.BlockComment) != 0 && len(l.BlockComment) != blockCommentParts {
			return nil, fmt.Errorf("markdown: %s: %v: block_comment needs open and close", SyntaxFile, l.Names)
		}
		ln := &lang{words: map[string]kit.Tone{}, line: l.LineComment, quotes: strings.Join(l.Quotes, "")}
		if len(l.BlockComment) == blockCommentParts {
			ln.open, ln.shut = l.BlockComment[0], l.BlockComment[1]
		}
		for _, w := range l.Types {
			ln.words[w] = kit.ToneType
		}
		for _, w := range l.Keywords {
			ln.words[w] = kit.ToneKeyword
		}
		for _, n := range l.Names {
			lx.langs[strings.ToLower(n)] = ln
		}
	}
	return lx, nil
}

// lookup returns the language named by a fence's info string, or nil.
func (lx *Lexicon) lookup(info string) *lang {
	if lx == nil {
		return nil
	}
	name, _, _ := strings.Cut(strings.TrimSpace(info), " ")
	return lx.langs[strings.ToLower(name)]
}

// title is what a code window shows: the language, or the default.
func (lx *Lexicon) title(info string) string {
	if name, _, _ := strings.Cut(strings.TrimSpace(info), " "); name != "" {
		return name
	}
	if lx == nil {
		return ""
	}
	return lx.codeTitle
}

// highlight splits one line of code into toned spans. inComment says
// the line starts inside a block comment; the result says whether the
// next one does.
func (l *lang) highlight(line string, inComment bool) ([]span, bool) {
	if l == nil {
		return []span{{text: line, tone: kit.ToneText, toned: true}}, false
	}
	var out []span
	emit := func(s string, t kit.Tone) {
		if s != "" {
			out = append(out, span{text: s, tone: t, toned: true})
		}
	}
	plain := 0 // start of the pending plain run
	i := 0
	flush := func() { emit(line[plain:i], kit.ToneText) }
	for i < len(line) {
		if inComment {
			end := strings.Index(line[i:], l.shut)
			if end < 0 {
				emit(line[i:], kit.ToneComment)
				return out, true
			}
			emit(line[i:i+end+len(l.shut)], kit.ToneComment)
			i += end + len(l.shut)
			plain, inComment = i, false
			continue
		}
		rest := line[i:]
		if l.open != "" && strings.HasPrefix(rest, l.open) {
			flush()
			end := strings.Index(rest[len(l.open):], l.shut)
			if end < 0 {
				emit(rest, kit.ToneComment)
				return out, true
			}
			stop := i + len(l.open) + end + len(l.shut)
			emit(line[i:stop], kit.ToneComment)
			i, plain = stop, stop
			continue
		}
		if l.lineComment(rest) {
			flush()
			emit(rest, kit.ToneComment)
			return out, false
		}
		c := line[i]
		r, size := utf8.DecodeRuneInString(rest)
		switch {
		case strings.IndexByte(l.quotes, c) >= 0:
			flush()
			end := quoteEnd(line, i)
			emit(line[i:end], kit.ToneString)
			i, plain = end, end
		case c >= '0' && c <= '9' && (i == 0 || !isWord(rune(line[i-1]))):
			flush()
			end := i + 1
			for end < len(line) && (isWord(rune(line[end])) || line[end] == '.') {
				end++
			}
			emit(line[i:end], kit.ToneNumber)
			i, plain = end, end
		case r == '_' || unicode.IsLetter(r):
			end := i + size
			for end < len(line) {
				r, n := utf8.DecodeRuneInString(line[end:])
				if !isWord(r) {
					break
				}
				end += n
			}
			word := line[i:end]
			tone, ok := l.words[word]
			if !ok && strings.HasPrefix(strings.TrimLeft(line[end:], " "), "(") {
				tone, ok = kit.ToneFunc, true
			}
			if ok {
				flush()
				emit(word, tone)
				plain = end
			}
			i = end
		default:
			i += size
		}
	}
	flush()
	return out, inComment
}

func (l *lang) lineComment(rest string) bool {
	for _, m := range l.line {
		if strings.HasPrefix(rest, m) {
			return true
		}
	}
	return false
}

// quoteEnd is the index just past the string literal opening at i, or
// the end of the line when it does not close.
func quoteEnd(line string, i int) int {
	q := line[i]
	for j := i + 1; j < len(line); j++ {
		switch line[j] {
		case '\\':
			j++
		case q:
			return j + 1
		}
	}
	return len(line)
}

func isWord(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) }
