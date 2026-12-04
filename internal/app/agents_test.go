package app

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/captainyugi00/wandersim-cli/internal/commands"
	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/mailbox"
	"github.com/captainyugi00/wandersim-cli/internal/mw/roster"
	"github.com/captainyugi00/wandersim-cli/internal/testutil/teaexec"
)

// TestAgentsPanelInTheShell opens /agents with ctrl+a after a turn: the
// main agent is listed, enter focuses it, and what the user types lands
// in its mailbox.
func TestAgentsPanelInTheShell(t *testing.T) {
	cfg := config.Defaults()
	cfg.UI.Animations = false
	cfg.Mock.TokenDelay = config.Duration(time.Microsecond)
	sh, err := newShell(context.Background(), cfg, testDirs(t))
	if err != nil {
		t.Fatal(err)
	}
	defer sh.close()
	m := sh.model
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	for _, r := range "hello" {
		m.Update(tea.KeyPressMsg(tea.Key{Code: r, Text: string(r)}))
	}
	r := teaexec.New(t, m, nil)
	r.Send(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}), nil)
	// The roster follows the bus on its own goroutine.
	deadline := time.Now().Add(5 * time.Second)
	for len(sh.rt.roster.List()) == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	m.Update(tea.KeyPressMsg(tea.Key{Code: 'a', Mod: tea.ModCtrl}))
	m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	for _, r := range "hi" {
		m.Update(tea.KeyPressMsg(tea.Key{Code: r, Text: string(r)}))
	}
	screen := ansi.Strip(m.View().Content)
	if !strings.Contains(screen, string(mainAgent)) || !strings.Contains(screen, "> hi") {
		t.Fatalf("focus view on the main agent:\n%s", screen)
	}
	// Enter posts into the main agent's mailbox; the confirmation shows
	// only once the post succeeded.
	m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	if screen := ansi.Strip(m.View().Content); !strings.Contains(screen, "sent") || strings.Contains(screen, "not sent") {
		t.Fatalf("no confirmation:\n%s", screen)
	}
}

// TestJoinAStepAgentThroughTheRoster writes to a running step agent the
// way the focus view does, and finds the letter in the roster's log.
func TestJoinAStepAgentThroughTheRoster(t *testing.T) {
	cfg := config.Defaults()
	cfg.Mock.TokenDelay = config.Duration(mailTokenDelay)
	rig := newSwarmRig(t, cfg, false)
	host := agentsHost{Roster: rig.rt.roster, mail: rig.rt.mail}
	done := make(chan error, 1)
	go func() {
		_, err := rig.sw.executor("main-session", "", nil).Run(context.Background(), rig.plan(t, "fix the parser", 1))
		done <- err
	}()
	var agent domain.AgentID
	for agent == "" {
		if list := host.List(); len(list) > 0 {
			agent = list[0].Agent
		}
		time.Sleep(time.Millisecond)
	}
	for {
		err := host.Post(agent, "focus on the lexer")
		if err == nil {
			break
		}
		if !errors.Is(err, mailbox.ErrNoMailbox) {
			t.Fatal(err)
		}
		time.Sleep(time.Millisecond)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		a, _ := host.Get(agent)
		for _, e := range a.Entries {
			if e.Kind == roster.KindMail && e.Peer == domain.You && e.Text == "focus on the lexer" {
				if _, ok := host.Diff(agent); ok {
					t.Fatal("no worktrees here")
				}
				return
			}
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("the letter never showed in the agent's log")
}

func TestWorldHostFocus(t *testing.T) {
	h := &worldHost{}
	if _, ok := h.Focus(context.Background(), "a").(commands.None); !ok {
		t.Fatal("no focus wired: nothing happens")
	}
	h.focus = func(_ context.Context, id domain.AgentID) commands.Outcome { return commands.Notice{Text: string(id)} }
	if n, ok := h.Focus(context.Background(), "a").(commands.Notice); !ok || n.Text != "a" {
		t.Fatal("focus goes through")
	}
}
