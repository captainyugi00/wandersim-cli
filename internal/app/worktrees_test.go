package app

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/mw/worktree"
	"github.com/captainyugi00/wandersim-cli/internal/testutil/teaexec"
)

// TestShellWiresWorktrees checks the shell owns a worktree manager and
// that a workspace outside any repository costs nothing until used.
func TestShellWiresWorktrees(t *testing.T) {
	sh, err := newShell(context.Background(), config.Defaults(), testDirs(t))
	if err != nil {
		t.Fatal(err)
	}
	defer sh.close()
	if sh.trees == nil || sh.trees.diffs == nil || len(sh.trees.List()) != 0 {
		t.Fatal("shell must start with an empty worktree manager")
	}
	if _, err := sh.trees.Create(t.Context(), mainAgent, ""); err == nil || errors.Is(err, worktree.ErrLimit) {
		t.Fatalf("a workspace outside a repository cannot hold worktrees: %v", err)
	}
}

// TestDiffCommandShowsWorkspace opens /diff over a repository with an
// edited file and checks the workspace and its change are listed.
func TestDiffCommandShowsWorkspace(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	d := testDirs(t)
	for _, args := range [][]string{
		{"init", "-q"},
		{"add", "."},
		{"-c", "user.name=test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false", "commit", "-q", "-m", "init"},
	} {
		if out, err := exec.CommandContext(t.Context(), "git", append([]string{"-C", d.Workspace}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	if err := os.WriteFile(filepath.Join(d.Workspace, "README.md"), []byte("# edited\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := config.Defaults()
	cfg.UI.Animations = false
	sh, err := newShell(context.Background(), cfg, d)
	if err != nil {
		t.Fatal(err)
	}
	defer sh.close()
	if err := sh.trees.diffs.Refresh(t.Context(), worktree.WorkspaceID); err != nil {
		t.Fatal(err)
	}
	m := sh.model
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	for _, r := range "/diff" {
		m.Update(tea.KeyPressMsg(tea.Key{Code: r, Text: string(r)}))
	}
	listed := func() bool {
		screen := ansi.Strip(m.View().Content)
		return strings.Contains(screen, "workspace") && strings.Contains(screen, "1 changed")
	}
	// The viewer is live: its ticks run until it closes, so stop at the
	// first frame that lists the change.
	r := teaexec.New(t, m, nil)
	r.Send(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}), listed)
	if !listed() {
		t.Fatalf("workspace diff not listed:\n%s", ansi.Strip(m.View().Content))
	}
}
