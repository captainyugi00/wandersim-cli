package commands

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/testutil/golden"
)

// trees is a fake DiffHost: a workspace, one agent worktree and one
// orphan.
type trees struct {
	targets   []DiffTarget
	orphans   []DiffTarget
	diffs     map[string]domain.FileDiff
	refreshed []domain.WorktreeID
	reaped    []domain.WorktreeID
}

func (h *trees) Targets() []DiffTarget { return append([]DiffTarget(nil), h.targets...) }

func (h *trees) Orphans(context.Context) []DiffTarget { return append([]DiffTarget(nil), h.orphans...) }

func (h *trees) Refresh(_ context.Context, id domain.WorktreeID) error {
	h.refreshed = append(h.refreshed, id)
	return nil
}

func (h *trees) Reap(_ context.Context, id domain.WorktreeID) error {
	h.reaped = append(h.reaped, id)
	h.orphans = nil
	return nil
}

func (h *trees) Diff(_ context.Context, _ domain.WorktreeID, path string) (domain.FileDiff, error) {
	fd, ok := h.diffs[path]
	if !ok {
		return domain.FileDiff{}, errors.New("no such file")
	}
	return fd, nil
}

var shellDiff = domain.FileDiff{
	FileStat: domain.FileStat{Path: "internal/app/shell.go", Change: domain.FileModified, Added: 2, Deleted: 1},
	Hunks: []domain.Hunk{{
		OldStart: 8, OldLines: 4, NewStart: 8, NewLines: 5, Section: "func newShell() {",
		Lines: []domain.DiffLine{
			{Kind: domain.LineContext, Old: 8, New: 8, Text: "\trt, err := newStack()"},
			{Kind: domain.LineDeleted, Old: 9, Text: "\treturn nil"},
			{Kind: domain.LineAdded, New: 9, Text: "\ttrees := newWorktrees()"},
			{Kind: domain.LineAdded, New: 10, Text: "\treturn trees"},
			{Kind: domain.LineContext, Old: 10, New: 11, Text: "}"},
			{Kind: domain.LineContext, Old: 11, New: 12, Text: ""},
		},
	}},
}

func fakeTrees() *trees {
	at := time.Unix(100, 0)
	return &trees{
		targets: []DiffTarget{
			{ID: "workspace", Branch: "main", Status: domain.WorktreeActive, Workspace: true, Updated: at, Stat: domain.DiffStat{
				Base: "0123456789abcdef", Added: 2, Deleted: 1,
				Files: []domain.FileStat{shellDiff.FileStat, {Path: "logo.png", Change: domain.FileAdded, Binary: true, Untracked: true}},
			}},
			{ID: "s1/coder", Owner: "coder", Branch: "wandersim/s1/coder", Status: domain.WorktreeActive, Updated: at, Stat: domain.DiffStat{
				Base: "fedcba9876543210", Added: 12,
				Files: []domain.FileStat{{Path: "new.go", OldPath: "old.go", Change: domain.FileRenamed, Added: 12}},
			}},
		},
		orphans: []DiffTarget{
			{ID: "s0/tester", Owner: "tester", Branch: "wandersim/s0/tester", Status: domain.WorktreeOrphaned, Orphan: true},
		},
		diffs: map[string]domain.FileDiff{
			shellDiff.Path: shellDiff,
			"logo.png":     {FileStat: domain.FileStat{Path: "logo.png", Change: domain.FileAdded, Binary: true}},
			"new.go": {FileStat: domain.FileStat{Path: "new.go", OldPath: "old.go", Change: domain.FileRenamed, Added: 1}, Hunks: []domain.Hunk{{
				OldStart: 1, OldLines: 0, NewStart: 1, NewLines: 1,
				Lines: []domain.DiffLine{{Kind: domain.LineAdded, New: 1, Text: "package x"}},
			}}},
		},
	}
}

