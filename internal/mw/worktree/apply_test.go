package worktree

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// runWith makes a run worktree whose branch adds files over the user's
// checkout, as a swarm run leaves it.
func runWith(t *testing.T, m *Manager, files map[string]string) Worktree {
	t.Helper()
	ctx := t.Context()
	run, err := m.Create(ctx, "run", "")
	if err != nil {
		t.Fatal(err)
	}
	for rel, body := range files {
		writeFile(t, run.Path, rel, body)
	}
	if ok, err := m.Commit(ctx, run.ID, "swarm(fix): change files"); !ok || err != nil {
		t.Fatalf("commit = %v, %v", ok, err)
	}
	return run
}

func TestApplyMergesARunIntoTheCheckout(t *testing.T) {
	repo := newRepo(t)
	m, _ := newManager(t, repo, "s1", testConfig())
	ctx := t.Context()
	run := runWith(t, m, map[string]string{"pkg/new.go": "package pkg\n", "README.md": "# changed\n"})

	p, err := m.Pending(ctx, run.Branch)
	if err != nil {
		t.Fatal(err)
	}
	if p.Into != "main" || !slices.Equal(p.Commits, []string{"swarm(fix): change files"}) || !slices.Equal(p.Files, []string{"README.md", "pkg/new.go"}) {
		t.Fatalf("pending = %+v", p)
	}
	got, err := m.Apply(ctx, run.Branch, "merge swarm run fix\n\n- swarm(fix): change files")
	if err != nil {
		t.Fatal(err)
	}
	if got.Into != "main" || got.Head == "" || !slices.Equal(got.Files, p.Files) {
		t.Fatalf("applied = %+v", got)
	}
	if head := strings.TrimSpace(git(t, repo, "rev-parse", "--short", "HEAD")); head != got.Head {
		t.Fatalf("head %s, reported %s", head, got.Head)
	}
	if subject := git(t, repo, "log", "-1", "--format=%s"); subject != "merge swarm run fix\n" {
		t.Fatalf("merge subject %q", subject)
	}
	if parents := strings.Fields(git(t, repo, "log", "-1", "--format=%p")); len(parents) != 2 {
		t.Fatalf("want a merge commit, parents %v", parents)
	}
	if _, err := os.Stat(filepath.Join(repo, "pkg", "new.go")); err != nil {
		t.Fatalf("merged file missing: %v", err)
	}
	// Merged now: a second apply has nothing to bring.
	if _, err := m.Apply(ctx, run.Branch, "again"); !errors.Is(err, ErrNothing) {
		t.Fatalf("second apply: %v", err)
	}
	// The run's worktree and branch go, as delete_merged_branch asks.
	if err := m.Discard(ctx, run.Branch); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(run.Path); !os.IsNotExist(err) {
		t.Fatalf("run worktree kept: %v", err)
	}
	if out := git(t, repo, "branch", "--list", run.Branch); strings.TrimSpace(out) != "" {
		t.Fatalf("run branch kept: %q", out)
	}
}

func TestApplyRefusesADirtyCheckout(t *testing.T) {
	repo := newRepo(t)
	m, _ := newManager(t, repo, "s1", testConfig())
	run := runWith(t, m, map[string]string{"pkg/new.go": "package pkg\n"})
	writeFile(t, repo, "README.md", "# my own edit\n")
	// Untracked files are not in the way of a merge that does not
	// touch them.
	writeFile(t, repo, "notes.txt", "scratch\n")
	before := git(t, repo, "rev-parse", "HEAD")

	_, err := m.Apply(t.Context(), run.Branch, "merge")
	var pe *PathsError
	if !errors.Is(err, ErrDirty) || !errors.As(err, &pe) || !slices.Equal(pe.Paths, []string{"README.md"}) {
		t.Fatalf("err = %v", err)
	}
	if after := git(t, repo, "rev-parse", "HEAD"); after != before {
		t.Fatal("a refused apply must not move HEAD")
	}
	if body, _ := os.ReadFile(filepath.Join(repo, "README.md")); strings.ReplaceAll(string(body), "\r\n", "\n") != "# my own edit\n" {
		t.Fatalf("the user's edit was touched: %q", body)
	}
}

func TestApplyAbortsAConflictCleanly(t *testing.T) {
	repo := newRepo(t)
	m, _ := newManager(t, repo, "s1", testConfig())
	run := runWith(t, m, map[string]string{"README.md": "# from the swarm\n"})
	writeFile(t, repo, "README.md", "# from the user\n")
	git(t, repo, "commit", "-q", "-am", "user edit")
	before := git(t, repo, "rev-parse", "HEAD")

	_, err := m.Apply(t.Context(), run.Branch, "merge")
	var pe *PathsError
	if !errors.Is(err, ErrConflict) || !errors.As(err, &pe) || !slices.Equal(pe.Paths, []string{"README.md"}) {
		t.Fatalf("err = %v", err)
	}
	if status := git(t, repo, "status", "--porcelain"); status != "" {
		t.Fatalf("the aborted merge left %q", status)
	}
	if after := git(t, repo, "rev-parse", "HEAD"); after != before {
		t.Fatal("an aborted apply must not move HEAD")
	}
	if _, err := os.Stat(filepath.Join(repo, ".git", "MERGE_HEAD")); !os.IsNotExist(err) {
		t.Fatalf("a merge is still in progress: %v", err)
	}
}

func TestApplyAndDiscardOnlyTakeTheManagersBranches(t *testing.T) {
	repo := newRepo(t)
	m, _ := newManager(t, repo, "s1", testConfig())
	git(t, repo, "branch", "feature")
	if _, err := m.Apply(t.Context(), "feature", "merge"); !errors.Is(err, ErrRefused) {
		t.Fatalf("apply of a user branch: %v", err)
	}
	if err := m.Discard(t.Context(), "feature"); !errors.Is(err, ErrRefused) {
		t.Fatalf("discard of a user branch: %v", err)
	}
	if out := git(t, repo, "branch", "--list", "feature"); strings.TrimSpace(out) == "" {
		t.Fatal("the user's branch was deleted")
	}
}

func TestDiscardKeepsAnUnmergedBranch(t *testing.T) {
	repo := newRepo(t)
	m, _ := newManager(t, repo, "s1", testConfig())
	run := runWith(t, m, map[string]string{"pkg/new.go": "package pkg\n"})
	// Not merged into the user's checkout: removing the worktree is
	// fine, the branch and its commits stay.
	if err := m.Discard(t.Context(), run.Branch); err != nil {
		t.Fatal(err)
	}
	if out := git(t, repo, "branch", "--list", run.Branch); strings.TrimSpace(out) == "" {
		t.Fatal("unmerged run branch deleted")
	}
}
