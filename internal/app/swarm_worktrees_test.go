package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/worktree"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/executor"
)

// TestSwarmGivesWritersWorktrees runs a plan in a repository: every
// writing step agent works in a worktree of its own, readers work in the
// run's, and with nothing written the if_clean policy leaves no
// worktree or branch behind.
func TestSwarmGivesWritersWorktrees(t *testing.T) {
	cfg := mockConfig()
	cfg.Mock.TokenDelay = config.Duration(stressTokenDelay)
	r := newSwarmRig(t, cfg, true)
	// Only worktree events: a burst of streamed tokens must not crowd
	// one out of the buffer and fake a leak.
	sub, err := r.rt.events.Subscribe(eventBuffer, func(e domain.Event) bool {
		_, ok := e.(domain.WorktreeChanged)
		return ok
	})
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()
	p := r.plan(t, "fix the parser", 8)
	res, err := r.sw.labelled("main-session", "", "", nil).Run(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	if res.Work.Changed || res.Work.Branch == "" {
		t.Fatalf("nothing written: the summary says no files changed: %+v", res.Work)
	}
	writers := map[domain.AgentID]bool{}
	for _, l := range res.Layers {
		for _, s := range l.Steps {
			if s.Err != nil {
				t.Fatalf("step %s: %v", s.Step.ID, s.Err)
			}
			for _, c := range r.sw.writers {
				if s.Step.Category == c {
					writers[s.Agent] = true
				}
			}
		}
	}
	active := map[domain.AgentID]string{}
	removed := 0
	for len(sub.C()) > 0 {
		if e, ok := (<-sub.C()).(domain.WorktreeChanged); ok {
			switch e.Status {
			case domain.WorktreeActive:
				active[e.Agent] = e.Path
			case domain.WorktreeRemoved:
				removed++
			case domain.WorktreeFinished, domain.WorktreeOrphaned, domain.WorktreeFailed:
			}
		}
	}
	if n := sub.Missed(); n > 0 {
		t.Fatalf("%d worktree events dropped", n)
	}
	// One per writer, plus the run's own.
	if len(writers) == 0 || len(active) != len(writers)+1 || removed != len(active) {
		t.Fatalf("%d writers, %d worktrees created, %d removed", len(writers), len(active), removed)
	}
	for a := range writers {
		if active[a] == "" {
			t.Fatalf("writer %s got no worktree", a)
		}
	}
	if left := r.trees.List(); len(left) != 0 {
		t.Fatalf("worktrees left: %+v", left)
	}
	if out := runGit(t, r.workspace, "branch", "--list", cfg.Worktree.BranchPrefix+"/*"); strings.TrimSpace(out) != "" {
		t.Fatalf("branches left: %q", out)
	}
}

// TestRunSpacesMergeBack drives the executor's view of worktrees: agents'
// work is merged into the run's worktree, later agents branch from it,
// and a conflicting change fails without touching it.
func TestRunSpacesMergeBack(t *testing.T) {
	r := newSwarmRig(t, mockConfig(), true)
	ctx := t.Context()
	rs, err := runSpaces{r.trees.Manager}.Open(ctx, "run")
	if err != nil || rs == nil {
		t.Fatalf("open: %v %v", rs, err)
	}
	write := func(co executor.Checkout, name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(co.Dir(), name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	checkout := func(agent domain.AgentID) executor.Checkout {
		t.Helper()
		co, err := rs.Checkout(ctx, agent)
		if err != nil {
			t.Fatal(err)
		}
		return co
	}
	a, b := checkout("run/a"), checkout("run/b")
	write(a, "a.txt", "a\n")
	write(b, "b.txt", "b\n")
	for _, co := range []executor.Checkout{a, b} {
		if err := co.Merge(ctx, "work", "merge work"); err != nil {
			t.Fatal(err)
		}
		if err := co.Finish(ctx); err != nil {
			t.Fatal(err)
		}
	}
	// A later layer's agent starts from the merged work.
	c := checkout("run/c")
	for _, f := range []string{"a.txt", "b.txt"} {
		if _, err := os.Stat(filepath.Join(c.Dir(), f)); err != nil {
			t.Fatalf("later agent misses %s: %v", f, err)
		}
	}
	d := checkout("run/d")
	write(c, "README.md", "# c\n")
	write(d, "README.md", "# d\n")
	if err := c.Merge(ctx, "c", "merge c"); err != nil {
		t.Fatal(err)
	}
	if err := d.Merge(ctx, "d", "merge d"); !errors.Is(err, worktree.ErrConflict) {
		t.Fatalf("conflicting merge: %v", err)
	}
	// core.autocrlf may check the merge out with CRLF.
	if got, _ := os.ReadFile(filepath.Join(rs.Dir(), "README.md")); strings.ReplaceAll(string(got), "\r\n", "\n") != "# c\n" {
		t.Fatalf("run worktree README %q", got)
	}
	for _, co := range []executor.Checkout{c, d} {
		if err := co.Finish(ctx); err != nil {
			t.Fatal(err)
		}
	}
	work, err := rs.Close(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !work.Changed || !strings.HasPrefix(work.Branch, config.Defaults().Worktree.BranchPrefix+"/") {
		t.Fatalf("the run's work is on its branch: %+v", work)
	}
	if out := runGit(t, r.workspace, "branch", "--list", work.Branch); strings.TrimSpace(out) == "" {
		t.Fatalf("branch %s named in the summary must exist", work.Branch)
	}
	// Merged agents' worktrees are gone; the conflicting one and the
	// run's, which holds work to review, stay.
	left := make([]domain.AgentID, 0, 2)
	for _, wt := range r.trees.List() {
		left = append(left, wt.Owner)
	}
	if len(left) != 2 || left[0] != "run" || left[1] != "run/d" {
		t.Fatalf("worktrees left: %v", left)
	}
}

// TestRunSpacesOutsideARepository share the workspace.
func TestRunSpacesOutsideARepository(t *testing.T) {
	r := newSwarmRig(t, mockConfig(), false)
	m := worktree.New(worktree.Options{
		Repo: r.workspace, Dir: t.TempDir(), Session: "s", Config: config.Defaults().Worktree,
		Slots: r.rt.gov, Clock: r.rt.clock,
	})
	rs, err := runSpaces{m}.Open(t.Context(), "run")
	if err != nil || rs != nil {
		t.Fatalf("open outside a repository: %v %v", rs, err)
	}
}
