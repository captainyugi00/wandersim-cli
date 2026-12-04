package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/permission"
	"github.com/captainyugi00/wandersim-cli/internal/testutil/golden"
)

// The bottom of the screen from issue #202: a busy turn that reported
// its status, was granted the shell for the session and runs commands,
// over a calm thread list, prompt and status bar.

var bottomWidths = []int{80, 120, 200}

// statusCall is a report_status call as the live session made it.
func statusCall(id, note, status string) domain.ToolCall {
	args, _ := json.Marshal(map[string]string{"note": note, "status": status})
	return domain.ToolCall{ID: domain.ToolCallID(id), Name: "report_status", Args: args}
}

// busyBottom is a model mid-turn: thinking, a status report, a shell
// command granted for the session, then a command still running.
func busyBottom(t *testing.T, src DockSource, width, height int) *Model {
	t.Helper()
	m, finish := busyModel(t, &recorder{})
	t.Cleanup(finish)
	m.Update(apiInfo())
	e := m.turn.entry
	now := time.Unix(0, 0)
	e.apply(domain.ThinkingDelta{Text: "Count the sources before estimating the effort."}, now)
	e.apply(domain.ToolCallChunk{Call: statusCall("c1", "Gathering repo metrics to estimate effort", "working")}, now)
	e.apply(domain.ToolResultChunk{Result: domain.ToolResult{CallID: "c1"}}, now)
	shell := domain.ToolCall{ID: "c2", Name: "shell", Args: json.RawMessage(`{"command":"find src -type f | wc -l"}`)}
	always := domain.AllowAlways
	e.blocks = append(e.blocks, &block{kind: blockAsk, ask: &askCard{req: permission.Request{Call: shell}, answer: &always}})
	e.apply(domain.ToolCallChunk{Call: shell}, now)
	e.apply(domain.ToolResultChunk{Result: domain.ToolResult{CallID: "c2"}}, now)
	e.apply(domain.ToolCallChunk{Call: domain.ToolCall{ID: "c3", Name: "shell", Args: json.RawMessage(`{"command":"go test ./..."}`)}}, now)
	e.touch()
	m.opts.Dock = src
	m.refreshDock()
	m.Update(tea.WindowSizeMsg{Width: width, Height: height})
	return m
}

// runningDock is what runs mid-turn: two commands, one with a command
// line far longer than the screen, and one that just finished.
func runningDock() *fakeDock {
	long := `find src cli sdk -type f \( -name "*.rs" -o -name "*.ts" -o -name "*.go" -o -name "*.py" \) -not -path "*/node_modules/*" | xargs wc -l | sort -n | tail -20`
	return &fakeDock{cmds: []DockCommand{
		{ID: "1", Agent: "main", Command: "go test ./...", State: domain.ProcessRunning, Exit: -1, Elapsed: 12 * time.Second},
		{ID: "2", Agent: "main", Command: long, State: domain.ProcessRunning, Exit: -1, Elapsed: 3 * time.Second},
		{ID: "3", Agent: "main", Command: "git status --short", State: domain.ProcessDone, Exit: 0, Elapsed: time.Second},
	}}
}

func TestBottomGolden(t *testing.T) {
	for _, w := range bottomWidths {
		t.Run(fmt.Sprint(w), func(t *testing.T) {
			idle := dockModel(t, &fakeDock{}, w, 24)
			golden.Assert(t, fmt.Sprintf("bottom_idle_%d", w), screen(idle))
			assertFits(t, idle, w, 24)

			busy := busyBottom(t, runningDock(), w, 30)
			golden.Assert(t, fmt.Sprintf("bottom_busy_%d", w), screen(busy))
			assertFits(t, busy, w, 30)

			// A short terminal drops the spacing before any content.
			short := busyBottom(t, runningDock(), w, 16)
			golden.Assert(t, fmt.Sprintf("bottom_short_%d", w), screen(short))
			assertFits(t, short, w, 16)
		})
	}
}

// lingerDock lists commands the way the app's source does: running ones,
// and ended ones only until the linger for their outcome has passed on
// a clock the test moves.
type lingerDock struct {
	fakeDock
	now                  time.Time
	ended                map[domain.ProcessID]time.Time
	linger, lingerFailed time.Duration
}

func (l *lingerDock) Commands() []DockCommand {
	var out []DockCommand
	for _, c := range l.cmds {
		linger := l.linger
		if c.State != domain.ProcessDone {
			linger = l.lingerFailed
		}
		if !c.State.Ended() || l.now.Sub(l.ended[c.ID]) < linger {
			out = append(out, c)
		}
	}
	return out
}

func (l *lingerDock) Wait(context.Context) bool { return false }

// finishedDock is the screenshot's flood: eight finished find commands,
// half of them failed, beside one still running.
func finishedDock(m *Model) *lingerDock {
	cfg := m.opts.UI.Dock
	l := &lingerDock{now: time.Unix(1000, 0), ended: map[domain.ProcessID]time.Time{}, linger: cfg.Linger.Std(), lingerFailed: cfg.LingerFailed.Std()}
	l.cmds = append(l.cmds, DockCommand{ID: "9", Agent: "main", Command: "cargo build --release", State: domain.ProcessRunning, Exit: -1, Elapsed: 40 * time.Second})
	for i := range 8 {
		c := DockCommand{
			ID: domain.ProcessID(fmt.Sprint(i + 1)), Agent: "main", Exit: i % 2, Elapsed: time.Duration(i) * time.Second,
			Command: fmt.Sprintf(`find src cli sdk -type f \( -name "*.rs" -o -name "*.ts" \) -path "*/%d/*" | wc -l`, i),
			State:   domain.ProcessDone,
		}
		if c.Exit != 0 {
			c.State = domain.ProcessFailed
		}
		l.cmds = append(l.cmds, c)
		l.ended[c.ID] = l.now
	}
	return l
}

