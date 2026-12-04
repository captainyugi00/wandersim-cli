package tui

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/testutil/golden"
)

func shellCall(id domain.ToolCallID, command string) domain.ToolCall {
	args, _ := json.Marshal(map[string]string{"command": command})
	return domain.ToolCall{ID: id, Name: "shell", Args: args}
}

// numbered is n lines "prefix 1" … "prefix n", each ending in a newline.
func numbered(prefix string, n int) string {
	var b strings.Builder
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, "%s %d\n", prefix, i)
	}
	return b.String()
}

// commandResult is a command's result as the shell tool reports it:
// output, where stderr's part is, the exit status and the tool's note.
func commandResult(id domain.ToolCallID, out string, stderr []domain.Span, exit int, note string) domain.ToolResult {
	res := domain.ToolResult{CallID: id, Content: out, Output: &domain.CommandOutput{Len: len(out), Stderr: stderr, Exit: exit}}
	if note != "" {
		res.Content += "\n" + note
		res.IsError = true
	}
	return res
}

// outputEntry is a live turn of m with chunks applied.
func outputEntry(m *Model, chunks ...domain.Chunk) *LiveEntry {
	e := m.newEntry()
	for _, c := range chunks {
		e.apply(c, time.Unix(0, 0))
	}
	return e
}

// plain is an entry's lines without styling, one per row.
func plain(m *Model, e *LiveEntry) string {
	var b strings.Builder
	for _, l := range e.Lines(m.opts.Kit, testWidth) {
		b.WriteString(ansi.Strip(l) + "\n")
	}
	return b.String()
}

func TestOutputGoldens(t *testing.T) {
	long := numbered("ok  internal/pkg", 30)
	failed := "building\n--- FAIL: TestParse\n"
	stderrFrom := strings.Index(failed, "---")
	finished := func(e *LiveEntry) *LiveEntry { e.finish(stateDone, ""); return e }
	cases := []struct {
		name  string
		entry func(m *Model) *LiveEntry
	}{
		{"output_running", func(m *Model) *LiveEntry {
			return outputEntry(m,
				domain.ToolCallChunk{Call: shellCall("c1", "go test ./...")},
				domain.ToolOutputChunk{Call: "c1", Text: numbered("ok  internal/pkg", 6)},
				domain.ToolOutputChunk{Call: "c1", Text: "warning: cache is cold\n", Stderr: true},
				domain.ToolOutputChunk{Call: "c1", Text: "ok  internal/tui"})
		}},
		{"output_finished", func(m *Model) *LiveEntry {
			return finished(outputEntry(m,
				domain.ToolCallChunk{Call: shellCall("c1", "Get-ChildItem -Recurse")},
				domain.ToolResultChunk{Result: commandResult("c1", "go.mod\ngo.sum\nmain.go\n", nil, 0, "")}))
		}},
		{"output_failed", func(m *Model) *LiveEntry {
			return finished(outputEntry(m,
				domain.ToolCallChunk{Call: shellCall("c1", "go test ./internal/parse")},
				domain.ToolResultChunk{Result: commandResult("c1", failed, []domain.Span{{From: stderrFrom, To: len(failed)}}, 1, "exit status 1")}))
		}},
		{"output_long_collapsed", func(m *Model) *LiveEntry {
			return finished(outputEntry(m,
				domain.ToolCallChunk{Call: shellCall("c1", "go test ./...")},
				domain.ToolResultChunk{Result: commandResult("c1", long, nil, 0, "")}))
		}},
		{"output_expanded", func(m *Model) *LiveEntry {
			e := finished(outputEntry(m,
				domain.ToolCallChunk{Call: shellCall("c1", "go test ./...")},
				domain.ToolResultChunk{Result: commandResult("c1", long, nil, 0, "")}))
			m.Update(AppendMsg{Entry: e})
			press(m, "ctrl+o")
			return e
		}},
		{"output_empty", func(m *Model) *LiveEntry {
			return finished(outputEntry(m,
				domain.ToolCallChunk{Call: shellCall("c1", "git add -A")},
				domain.ToolResultChunk{Result: domain.ToolResult{CallID: "c1", Content: "(no output)", Output: &domain.CommandOutput{}}}))
		}},
		{"output_read_file", func(m *Model) *LiveEntry {
			body := "     1\tpackage tui\n     2\t\n     3\timport \"strings\"\n     4\t\n     5\tfunc f() {}\n"
			return finished(outputEntry(m,
				domain.ToolCallChunk{Call: domain.ToolCall{ID: "c1", Name: "read_file", Args: json.RawMessage(`{"path":"internal/tui/live.go"}`)}},
				domain.ToolResultChunk{Result: domain.ToolResult{CallID: "c1", Content: body}}))
		}},
		{"output_grep", func(m *Model) *LiveEntry {
			body := "a.go:3: func Render()\nb.go:9: Render(k)\nc.go:12: // Render paints\nd.go:40: x := Render\n"
			return finished(outputEntry(m,
				domain.ToolCallChunk{Call: domain.ToolCall{ID: "c1", Name: "grep", Args: json.RawMessage(`{"pattern":"Render"}`)}},
				domain.ToolResultChunk{Result: domain.ToolResult{CallID: "c1", Content: body}}))
		}},
		{"output_tool_failed", func(m *Model) *LiveEntry {
			return finished(outputEntry(m,
				domain.ToolCallChunk{Call: domain.ToolCall{ID: "c1", Name: "read_file", Args: json.RawMessage(`{"path":"../etc/passwd"}`)}},
				domain.ToolResultChunk{Result: domain.ToolResult{CallID: "c1", Content: "path is outside the workspace", IsError: true}}))
		}},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			m := testModel(t, nil)
			golden.Assert(t, tt.name, plain(m, tt.entry(m)))
		})
	}
}

