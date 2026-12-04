// Package worktree gives every coding agent its own git worktree on its
// own branch, <prefix>/<session>/<agent>, so agents never write over
// each other or over the user's checkout. It tracks each worktree's
// owner, branch, base and status, runs merge-back hooks when an agent
// finishes, removes worktrees by the configured cleanup policy, and finds
// worktrees that crashed sessions left behind. Every git command holds a
// CPU slot from the governor. The user's own worktree is never touched.
package worktree

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/governor"
)

// Errors.
var (
	ErrNotRepo = errors.New("worktree: not inside a git repository")
	ErrLimit   = errors.New("worktree: too many active worktrees")
	ErrExists  = errors.New("worktree: agent already has a worktree")
	ErrUnknown = errors.New("worktree: unknown worktree")
	// ErrRefused guards the user's checkout: the manager only removes
	// worktrees on its own branches, never the repository it serves.
	ErrRefused = errors.New("worktree: refusing to touch the user's worktree")
)

// Slots is the slice of the governor the manager needs.
type Slots interface {
	Acquire(ctx context.Context, c governor.Class, n int64) (governor.Release, error)
}

// Publisher receives the manager's events.
type Publisher interface {
	Publish(e domain.Event) int
}

// Clock tells event time.
type Clock interface{ Now() time.Time }

// Hook runs when an agent finishes, before cleanup: the place to merge
// its branch back. An error keeps the worktree.
type Hook func(ctx context.Context, wt Worktree) error

// Options configures a Manager.
type Options struct {
	// Repo is a directory inside the user's repository.
	Repo string
	// Dir holds every worktree; it must be outside Repo.
	Dir string
	// Session names this run; it is the middle segment of every branch.
	Session domain.SessionID
	Config  config.Worktree
	Slots   Slots
	Clock   Clock
	// Events, Handles and OnFinish are optional. Handles counts each git
	// process as an open handle (meter.Handle).
	Events   Publisher
	Handles  func() func()
	OnFinish []Hook
}

// Worktree is one agent's checkout.
type Worktree struct {
	ID      domain.WorktreeID
	Owner   domain.AgentID
	Session domain.SessionID
	Branch  string
	// Base is the commit the branch started from; BaseRef is how the
	// caller named it.
	Base    string
	BaseRef string
	Path    string
	Status  domain.WorktreeStatus
	Created time.Time
	// Merged is the branch Merge last merged this one into; commits it
	// holds there no longer count as unreviewed work.
	Merged string
}

// Manager creates, tracks and removes agent worktrees for one repository.
type Manager struct {
	opts Options
	git  runner

	mu      sync.Mutex
	top     string
	trees   map[domain.WorktreeID]*Worktree
	pending int
	// freed is closed, and replaced, whenever a slot under the active
	// limit frees up; CreateQueued waits on it.
	freed chan struct{}
	// merging serialises merges, which move branches other worktrees
	// may be created from.
	merging sync.Mutex
	// admin serialises commands that change the repository's worktree
	// list and branches: git does not guard .git/worktrees against
	// concurrent adds and removes.
	admin sync.Mutex
}

// New returns a manager. It runs no git until first used, so a workspace
// that is not a repository costs nothing.
func New(opts Options) *Manager {
	return &Manager{
		opts:  opts,
		git:   newRunner(opts.Config, opts.Slots, opts.Handles),
		trees: make(map[domain.WorktreeID]*Worktree),
		freed: make(chan struct{}),
	}
}

// headRef is the base used when Create gets none.
const headRef = "HEAD"

// Repo returns the top directory of the user's worktree.
func (m *Manager) Repo(ctx context.Context) (string, error) {
	m.mu.Lock()
	top := m.top
	m.mu.Unlock()
	if top != "" {
		return top, nil
	}
	top, err := m.git.line(ctx, m.opts.Repo, "rev-parse", "--show-toplevel")
	if err != nil || top == "" {
		return "", fmt.Errorf("%w: %s: %w", ErrNotRepo, m.opts.Repo, err)
	}
	top = canon(top)
	m.mu.Lock()
	m.top = top
	m.mu.Unlock()
	return top, nil
}

// ID is the worktree ID of owner's worktree in this session.
func (m *Manager) ID(owner domain.AgentID) domain.WorktreeID {
	return domain.WorktreeID(string(m.opts.Session) + "/" + string(owner))
}

// branchSep separates a branch's prefix, session and agent.
const branchSep = "/"

