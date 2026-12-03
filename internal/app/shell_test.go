package app

import (
	"context"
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
	cfg := config.Defaults()
	cfg.UI.Animations = false
	cfg.Mock.TokenDelay = config.Duration(time.Microsecond)
	ctx := context.Background()
	sh, err := newShell(ctx, cfg, t.TempDir())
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
	if strings.Contains(screen, " 0 tokens") {
		t.Fatalf("usage must reach the status bar:\n%s", screen)
	}
	sessions, err := sh.rt.store.List(ctx)
	if err != nil || len(sessions) != 1 || sessions[0].Messages != 2 {
		t.Fatalf("persisted %+v %v", sessions, err)
	}
}

func TestShellRejectsUnknownModel(t *testing.T) {
	cfg := config.Defaults()
	cfg.Model.Default = "no-such-model"
	if _, err := newShell(context.Background(), cfg, t.TempDir()); err == nil {
		t.Fatal("want ErrUnknownModel")
	}
}
