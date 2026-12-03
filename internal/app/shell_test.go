package app

import (
	"context"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/captainyugi00/wandersim-cli/internal/config"
)

// pump runs cmd and the commands it leads to, feeding messages back into
// the model. Animations are off, so nothing sleeps.
func pump(m tea.Model, cmd tea.Cmd) {
	queue := []tea.Cmd{cmd}
	for len(queue) > 0 {
		c := queue[0]
		queue = queue[1:]
		if c == nil {
			continue
		}
		switch msg := c().(type) {
		case nil:
		case tea.BatchMsg:
			queue = append(queue, msg...)
		default:
			_, next := m.Update(msg)
			queue = append(queue, next)
		}
	}
}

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
	_, cmd := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	pump(m, cmd)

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