// TestOutputStyles checks the tones: stderr and a failure in the
// danger tone, the hidden-lines marker and an empty output dim.
func TestOutputStyles(t *testing.T) {
	m := testModel(t, nil)
	k := m.opts.Kit
	failed := "out\nerr\n"
	e := outputEntry(m,
		domain.ToolCallChunk{Call: shellCall("c1", "make")},
		domain.ToolResultChunk{Result: commandResult("c1", failed, []domain.Span{{From: 4, To: 8}}, 2, "exit status 2")})
	lines := strings.Join(e.Lines(k, testWidth), "\n")
	for _, want := range []string{k.Paint(kit.ToneMuted, "out"), k.Paint(kit.ToneDanger, "err"), k.Paint(kit.ToneDanger, "exit status 2")} {
		if !strings.Contains(lines, want) {
			t.Fatalf("missing %q in\n%s", want, lines)
		}
	}
	e = outputEntry(m,
		domain.ToolCallChunk{Call: shellCall("c1", "true")},
		domain.ToolResultChunk{Result: commandResult("c1", "", nil, 0, "")})
	if lines := strings.Join(e.Lines(k, testWidth), "\n"); !strings.Contains(lines, k.Paint(kit.ToneDim, m.opts.Text.OutputEmpty)) {
		t.Fatalf("no output is dim:\n%s", lines)
	}
}

// TestOutputExitWithoutNote shows the exit status when the tool added
// no note of its own.
func TestOutputExitWithoutNote(t *testing.T) {
	m := testModel(t, nil)
	res := commandResult("c1", "oops\n", nil, 4, "")
	res.IsError = true
	e := outputEntry(m, domain.ToolCallChunk{Call: shellCall("c1", "false")}, domain.ToolResultChunk{Result: res})
	if got := plain(m, e); !strings.Contains(got, fmt.Sprintf(m.opts.Text.OutputExit, 4)) {
		t.Fatalf("exit status missing:\n%s", got)
	}
}

// TestOutputIsSanitised streams and returns output full of escape
// sequences: none reaches the screen.
func TestOutputIsSanitised(t *testing.T) {
	m := testModel(t, nil)
	evil := "\x1b]0;pwned\x07\x1b[2J\x1b[Hclean\x1b]52;c;ZXZpbA==\x07\r\nline\twith tab\x1b[31m\n"
	for _, done := range []bool{false, true} {
		chunks := []domain.Chunk{domain.ToolCallChunk{Call: shellCall("c1", "cat evil")}, domain.ToolOutputChunk{Call: "c1", Text: evil}}
		if done {
			chunks = append(chunks, domain.ToolResultChunk{Result: commandResult("c1", evil, nil, 0, "")})
		}
		e := outputEntry(m, chunks...)
		raw := strings.Join(e.Lines(m.opts.Kit, testWidth), "\n")
		for _, bad := range []string{"\x1b]", "\x1b[2J", "\x1b[H", "\x07", "\r", "\t", "pwned"} {
			if strings.Contains(raw, bad) {
				t.Fatalf("done %v: %q reached the screen: %q", done, bad, raw)
			}
		}
		if p := plain(m, e); !strings.Contains(p, "clean") || !strings.Contains(p, "line    with tab") {
			t.Fatalf("done %v: the text stays: %q", done, p)
		}
	}
}