func (m *Manager) branch(session domain.SessionID, owner domain.AgentID) string {
	return strings.Join([]string{m.opts.Config.BranchPrefix, slug(string(session)), slug(string(owner))}, branchSep)
}

// dirPerm is the permission of directories the manager creates.
const dirPerm = 0o755

// Create checks out a new branch for owner at base (HEAD when empty) in
// a fresh worktree under the configured directory.
func (m *Manager) Create(ctx context.Context, owner domain.AgentID, base string) (Worktree, error) {
	return m.create(ctx, owner, base, false)
}

// CreateQueued is Create, but at the active limit it waits for a
// worktree to be removed instead of failing with ErrLimit. It returns
// ctx's cause if ctx ends first.
func (m *Manager) CreateQueued(ctx context.Context, owner domain.AgentID, base string) (Worktree, error) {
	return m.create(ctx, owner, base, true)
}

func (m *Manager) create(ctx context.Context, owner domain.AgentID, base string, queue bool) (Worktree, error) {
	top, err := m.Repo(ctx)
	if err != nil {
		return Worktree{}, err
	}
	if base == "" {
		base = headRef
	}
	id := m.ID(owner)
	if err := m.reserveQueued(ctx, id, queue); err != nil {
		return Worktree{}, err
	}
	defer m.unreserve()

	sha, err := m.git.line(ctx, top, "rev-parse", "--verify", "--quiet", base+"^{commit}")
	if err != nil {
		return Worktree{}, err
	}
	path := filepath.Join(m.opts.Dir, repoKey(top), slug(string(m.opts.Session)), slug(string(owner)))
	if within(path, top) {
		return Worktree{}, fmt.Errorf("%w: %s is inside %s", ErrRefused, path, top)
	}
	if err := os.MkdirAll(filepath.Dir(path), dirPerm); err != nil {
		return Worktree{}, fmt.Errorf("worktree: %w", err)
	}
	branch := m.branch(m.opts.Session, owner)
	// Once started, the add runs to the end even if ctx ends: git killed
	// halfway leaves a checkout and a branch no one tracks, which nothing
	// would ever remove. A caller cancelled meanwhile still gets the
	// worktree, and finishes it like any other.
	m.admin.Lock()
	_, err = m.git.run(context.WithoutCancel(ctx), top, "worktree", "add", "--quiet", "-b", branch, path, sha)
	m.admin.Unlock()
	if err != nil {
		return Worktree{}, err
	}
	wt := Worktree{
		ID: id, Owner: owner, Session: m.opts.Session, Branch: branch, Base: sha, BaseRef: base,
		Path: path, Status: domain.WorktreeActive, Created: m.opts.Clock.Now(),
	}
	m.mu.Lock()
	m.trees[id] = &wt
	m.mu.Unlock()
	m.publish(wt)
	return wt, nil
}

// reserve claims a slot for id under the active limit.
func (m *Manager) reserve(id domain.WorktreeID) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.trees[id]; ok {
		return fmt.Errorf("%w: %s", ErrExists, id)
	}
	if len(m.trees)+m.pending >= m.opts.Config.MaxActive {
		return fmt.Errorf("%w: %d", ErrLimit, m.opts.Config.MaxActive)
	}
	m.pending++
	return nil
}

// reserveQueued is reserve, waiting for a free slot when queue is set.
func (m *Manager) reserveQueued(ctx context.Context, id domain.WorktreeID, queue bool) error {
	for {
		m.mu.Lock()
		freed := m.freed
		m.mu.Unlock()
		err := m.reserve(id)
		if !queue || !errors.Is(err, ErrLimit) {
			return err
		}
		select {
		case <-freed:
		case <-ctx.Done():
			return context.Cause(ctx)
		}
	}
}

func (m *Manager) unreserve() {
	m.mu.Lock()
	m.pending--
	m.signal()
	m.mu.Unlock()
}

// signal wakes CreateQueued waiters; m.mu must be held.
func (m *Manager) signal() {
	close(m.freed)
	m.freed = make(chan struct{})
}

// List returns every tracked worktree, oldest first.
func (m *Manager) List() []Worktree {
	m.mu.Lock()
	out := make([]Worktree, 0, len(m.trees))
	for _, wt := range m.trees {
		out = append(out, *wt)
	}
	m.mu.Unlock()
	slices.SortFunc(out, func(a, b Worktree) int {
		return cmp.Or(a.Created.Compare(b.Created), cmp.Compare(a.ID, b.ID))
	})
	return out
}

