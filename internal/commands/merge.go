package commands

import (
	"context"
	"errors"
	"strings"

	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/mw/worktree"
)

// MergeName is the /merge command's name.
const MergeName Name = "merge"

// MergeRun is a swarm run /merge knows: one whose agents changed files
// on its branch, or one still running.
type MergeRun struct {
	Label  string
	Branch string
	// Running marks a run that has not ended: nothing to apply yet.
	Running bool
}

// Merged is a run's branch merged into the workspace.
type Merged struct {
	Branch string
	// Into is the workspace's branch; Head its new HEAD.
	Into  string
	Head  string
	Files []string
	// Deleted says the branch and its worktree were removed
	// (swarm.delete_merged_branch).
	Deleted bool
}

// MergeHost knows the session's runs and merges their branches through
// the worktree manager.
type MergeHost interface {
	// MergeRuns lists the live runs and the finished runs with a branch
	// to apply, newest first.
	MergeRuns() []MergeRun
	// Merge merges the finished run labelled label into the workspace's
	// current branch. Its errors wrap worktree.ErrDirty, ErrConflict
	// (both as a worktree.PathsError) and ErrNothing.
	Merge(ctx context.Context, label string) (Merged, error)
}

// Completer offers the values a command's argument may take, for tab.
type Completer interface {
	Complete() []string
}

// Merge applies a finished swarm run's branch to the workspace: "/merge"
// takes the latest finished run with changes, "/merge <run>" names one
// by label. It refuses a dirty tree, a running run, a conflict (aborted,
// the tree left as it was) and a branch with nothing new; it never
// forces or resets. rows caps the files a report lists.
func Merge(host MergeHost, rows int) Command { return mergeCmd{host: host, rows: rows} }

type mergeCmd struct {
	host MergeHost
	rows int
}

func (mergeCmd) Name() Name { return MergeName }

// Complete implements Completer: the finished runs' labels, newest
// first.
func (c mergeCmd) Complete() []string {
	var out []string
	for _, r := range c.host.MergeRuns() {
		if !r.Running {
			out = append(out, r.Label)
		}
	}
	return out
}

func (c mergeCmd) Run(_ context.Context, spec Spec, inv Invocation) Outcome {
	run, out := pickRun(spec, c.host.MergeRuns(), strings.TrimSpace(inv.Arg(spec, "run")))
	if out != nil {
		return out
	}
	return Task{Run: func(ctx context.Context) Outcome {
		m, err := c.host.Merge(ctx, run.Label)
		text, ok := MergeReport(spec, run.Label, m, err, c.rows)
		tone := kit.ToneSuccess
		if !ok {
			tone = kit.ToneDanger
		}
		return Notice{Text: text, Tone: tone}
	}}
}

// pickRun finds the run want names, or the latest finished one; out is
// the notice when there is none to merge.
func pickRun(spec Spec, all []MergeRun, want string) (MergeRun, Outcome) {
	if want == "" {
		for _, r := range all {
			if !r.Running {
				return r, nil
			}
		}
		if len(all) > 0 {
			return MergeRun{}, Notice{Text: spec.Msg("running", all[0].Label), Tone: kit.ToneMuted}
		}
		return MergeRun{}, Notice{Text: spec.Msg("none"), Tone: kit.ToneMuted}
	}
	for _, r := range all {
		if strings.EqualFold(r.Label, want) || r.Branch == want {
			if r.Running {
				return MergeRun{}, Notice{Text: spec.Msg("running", r.Label), Tone: kit.ToneMuted}
			}
			return r, nil
		}
	}
	return MergeRun{}, Notice{Text: spec.Msg("unknown", want), Tone: kit.ToneDanger}
}

// MergeReport words how merging the run labelled label went, for /merge
// and the offer card; ok is false when nothing was merged. At most rows
// files are named.
func MergeReport(spec Spec, label string, m Merged, err error, rows int) (text string, ok bool) {
	var pe *worktree.PathsError
	paths := ""
	if errors.As(err, &pe) {
		paths = fileList(spec, pe.Paths, rows)
	}
	switch {
	case err == nil:
	case errors.Is(err, worktree.ErrDirty):
		return spec.Msg("dirty", paths, label), false
	case errors.Is(err, worktree.ErrConflict):
		return spec.Msg("conflict", label, paths, m.Branch), false
	case errors.Is(err, worktree.ErrNothing):
		return spec.Msg("nothing", label), false
	default:
		return spec.Msg("failed", label, err), false
	}
	text = spec.Msg("merged", label, m.Into, m.Head, fileList(spec, m.Files, rows))
	if m.Deleted {
		return text + spec.Msg("deleted"), true
	}
	return text + spec.Msg("kept", m.Branch), true
}

// fileList names paths, at most rows of them.
func fileList(spec Spec, paths []string, rows int) string {
	if rows <= 0 || len(paths) <= rows {
		return strings.Join(paths, spec.Msg("join"))
	}
	return spec.Msg("more", strings.Join(paths[:rows], spec.Msg("join")), len(paths)-rows)
}
