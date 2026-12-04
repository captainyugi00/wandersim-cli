package commands

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/mw/worktree"
)

// mergeHost fakes the runs and the worktree manager.
type mergeHost struct {
	runs   []MergeRun
	err    error
	merged []string
}

func (h *mergeHost) MergeRuns() []MergeRun { return h.runs }

func (h *mergeHost) Merge(_ context.Context, label string) (Merged, error) {
	h.merged = append(h.merged, label)
	m := Merged{Branch: "wandersim/s/" + label}
	if h.err != nil {
		return m, h.err
	}
	m.Into, m.Head, m.Files, m.Deleted = "main", "abc1234", []string{"a.go", "b.go", "c.go"}, true
	return m, nil
}

func mergeSet(t *testing.T, h MergeHost) *Set {
	t.Helper()
	cat, err := LoadCatalogue(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	s, err := NewSet(subset(cat, MergeName, KillName), Merge(h, 2), Kill(nil, 8))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// runMerge runs a /merge line through its task and returns the notice.
func runMerge(t *testing.T, s *Set, line string) Notice {
	t.Helper()
	out := mustRun(t, s, line)
	if task, ok := out.(Task); ok {
		out = task.Run(context.Background())
	}
	n, ok := out.(Notice)
	if !ok {
		t.Fatalf("%s: %#v", line, out)
	}
	return n
}

var finished = []MergeRun{
	{Label: "rename config", Branch: "wandersim/s/r3", Running: true},
	{Label: "fix bug calc.go", Branch: "wandersim/s/r2"},
	{Label: "add docs", Branch: "wandersim/s/r1"},
}

func TestMergePicksARun(t *testing.T) {
	for _, tc := range []struct {
		line, merged, want string
		runs               []MergeRun
		tone               kit.Tone
	}{
		{line: "/merge", runs: finished, merged: "fix bug calc.go", want: "merged “fix bug calc.go” into main at abc1234 · changed a.go, b.go and 1 more · branch deleted", tone: kit.ToneSuccess},
		{line: "/merge add docs", runs: finished, merged: "add docs", want: "merged “add docs”", tone: kit.ToneSuccess},
		{line: "/merge ADD DOCS", runs: finished, merged: "add docs", want: "merged “add docs”", tone: kit.ToneSuccess},
		{line: "/merge wandersim/s/r1", runs: finished, merged: "add docs", want: "merged “add docs”", tone: kit.ToneSuccess},
		{line: "/merge rename config", runs: finished, want: "“rename config” is still running", tone: kit.ToneMuted},
		{line: "/merge", runs: finished[:1], want: "“rename config” is still running", tone: kit.ToneMuted},
		{line: "/merge", want: "no finished swarm run has changes", tone: kit.ToneMuted},
		{line: "/merge nope", runs: finished, want: "no finished swarm run “nope”", tone: kit.ToneDanger},
	} {
		t.Run(tc.line, func(t *testing.T) {
			h := &mergeHost{runs: tc.runs}
			n := runMerge(t, mergeSet(t, h), tc.line)
			if !strings.Contains(n.Text, tc.want) || n.Tone != tc.tone {
				t.Fatalf("notice %q (%v), want %q (%v)", n.Text, n.Tone, tc.want, tc.tone)
			}
			if got := strings.Join(h.merged, ","); got != tc.merged {
				t.Fatalf("merged %q, want %q", got, tc.merged)
			}
		})
	}
}

func TestMergeRefusals(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{
			"dirty", &worktree.PathsError{Err: worktree.ErrDirty, Paths: []string{"README.md"}},
			"uncommitted changes in README.md. Commit or stash them, then /merge fix bug calc.go again.",
		},
		{
			"conflict", fmt.Errorf("wrapped: %w", &worktree.PathsError{Err: worktree.ErrConflict, Paths: []string{"calc.go", "a", "b"}}),
			"conflicts with your checkout in calc.go, a and 1 more. The merge was aborted and your files are as they were: " +
				"review the run in /diff, or merge wandersim/s/fix bug calc.go in git",
		},
		{"nothing", fmt.Errorf("%w: x", worktree.ErrNothing), "already has every change of “fix bug calc.go”"},
		{"other", errors.New("git exploded"), "not merged: “fix bug calc.go”: git exploded"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n := runMerge(t, mergeSet(t, &mergeHost{runs: finished, err: tc.err}), "/merge")
			if !strings.Contains(n.Text, tc.want) || n.Tone != kit.ToneDanger {
				t.Fatalf("notice %q, want %q", n.Text, tc.want)
			}
		})
	}
}

func TestMergeKeptBranch(t *testing.T) {
	cat, err := LoadCatalogue(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	spec := Spec{Name: MergeName, Entry: cat[MergeName]}
	text, ok := MergeReport(spec, "x", Merged{Branch: "wandersim/s/r", Into: "main", Head: "1", Files: []string{"a"}}, nil, 0)
	if !ok || !strings.HasSuffix(text, "changed a · branch wandersim/s/r kept") {
		t.Fatalf("%q", text)
	}
}

func TestCompleteCyclesValues(t *testing.T) {
	s := mergeSet(t, &mergeHost{runs: finished})
	for _, tc := range []struct{ in, want string }{
		{"/merge ", "/merge fix bug calc.go"},
		{"/merge a", "/merge add docs"},
		{"/merge FIX", "/merge fix bug calc.go"},
		{"/merge fix bug calc.go", "/merge add docs"},
		{"/merge add docs", "/merge fix bug calc.go"},
		{"/merge zzz", ""},
		{"/merge", ""},
		{"/kill 1", ""},
		{"/nope x", ""},
		{"plain text", ""},
	} {
		got, ok := s.Complete(tc.in)
		if got != tc.want || ok != (tc.want != "") {
			t.Errorf("Complete(%q) = %q, %v; want %q", tc.in, got, ok, tc.want)
		}
	}
}
