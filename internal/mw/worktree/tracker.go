package worktree

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/bus"
	"github.com/captainyugi00/wandersim-cli/internal/mw/governor"
)

// WorkspaceID names the user's own checkout among the tracked targets.
const WorkspaceID domain.WorktreeID = "workspace"

// ErrNoFile is returned when a diff is asked for a file that did not
// change.
var ErrNoFile = errors.New("worktree: file has no changes")

// Trees is the slice of the Manager the tracker reads.
type Trees interface {
	List() []Worktree
	Repo(ctx context.Context) (string, error)
}

// Events is the bus the tracker listens on and publishes to.
type Events interface {
	Subscribe(buffer int, filter bus.Filter[domain.Event]) (*bus.Subscription[domain.Event], error)
	Publisher
}

// TrackerOptions configures a Tracker.
type TrackerOptions struct {
	Trees  Trees
	Events Events
	Config config.Worktree
	// Buffer is the bus subscription's capacity.
	Buffer int
	Slots  Slots
	Clock  Clock
	// Handles is optional: it counts each git process as an open handle.
	Handles func() func()
	// Workspace also tracks the user's checkout, as WorkspaceID, where
	// agents without a worktree write.
	Workspace bool
}

// Target is a tracked checkout and its latest diff.
type Target struct {
	Worktree
	Stat domain.DiffStat
	// Updated is when Stat was computed; zero before the first refresh.
	Updated time.Time
	Err     error
}

// Tracker keeps every worktree's diff against its base current. It
// listens for file writes on the bus, waits for them to settle for the
// debounce interval and recomputes only the worktree that changed. With
// nothing writing, it does nothing: there is no polling.
type Tracker struct {
	opts TrackerOptions
	git  runner

	mu    sync.Mutex
	stats map[domain.WorktreeID]*Target
	space *Worktree

	cancel context.CancelFunc
	done   chan struct{}
}

// NewTracker returns a tracker; Start begins listening.
func NewTracker(opts TrackerOptions) *Tracker {
	return &Tracker{
		opts: opts, git: newRunner(opts.Config, opts.Slots, opts.Handles),
		stats: make(map[domain.WorktreeID]*Target),
	}
}

// watched selects the events that can change a diff.
func watched(e domain.Event) bool {
	switch e.(type) {
	case domain.FileWritten, domain.FileRemoved, domain.WorktreeChanged:
		return true
	default:
		return false
	}
}

// Start subscribes to the bus and runs the tracker until ctx ends or
// Close. The first refresh of the workspace runs at once.
func (t *Tracker) Start(ctx context.Context) error {
	sub, err := t.opts.Events.Subscribe(t.opts.Buffer, watched)
	if err != nil {
		return err
	}
	ctx, t.cancel = context.WithCancel(ctx)
	t.done = make(chan struct{})
	go t.loop(ctx, sub)
	return nil
}

// Close stops the tracker and waits for it.
func (t *Tracker) Close() {
	if t.cancel == nil {
		return
	}
	t.cancel()
	<-t.done
}

// loop debounces writes per target and refreshes a target once its
// writes have settled. The timer is armed only while a target is dirty.
func (t *Tracker) loop(ctx context.Context, sub *bus.Subscription[domain.Event]) {
	defer close(t.done)
	defer sub.Close()
	dirty := map[domain.WorktreeID]time.Time{}
	if t.opts.Workspace {
		dirty[WorkspaceID] = time.Time{}
	}
	timer := time.NewTimer(0)
	defer timer.Stop()
	debounce := t.opts.Config.DiffDebounce.Std()
	for {
		var fire <-chan time.Time
		if next, ok := earliest(dirty); ok {
			timer.Reset(max(0, time.Until(next.Add(debounce))))
			fire = timer.C
		}
		select {
		case <-ctx.Done():
			return
		case e, ok := <-sub.C():
			if !ok {
				return
			}
			if sub.Missed() > 0 {
				for _, tg := range t.Targets() {
					dirty[tg.ID] = time.Now()
				}
			}
			if id, ok := t.affected(e); ok {
				dirty[id] = time.Now()
			}
		case now := <-fire:
			for id, at := range dirty {
				if !now.Before(at.Add(debounce)) {
					delete(dirty, id)
					_ = t.Refresh(ctx, id)
				}
			}
		}
	}
}

