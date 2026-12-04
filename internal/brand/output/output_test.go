package output

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"go.uber.org/goleak"

	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/testutil/golden"
	"github.com/captainyugi00/wandersim-cli/internal/testutil/kittest"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

var opts = Options{TabWidth: 4, MaxLineRunes: 20, Ellipsis: "…"}

// TestCleanNeutralisesTerminalControl feeds escape sequences that
// would move the cursor, clear the screen, retitle the window, set a
// hyperlink or write to the clipboard: none survives, and the text
// around them does.
func TestCleanNeutralisesTerminalControl(t *testing.T) {
	tests := []struct {
		name, in, want string
	}{
		{"color", "\x1b[31mred\x1b[0m done", "red done"},
		{"cursor and clear", "a\x1b[2J\x1b[H\x1b[10;20Hb", "ab"},
		{"private mode", "\x1b[?1049hscreen\x1b[?25l", "screen"},
		{"title by bel", "\x1b]0;pwned\x07ok", "ok"},
		{"hyperlink by st", "\x1b]8;;https://x.test\x1b\\link\x1b]8;;\x1b\\", "link"},
		{"clipboard", "\x1b]52;c;ZXZpbA==\x07safe", "safe"},
		{"dcs", "\x1bPq#0;2;0;0;0\x1b\\after", "after"},
		{"apc", "\x1b_Gi=1;payload\x1b\\after", "after"},
		{"short escape", "\x1bcreset\x1b7saved\x1b(Bcharset", "resetsavedcharset"},
		{"c1 csi", "\u009b31mred", "red"},
		{"c1 osc", "\u009d0;t\u009cok", "ok"},
		{"unfinished", "keep\x1b[31", "keep"},
		{"lone esc", "end\x1b", "end"},
		{"controls", "a\x00b\x07c\x08d\x7fe", "abcde"},
		{"bidi override", "abc" + string(rune(0x202e)) + "dcba" + string(rune(0x202c)), "abcdcba"},
		{"carriage return", "10%\r50%\r100%", "100%"},
		{"progress clear", "copying\x1b[2K\rcopied", "copied"},
		{"tabs", "a\tb\t\tc", "a   b       c"},
		{"invalid utf-8", "a\xffb", "a�b"},
		{"long line", strings.Repeat("x", 30), strings.Repeat("x", 20) + "…"},
		{"long blank tail", strings.Repeat("x", 20) + "    ", strings.Repeat("x", 20)},
		{"wide", "héllo wörld", "héllo wörld"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Clean(tt.in, opts)
			if got != tt.want {
				t.Fatalf("Clean(%q) = %q, want %q", tt.in, got, tt.want)
			}
			if strings.ContainsAny(got, "\x1b\x07\r\n\u009b\u009d") {
				t.Fatalf("control left in %q", got)
			}
		})
	}
}

func TestHeadTailAndCount(t *testing.T) {
	text := "one\r\ntwo\nthree\nfour\n\n"
	if n := Count(text); n != 4 {
		t.Fatalf("Count = %d", n)
	}
	if Count("") != 0 || Count("\n\n") != 0 || Count("x") != 1 {
		t.Fatal("Count of empty, blank and one line")
	}
	texts := func(ls []Line) string {
		out := make([]string, len(ls))
		for i, l := range ls {
			out[i] = l.Text
		}
		return strings.Join(out, "|")
	}
	if got := texts(Head(text, nil, 2, opts)); got != "one|two" {
		t.Fatalf("Head = %q", got)
	}
	if got := texts(Tail(text, nil, 2, opts)); got != "three|four" {
		t.Fatalf("Tail = %q", got)
	}
	if got := texts(Tail(text, nil, 10, opts)); got != "one|two|three|four" {
		t.Fatalf("Tail past the start = %q", got)
	}
	if Head(text, nil, 0, opts) != nil || Tail("", nil, 3, opts) != nil {
		t.Fatal("no lines")
	}
}

func TestStderrSpansMarkLines(t *testing.T) {
	text := "out 1\nerr 1\nout 2\nerr 2\n"
	spans := []domain.Span{{From: 6, To: 12}, {From: 18, To: 24}}
	for name, lines := range map[string][]Line{
		"head": Head(text, spans, 4, opts),
		"tail": Tail(text, spans, 4, opts),
	} {
		for _, l := range lines {
			if want := strings.HasPrefix(l.Text, "err"); l.Err != want {
				t.Fatalf("%s: %q err=%v", name, l.Text, l.Err)
			}
		}
	}
	if got := Tail(text, spans, 1, opts); len(got) != 1 || !got[0].Err {
		t.Fatalf("a tail keeps its spans: %+v", got)
	}
}

func TestRender(t *testing.T) {
	k := kittest.New(t, "mono")
	lines := []Line{{Text: "ok"}, {Text: "boom", Err: true}, {Text: "(no output)", Note: true}}
	lead, indent := Gutter(k)
	shape := Shape{Lead: lead, Indent: indent, More: "… +3 lines", Above: true}
	got := Render(k, lines, 40, shape)
	if len(got) != 4 {
		t.Fatalf("rows: %q", got)
	}
	if got[2] != indent+k.Paint(kit.ToneDanger, "boom") {
		t.Fatalf("stderr is painted in the danger tone: %q", got[2])
	}
	if got[3] != indent+k.Paint(kit.ToneDim, "(no output)") {
		t.Fatalf("a note is dim: %q", got[3])
	}
	var b strings.Builder
	for _, l := range got {
		b.WriteString(ansi.Strip(l) + "\n")
	}
	shape.Above, shape.Wrap = false, true
	for _, l := range Render(k, []Line{{Text: "a long line that wraps at the width"}}, 20, shape) {
		if kit.Width(l) > 20 {
			t.Fatalf("wrapped row too wide: %q", ansi.Strip(l))
		}
		b.WriteString(ansi.Strip(l) + "\n")
	}
	golden.Assert(t, "render", b.String())
}

func BenchmarkTail(b *testing.B) {
	var sb strings.Builder
	for i := range 2000 {
		sb.WriteString("\x1b[32mok\x1b[0m   internal/pkg")
		sb.WriteString(strings.Repeat("x", i%40))
		sb.WriteString("\t0.01s\n")
	}
	text := sb.String()
	o := Options{TabWidth: 4, MaxLineRunes: 500, Ellipsis: "…"}
	b.ReportAllocs()
	for b.Loop() {
		_ = Count(text)
		_ = Tail(text, nil, 5, o)
	}
}
