package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/testutil/teaexec"
)

// TestShellEndToEnd types a prompt into the wired shell and checks the
// mock's answer streams into the transcript, usage reaches the status
// bar, and both messages are on disk.
func TestShellEndToEnd(t *testing.T) {
	cfg := mockConfig()
	cfg.UI.Animations = false
	cfg.Mock.TokenDelay = config.Duration(time.Microsecond)
	ctx := context.Background()
	sh, err := newShell(ctx, cfg, testDirs(t))
	if err != nil {
		t.Fatal(err)
	}
	defer sh.close()
	m := sh.model
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	for _, r := range "hello there" {
		m.Update(tea.KeyPressMsg(tea.Key{Code: r, Text: string(r)}))
	}
	r := teaexec.New(t, m, nil)
	r.Send(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}), nil)

	screen := ansi.Strip(m.View().Content)
	if !strings.Contains(screen, "> hello there") || !strings.Contains(screen, "mock provider") {
		t.Fatalf("answer not streamed:\n%s", screen)
	}
	// The mock was chosen explicitly: the header and status bar say so.
	lines := strings.Split(screen, "\n")
	if !strings.Contains(lines[0], "MOCK") || !strings.Contains(screen, "MOCK · scripted answers") || strings.Contains(screen, "nothing runs") {
		t.Fatalf("the mock is marked, and no key is needed:\n%s", screen)
	}
	if strings.Contains(screen, " 0 tokens") {
		t.Fatalf("usage must reach the status bar:\n%s", screen)
	}
	sessions, err := sh.rt.store.List(ctx)
	if err != nil || len(sessions) != 1 || sessions[0].Messages != 2 {
		t.Fatalf("persisted %+v %v", sessions, err)
	}
}

func TestShellRejectsUnknownModel(t *testing.T) {
	cfg := mockConfig()
	cfg.Model.Default = "no-such-model"
	if _, err := newShell(context.Background(), cfg, testDirs(t)); err == nil {
		t.Fatal("want ErrUnknownModel")
	}
}

// TestRemovedSettingWarns loads a settings file from an older version
// that still sets ui.splash_duration: it loads, and the shell opens with
// a one-line warning naming the setting.
func TestRemovedSettingWarns(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	settings := filepath.Join(config.Defaults().State.ResolveDir(home), settingsFile)
	if err := os.MkdirAll(filepath.Dir(settings), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settings, []byte(`{"ui":{"splash_duration":"1.2s"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, d, err := load()
	if err != nil {
		t.Fatalf("an old settings file must load: %v", err)
	}
	if len(d.Warnings) != 1 || !strings.Contains(d.Warnings[0], "ui.splash_duration") {
		t.Fatalf("warnings = %q", d.Warnings)
	}
	cfg.UI.Animations = false
	test := testDirs(t)
	test.Warnings = d.Warnings
	sh, err := newShell(context.Background(), cfg, test)
	if err != nil {
		t.Fatal(err)
	}
	defer sh.close()
	sh.model.Update(tea.WindowSizeMsg{Width: 200, Height: 20})
	if screen := ansi.Strip(sh.model.View().Content); !strings.Contains(screen, "ui.splash_duration was removed") {
		t.Fatalf("warning not shown:\n%s", screen)
	}
}

// testDirs gives a shell fresh state and a workspace with a README.
func testDirs(t *testing.T) dirs {
	t.Helper()
	ws := t.TempDir()
	if err := os.WriteFile(filepath.Join(ws, "README.md"), []byte("# fixture project\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	state := t.TempDir()
	return dirs{State: state, Workspace: ws, Settings: filepath.Join(state, settingsFile)}
}

// TestShellDeclinesASwarm: the mock's swarm scene calls the swarm tool,
// the consent card comes up in the turn, esc declines, the model is told
// and carries on, and no run starts.
func TestShellDeclinesASwarm(t *testing.T) {
	cfg := mockConfig()
	cfg.UI.Animations = false
	cfg.Mock.TokenDelay = config.Duration(time.Microsecond)
	sh, err := newShell(context.Background(), cfg, testDirs(t))
	if err != nil {
		t.Fatal(err)
	}
	defer sh.close()
	m := sh.model
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 40})
	for _, r := range "use a swarm on this repo" {
		m.Update(tea.KeyPressMsg(tea.Key{Code: r, Text: string(r)}))
	}
	run := teaexec.New(t, m, nil)
	run.Send(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}), func() bool {
		return strings.Contains(ansi.Strip(m.View().Content), "start agents on this")
	})
	run.Send(tea.KeyPressMsg(tea.Key{Code: tea.KeyEscape}), nil)
	screen := ansi.Strip(m.View().Content)
	if !strings.Contains(screen, "declined: the agent carries on alone") || !strings.Contains(screen, "beside our conversation") {
		t.Fatalf("declined consent not shown, or the turn did not go on:\n%s", screen)
	}
	if len(sh.rt.roster.Runs()) != 0 {
		t.Fatal("a declined swarm must not start")
	}
}

// TestShellRunsTools sends a coding prompt: the mock calls read_file,
// which runs through the gate (reads need no consent) and the broker,
// and the model's follow-up streams after the result.
func TestShellRunsTools(t *testing.T) {
	cfg := mockConfig()
	cfg.UI.Animations = false
	cfg.Mock.TokenDelay = config.Duration(time.Microsecond)
	ctx := context.Background()
	sh, err := newShell(ctx, cfg, testDirs(t))
	if err != nil {
		t.Fatal(err)
	}
	defer sh.close()
	m := sh.model
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 40})
	for _, r := range "refactor the session" {
		m.Update(tea.KeyPressMsg(tea.Key{Code: r, Text: string(r)}))
	}
	// No word starts a swarm: the prompt goes straight to the agent.
	run := teaexec.New(t, m, nil)
	run.Send(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}), nil)

	screen := ansi.Strip(m.View().Content)
	if strings.Contains(screen, "start agents") || len(sh.runs.Live()) != 0 {
		t.Fatalf("no consent card or swarm without a tool call:\n%s", screen)
	}
	if !strings.Contains(screen, "✓ read_file README.md") || !strings.Contains(screen, "Here is the plan") {
		t.Fatalf("tool round trip not shown:\n%s", screen)
	}
	sessions, err := sh.rt.store.List(ctx)
	if err != nil || len(sessions) != 1 {
		t.Fatal(sessions, err)
	}
	_, msgs, err := sh.rt.store.Load(ctx, sessions[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, msg := range msgs {
		if msg.ToolResult != nil && strings.Contains(msg.ToolResult.Content, "# fixture project") && !msg.ToolResult.IsError {
			found = true
		}
	}
	if !found {
		t.Fatalf("the file's content must reach the model: %+v", msgs)
	}
}