func TestBottomFinishedCommandsDrop(t *testing.T) {
	for _, w := range bottomWidths {
		t.Run(fmt.Sprint(w), func(t *testing.T) {
			m := testModel(t, fullTurn())
			m.Update(apiInfo())
			src := finishedDock(m)
			m.opts.Dock = src
			m.opts.After = func(_ time.Duration, msg tea.Msg) tea.Cmd { return func() tea.Msg { return msg } }
			m.Update(tea.WindowSizeMsg{Width: w, Height: 30})
			tick := m.watchDock()
			m.Update(tea.WindowSizeMsg{Width: w, Height: 30})
			s := screen(m)
			if more := fmt.Sprintf(m.opts.Text.DockMore, 9+1-m.opts.UI.Dock.MaxRows+1); !strings.Contains(s, more) {
				t.Fatalf("the list keeps to ui.dock.max_rows with %q:\n%s", more, s)
			}
			golden.Assert(t, fmt.Sprintf("bottom_finished_%d", w), s)

			src.now = src.now.Add(src.linger)
			_, tick = m.Update(tick())
			s = screen(m)
			if strings.Contains(s, "done ·") || strings.Count(s, "exit 1") != 4 {
				t.Fatalf("after ui.dock.linger the finished commands drop, the failed ones stay:\n%s", s)
			}
			golden.Assert(t, fmt.Sprintf("bottom_finished_linger_%d", w), s)

			src.now = src.now.Add(src.lingerFailed)
			m.Update(tick())
			s = screen(m)
			if strings.Contains(s, "find src") || !strings.Contains(s, "cargo build") {
				t.Fatalf("after ui.dock.linger_failed only running work is listed:\n%s", s)
			}
			golden.Assert(t, fmt.Sprintf("bottom_finished_after_%d", w), s)
		})
	}
}

func TestApprovalIsANote(t *testing.T) {
	m := busyBottom(t, &fakeDock{}, 80, 30)
	k, g := m.opts.Kit, m.opts.Kit.Glyphs()
	var note string
	for _, l := range m.turn.entry.Lines(k, 80) {
		if strings.Contains(l, m.opts.Text.AllowedAlways) {
			note = l
		}
	}
	want := k.Paint(kit.ToneDim, g.Note+" shell "+m.opts.Text.AllowedAlways)
	if note != want {
		t.Fatalf("a session grant is one dim note:\n got %q\nwant %q", note, want)
	}
	if strings.Contains(ansi.Strip(note), g.Check) {
		t.Fatalf("a grant does not look like a tool call: %q", ansi.Strip(note))
	}
}

func TestStatusToolLines(t *testing.T) {
	k := testKit(t)
	text, shown := testModel(t, nil).opts.Text, false
	e := newLiveEntry(&text, &shown)
	now := time.Unix(0, 0)
	e.apply(domain.ToolCallChunk{Call: statusCall("c1", "Gathering repo\nmetrics", "working")}, now)
	e.apply(domain.ToolResultChunk{Result: domain.ToolResult{CallID: "c1"}}, now)
	e.apply(domain.ToolCallChunk{Call: domain.ToolCall{ID: "c2", Name: "report_progress", Args: json.RawMessage(`{"done":3,"total":5,"note":"running the tests"}`)}}, now)
	e.apply(domain.ToolResultChunk{Result: domain.ToolResult{CallID: "c2"}}, now)
	e.apply(domain.ToolCallChunk{Call: domain.ToolCall{ID: "c3", Name: "report_status", Args: json.RawMessage(`{"status":"verifying"}`)}}, now)
	e.apply(domain.ToolResultChunk{Result: domain.ToolResult{CallID: "c3"}}, now)
	lines := e.Lines(k, 80)
	var b strings.Builder
	for _, l := range lines {
		b.WriteString(ansi.Strip(l) + "\n")
	}
	golden.Assert(t, "tool_status_lines", b.String())
	tag := k.Paint(kit.ToneDim, fmt.Sprintf(text.ToolTag, "working"))
	if !strings.HasSuffix(lines[0], tag) {
		t.Fatalf("the state is a dim tag, not part of the message: %q", lines[0])
	}
}

func TestPromptHintAfterCaret(t *testing.T) {
	for _, busy := range []bool{false, true} {
		m := testModel(t, nil)
		if busy {
			var finish func()
			m, finish = busyModel(t, &recorder{})
			t.Cleanup(finish)
		}
		k := m.opts.Kit
		line := m.promptLines()[0]
		hint := m.placeholder()
		want := m.editorView().prefix + k.CaretOver(" ", m.caretOn) + " " + k.Paint(kit.ToneDim, hint)
		if line != want {
			t.Fatalf("busy %v: the hint sits dim after the caret and a space:\n got %q\nwant %q", busy, line, want)
		}
		plain := ansi.Strip(line)
		if at := strings.Index(plain, hint); at != kit.Width(ansi.Strip(m.editorView().prefix))+2 {
			t.Fatalf("busy %v: the hint starts at cell %d, past the caret: %q", busy, at, plain)
		}
	}
}