func earliest(dirty map[domain.WorktreeID]time.Time) (time.Time, bool) {
	var first time.Time
	found := false
	for _, at := range dirty {
		if !found || at.Before(first) {
			first, found = at, true
		}
	}
	return first, found
}

// affected maps an event to the target whose diff it may change.
func (t *Tracker) affected(e domain.Event) (domain.WorktreeID, bool) {
	switch ev := e.(type) {
	case domain.WorktreeChanged:
		if ev.Status == domain.WorktreeRemoved {
			t.mu.Lock()
			delete(t.stats, ev.Worktree)
			t.mu.Unlock()
			return "", false
		}
		return ev.Worktree, true
	default:
		agent := e.EventMeta().Agent
		for _, wt := range t.opts.Trees.List() {
			if wt.Owner == agent {
				return wt.ID, true
			}
		}
		return WorkspaceID, t.opts.Workspace
	}
}

// Targets returns the workspace, when tracked, then every worktree, each
// with its latest diff. It runs no git, so views may call it per frame.
func (t *Tracker) Targets() []Target {
	trees := t.opts.Trees.List()
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]Target, 0, len(trees)+1)
	if t.space != nil {
		out = append(out, t.target(*t.space))
	}
	for _, wt := range trees {
		out = append(out, t.target(wt))
	}
	return out
}

// target joins wt with its stats; the caller holds mu.
func (t *Tracker) target(wt Worktree) Target {
	tg := Target{Worktree: wt}
	if s, ok := t.stats[wt.ID]; ok {
		tg.Stat, tg.Updated, tg.Err = s.Stat, s.Updated, s.Err
	}
	return tg
}

// Refresh recomputes id's diff now and publishes DiffUpdated.
func (t *Tracker) Refresh(ctx context.Context, id domain.WorktreeID) error {
	wt, err := t.resolve(ctx, id)
	if err != nil {
		return err
	}
	stat, err := t.compute(ctx, wt)
	now := t.opts.Clock.Now()
	t.mu.Lock()
	if wt.ID == WorkspaceID {
		t.space = &wt
	}
	t.stats[id] = &Target{Worktree: wt, Stat: stat, Updated: now, Err: err}
	t.mu.Unlock()
	if err != nil {
		return err
	}
	t.opts.Events.Publish(domain.DiffUpdated{
		Meta: domain.Meta{At: now, Session: wt.Session, Agent: wt.Owner}, Worktree: id, Stat: stat,
	})
	return nil
}

// resolve finds the checkout id names. The workspace's base is its
// current HEAD, which moves as the user commits.
func (t *Tracker) resolve(ctx context.Context, id domain.WorktreeID) (Worktree, error) {
	if id != WorkspaceID {
		for _, wt := range t.opts.Trees.List() {
			if wt.ID == id {
				return wt, nil
			}
		}
		return Worktree{}, fmt.Errorf("%w: %s", ErrUnknown, id)
	}
	top, err := t.opts.Trees.Repo(ctx)
	if err != nil {
		return Worktree{}, err
	}
	head, err := t.git.line(ctx, top, "rev-parse", "--verify", "--quiet", headRef)
	if err != nil {
		return Worktree{}, err
	}
	branch, _ := t.git.line(ctx, top, "rev-parse", "--abbrev-ref", headRef)
	return Worktree{ID: WorkspaceID, Branch: branch, Base: head, BaseRef: headRef, Path: top, Status: domain.WorktreeActive}, nil
}

// diffFlags keep the user's git configuration from changing the output.
var diffFlags = []string{"diff", "--no-color", "--no-ext-diff", "--no-textconv", "-M"}

