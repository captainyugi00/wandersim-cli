package kit

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/brand/glyph"
	"github.com/captainyugi00/wandersim-cli/internal/brand/theme"
	"github.com/captainyugi00/wandersim-cli/internal/testutil/golden"
)

const testWidth = 48

func newKit(t testing.TB, themeName theme.Name, unicode bool) *Kit {
	t.Helper()
	themes, err := theme.Load(assets.FS(), theme.Dir, themeName)
	if err != nil {
		t.Fatal(err)
	}
	sets, err := glyph.Load(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	return New(themes[0], sets.Pick(unicode))
}

// plain strips ANSI so goldens show structure only.
func plain(s string) string { return ansi.Strip(s) }

func TestComponentsGolden(t *testing.T) {
	k := newKit(t, "mono", true)
	cases := map[string]string{
		"section":      k.Section("connect"),
		"prompt":       k.Prompt("wandersim init"),
		"wordmark_on":  k.Wordmark("wandersim", true),
		"wordmark_off": k.Wordmark("wandersim", false),
		"bullets":      k.Bullets("Streaming and tool calls work as they do with OpenAI", "One key for all 22 models"),
		"join":         k.Join(ToneText, "22 models", "10 abliterated", "from $1"),
		"chips":        k.Chip("abliterated", Filled) + " " + k.Chip("uncensored", Outline),
		"buttons":      k.Button("open your dashboard", Filled) + " " + k.Button("see the models", Outline),
		"bars":         strings.Join([]string{k.Bar(0, 10), k.Bar(0.25, 10), k.Bar(1, 10), k.Bar(7, 10)}, "\n"),
		"select": k.Select(Select{
			Question: "Where will you use it?", Hint: "↑↓ enter",
			Options: []Option{{Label: "Python", Detail: "OpenAI SDK"}, {Label: "curl"}, {Label: "Aider"}},
			Cursor:  0, Width: testWidth,
		}),
		"tree": k.Tree([]Node{
			{Label: "abliterated/", Suffix: "(2)", Open: true, Children: []Node{
				{Label: "glm-5.3-abliterated"}, {Label: "deepseek-v4.1-flash-abliterated"},
			}},
			{Label: "kimi/", Suffix: "(4)", Children: []Node{{Label: "hidden"}}},
		}),
		"window": k.Window("~ wandersim init", k.Prompt("wandersim init")+"\n\n"+k.Section("ready"), testWidth),
		"receipt": k.Receipt([]ReceiptRow{
			{Key: "top-up", Value: "$10.00"},
			{Key: "bonus +10%", Note: "(running now)", Value: "+ $1.00"},
			{Key: "credit", Value: "$11.00", Strong: true},
			{Rule: true},
		}, testWidth),
		"statusbar": k.StatusBar("WANDERSIM", k.Join(ToneStrong, "22 models", "10 abliterated"), "© 2026", testWidth),
	}
	for name, got := range cases {
		t.Run(name, func(t *testing.T) { golden.Assert(t, "kit_"+name, plain(got)) })
	}
}

func TestASCIIFallbackGolden(t *testing.T) {
	k := newKit(t, "mono", false)
	golden.Assert(t, "kit_ascii_window", plain(k.Window("ascii", k.Tree([]Node{
		{Label: "dir/", Open: true, Children: []Node{{Label: "a"}, {Label: "b"}}},
	}), testWidth)))
}

func TestWindowLinesShareWidth(t *testing.T) {
	k := newKit(t, "mono", true)
	for i, line := range strings.Split(k.Window("t", "short\nlonger line here", testWidth), "\n") {
		if w := Width(line); w != testWidth {
			t.Errorf("line %d width %d, want %d: %q", i, w, testWidth, line)
		}
	}
}

func TestStatusBarFillsWidth(t *testing.T) {
	if w := Width(newKit(t, "mono", true).StatusBar("WANDERSIM", "mid", "end", testWidth)); w != testWidth {
		t.Fatalf("status bar width = %d", w)
	}
}

func TestTruncate(t *testing.T) {
	k := newKit(t, "mono", true)
	if got := k.Truncate("abcdefgh", 5); Width(got) != 5 || !strings.HasSuffix(got, "…") {
		t.Fatalf("Truncate = %q", got)
	}
	if got := k.Truncate("abc", 5); got != "abc" {
		t.Fatalf("short string changed: %q", got)
	}
	if got := k.Truncate("abc", 1); got != "" {
		t.Fatalf("too narrow = %q", got)
	}
}

// Colors must come from the theme: forest primary is the site's gold.
func TestTrueColorUsesThemeTokens(t *testing.T) {
	k := newKit(t, "forest", true)
	if got := k.Paint(TonePrimary, "x"); !strings.Contains(got, "240;207;94") {
		t.Fatalf("forest primary not #f0cf5e: %q", got)
	}
	if got := k.Paint(ToneDanger, "x"); !strings.Contains(got, "240;122;106") {
		t.Fatalf("destructive not #f07a6a: %q", got)
	}
}

// Slots must keep their styling: no part of a joined string may fall back
// to the terminal default (an SGR reset followed by unstyled text).
func TestJoinStylesEveryPart(t *testing.T) {
	k := newKit(t, "mono", true)
	got := k.Join(ToneStrong, "a", "b", "c")
	for _, part := range strings.Split(got, "\x1b[m") {
		if part != "" && !strings.HasPrefix(part, "\x1b[") {
			t.Fatalf("unstyled segment %q in %q", part, got)
		}
	}
}
