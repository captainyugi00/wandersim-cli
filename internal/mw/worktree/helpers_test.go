package worktree

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"go.uber.org/goleak"

	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/governor"
)

// TestMain keeps the user's git configuration out of test repos and
// names the committer, once, so tests can run in parallel.
func TestMain(m *testing.M) {
	for k, v := range map[string]string{
		// A global config that does not exist reads as empty.
		"GIT_CONFIG_GLOBAL": filepath.Join(os.TempDir(), "wandersim-no-such-gitconfig"), "GIT_CONFIG_NOSYSTEM": "1",
		"GIT_AUTHOR_NAME": "test", "GIT_AUTHOR_EMAIL": "test@example.com",
		"GIT_COMMITTER_NAME": "test", "GIT_COMMITTER_EMAIL": "test@example.com",
	} {
		_ = os.Setenv(k, v)
	}
	goleak.VerifyTestMain(m)
}

// freeSlots grants every request at once and counts them.
type freeSlots struct {
	mu    sync.Mutex
	taken int
}

func (s *freeSlots) Acquire(context.Context, governor.Class, int64) (governor.Release, error) {
	s.mu.Lock()
	s.taken++
	s.mu.Unlock()
	return func() {}, nil
}

// events records published events.
type events struct {
	mu  sync.Mutex
	all []domain.Event
}

func (e *events) Publish(ev domain.Event) int {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.all = append(e.all, ev)
	return 1
}

func (e *events) list() []domain.Event {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]domain.Event(nil), e.all...)
}

type fixedClock struct{ t time.Time }

func (c fixedClock) Now() time.Time { return c.t }

// isolateGit runs the test in parallel, skipping it when git is not
// installed.
func isolateGit(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	t.Parallel()
}

// git runs a git command in dir for a test.
func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.CommandContext(t.Context(), "git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return string(out)
}

// writeFile writes content to dir/rel.
func writeFile(t *testing.T, dir, rel, content string) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// newRepo makes a repository with one commit holding README.md.
func newRepo(t *testing.T) string {
	t.Helper()
	isolateGit(t)
	dir := t.TempDir()
	git(t, dir, "init", "-q", "-b", "main")
	writeFile(t, dir, "README.md", "# fixture\n")
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-q", "-m", "init")
	return dir
}

func testConfig() config.Worktree {
	c := config.Defaults().Worktree
	c.MaxActive = 3
	return c
}

// newManager makes a manager for repo with its own worktree root.
func newManager(t *testing.T, repo string, session domain.SessionID, cfg config.Worktree) (*Manager, *events) {
	t.Helper()
	ev := &events{}
	m := New(Options{
		Repo: repo, Dir: t.TempDir(), Session: session, Config: cfg,
		Slots: &freeSlots{}, Clock: fixedClock{time.Unix(0, 0)}, Events: ev,
	})
	return m, ev
}