// TestOutputStreamIsCapped keeps only the newest ui.output.max_bytes of
// a running command, still counting the lines it dropped.
func TestOutputStreamIsCapped(t *testing.T) {
	m := testModel(t, nil)
	m.opts.UI.Output.MaxBytes = 64
	e := outputEntry(m, domain.ToolCallChunk{Call: shellCall("c1", "yes")})
	for i := range 100 {
		e.apply(domain.ToolOutputChunk{Call: "c1", Text: fmt.Sprintf("line %d\n", i)}, time.Unix(0, 0))
	}
	o := e.toolBlock("c1").card.out
	if len(o.live) > 64 {
		t.Fatalf("kept %d bytes", len(o.live))
	}
	if got := o.text().lines(); got != 100 {
		t.Fatalf("counted %d lines, want 100", got)
	}
	if p := plain(m, e); !strings.Contains(p, "line 99") || !strings.Contains(p, fmt.Sprintf(m.opts.Text.OutputMore, 95, "ctrl+o")) {
		t.Fatalf("tail and count:\n%s", p)
	}
}

// TestOutputCacheSkipsSpinnerFrames re-renders a running card's spinner
// on every frame but its output only when the output changes.
func TestOutputCacheSkipsSpinnerFrames(t *testing.T) {
	m := testModel(t, nil)
	e := outputEntry(m, domain.ToolCallChunk{Call: shellCall("c1", "go test ./...")},
		domain.ToolOutputChunk{Call: "c1", Text: "ok a\n"})
	k := m.opts.Kit
	first := e.Lines(k, testWidth)
	b := e.toolBlock("c1")
	cached := b.card.out.cache.lines
	e.tick(time.Unix(1, 0), time.Second)
	if second := e.Lines(k, testWidth); &b.card.out.cache.lines[0] != &cached[0] || len(second) != len(first) {
		t.Fatal("a spinner frame re-rendered the output")
	}
	e.apply(domain.ToolOutputChunk{Call: "c1", Text: "ok b\n"}, time.Unix(1, 0))
	if !strings.Contains(plain(m, e), "ok b") {
		t.Fatal("new output shows")
	}
}

// TestOutputKeyTogglesLatestCall opens and folds the newest call with
// more output than its preview, and leaves shorter ones alone.
func TestOutputKeyTogglesLatestCall(t *testing.T) {
	m := testModel(t, nil)
	e := outputEntry(m,
		domain.ToolCallChunk{Call: shellCall("c1", "go test ./...")},
		domain.ToolResultChunk{Result: commandResult("c1", numbered("ok", 12), nil, 0, "")},
		domain.ToolCallChunk{Call: shellCall("c2", "go vet ./...")},
		domain.ToolResultChunk{Result: commandResult("c2", numbered("vet", 20), nil, 0, "")},
		domain.ToolCallChunk{Call: shellCall("c3", "echo hi")},
		domain.ToolResultChunk{Result: commandResult("c3", "hi\n", nil, 0, "")})
	e.finish(stateDone, "")
	m.Update(AppendMsg{Entry: e})
	press(m, "ctrl+o")
	if !e.toolBlock("c2").card.out.open || e.toolBlock("c1").card.out.open {
		t.Fatal("ctrl+o opens the latest call with more to show")
	}
	if !strings.Contains(screen(m), "vet 1") {
		t.Fatalf("the whole output shows:\n%s", screen(m))
	}
	press(m, "ctrl+o")
	if e.toolBlock("c2").card.out.open {
		t.Fatal("ctrl+o folds it again")
	}
}