// Get returns the tracked worktree id.
func (m *Manager) Get(id domain.WorktreeID) (Worktree, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	wt, ok := m.trees[id]
	if !ok {
		return Worktree{}, false
	}
	return *wt, true
}

// Finish marks id's agent done, runs the merge-back hooks, then applies
// the cleanup policy. A failing hook keeps the worktree.
func (m *Manager) Finish(ctx context.Context, id domain.WorktreeID) error {
	wt, ok := m.setStatus(id, domain.WorktreeFinished)
	if !ok {
		return fmt.Errorf("%w: %s", ErrUnknown, id)
	}
	m.publish(wt)
	for _, hook := range m.opts.OnFinish {
		if err := hook(ctx, wt); err != nil {
			m.fail(id)
			return fmt.Errorf("worktree: finish hook: %w", err)
		}
	}
	return m.cleanup(ctx, wt)
}

// Remove deletes id's worktree. Without force, a worktree with
// uncommitted changes is kept and git's refusal is returned. The branch
// is deleted only when it has nothing unmerged.
func (m *Manager) Remove(ctx context.Context, id domain.WorktreeID, force bool) error {
	wt, ok := m.Get(id)
	if !ok {
		return fmt.Errorf("%w: %s", ErrUnknown, id)
	}
	return m.remove(ctx, wt, force)
}

// Close applies the cleanup policy to every tracked worktree, as when
// the CLI exits.
func (m *Manager) Close(ctx context.Context) error {
	trees := m.List()
	errs := make([]error, 0, len(trees))
	for _, wt := range trees {
		errs = append(errs, m.cleanup(ctx, wt))
	}
	return errors.Join(errs...)
}

// cleanup removes wt when the policy says so.
func (m *Manager) cleanup(ctx context.Context, wt Worktree) error {
	switch m.opts.Config.Cleanup {
	case config.CleanupNever:
		return nil
	case config.CleanupAlways:
		return m.remove(ctx, wt, true)
	case config.CleanupIfClean:
		clean, err := m.Clean(ctx, wt)
		if err != nil || !clean {
			return err
		}
		return m.remove(ctx, wt, false)
	default:
		return nil
	}
}

// Clean reports whether wt has no uncommitted changes and no commits
// beyond its base.
func (m *Manager) Clean(ctx context.Context, wt Worktree) (bool, error) {
	status, err := m.git.run(ctx, wt.Path, "status", "--porcelain")
	if err != nil {
		return false, err
	}
	if strings.TrimSpace(status) != "" {
		return false, nil
	}
	args := []string{"rev-list", "--count", "HEAD", "--not", wt.Base}
	if wt.Merged != "" {
		args = append(args, wt.Merged)
	}
	ahead, err := m.git.line(ctx, wt.Path, args...)
	if err != nil {
		return false, err
	}
	return ahead == "0", nil
}

// remove deletes a tracked worktree after checking it is one of ours.
func (m *Manager) remove(ctx context.Context, wt Worktree, force bool) error {
	if !within(wt.Path, m.opts.Dir) {
		return fmt.Errorf("%w: %s is outside %s", ErrRefused, wt.Path, m.opts.Dir)
	}
	if err := m.drop(ctx, wt, force); err != nil {
		m.fail(wt.ID)
		return err
	}
	m.mu.Lock()
	delete(m.trees, wt.ID)
	m.signal()
	m.mu.Unlock()
	wt.Status = domain.WorktreeRemoved
	m.publish(wt)
	return nil
}

// drop removes wt's checkout and, when nothing on it is unmerged, its
// branch. It refuses the user's worktree and branches not under the
// prefix.
func (m *Manager) drop(ctx context.Context, wt Worktree, force bool) error {
	top, err := m.Repo(ctx)
	if err != nil {
		return err
	}
	m.admin.Lock()
	defer m.admin.Unlock()
	if samePath(wt.Path, top) || !strings.HasPrefix(wt.Branch, m.opts.Config.BranchPrefix+branchSep) {
		return fmt.Errorf("%w: %s", ErrRefused, wt.Path)
	}
	args := []string{"worktree", "remove"}
	if force {
		args = append(args, "--force")
	}
	if _, err := m.git.run(ctx, top, append(args, wt.Path)...); err != nil {
		if _, statErr := os.Stat(wt.Path); !errors.Is(statErr, os.ErrNotExist) {
			return err
		}
		// Already gone from disk: forget the registration instead.
		if _, err := m.git.run(ctx, top, "worktree", "prune"); err != nil {
			return err
		}
	}
	// -d keeps a branch with unmerged commits: the agent's work survives.
	if _, err := m.git.run(ctx, top, "branch", "-d", wt.Branch); err != nil && wt.Merged != "" {
		// Unmerged into the user's HEAD, but held by the branch Merge
		// merged it into: nothing is lost.
		if _, err := m.git.run(ctx, top, "merge-base", "--is-ancestor", wt.Branch, wt.Merged); err == nil {
			_, _ = m.git.run(ctx, top, "branch", "-D", wt.Branch)
		}
	}
	return nil
}

