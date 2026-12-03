package markdown

import (
	"fmt"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/charmbracelet/x/ansi"
	"go.uber.org/goleak"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/brand/theme"
	"github.com/captainyugi00/wandersim-cli/internal/testutil/golden"
	"github.com/captainyugi00/wandersim-cli/internal/testutil/kittest"
)

// TestMain fails the package if any test leaves a goroutine running.
func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

const (
	testWidth = 48
	testTab   = 4
)

func renderer(tb testing.TB) *Renderer {
	tb.Helper()
	lx, err := LoadLexicon(assets.FS())
	if err != nil {
		tb.Fatal(err)
	}
	return New(lx, testTab)
}

func plain(lines []string) string { return ansi.Strip(strings.Join(lines, "\n")) + "\n" }

// answer is a reply that uses every element.
const answer = "# Close the session\n\n" +
	"I read the **project** overview. Run `go test ./...` first; see the [guide](https://wandersim.lol/docs) and _mind_ snake_case_names.\n\n" +
	"## Plan\n\n" +
	"1. **Survey**: map the packages the change touches\n" +
	"2. **Edit**: one small agent per file\n" +
	"   - nested: each with a narrow brief\n" +
	"3. ~~Guess~~ **Verify**: run the tests\n\n" +
	"> Sessions are stateless: all state is the *config* plus the transcript.\n\n" +
	"| step | agents | time |\n" +
	"|:--|:-:|--:|\n" +
	"| survey | 1 | 2s |\n" +
	"| edit | `n` | 14s |\n\n" +
	"---\n\n" +
	"```go\n" +
	"// Close stops the session.\n" +
	"func (s *Session) Close() error {\n" +
	"\ts.cancel() /* stop */\n" +
	"\treturn s.wait(\"done\", 42)\n" +
	"}\n" +
	"```\n" +
	"The mock provider stops here."

func TestElementsGolden(t *testing.T) {
	r := renderer(t)
	k := kittest.New(t, "mono")
	cases := map[string]string{
		"headings":      "# One\n\n## Two\n\n### Three ###\n\n#### Four",
		"inline":        "Plain **bold** *em* __strong__ _em_ ~~gone~~ `code` <https://wandersim.lol> and a [link](https://x.y) \\*escaped\\*, snake_case and 2 * 3.",
		"lists":         "- one\n- two that is long enough to wrap onto a second row of the answer\n  - nested\n    - deeper\n- three\n\n1. first\n2. second\n10. tenth",
		"quote":         "> a quote that is long enough to wrap onto the next row of text\n> - with a list",
		"table":         "| name | n | note |\n|:--|--:|:-:|\n| a | 1 | x |\n| bb | 22 | `yy` |",
		"table_narrow":  "| a very long column header | another long one |\n|---|---|\n| cell with plenty of text | more text in here too |",
		"rule":          "above\n\n***\n\nbelow",
		"code":          "```go\npackage main\n\n// main runs.\nfunc main() {\n\tfmt.Println(\"hi\", 42) /* done */\n}\n```",
		"code_plain":    "```\nno language here, and a line long enough to be cut at the edge of the window\n```",
		"code_unclosed": "text\n```py\ndef f():\n    return None",
		"answer":        answer,
	}
	for name, src := range cases {
		t.Run(name, func(t *testing.T) {
			golden.Assert(t, "md_"+name, plain(r.Render(k, src, testWidth)))
		})
	}
}

func TestLinesFitWidth(t *testing.T) {
	r := renderer(t)
	for _, name := range kittest.Themes {
		k := kittest.New(t, name)
		for _, w := range []int{12, 30, testWidth, 100} {
			for i, l := range r.Render(k, answer, w) {
				if got := kit.Width(l); got > w {
					t.Errorf("%s width %d: line %d is %d wide: %q", name, w, i, got, ansi.Strip(l))
				}
			}
		}
	}
}

// TestStreamingNeverShowsMarkers streams the answer a byte at a time:
// no frame shows raw emphasis or fence markers, every line fits, and
// everything above the open segment is already final.
func TestStreamingNeverShowsMarkers(t *testing.T) {
	r := renderer(t)
	k := kittest.New(t, "forest")
	final := strings.Split(plain(r.Render(k, answer, testWidth)), "\n")
	d := r.Doc()
	for i := range len(answer) {
		d.Append(answer[i : i+1])
		lines := d.Lines(k, testWidth)
		text := plain(lines)
		for _, marker := range []string{"**", "```", "~~", "](", "|--", "# "} {
			if strings.Contains(text, marker) {
				t.Fatalf("after %q the frame shows %q:\n%s", answer[:i+1], marker, text)
			}
		}
		for _, l := range lines {
			if kit.Width(l) > testWidth {
				t.Fatalf("after %d bytes a line overflows: %q", i+1, ansi.Strip(l))
			}
		}
		got := strings.Split(text, "\n")
		last := 0
		for j, l := range got {
			if l == "" && j < len(got)-1 {
				last = j
			}
		}
		for j := range last {
			if got[j] != final[j] {
				t.Fatalf("after %d bytes settled line %d is %q, final %q", i+1, j, got[j], final[j])
			}
		}
	}
	d.Finish()
	if got := plain(d.Lines(k, testWidth)); got != strings.Join(final, "\n") {
		t.Fatalf("streamed render differs from the whole render:\n%s\n---\n%s", got, strings.Join(final, "\n"))
	}
}

