package app

import (
	"context"
	"errors"
	"testing"

	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/mw/worktree"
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