// Orphans lists worktrees on this manager's branches that it does not
// track: left behind by crashed sessions, or by other runs. Offer them
// to the user and pass the chosen ones to Reap.
func (m *Manager) Orphans(ctx context.Context) ([]Worktree, error) {
	top, err := m.Repo(ctx)
	if err != nil {
		return nil, err
	}
	m.admin.Lock()
	out, err := m.git.run(ctx, top, "worktree", "list", "--porcelain")
	m.admin.Unlock()
	if err != nil {
		return nil, err
	}
	prefix := m.opts.Config.BranchPrefix + branchSep
	var orphans []Worktree
	for _, e := range parseList(out) {
		name, ok := strings.CutPrefix(e.branch, prefix)
		if !ok || samePath(e.path, top) {
			continue
		}
		session, agent, ok := strings.Cut(name, branchSep)
		if !ok || m.tracks(e.branch) {
			continue
		}
		orphans = append(orphans, Worktree{
			ID: domain.WorktreeID(name), Owner: domain.AgentID(agent), Session: domain.SessionID(session), Branch: e.branch,
			Base: e.head, Path: e.path, Status: domain.WorktreeOrphaned,
		})
	}
	return orphans, nil
}

// Reap removes an orphan Orphans returned, discarding its uncommitted
// changes. Its branch survives if it has unmerged commits.
func (m *Manager) Reap(ctx context.Context, orphan Worktree) error {
	if err := m.drop(ctx, orphan, true); err != nil {
		return err
	}
	orphan.Status = domain.WorktreeRemoved
	m.publish(orphan)
	return nil
}

// tracks reports whether a tracked worktree is on branch.
func (m *Manager) tracks(branch string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, wt := range m.trees {
		if wt.Branch == branch {
			return true
		}
	}
	return false
}

// setStatus changes a tracked worktree's status and returns it.
func (m *Manager) setStatus(id domain.WorktreeID, s domain.WorktreeStatus) (Worktree, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	wt, ok := m.trees[id]
	if !ok {
		return Worktree{}, false
	}
	wt.Status = s
	return *wt, true
}

func (m *Manager) fail(id domain.WorktreeID) {
	if wt, ok := m.setStatus(id, domain.WorktreeFailed); ok {
		m.publish(wt)
	}
}

func (m *Manager) publish(wt Worktree) {
	if m.opts.Events == nil {
		return
	}
	m.opts.Events.Publish(domain.WorktreeChanged{
		Meta:     domain.Meta{At: m.opts.Clock.Now(), Session: wt.Session, Agent: wt.Owner},
		Worktree: wt.ID, Branch: wt.Branch, Base: wt.Base, Path: wt.Path, Status: wt.Status,
	})
}

// listed is one entry of `git worktree list --porcelain`.
type listed struct {
	path, head, branch string
}

// Porcelain keys of `git worktree list`.
const (
	keyWorktree = "worktree "
	keyHead     = "HEAD "
	keyBranch   = "branch refs/heads/"
)

func parseList(out string) []listed {
	var all []listed
	for block := range strings.SplitSeq(strings.ReplaceAll(out, "\r\n", "\n"), "\n\n") {
		var e listed
		for line := range strings.SplitSeq(block, "\n") {
			switch {
			case strings.HasPrefix(line, keyWorktree):
				e.path = canon(strings.TrimPrefix(line, keyWorktree))
			case strings.HasPrefix(line, keyHead):
				e.head = strings.TrimPrefix(line, keyHead)
			case strings.HasPrefix(line, keyBranch):
				e.branch = strings.TrimPrefix(line, keyBranch)
			}
		}
		if e.path != "" {
			all = append(all, e)
		}
	}
	return all
}