func TestOpenMarkersStyleToTheEnd(t *testing.T) {
	r := renderer(t)
	k := kittest.New(t, "mono")
	tests := []struct{ src, want string }{
		{"a **bol", "a bol"},
		{"a `go te", "a go te"},
		{"see [the gui", "see [the gui"},
		{"see [the guide](https://x", "see the guide"},
		{"a *", "a"},
		{"text\n**", "text"},
		{"text\n- ", "text"},
		{"| a | b |\n|--", "a  b\n────"},
	}
	for _, tt := range tests {
		d := r.Doc()
		d.Append(tt.src)
		got := strings.TrimSpace(ansi.Strip(strings.Join(d.Lines(k, testWidth), "\n")))
		if tt.src == "| a | b |\n|--" {
			if !strings.HasPrefix(got, "a  b") {
				t.Errorf("%q: table header not shown: %q", tt.src, got)
			}
			continue
		}
		if got != tt.want {
			t.Errorf("%q renders %q, want %q", tt.src, got, tt.want)
		}
	}
	// Finished text shows unclosed markers as typed.
	if got := strings.TrimSpace(plain(r.Render(k, "a **bol", testWidth))); got != "a **bol" {
		t.Errorf("finished unclosed emphasis = %q", got)
	}
}

func TestStylesComeFromTheTheme(t *testing.T) {
	r := renderer(t)
	k := kittest.New(t, "forest")
	th := k.Theme()
	out := strings.Join(r.Render(k, "**b** *i* [l](u)\n\n```go\nfunc f() {}\n```", testWidth), "\n")
	for _, want := range []string{"\x1b[1;", "\x1b[3;", "\x1b[4;", sgr(th.Hex(theme.SyntaxKeyword)), sgr(th.Hex(theme.Link))} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%q", want, out)
		}
	}
}

// sgr is the truecolor parameters of a #rrggbb color.
func sgr(hex string) string {
	c, err := theme.ParseHex(hex)
	if err != nil {
		panic(err)
	}
	return fmt.Sprintf("%d;%d;%d", c.R, c.G, c.B)
}

func TestMonoSyntaxIsGrey(t *testing.T) {
	th := kittest.New(t, "mono").Theme()
	for _, tok := range []theme.Token{theme.Link, theme.SyntaxKeyword, theme.SyntaxType, theme.SyntaxFunc, theme.SyntaxString, theme.SyntaxNumber, theme.SyntaxComment} {
		c, err := theme.ParseHex(th.Hex(tok))
		if err != nil {
			t.Fatal(err)
		}
		if c.R != c.G || c.G != c.B {
			t.Errorf("mono %s = %s, want a grey", tok, th.Hex(tok))
		}
	}
}

func TestLexiconErrors(t *testing.T) {
	for name, data := range map[string]string{
		"missing":  "",
		"unknown":  `{"code_title":"code","languages":[],"extra":1}`,
		"untitled": `{"code_title":"","languages":[]}`,
		"comment":  `{"code_title":"code","languages":[{"names":["x"],"block_comment":["/*"]}]}`,
	} {
		fsys := fstest.MapFS{}
		if data != "" {
			fsys[SyntaxFile] = &fstest.MapFile{Data: []byte(data)}
		}
		if _, err := LoadLexicon(fsys); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestNilRendererStillRenders(t *testing.T) {
	var r *Renderer
	k := kittest.New(t, "mono")
	got := plain(r.Render(k, "**a**\n\n```\n\tx\n```", testWidth))
	if !strings.Contains(got, "a\n") || !strings.Contains(got, " x ") {
		t.Fatalf("nil renderer output:\n%s", got)
	}
}

func TestCacheFollowsKitAndWidth(t *testing.T) {
	r := renderer(t)
	d := r.Doc()
	d.Append("first paragraph\n\nsecond")
	mono, forest := kittest.New(t, "mono"), kittest.New(t, "forest")
	a := strings.Join(d.Lines(mono, testWidth), "\n")
	if b := strings.Join(d.Lines(forest, testWidth), "\n"); a == b {
		t.Fatal("a theme change kept the cached colors")
	}
	if narrow := d.Lines(mono, 8); len(narrow) <= len(d.Lines(mono, testWidth)) {
		t.Fatal("a width change kept the cached wrapping")
	}
}

// BenchmarkStreamToken streams a long answer (the sample answer repeated:
// about 7 KB and 28 KB) a word at a time and renders after every word,
// as the shell does. ns/token is the cost of one streamed token; it
// stays near flat as the answer grows because settled segments are
// cached.
func BenchmarkStreamToken(b *testing.B) {
	r := renderer(b)
	k := kittest.New(b, "forest")
	for _, repeat := range []int{8, 32} {
		long := strings.Repeat(answer+"\n\n", repeat)
		var tokens []string
		for rest := long; rest != ""; {
			i := strings.IndexAny(rest[1:], " \n")
			if i < 0 {
				tokens = append(tokens, rest)
				break
			}
			tokens = append(tokens, rest[:i+1])
			rest = rest[i+1:]
		}
		b.Run(fmt.Sprintf("%dKB", len(long)>>10), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				d := r.Doc()
				for _, tok := range tokens {
					d.Append(tok)
					_ = d.Lines(k, testWidth)
				}
			}
			b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N*len(tokens)), "ns/token")
		})
	}
}
