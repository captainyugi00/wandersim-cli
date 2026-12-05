package tui

import (
	"context"
	"fmt"
	"iter"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/testutil/golden"
	"github.com/captainyugi00/wandersim-cli/internal/testutil/kittest"
)

const (
	testWidth  = 64
	testHeight = 18
)

// testClock is the still clock of testModel.
var testClock = time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)

func testKit(tb testing.TB) *kit.Kit {
	tb.Helper()
	return kittest.New(tb, "mono")
}

func testModel(tb testing.TB, runner Runner) *Model {
	tb.Helper()
	text, err := LoadText(assets.FS())
	if err != nil {
		tb.Fatal(err)
	}
	keys, err := LoadKeymap(assets.FS())
	if err != nil {
		tb.Fatal(err)
	}
	outputs, err := LoadOutputs(assets.FS())
	if err != nil {
		tb.Fatal(err)
	}
	ui := config.Defaults().UI
	ui.Animations = false
	cfg := config.Defaults()
	// The working line's verb is the first, and its clock stands still,
	// so goldens of running turns are stable.
	m := New(Options{
		Kit: testKit(tb), UI: ui, Keys: keys, Text: text, Outputs: outputs, Runner: runner, KeyEnv: cfg.API.KeyEnv, Links: cfg.Auth.Links,
		Pick: func(int) int { return 0 }, Now: func() time.Time { return testClock },
	})
	m.Update(tea.WindowSizeMsg{Width: testWidth, Height: testHeight})
	m.Update(InfoMsg{
		Model: "glm-5.3-abliterated", Session: "refactor session", Effort: domain.EffortMedium,
		Usage: domain.Usage{InputTokens: 12_000, OutputTokens: 345}, Cost: 4_210, Context: 0.12,
		Asks: []domain.ToolEffect{domain.EffectWrite, domain.EffectExec}, Theme: "mono", Workspace: "wandersim-cli", Branch: "main",
	})
	return m
}

func press(m *Model, keys ...string) {
	for _, k := range keys {
		m.Update(keyMsg(k))
	}
}

// keyMsg builds the key press whose String() is k.
func keyMsg(k string) tea.KeyPressMsg {
	special := map[string]tea.Key{
		"enter": {Code: tea.KeyEnter}, "shift+enter": {Code: tea.KeyEnter, Mod: tea.ModShift},
		"up": {Code: tea.KeyUp}, "down": {Code: tea.KeyDown}, "left": {Code: tea.KeyLeft},
		"backspace": {Code: tea.KeyBackspace}, "pgup": {Code: tea.KeyPgUp}, "pgdown": {Code: tea.KeyPgDown},
		"end": {Code: tea.KeyEnd}, "ctrl+end": {Code: tea.KeyEnd, Mod: tea.ModCtrl}, "ctrl+w": {Code: 'w', Mod: tea.ModCtrl},
		"ctrl+c": {Code: 'c', Mod: tea.ModCtrl}, "ctrl+home": {Code: tea.KeyHome, Mod: tea.ModCtrl},
		"home": {Code: tea.KeyHome}, "esc": {Code: tea.KeyEscape},
		"ctrl+enter": {Code: tea.KeyEnter, Mod: tea.ModCtrl}, "alt+enter": {Code: tea.KeyEnter, Mod: tea.ModAlt},
		"ctrl+x": {Code: 'x', Mod: tea.ModCtrl}, "alt+x": {Code: 'x', Mod: tea.ModAlt},
		"ctrl+g": {Code: 'g', Mod: tea.ModCtrl}, "alt+w": {Code: 'w', Mod: tea.ModAlt},
		"ctrl+k": {Code: 'k', Mod: tea.ModCtrl}, "shift+tab": {Code: tea.KeyTab, Mod: tea.ModShift},
		"ctrl+o": {Code: 'o', Mod: tea.ModCtrl}, "alt+p": {Code: 'p', Mod: tea.ModAlt},
	}
	if key, ok := special[k]; ok {
		return tea.KeyPressMsg(key)
	}
	r := []rune(k)
	return tea.KeyPressMsg(tea.Key{Code: r[0], Text: k})
}

func typeText(m *Model, s string) {
	for _, r := range s {
		m.Update(keyMsg(string(r)))
	}
}

// screen renders the model without styling.
func screen(m *Model) string { return ansi.Strip(m.render()) }

func assertFits(t *testing.T, m *Model, width, height int) {
	t.Helper()
	lines := strings.Split(m.render(), "\n")
	if len(lines) != height {
		t.Fatalf("%dx%d: %d lines", width, height, len(lines))
	}
	for i, l := range lines {
		if w := kit.Width(l); w > width {
			t.Fatalf("%dx%d: line %d is %d wide: %q", width, height, i, w, ansi.Strip(l))
		}
	}
}

