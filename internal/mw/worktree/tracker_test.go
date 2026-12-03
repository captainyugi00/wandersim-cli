package worktree

import (
	"strings"
	"testing"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/bus"
)

// waitFor is how long a test waits for a refresh; git is slow on some
// CI machines.
const waitFor = 30 * time.Second

// live is a manager and a started tracker over one repository.
type live struct {
	m     *Manager
	tr    *Tracker
	bus   *bus.Bus[domain.Event]
	diffs *bus.Subscription[domain.Event]
	slots *freeSlots
}

func newLive(t *testing.T, repo string, workspace bool) *live {
	t.Helper()
	b := bus.New[domain.Event]()
	t.Cleanup(b.Close)
	cfg := testConfig()
	cfg.DiffDebounce = config.Duration(5 * time.Millisecond)
	cfg.DiffMaxSize = 1 * config.KiB
	slots := &freeSlots{}
	m := New(Options{
		Repo: repo, Dir: t.TempDir(), Session: "s", Config: cfg, Slots: slots, Clock: fixedClock{time.Unix(1, 0)}, Events: b,
	})
	diffs, err := b.Subscribe(64, func(e domain.Event) bool { _, ok := e.(domain.DiffUpdated); return ok })
	if err != nil {
		t.Fatal(err)
	}
	tr := NewTracker(TrackerOptions{
		Trees: m, Events: b, Config: cfg, Buffer: 64, Slots: slots, Clock: fixedClock{time.Unix(2, 0)}, Workspace: workspace,
	})
	if err := tr.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tr.Close)
	return &live{m: m, tr: tr, bus: b, diffs: diffs, slots: slots}
}

// next waits for the next DiffUpdated for id.
func (l *live) next(t *testing.T, id domain.WorktreeID) domain.DiffStat {
	t.Helper()
	deadline := time.After(waitFor)
	for {
		select {
		case e := <-l.diffs.C():
			if d, ok := e.(domain.DiffUpdated); ok && d.Worktree == id {
				return d.Stat
			}
		case <-deadline:
			t.Fatalf("no diff update for %s", id)
		}
	}
}

// wrote reports a write by agent, as the file broker does.
func (l *live) wrote(agent domain.AgentID, path string) {
	l.bus.Publish(domain.FileWritten{Meta: domain.Meta{Agent: agent}, Path: path})
}

func fileByPath(stat domain.DiffStat, path string) (domain.FileStat, bool) {
	for _, f := range stat.Files {
		if f.Path == path {
			return f, true
		}
	}
	return domain.FileStat{}, false
}

func TestTrackerFollowsWrites(t *testing.T) {
	repo := newRepo(t)
	writeFile(t, repo, "old.txt", "one\ntwo\nthree\n")
	git(t, repo, "add", ".")
	git(t, repo, "commit", "-q", "-m", "more")
	l := newLive(t, repo, false)
	wt, err := l.m.Create(t.Context(), "coder", "")
	if err != nil {
		t.Fatal(err)
	}
	if stat := l.next(t, wt.ID); len(stat.Files) != 0 {
		t.Fatalf("fresh worktree has changes: %+v", stat)
	}

	writeFile(t, wt.Path, "README.md", "# fixture\nmore\n")
	writeFile(t, wt.Path, "new.go", "package x\n\nfunc X() {}\n")
	writeFile(t, wt.Path, "blob.bin", "a\x00b")
	writeFile(t, wt.Path, "big.txt", strings.Repeat("x\n", 1024))
	git(t, wt.Path, "mv", "old.txt", "renamed.txt")
	l.wrote("coder", "README.md")
	stat := l.next(t, wt.ID)

	if f, ok := fileByPath(stat, "README.md"); !ok || f.Change != domain.FileModified || f.Added != 1 || f.Deleted != 0 {
		t.Fatalf("README.md: %+v", f)
	}
	if f, ok := fileByPath(stat, "new.go"); !ok || !f.Untracked || f.Added != 3 {
		t.Fatalf("new.go: %+v", f)
	}
	if f, ok := fileByPath(stat, "blob.bin"); !ok || !f.Binary {
		t.Fatalf("binary file must be summarised: %+v", f)
	}
	if f, ok := fileByPath(stat, "big.txt"); !ok || !f.Large {
		t.Fatalf("large file must be summarised: %+v", f)
	}
	if f, ok := fileByPath(stat, "renamed.txt"); !ok || f.Change != domain.FileRenamed || f.OldPath != "old.txt" {
		t.Fatalf("rename: %+v", stat.Files)
	}
	if stat.Added < 4 {
		t.Fatalf("totals %+v", stat)
	}

	fd, err := l.tr.Diff(t.Context(), wt.ID, "README.md")
	if err != nil {
		t.Fatal(err)
	}
	if len(fd.Hunks) != 1 {
		t.Fatalf("hunks %+v", fd.Hunks)
	}
	last := fd.Hunks[0].Lines[len(fd.Hunks[0].Lines)-1]
	if last.Kind != domain.LineAdded || last.Text != "more" || last.New != 2 || last.Old != 0 {
		t.Fatalf("last line %+v", last)
	}
	if fd, err := l.tr.Diff(t.Context(), wt.ID, "new.go"); err != nil || len(fd.Hunks) != 1 || fd.Hunks[0].Lines[2].Text != "func X() {}" {
		t.Fatalf("untracked diff %+v %v", fd, err)
	}
	if fd, err := l.tr.Diff(t.Context(), wt.ID, "blob.bin"); err != nil || len(fd.Hunks) != 0 || !fd.Binary {
		t.Fatalf("binary diff must not render: %+v %v", fd, err)
	}
	if got := l.tr.Targets(); len(got) != 1 || got[0].ID != wt.ID || len(got[0].Stat.Files) != len(stat.Files) {
		t.Fatalf("targets %+v", got)
	}
}

