package worktree

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

// ErrConflict is returned when merging one worktree's branch into
// another conflicts; the target is left as it was before the merge.
var ErrConflict = errors.New("worktree: merge conflict")

// identity returns the git options that author the manager's own
// commits: the configured agent identity, never signed, so they need
// no key or prompt. They only ever land on the manager's branches.
func (m *Manager) identity() []string {
	return []string{
		"-c", "user.name=" + m.opts.Config.AuthorName,
		"-c", "user.email=" + m.opts.Config.AuthorEmail,
		"-c", "commit.gpgsign=false",
	}
}

// Commit records every change in id's checkout as one commit with
// message. It reports false, and commits nothing, when the checkout is
// clean. Hooks are skipped: this is a checkpoint on an agent branch,
// not a commit of the user's.
func (m *Manager) Commit(ctx context.Context, id domain.WorktreeID, message string) (bool, error) {
	wt, ok := m.Get(id)
	if !ok {
		return false, fmt.Errorf("%w: %s", ErrUnknown, id)
	}
	status, err := m.git.run(ctx, wt.Path, "status", "--porcelain")
	if err != nil || strings.TrimSpace(status) == "" {
		return false, err
	}
	if _, err := m.git.run(ctx, wt.Path, "add", "--all"); err != nil {
		return false, err
	}
	args := append(m.identity(), "commit", "--quiet", "--no-verify", "--message", message)
	if _, err := m.git.run(ctx, wt.Path, args...); err != nil {
		return false, err
	}
	return true, nil
}

// Merge merges from's branch into into's checkout with a merge commit.
// On a conflict the merge is aborted and ErrConflict names the
// conflicting paths. Afterwards from's commits count as merged, so the
// if_clean policy may remove it. Merges run one at a time.
func (m *Manager) Merge(ctx context.Context, into, from domain.WorktreeID, message string) error {
	dst, ok := m.Get(into)
	if !ok {
		return fmt.Errorf("%w: %s", ErrUnknown, into)
	}
	src, ok := m.Get(from)
	if !ok {
		return fmt.Errorf("%w: %s", ErrUnknown, from)
	}
	m.merging.Lock()
	defer m.merging.Unlock()
	args := append(m.identity(), "merge", "--no-ff", "--no-verify", "--quiet", "--message", message, src.Branch)
	if _, err := m.git.run(ctx, dst.Path, args...); err != nil {
		// A merge stopped on conflicts leaves unmerged paths; anything
		// else (a timeout, a dirty target) is returned as it is.
		out, _ := m.git.run(context.WithoutCancel(ctx), dst.Path, "diff", "--name-only", "--diff-filter=U")
		_, _ = m.git.run(context.WithoutCancel(ctx), dst.Path, "merge", "--abort")
		if paths := lines(out); len(paths) > 0 {
			return fmt.Errorf("%w: %s into %s: %s", ErrConflict, src.Branch, dst.Branch, strings.Join(paths, ", "))
		}
		return err
	}
	m.mu.Lock()
	if wt, ok := m.trees[from]; ok {
		wt.Merged = dst.Branch
	}
	m.mu.Unlock()
	return nil
}

// lines returns out's non-empty lines, trimmed.
func lines(out string) []string {
	var all []string
	for l := range strings.SplitSeq(out, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			all = append(all, l)
		}
	}
	return all
}
