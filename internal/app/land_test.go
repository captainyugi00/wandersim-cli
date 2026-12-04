package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/commands"
	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/worktree"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/router"
)

// landRig is a repository workspace with a landing over its worktrees.
type landRig struct {
	swarmRig
	land *landing
}

func newLandRig(t *testing.T, del bool) landRig {
	t.Helper()
	// The user's own git config (hooks, signing) stays out of the test
	// repository.
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(t.TempDir(), "no-gitconfig"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	cfg := mockConfig()
	cfg.Swarm.DeleteMergedBranch = del
	r := newSwarmRig(t, cfg, true)
	land, err := newLanding(cfg, r.trees, nil, r.sw.text.Commit)
	if err != nil {
		t.Fatal(err)
	}
	return landRig{swarmRig: r, land: land}
}

// finish leaves a run labelled label whose step agent wrote files, as
// the executor does, and lands it.
func (r landRig) finish(t *testing.T, label string, files map[string]string) router.Landing {
	t.Helper()
	ctx := t.Context()
	run := strings.ReplaceAll(label, " ", "-")
	rs, err := runSpaces{r.trees.Manager}.Open(ctx, run)
	if err != nil || rs == nil {
		t.Fatalf("open: %v %v", rs, err)
	}
	co, err := rs.Checkout(ctx, domain.AgentID(run+"/fix"))
	if err != nil {
		t.Fatal(err)
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(co.Dir(), name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	text := r.sw.text.Commit
	if err := co.Merge(ctx, "swarm(fix): change "+label, text.MergeStep("fix", label)); err != nil {
		t.Fatal(err)
	}
	if err := co.Finish(ctx); err != nil {
		t.Fatal(err)
	}
	work, err := rs.Close(ctx)
	if err != nil || !work.Changed {
		t.Fatalf("close: %+v %v", work, err)
	}
	l := router.Landing{Run: domain.RunID(run), Label: label, Branch: work.Branch, Passed: true}
	r.land.Land(l)
	return l
}

func (r landRig) read(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(r.workspace, name))
	if err != nil {
		t.Fatal(err)
	}
	return strings.ReplaceAll(string(b), "\r\n", "\n")
}

func TestMergeAppliesARunsBranch(t *testing.T) {
	for _, del := range []bool{true, false} {
		t.Run(map[bool]string{true: "delete_merged_branch", false: "keep the branch"}[del], func(t *testing.T) {
			r := newLandRig(t, del)
			l := r.finish(t, "fix calc", map[string]string{"calc.go": "package calc\n"})
			if runs := r.land.MergeRuns(); len(runs) != 1 || runs[0].Label != "fix calc" || runs[0].Running {
				t.Fatalf("runs %+v", runs)
			}
			m, err := r.land.Merge(t.Context(), "fix calc")
			if err != nil {
				t.Fatal(err)
			}
			if m.Into != "main" || m.Head == "" || !slices.Equal(m.Files, []string{"calc.go"}) || m.Deleted != del {
				t.Fatalf("merged %+v", m)
			}
			if r.read(t, "calc.go") != "package calc\n" {
				t.Fatal("the run's file is not in the checkout")
			}
			msg := runGit(t, r.workspace, "log", "-1", "--format=%B")
			if want := "merge swarm run fix calc\n\n- swarm(fix): change fix calc\n"; strings.TrimSpace(msg) != strings.TrimSpace(want) {
				t.Fatalf("merge message %q, want %q", msg, want)
			}
			if head := strings.TrimSpace(runGit(t, r.workspace, "rev-parse", "--short", "HEAD")); head != m.Head {
				t.Fatalf("head %s, reported %s", head, m.Head)
			}
			branch := strings.TrimSpace(runGit(t, r.workspace, "branch", "--list", l.Branch))
			if del == (branch != "") {
				t.Fatalf("delete_merged_branch=%v, branch list %q", del, branch)
			}
			trees := len(r.trees.List())
			if del == (trees != 0) {
				t.Fatalf("delete_merged_branch=%v, %d worktrees left", del, trees)
			}
			// Applied runs are no longer offered.
			if runs := r.land.MergeRuns(); len(runs) != 0 {
				t.Fatalf("still offered: %+v", runs)
			}
			if _, err := r.land.Merge(t.Context(), "fix calc"); !errors.Is(err, errNoRun) {
				t.Fatalf("second merge: %v", err)
			}
		})
	}
}

func TestMergeRefusesADirtyTree(t *testing.T) {
	r := newLandRig(t, true)
	r.finish(t, "fix calc", map[string]string{"calc.go": "package calc\n"})
	if err := os.WriteFile(filepath.Join(r.workspace, "README.md"), []byte("# mine\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	before := runGit(t, r.workspace, "rev-parse", "HEAD")
	if r.land.Clean(t.Context()) {
		t.Fatal("a modified README is not clean")
	}
	a := r.land.Apply(t.Context(), router.Landing{Label: "fix calc", Branch: r.land.MergeRuns()[0].Branch})
	if a.OK || !strings.Contains(a.Text, "uncommitted changes in README.md") {
		t.Fatalf("applied %+v", a)
	}
	if runGit(t, r.workspace, "rev-parse", "HEAD") != before || r.read(t, "README.md") != "# mine\n" {
		t.Fatal("a refused merge touched the checkout")
	}
	if runs := r.land.MergeRuns(); len(runs) != 1 {
		t.Fatalf("a refused run is still offered: %+v", runs)
	}
}

func TestMergeAbortsAConflictCleanly(t *testing.T) {
	r := newLandRig(t, true)
	l := r.finish(t, "edit readme", map[string]string{"README.md": "# swarm\n"})
	if err := os.WriteFile(filepath.Join(r.workspace, "README.md"), []byte("# user\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit(t, r.workspace, append(gitIdentity, "commit", "-q", "--no-verify", "-am", "user edit")...)
	before := runGit(t, r.workspace, "rev-parse", "HEAD")

	m, err := r.land.Merge(t.Context(), "edit readme")
	var pe *worktree.PathsError
	if !errors.Is(err, worktree.ErrConflict) || !errors.As(err, &pe) || !slices.Equal(pe.Paths, []string{"README.md"}) {
		t.Fatalf("err = %v", err)
	}
	if status := runGit(t, r.workspace, "status", "--porcelain"); status != "" {
		t.Fatalf("the aborted merge left %q", status)
	}
	if runGit(t, r.workspace, "rev-parse", "HEAD") != before || r.read(t, "README.md") != "# user\n" {
		t.Fatal("an aborted merge moved the checkout")
	}
	cat, cerr := commands.LoadCatalogue(assets.FS())
	if cerr != nil {
		t.Fatal(cerr)
	}
	text, ok := commands.MergeReport(commands.Spec{Name: commands.MergeName, Entry: cat[commands.MergeName]}, l.Label, m, err, config.Defaults().UI.PickerRows)
	if ok || !strings.Contains(text, "conflicts with your checkout in README.md") || !strings.Contains(text, l.Branch) {
		t.Fatalf("report %q", text)
	}
	// The branch is kept for review.
	if out := runGit(t, r.workspace, "branch", "--list", l.Branch); strings.TrimSpace(out) == "" {
		t.Fatal("the conflicting run's branch is gone")
	}
}

func TestMergeNothingNew(t *testing.T) {
	r := newLandRig(t, true)
	l := r.finish(t, "fix calc", map[string]string{"calc.go": "package calc\n"})
	runGit(t, r.workspace, append(gitIdentity, "merge", "-q", "--no-edit", "--no-verify", l.Branch)...)
	if _, err := r.land.Merge(context.Background(), "fix calc"); !errors.Is(err, worktree.ErrNothing) {
		t.Fatalf("err = %v", err)
	}
	if runs := r.land.MergeRuns(); len(runs) != 0 {
		t.Fatalf("a run merged in git is still offered: %+v", runs)
	}
}