// TestOutputPager opens output longer than ui.output.max_inline in the
// pager, at its end, scrolls it and closes it with esc or the key.
func TestOutputPager(t *testing.T) {
	m := testModel(t, nil)
	e := outputEntry(m,
		domain.ToolCallChunk{Call: shellCall("c1", "go test -v ./...")},
		domain.ToolResultChunk{Result: commandResult("c1", numbered("=== RUN TestCase", 120), nil, 0, "")})
	e.finish(stateDone, "")
	m.Update(AppendMsg{Entry: e})
	press(m, "ctrl+o")
	if _, ok := m.panel.(*outputPager); !ok {
		t.Fatalf("long output opens the pager: %T", m.panel)
	}
	if e.toolBlock("c1").card.out.open {
		t.Fatal("the transcript keeps its preview")
	}
	golden.Assert(t, "output_pager", screen(m))
	if !strings.Contains(screen(m), "TestCase 120") {
		t.Fatal("a command's pager opens at its end")
	}
	press(m, "pgup")
	if s := screen(m); !strings.Contains(s, fmt.Sprintf(m.opts.Text.OutputPagerPosition, 105, 112, 120)) {
		t.Fatalf("pgup scrolls back a page:\n%s", s)
	}
	press(m, "esc")
	if m.panel != nil {
		t.Fatal("esc closes the pager")
	}
	press(m, "ctrl+o")
	press(m, "ctrl+o")
	if m.panel != nil {
		t.Fatal("the output key closes the pager too")
	}
}

// TestOutputClickTogglesCard opens a call's output by clicking its line.
func TestOutputClickTogglesCard(t *testing.T) {
	m := testModel(t, nil)
	e := outputEntry(m,
		domain.ToolCallChunk{Call: shellCall("c1", "go test ./...")},
		domain.ToolResultChunk{Result: commandResult("c1", numbered("ok", 12), nil, 0, "")})
	e.finish(stateDone, "")
	e.Lines(m.opts.Kit, testWidth)
	b := e.cardAt(0)
	if b == nil || b.card.call.ID != "c1" {
		t.Fatal("the card's line is known")
	}
	m.toggleCard(e, b)
	if !b.card.out.open {
		t.Fatal("toggling a card opens it")
	}
}

// TestOutputDockSelectsCall opens the output of the command selected
// in the thread list: in the transcript when its call shows there, as
// its tail in the list otherwise.
func TestOutputDockSelectsCall(t *testing.T) {
	src := &fakeDock{cmds: []DockCommand{
		{ID: "1", Agent: "main", Call: "c1", Command: "go test ./...", State: domain.ProcessDone, Tail: "ok\n"},
		{ID: "2", Agent: "r1/s1", Command: "npm test", State: domain.ProcessRunning, Tail: "pass\n"},
	}}
	m := dockModel(t, src, testWidth, testHeight)
	e := outputEntry(m,
		domain.ToolCallChunk{Call: shellCall("c1", "go test ./...")},
		domain.ToolResultChunk{Result: commandResult("c1", numbered("ok", 12), nil, 0, "")},
		domain.ToolCallChunk{Call: shellCall("c2", "go vet ./...")},
		domain.ToolResultChunk{Result: commandResult("c2", numbered("vet", 12), nil, 0, "")})
	e.finish(stateDone, "")
	m.Update(AppendMsg{Entry: e})
	if !m.focusDock() {
		t.Fatal("the list takes focus")
	}
	press(m, "down")
	press(m, "ctrl+o")
	if !e.toolBlock("c1").card.out.open || e.toolBlock("c2").card.out.open {
		t.Fatal("the selected command's call opens, not the latest")
	}
	press(m, "down")
	press(m, "ctrl+o")
	if !m.dock.tails["2"] {
		t.Fatal("a step agent's command opens its tail")
	}
	if !strings.Contains(screen(m), "⎿  pass") {
		t.Fatalf("the tail shows through the output component:\n%s", screen(m))
	}
}

// TestOutputResumes renders a stored result's output on resume.
func TestOutputResumes(t *testing.T) {
	m := testModel(t, nil)
	call := shellCall("c1", "go build ./...")
	res := commandResult("c1", "main.go:3: undefined: x\n", []domain.Span{{To: 24}}, 1, "exit status 1")
	m.replay([]domain.Message{
		{Role: domain.RoleUser, Text: "build it"},
		{Role: domain.RoleAssistant, ToolCalls: []domain.ToolCall{call}},
		{Role: domain.RoleTool, ToolResult: &res},
	})
	if s := screen(m); !strings.Contains(s, "⎿  main.go:3: undefined: x") || !strings.Contains(s, "exit status 1") {
		t.Fatalf("a resumed session keeps the output:\n%s", s)
	}
}

func TestLoadOutputs(t *testing.T) {
	bad := map[string]string{
		"unknown end":    `{"shell": {"from": "middle"}}`,
		"negative lines": `{"shell": {"from": "tail", "lines": -1}}`,
		"unknown field":  `{"shell": {"from": "tail", "rows": 3}}`,
	}
	for name, data := range bad {
		if _, err := LoadOutputs(fstest.MapFS{OutputFile: {Data: []byte(data)}}); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
}