func openDiff(t *testing.T, h *trees) View {
	t.Helper()
	cat, err := LoadCatalogue(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	s, err := NewSet(subset(cat, DiffName), Diff(h, DiffLayout{Rows: 12, DiffRows: 5, TabWidth: 2, BarWidth: 5}))
	if err != nil {
		t.Fatal(err)
	}
	return mustRun(t, s, "/diff").(Open).View
}

func TestDiffViewer(t *testing.T) {
	h := fakeTrees()
	v := openDiff(t, h)
	golden.Assert(t, "diff_trees", render(t, v))

	nav(v, NavSelect)
	if len(h.refreshed) != 1 || h.refreshed[0] != "workspace" {
		t.Fatalf("opening a worktree refreshes it: %v", h.refreshed)
	}
	golden.Assert(t, "diff_files", render(t, v))

	nav(v, NavSelect)
	golden.Assert(t, "diff_file", render(t, v))

	nav(v, NavDown, NavDown)
	if !strings.Contains(render(t, v), "lines 3–7 of 7") {
		t.Fatalf("down scrolls the diff:\n%s", render(t, v))
	}
	v.Type(keyNext)
	if out := render(t, v); !strings.Contains(out, "binary file not shown") || !strings.Contains(out, "file 2 of 2") {
		t.Fatalf("n opens the next file, binary summarised:\n%s", out)
	}
	nav(v, NavCancel, NavCancel)
	if _, done := v.Nav(context.Background(), NavCancel); !done {
		t.Fatal("esc steps back, then closes")
	}
}

func TestDiffViewerLive(t *testing.T) {
	h := fakeTrees()
	v := openDiff(t, h)
	nav(v, NavSelect, NavSelect)
	ticker, ok := v.(Ticker)
	if !ok {
		t.Fatal("the diff viewer is live")
	}
	// The agent writes again: new stats, a new diff for the open file.
	changed := shellDiff
	changed.Hunks = []domain.Hunk{{OldStart: 1, OldLines: 1, NewStart: 1, NewLines: 1, Lines: []domain.DiffLine{
		{Kind: domain.LineAdded, New: 1, Text: "package live"},
	}}}
	h.diffs[shellDiff.Path] = changed
	h.targets[0].Updated = h.targets[0].Updated.Add(time.Second)
	ticker.Tick(time.Now())
	if out := render(t, v); !strings.Contains(out, "+ package live") {
		t.Fatalf("the open file follows the worktree:\n%s", out)
	}
	// The worktree disappears: back to the list.
	h.targets = h.targets[1:]
	ticker.Tick(time.Now())
	if out := render(t, v); !strings.Contains(out, "worktrees") || strings.Contains(out, "package live") {
		t.Fatalf("a vanished worktree returns to the list:\n%s", out)
	}
}

func TestDiffViewerClicksAndOrphans(t *testing.T) {
	h := fakeTrees()
	v := openDiff(t, h)
	c, ok := v.(Clicker)
	if !ok {
		t.Fatal("the diff viewer takes clicks")
	}
	c.Click(context.Background(), 2)
	if out := render(t, v); !strings.Contains(out, "old.go → new.go") {
		t.Fatalf("a click opens the clicked worktree:\n%s", out)
	}
	c.Click(context.Background(), filesHead)
	if out := render(t, v); !strings.Contains(out, "new.go") || !strings.Contains(out, "file 1 of 1") {
		t.Fatalf("a click opens the clicked file:\n%s", out)
	}
	nav(v, NavCancel, NavCancel, NavDown)
	nav(v, NavSelect)
	if out := render(t, v); !strings.Contains(out, "wandersim/s0/tester was left behind") {
		t.Fatalf("an orphan does not open; it offers removal:\n%s", out)
	}
	nav(v, NavErase)
	if len(h.reaped) != 1 || h.reaped[0] != "s0/tester" || strings.Contains(render(t, v), "tester  ") {
		t.Fatalf("backspace reaps the orphan: %v\n%s", h.reaped, render(t, v))
	}
	nav(v, NavUp, NavErase)
	if len(h.reaped) != 1 {
		t.Fatal("backspace on a live worktree removes nothing")
	}
}

func TestDiffViewerEmpty(t *testing.T) {
	v := openDiff(t, &trees{})
	if out := render(t, v); !strings.Contains(out, "no worktrees") {
		t.Fatalf("empty state:\n%s", out)
	}
	nav(v, NavSelect, NavErase)
}