// compute diffs wt's working tree, untracked files included, against
// its base.
func (t *Tracker) compute(ctx context.Context, wt Worktree) (domain.DiffStat, error) {
	out, err := t.git.run(ctx, wt.Path, append(slices.Clone(diffFlags), "--raw", "--numstat", "-z", wt.Base)...)
	if err != nil {
		return domain.DiffStat{}, err
	}
	files := parseStat(out)
	for i := range files {
		if files[i].Change != domain.FileDeleted && t.tooLarge(wt.Path, files[i].Path) {
			files[i].Large = true
		}
	}
	untracked, err := t.git.run(ctx, wt.Path, "ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return domain.DiffStat{}, err
	}
	for rel := range strings.SplitSeq(strings.TrimRight(untracked, "\x00"), "\x00") {
		if rel == "" {
			continue
		}
		f, err := t.untracked(ctx, wt.Path, rel)
		if err != nil {
			return domain.DiffStat{}, err
		}
		files = append(files, f)
	}
	slices.SortFunc(files, func(a, b domain.FileStat) int { return cmp.Compare(a.Path, b.Path) })
	stat := domain.DiffStat{Base: wt.Base, Files: files}
	for _, f := range files {
		stat.Added += f.Added
		stat.Deleted += f.Deleted
	}
	return stat, nil
}

func (t *Tracker) tooLarge(root, rel string) bool {
	info, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel)))
	return err == nil && info.Size() > int64(t.opts.Config.DiffMaxSize)
}

// untracked summarises a file git does not know yet.
func (t *Tracker) untracked(ctx context.Context, root, rel string) (domain.FileStat, error) {
	f := domain.FileStat{Path: rel, Change: domain.FileAdded, Untracked: true}
	data, large, err := t.read(ctx, root, rel)
	switch {
	case err != nil:
		return f, err
	case large:
		f.Large = true
	case isBinary(data):
		f.Binary = true
	default:
		f.Added = lineCount(data)
	}
	return f, nil
}

// read reads a file under root, holding an FS slot, unless it is over
// the size limit.
func (t *Tracker) read(ctx context.Context, root, rel string) (data []byte, large bool, err error) {
	release, err := t.opts.Slots.Acquire(ctx, governor.ClassFS, 1)
	if err != nil {
		return nil, false, err
	}
	defer release()
	// The path comes from git; a root keeps it inside the checkout.
	dir, err := os.OpenRoot(root)
	if err != nil {
		return nil, false, fmt.Errorf("worktree: %w", err)
	}
	defer dir.Close()
	f, err := dir.Open(filepath.FromSlash(rel))
	if err != nil {
		return nil, false, fmt.Errorf("worktree: %w", err)
	}
	defer f.Close()
	limit := int64(t.opts.Config.DiffMaxSize)
	data, err = io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, false, fmt.Errorf("worktree: %w", err)
	}
	if int64(len(data)) > limit {
		return nil, true, nil
	}
	return data, false, nil
}

// Diff returns one changed file's full diff against id's base, as of
// the latest refresh. Binary and large files come back summarised,
// without hunks.
func (t *Tracker) Diff(ctx context.Context, id domain.WorktreeID, path string) (domain.FileDiff, error) {
	t.mu.Lock()
	s, ok := t.stats[id]
	var tg Target
	if ok {
		tg = *s
	}
	t.mu.Unlock()
	if !ok {
		return domain.FileDiff{}, fmt.Errorf("%w: %s", ErrUnknown, id)
	}
	i := slices.IndexFunc(tg.Stat.Files, func(f domain.FileStat) bool { return f.Path == path })
	if i < 0 {
		return domain.FileDiff{}, fmt.Errorf("%w: %s", ErrNoFile, path)
	}
	fd := domain.FileDiff{FileStat: tg.Stat.Files[i]}
	if fd.Binary || fd.Large {
		return fd, nil
	}
	if fd.Untracked {
		data, large, err := t.read(ctx, tg.Path, path)
		if err != nil {
			return fd, err
		}
		fd.Large = large
		fd.Hunks = addedHunk(data)
		return fd, nil
	}
	args := append(slices.Clone(diffFlags), tg.Stat.Base, "--", path)
	if fd.OldPath != "" {
		args = append(args, fd.OldPath)
	}
	out, cut, err := t.git.capped(ctx, tg.Path, int64(t.opts.Config.DiffMaxSize), args...)
	if err != nil {
		return fd, err
	}
	if cut {
		fd.Large = true
		return fd, nil
	}
	hunks, binary := parseHunks(out)
	fd.Hunks, fd.Binary = hunks, fd.Binary || binary
	return fd, nil
}
