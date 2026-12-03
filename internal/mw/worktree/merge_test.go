package worktree

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

func TestCreateQueuedWaitsForASlot(t *testing.T) {
	repo := newRepo(t)
	cfg := testConfig()
	cfg.MaxActive = 1
	m, _ := newManager(t, repo, "s1", cfg)
	first, err := m.Create(t.Context(), "a", "")
	if err != nil {
		t.Fatal(err)
	}
	got := make(chan error, 1)
	go func() {
		_, err := m.CreateQueued(t.Context(), "b", "")
		got <- err
	}()
	select {
	case err := <-got:
		t.Fatalf("queued create returned before a slot freed: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	if err := m.Remove(t.Context(), first.ID, false); err != nil {
		t.Fatal(err)
	}
	if err := <-got; err != nil {
		t.Fatal(err)
	}
}

func TestCreateQueuedStopsWithItsContext(t *testing.T) {
	repo := newRepo(t)
	cfg := testConfig()
	cfg.MaxActive = 1
	m, _ := newManager(t, repo, "s1", cfg)
	if _, err := m.Create(t.Context(), "a", ""); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if _, err := m.CreateQueued(ctx, "b", ""); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v", err)
	}
}

func TestCommitAndMergeBack(t *testing.T) {
	repo := newRepo(t)
	m, _ := newManager(t, repo, "s1", testConfig())
	ctx := t.Context()
	run, err := m.Create(ctx, "run", "")
	if err != nil {
		t.Fatal(err)
	}
	step, err := m.Create(ctx, "run-step", run.Branch)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := m.Commit(ctx, step.ID, "nothing"); ok || err != nil {
		t.Fatalf("clean commit = %v, %v", ok, err)
	}
	writeFile(t, step.Path, "pkg/new.go", "package pkg\n")
	if ok, err := m.Commit(ctx, step.ID, "add pkg"); !ok || err != nil {
		t.Fatalf("commit = %v, %v", ok, err)
	}
	if err := m.Merge(ctx, run.ID, step.ID, "merge step"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(run.Path + "/pkg/new.go"); err != nil {
		t.Fatalf("merged file missing from the run's checkout: %v", err)
	}
	// Merged work is not unreviewed work: if_clean removes the step's
	// worktree and its branch, and keeps the run's.
	if err := m.Finish(ctx, step.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(step.Path); !os.IsNotExist(err) {
		t.Fatalf("merged worktree kept: %v", err)
	}
	if out := git(t, repo, "branch", "--list", step.Branch); strings.TrimSpace(out) != "" {
		t.Fatalf("merged branch kept: %q", out)
	}
	if clean, err := m.Clean(ctx, run); clean || err != nil {
		t.Fatalf("run worktree clean = %v, %v; it holds the merge", clean, err)
	}
	if git(t, repo, "rev-parse", "--abbrev-ref", "HEAD") != "main\n" {
		t.Fatal("the user's checkout must stay on its branch")
	}
}

func TestMergeConflictAborts(t *testing.T) {
	repo := newRepo(t)
	m, _ := newManager(t, repo, "s1", testConfig())
	ctx := t.Context()
	run, err := m.Create(ctx, "run", "")
	if err != nil {
		t.Fatal(err)
	}
	steps := make([]domain.WorktreeID, 0, 2)
	for i, owner := range []string{"one", "two"} {
		wt, err := m.Create(ctx, domain.AgentID("run-"+owner), run.Branch)
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, wt.Path, "README.md", strings.Repeat("x", i+1)+"\n")
		if _, err := m.Commit(ctx, wt.ID, owner); err != nil {
			t.Fatal(err)
		}
		steps = append(steps, wt.ID)
	}
	if err := m.Merge(ctx, run.ID, steps[0], "first"); err != nil {
		t.Fatal(err)
	}
	err = m.Merge(ctx, run.ID, steps[1], "second")
	if !errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), "README.md") {
		t.Fatalf("err = %v", err)
	}
	if status := git(t, run.Path, "status", "--porcelain"); status != "" {
		t.Fatalf("aborted merge left %q", status)
	}
}