func TestLayoutGolden(t *testing.T) {
	m := testModel(t, nil)
	m.Update(AppendMsg{Entry: &UserEntry{Text: "rename Session.Close to Shutdown everywhere"}})
	m.Update(AppendMsg{Entry: &TextEntry{Text: "On it. I will survey the packages that call Close, then edit each one in a small agent and run the tests."}})
	golden.Assert(t, "layout_conversation", screen(m))

	typeText(m, "first line")
	press(m, "shift+enter")
	typeText(m, "second")
	golden.Assert(t, "layout_multiline_prompt", screen(m))
}

func TestEmptyGolden(t *testing.T) {
	golden.Assert(t, "layout_empty", screen(testModel(t, nil)))
}

func TestResizesCleanly(t *testing.T) {
	m := testModel(t, nil)
	for i := range 40 {
		m.Update(AppendMsg{Entry: &TextEntry{Text: fmt.Sprintf("message %d with enough words to wrap on a narrow terminal window", i)}})
	}
	typeText(m, strings.Repeat("long prompt ", 30))
	for _, size := range [][2]int{{80, 24}, {40, 12}, {120, 40}, {20, 8}, {64, 18}, {10, 5}} {
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		assertFits(t, m, size[0], size[1])
	}
}

func TestSubmitAndHistory(t *testing.T) {
	var got []string
	m := testModel(t, RunnerFunc(func(_ context.Context, s string) iter.Seq2[domain.Chunk, error] {
		got = append(got, s)
		return func(func(domain.Chunk, error) bool) {}
	}))
	typeText(m, "one")
	drive(m, pressCmd(m, "enter"))
	typeText(m, "two")
	drive(m, pressCmd(m, "enter"))
	drive(m, pressCmd(m, "enter")) // empty: ignored
	if strings.Join(got, ",") != "one,two" {
		t.Fatalf("submitted %q", got)
	}
	typeText(m, "draft")
	press(m, "up")
	if m.editor.Value() != "two" {
		t.Fatalf("up recalls last prompt, got %q", m.editor.Value())
	}
	press(m, "up", "up")
	if m.editor.Value() != "one" {
		t.Fatalf("history stops at the oldest, got %q", m.editor.Value())
	}
	press(m, "down", "down")
	if m.editor.Value() != "draft" {
		t.Fatalf("down returns to the draft, got %q", m.editor.Value())
	}
	if !strings.Contains(screen(m), "> two") {
		t.Fatal("submitted prompt missing from transcript")
	}
}

func TestScrolling(t *testing.T) {
	m := testModel(t, nil)
	for i := range 50 {
		m.Update(AppendMsg{Entry: &TextEntry{Text: fmt.Sprintf("line %02d", i)}})
	}
	if !strings.Contains(screen(m), "line 49") {
		t.Fatal("must follow the newest output")
	}
	press(m, "pgup")
	s := screen(m)
	if strings.Contains(s, "line 49") || !strings.Contains(s, "more below") {
		t.Fatalf("page up must scroll into history and say so:\n%s", s)
	}
	press(m, "ctrl+home")
	if s := screen(m); !strings.Contains(s, "ready") {
		t.Fatalf("top must show the first entry:\n%s", s)
	}
	for range 100 {
		press(m, "pgup") // clamped at the top
	}
	press(m, "ctrl+end")
	if !strings.Contains(screen(m), "line 49") || !m.transcript.Following() {
		t.Fatal("bottom must resume following")
	}
	m.Update(tea.MouseWheelMsg(tea.Mouse{Button: tea.MouseWheelUp}))
	if m.transcript.Following() {
		t.Fatal("wheel up must scroll")
	}
}

func TestQuit(t *testing.T) {
	m := testModel(t, nil)
	_, cmd := m.Update(keyMsg("ctrl+c"))
	if cmd == nil {
		t.Fatal("quit returns a command")
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Fatal("ctrl+c must quit")
	}
}

func TestPasteNormalises(t *testing.T) {
	m := testModel(t, nil)
	m.Update(tea.PasteMsg{Content: "a\r\nb\tc\x07"})
	if got := m.editor.Value(); got != "a\nb    c" {
		t.Fatalf("paste = %q", got)
	}
}

func BenchmarkView500(b *testing.B) {
	m := testModel(b, nil)
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	for i := range 500 {
		var e Entry = &TextEntry{Text: fmt.Sprintf("assistant answer %d: %s", i, strings.Repeat("words that wrap ", 12))}
		if i%2 == 0 {
			e = &UserEntry{Text: fmt.Sprintf("prompt %d", i)}
		}
		m.Update(AppendMsg{Entry: e})
	}
	m.render() // warm the line cache, as the first frame does
	b.ReportAllocs()
	for b.Loop() {
		_ = m.View()
	}
}
