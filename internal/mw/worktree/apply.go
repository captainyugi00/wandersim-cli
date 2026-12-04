package worktree

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// Errors of Apply.
var (
	// ErrDirty refuses to merge into a checkout with uncommitted changes.
	ErrDirty = errors.New("worktree: uncommitted changes")
	// ErrNothing is a branch whose changes the checkout already has.
	ErrNothing = errors.New("worktree: nothing to merge")
)

// PathsError is Err (ErrDirty, ErrConflict) with the files behind it.
type PathsError struct {
	Err   error
	Paths []string
}

func (e *PathsError) Error() string { return fmt.Sprintf("%v: %s", e.Err, strings.Join(e.Paths, ", ")) }

func (e *PathsError) Unwrap() error { return e.Err }

// Pending is what merging a branch into the user's checkout would bring.
type Pending struct {
	// Into is the checkout's current branch, or HEAD when detached.
	Into string
	// Commits are the subjects of the branch's own commits that the
	// checkout lacks, merges left out, oldest first.
	Commits []string
	// Files are the paths the branch changed since it forked.
	Files []string
}

// Applied is a merge Apply made.
type Applied struct {
	Into string
	// Head is the checkout's new HEAD, abbreviated.
	Head  string
	Files []string
}

// Pending reports what merging branch, one of the manager's, into the
// user's checkout would bring.
func (m *Manager) Pending(ctx context.Context, branch string) (Pending, error) {
	top, err := m.Repo(ctx)
	if err != nil {
		return Pending{}, err
	}
	if err := m.ours(branch); err != nil {
		return Pending{}, err
	}
	into, err := m.git.line(ctx, top, "rev-parse", "--abbrev-ref", headRef)
	if err != nil {
		return Pending{}, err
	}
	commits, err := m.git.run(ctx, top, "log", "--no-merges", "--reverse", "--format=%s", headRef+".."+branch)
	if err != nil {
		return Pending{}, err
	}
	files, err := m.git.run(ctx, top, "diff", "--name-only", headRef+"..."+branch)
	if err != nil {
		return Pending{}, err
	}
	return Pending{Into: into, Commits: lines(commits), Files: lines(files)}, nil
}

// Dirty lists the user's checkout's uncommitted changes to tracked
// files. Untracked files do not count: git refuses a merge that would
// overwrite one on its own.
func (m *Manager) Dirty(ctx context.Context) ([]string, error) {
	top, err := m.Repo(ctx)
	if err != nil {
		return nil, err
	}
	out, err := m.git.run(ctx, top, "status", "--porcelain", "--untracked-files=no")
	if err != nil {
		return nil, err
	}
	all := lines(out)
	for i, l := range all {
		// "XY path", or "XY old -> new" for a rename.
		if len(l) > len("XY") {
			l = strings.TrimSpace(l[len("XY"):])
		}
		if _, to, ok := strings.Cut(l, " -> "); ok {
			l = to
		}
		all[i] = l
	}
	return all, nil
}

// Apply merges branch, one of the manager's, into the user's checkout
// with a merge commit carrying message. It refuses a dirty checkout
// (ErrDirty) and a branch with nothing new (ErrNothing). On a conflict
// the merge is aborted, the checkout is left as it was, and ErrConflict
// names the conflicting files. It never forces or resets anything, and
// the user's hooks run.
func (m *Manager) Apply(ctx context.Context, branch, message string) (Applied, error) {
	p, err := m.Pending(ctx, branch)
	if err != nil {
		return Applied{}, err
	}
	if len(p.Files) == 0 {
		return Applied{}, fmt.Errorf("%w: %s", ErrNothing, branch)
	}
	dirty, err := m.Dirty(ctx)
	if err != nil {
		return Applied{}, err
	}
	if len(dirty) > 0 {
		return Applied{}, &PathsError{Err: ErrDirty, Paths: dirty}
	}
	top, err := m.Repo(ctx)
	if err != nil {
		return Applied{}, err
	}
	m.merging.Lock()
	defer m.merging.Unlock()
	if err := m.merge(ctx, top, branch, message); err != nil {
		return Applied{}, err
	}
	head, err := m.git.line(ctx, top, "rev-parse", "--short", headRef)
	if err != nil {
		return Applied{}, err
	}
	return Applied{Into: p.Into, Head: head, Files: p.Files}, nil
}

// merge merges branch into the checkout at dir with a merge commit,
// authored as the manager. A merge that stops on conflicts is aborted
// and returned as a PathsError around ErrConflict; any other failure (a
// timeout, an untracked file in the way) is returned as it is, and git
// has then changed nothing. m.merging must be held.
func (m *Manager) merge(ctx context.Context, dir, branch, message string, extra ...string) error {
	args := append(append(m.identity(), "merge", "--no-ff", "--quiet"), extra...)
	if _, err := m.git.run(ctx, dir, append(args, "--message", message, branch)...); err != nil {
		bg := context.WithoutCancel(ctx)
		out, _ := m.git.run(bg, dir, "diff", "--name-only", "--diff-filter=U")
		paths := lines(out)
		if len(paths) == 0 {
			return err
		}
		// Only a merge this call started has unmerged paths: the
		// checkout was clean, so aborting restores it exactly.
		if _, aerr := m.git.run(bg, dir, "merge", "--abort"); aerr != nil {
			return errors.Join(&PathsError{Err: ErrConflict, Paths: paths}, aerr)
		}
		return &PathsError{Err: ErrConflict, Paths: paths}
	}
	return nil
}

// Discard removes branch, one of the manager's, once its work is merged
// into the user's checkout: the worktree that has it checked out, if
// any, then the branch. Neither is forced: a worktree with uncommitted
// changes, or a branch with unmerged commits, is kept and git's refusal
// returned.
func (m *Manager) Discard(ctx context.Context, branch string) error {
	if err := m.ours(branch); err != nil {
		return err
	}
	for _, wt := range m.List() {
		if wt.Branch == branch {
			return m.remove(ctx, wt, false)
		}
	}
	orphans, err := m.Orphans(ctx)
	if err != nil {
		return err
	}
	for _, wt := range orphans {
		if wt.Branch == branch {
			if err := m.drop(ctx, wt, false); err != nil {
				return err
			}
			return m.branchGone(ctx, branch)
		}
	}
	top, err := m.Repo(ctx)
	if err != nil {
		return err
	}
	m.admin.Lock()
	defer m.admin.Unlock()
	_, err = m.git.run(ctx, top, "branch", "-d", branch)
	return err
}

// branchGone reports git's refusal when branch survived a drop: drop
// keeps a branch with unmerged commits without saying so.
func (m *Manager) branchGone(ctx context.Context, branch string) error {
	top, err := m.Repo(ctx)
	if err != nil {
		return err
	}
	if _, err := m.git.run(ctx, top, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch); err == nil {
		return fmt.Errorf("%w: branch %s has unmerged commits", ErrRefused, branch)
	}
	return nil
}

// ours refuses a branch outside the manager's prefix.
func (m *Manager) ours(branch string) error {
	if !strings.HasPrefix(branch, m.opts.Config.BranchPrefix+branchSep) {
		return fmt.Errorf("%w: branch %s", ErrRefused, branch)
	}
	return nil
}
