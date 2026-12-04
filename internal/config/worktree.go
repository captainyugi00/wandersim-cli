package config

import (
	"path/filepath"
	"strings"

	"github.com/captainyugi00/wandersim-cli/internal/enum"
)

// Worktree configures the per-agent git worktrees (mw/worktree).
type Worktree struct {
	// Dir holds every worktree. A relative path is under the state
	// directory; "~" expands to the home directory.
	Dir string `json:"dir"`
	// BranchPrefix starts every agent branch: <prefix>/<session>/<agent>.
	BranchPrefix string `json:"branch_prefix"`
	// Git is the git executable.
	Git string `json:"git"`
	// GitTimeout bounds one git command.
	GitTimeout Duration `json:"git_timeout"`
	// MaxActive caps worktrees alive at once. A swarm queues writing
	// agents for a free one rather than failing. It must exceed
	// swarm.max_runs (and be at least 2): every swarm run keeps one
	// worktree for its merged work while it runs.
	MaxActive int `json:"max_active"`
	// AuthorName and AuthorEmail sign the commits agents' work is
	// merged back with, on the manager's own branches.
	AuthorName  string `json:"author_name"`
	AuthorEmail string `json:"author_email"`
	// Cleanup says what happens to a worktree when its agent finishes
	// and when the CLI exits.
	Cleanup Cleanup `json:"cleanup"`
	// DiffDebounce is how long writes must pause before a worktree's
	// diff is recomputed.
	DiffDebounce Duration `json:"diff_debounce"`
	// DiffMaxSize is the largest file, or file diff, that is rendered;
	// bigger ones are summarised.
	DiffMaxSize ByteSize `json:"diff_max_size"`
}

// Cleanup is a worktree cleanup policy.
type Cleanup uint8

// Cleanup policies.
const (
	// CleanupIfClean removes a worktree that has no changes and no
	// commits beyond its base, and keeps the rest.
	CleanupIfClean Cleanup = iota
	// CleanupAlways removes every worktree. Its branch survives when it
	// has commits that are not merged.
	CleanupAlways
	// CleanupNever keeps every worktree.
	CleanupNever
)

var cleanups = enum.New[Cleanup]("cleanup", "if_clean", "always", "never")

func (c Cleanup) String() string                { return cleanups.Name(c) }
func (c Cleanup) Valid() bool                   { return cleanups.Valid(c) }
func (c Cleanup) MarshalText() ([]byte, error)  { return []byte(c.String()), nil }
func (c *Cleanup) UnmarshalText(b []byte) error { return cleanups.Unmarshal(c, b) }

// ResolveDir returns the worktree root: a relative path is joined to
// stateDir, and a leading "~" expands against home.
func (w Worktree) ResolveDir(home, stateDir string) string { return underState(w.Dir, home, stateDir) }

// underState resolves dir: a relative path is joined to stateDir, "~"
// expands against home, and an absolute path is kept.
func underState(dir, home, stateDir string) string {
	if strings.HasPrefix(dir, homePrefix) || filepath.IsAbs(dir) {
		return State{Dir: dir}.ResolveDir(home)
	}
	return filepath.Join(stateDir, filepath.FromSlash(dir))
}
