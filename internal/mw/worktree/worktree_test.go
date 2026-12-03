package worktree

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

func TestCreateListsOwnerBranchBaseStatus(t *testing.T) {
	repo := newRepo(t)
	m, ev := newManager(t, repo, "s1", testConfig())
	ctx := t.Context()
	wt, err := m.Create(ctx, "coder", "")
	if err != nil {
		t.Fatal(err)
	}
	head := strings.TrimSpace(git(t, repo, "rev-parse", "HEAD"))
	if wt.Owner != "coder" || wt.Branch != "wandersim/s1/coder" || wt.Base != head || wt.Status != domain.WorktreeActive {
		t.Fatalf("created %+v", wt)
	}
	if !within(wt.Path, m.opts.Dir) || within(wt.Path, repo) {
		t.Fatalf("worktree at %s must be under the root and outside the repo", wt.Path)
	}
	if _, err := os.Stat(wt.Path + "/README.md"); err != nil {
		t.Fatalf("checkout missing: %v", err)
	}
	if got := m.List(); len(got) != 1 || got[0].ID != wt.ID {
		t.Fatalf("list %+v", got)
	}
	if _, err := m.Create(ctx, "coder", ""); !errors.Is(err, ErrExists) {
		t.Fatalf("second create: %v", err)
	}
	if e, ok := ev.list()[0].(domain.WorktreeChanged); !ok || e.Agent != "coder" || e.Status != domain.WorktreeActive {
		t.Fatalf("event %+v", ev.list())
	}
}

func TestCreateOutsideRepo(t *testing.T) {
	isolateGit(t)
	m, _ := newManager(t, t.TempDir(), "s1", testConfig())
	if _, err := m.Create(t.Context(), "a", ""); !errors.Is(err, ErrNotRepo) {
		t.Fatalf("err = %v", err)
	}
}