func TestTrackerDoesNotPoll(t *testing.T) {
	repo := newRepo(t)
	l := newLive(t, repo, true)
	l.next(t, WorkspaceID)
	time.Sleep(20 * l.tr.opts.Config.DiffDebounce.Std())
	l.slots.mu.Lock()
	before := l.slots.taken
	l.slots.mu.Unlock()
	time.Sleep(20 * l.tr.opts.Config.DiffDebounce.Std())
	l.slots.mu.Lock()
	after := l.slots.taken
	l.slots.mu.Unlock()
	if after != before {
		t.Fatalf("tracker ran %d git commands with nothing writing", after-before)
	}
}

func TestTrackerWorkspaceAndDebounce(t *testing.T) {
	repo := newRepo(t)
	l := newLive(t, repo, true)
	if stat := l.next(t, WorkspaceID); len(stat.Files) != 0 {
		t.Fatalf("clean workspace: %+v", stat)
	}
	writeFile(t, repo, "README.md", "changed\n")
	// A burst of writes settles into one refresh.
	for range 5 {
		l.wrote("main", "README.md")
	}
	stat := l.next(t, WorkspaceID)
	if f, ok := fileByPath(stat, "README.md"); !ok || f.Added != 1 || f.Deleted != 1 {
		t.Fatalf("workspace stat %+v", stat)
	}
	select {
	case e := <-l.diffs.C():
		t.Fatalf("burst must refresh once, got another %+v", e)
	case <-time.After(20 * l.tr.opts.Config.DiffDebounce.Std()):
	}
	tg := l.tr.Targets()
	if len(tg) != 1 || tg[0].ID != WorkspaceID || tg[0].Branch != "main" || tg[0].Path == "" {
		t.Fatalf("targets %+v", tg)
	}
}

func TestParseStat(t *testing.T) {
	out := ":100644 100644 a b M\x00m.go\x00:000000 100644 0 c A\x00n.go\x00:100644 100644 d e R090\x00o.go\x00p.go\x00:100644 100644 f g M\x00img.png\x00" +
		"2\t1\tm.go\x005\t0\tn.go\x001\t1\t\x00o.go\x00p.go\x00-\t-\timg.png\x00"
	got := parseStat(out)
	want := []domain.FileStat{
		{Path: "m.go", Change: domain.FileModified, Added: 2, Deleted: 1},
		{Path: "n.go", Change: domain.FileAdded, Added: 5},
		{Path: "p.go", OldPath: "o.go", Change: domain.FileRenamed, Added: 1, Deleted: 1},
		{Path: "img.png", Change: domain.FileModified, Binary: true},
	}
	if len(got) != len(want) {
		t.Fatalf("got %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("file %d: got %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestParseHunks(t *testing.T) {
	out := "diff --git a/x b/x\nindex 1..2 100644\n--- a/x\n+++ b/x\n@@ -1,3 +1,3 @@ func main() {\n a\r\n-b\n+B\n c\n\\ No newline at end of file\n@@ -10 +10,2 @@\n z\n+y\n"
	hunks, binary := parseHunks(out)
	if binary || len(hunks) != 2 {
		t.Fatalf("hunks %+v binary %v", hunks, binary)
	}
	h := hunks[0]
	if h.Section != "func main() {" || h.OldStart != 1 || h.NewLines != 3 || len(h.Lines) != 4 {
		t.Fatalf("hunk %+v", h)
	}
	if h.Lines[0].Text != "a" || h.Lines[1].Kind != domain.LineDeleted || h.Lines[1].Old != 2 || h.Lines[2].New != 2 || h.Lines[3].Old != 3 {
		t.Fatalf("lines %+v", h.Lines)
	}
	if hunks[1].OldLines != 1 || hunks[1].Lines[1].New != 11 {
		t.Fatalf("second hunk %+v", hunks[1])
	}
	if _, binary := parseHunks("diff --git a/i b/i\nBinary files a/i and b/i differ\n"); !binary {
		t.Fatal("binary summary not seen")
	}
}