func TestLimit(t *testing.T) {
	repo := newRepo(t)
	cfg := testConfig()
	cfg.MaxActive = 1
	m, _ := newManager(t, repo, "s1", cfg)
	if _, err := m.Create(t.Context(), "a", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Create(t.Context(), "b", ""); !errors.Is(err, ErrLimit) {
		t.Fatalf("err = %v", err)
	}
}

func TestFinishCleanupPolicies(t *testing.T) {
	tests := []struct {
		policy config.Cleanup
		dirty  bool
		kept   bool
	}{
		{config.CleanupIfClean, false, false},
		{config.CleanupIfClean, true, true},
		{config.CleanupAlways, true, false},
		{config.CleanupNever, false, true},
	}
	for _, tc := range tests {
		t.Run(tc.policy.String(), func(t *testing.T) {
			repo := newRepo(t)
			cfg := testConfig()
			cfg.Cleanup = tc.policy
			var hooked domain.WorktreeID
			m, _ := newManager(t, repo, "s1", cfg)
			m.opts.OnFinish = []Hook{func(_ context.Context, wt Worktree) error { hooked = wt.ID; return nil }}
			wt, err := m.Create(t.Context(), "a", "")
			if err != nil {
				t.Fatal(err)
			}
			if tc.dirty {
				writeFile(t, wt.Path, "new.txt", "hi\n")
			}
			if err := m.Finish(t.Context(), wt.ID); err != nil {
				t.Fatal(err)
			}
			if hooked != wt.ID {
				t.Fatal("merge-back hook did not run")
			}
			_, statErr := os.Stat(wt.Path)
			if kept := statErr == nil; kept != tc.kept {
				t.Fatalf("kept = %v, want %v", kept, tc.kept)
			}
			if got, ok := m.Get(wt.ID); tc.kept && (!ok || got.Status != domain.WorktreeFinished) {
				t.Fatalf("kept worktree %+v %v", got, ok)
			}
			if git(t, repo, "rev-parse", "--abbrev-ref", "HEAD") != "main\n" {
				t.Fatal("the user's checkout must stay on its branch")
			}
		})
	}
}

func TestFailingHookKeepsWorktree(t *testing.T) {
	repo := newRepo(t)
	m, _ := newManager(t, repo, "s1", testConfig())
	boom := errors.New("merge conflict")
	m.opts.OnFinish = []Hook{func(context.Context, Worktree) error { return boom }}
	wt, err := m.Create(t.Context(), "a", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Finish(t.Context(), wt.ID); !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
	if got, _ := m.Get(wt.ID); got.Status != domain.WorktreeFailed {
		t.Fatalf("status %s", got.Status)
	}
}

func TestCloseRemovesCleanAndKeepsCommittedBranch(t *testing.T) {
	repo := newRepo(t)
	m, _ := newManager(t, repo, "s1", testConfig())
	ctx := t.Context()
	clean, err := m.Create(ctx, "clean", "")
	if err != nil {
		t.Fatal(err)
	}
	busy, err := m.Create(ctx, "busy", "")
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, busy.Path, "work.go", "package work\n")
	git(t, busy.Path, "add", ".")
	git(t, busy.Path, "commit", "-q", "-m", "work")
	if err := m.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(clean.Path); !os.IsNotExist(err) {
		t.Fatal("clean worktree must be removed on exit")
	}
	if _, err := os.Stat(busy.Path); err != nil {
		t.Fatal("worktree with commits must be kept on exit")
	}
	if !strings.Contains(git(t, repo, "branch", "--list"), "wandersim/s1/busy") {
		t.Fatal("branch with commits must survive")
	}
	if err := m.Remove(ctx, busy.ID, true); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(git(t, repo, "branch", "--list"), "wandersim/s1/busy") {
		t.Fatal("removing a worktree must keep unmerged commits on its branch")
	}
	if strings.Contains(git(t, repo, "branch", "--list"), "wandersim/s1/clean") {
		t.Fatal("a branch with nothing unmerged is deleted")
	}
}

func TestOrphansFromCrashedSession(t *testing.T) {
	repo := newRepo(t)
	crashed, _ := newManager(t, repo, "old", testConfig())
	left, err := crashed.Create(t.Context(), "a", "")
	if err != nil {
		t.Fatal(err)
	}
	// The old session never closed. A new one finds its worktree.
	m, ev := newManager(t, repo, "new", testConfig())
	mine, err := m.Create(t.Context(), "b", "")
	if err != nil {
		t.Fatal(err)
	}
	orphans, err := m.Orphans(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(orphans) != 1 || orphans[0].Branch != left.Branch || orphans[0].Owner != "a" ||
		orphans[0].Session != "old" || orphans[0].Status != domain.WorktreeOrphaned {
		t.Fatalf("orphans %+v (mine %s)", orphans, mine.Branch)
	}
	if err := m.Reap(t.Context(), orphans[0]); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(left.Path); !os.IsNotExist(err) {
		t.Fatal("reaped worktree must be gone")
	}
	if last, ok := ev.list()[len(ev.list())-1].(domain.WorktreeChanged); !ok || last.Status != domain.WorktreeRemoved {
		t.Fatalf("events %+v", ev.list())
	}
	if orphans, _ := m.Orphans(t.Context()); len(orphans) != 0 {
		t.Fatalf("orphans after reap %+v", orphans)
	}
}

func TestNeverTouchesUsersWorktree(t *testing.T) {
	repo := newRepo(t)
	m, _ := newManager(t, repo, "s1", testConfig())
	ctx := t.Context()
	top, err := m.Repo(ctx)
	if err != nil {
		t.Fatal(err)
	}
	fake := Worktree{ID: "x", Branch: "wandersim/s1/x", Path: top}
	if err := m.Reap(ctx, fake); !errors.Is(err, ErrRefused) {
		t.Fatalf("reaping the user's worktree: %v", err)
	}
	if err := m.Reap(ctx, Worktree{Branch: "main", Path: t.TempDir()}); !errors.Is(err, ErrRefused) {
		t.Fatalf("reaping a foreign branch: %v", err)
	}
	m.trees[fake.ID] = &fake
	if err := m.Remove(ctx, fake.ID, true); !errors.Is(err, ErrRefused) {
		t.Fatalf("removing the user's worktree: %v", err)
	}
	if _, err := os.Stat(repo + "/README.md"); err != nil {
		t.Fatal("the user's checkout was touched")
	}
	inside := testConfig()
	m2 := New(Options{Repo: repo, Dir: repo + "/trees", Session: "s", Config: inside, Slots: &freeSlots{}, Clock: fixedClock{}})
	if _, err := m2.Create(ctx, "a", ""); !errors.Is(err, ErrRefused) {
		t.Fatalf("worktree root inside the repo: %v", err)
	}
}

func TestSlug(t *testing.T) {
	tests := map[string]string{"coder": "coder", "layer 1/step.2": "layer-1-step-2", "../..": slugFallback, "": slugFallback}
	for in, want := range tests {
		if got := slug(in); got != want {
			t.Errorf("slug(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestParseList(t *testing.T) {
	out := "worktree /repo\nHEAD abc\nbranch refs/heads/main\n\nworktree /trees/x\nHEAD def\nbranch refs/heads/wandersim/s/a\nprunable gitdir file points to non-existent location\n\nworktree /trees/d\nHEAD 123\ndetached\n"
	got := parseList(out)
	if len(got) != 3 || got[1].branch != "wandersim/s/a" || got[1].head != "def" || got[2].branch != "" {
		t.Fatalf("parsed %+v", got)
	}
}
