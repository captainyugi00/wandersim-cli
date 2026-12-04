package procs

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"go.uber.org/goleak"

	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

type clock struct{ now time.Time }

func (c *clock) Now() time.Time      { return c.now }
func (c *clock) add(d time.Duration) { c.now = c.now.Add(d) }

func newRegistry(c *clock) *Registry {
	o := OptionsFrom(config.Defaults().Processes)
	o.MaxFinished, o.Tail, o.MaxCommand = 2, 8, 12
	o.Now = c.Now
	o.Mask = func(s string) string { return strings.ReplaceAll(s, "hunter2", "•••") }
	return New(o)
}

func TestLifecycle(t *testing.T) {
	c := &clock{now: time.Unix(1000, 0)}
	r := newRegistry(c)
	h := r.Start("a1", "echo hunter2", "/w", nil)
	select {
	case <-r.Changed():
	default:
		t.Fatal("a start signals a change")
	}
	p, ok := r.Get(h.ID())
	if !ok || p.State != domain.ProcessRunning || p.Command != "echo •••" || p.Exit != -1 || p.Agent != "a1" {
		t.Fatalf("started: %+v", p)
	}
	_, _ = h.Write([]byte("0123456789abc"))
	c.add(31 * time.Second)
	if p, _ = r.Get(h.ID()); p.Tail != "6789abc" && p.Tail != "56789abc" {
		t.Fatalf("the newest output stays: %q", p.Tail)
	}
	if !p.Long || p.Stale {
		t.Fatalf("31s with output 31s ago: long, not stale: %+v", p)
	}
	c.add(time.Minute)
	if p, _ = r.Get(h.ID()); !p.Stale {
		t.Fatal("a minute and a half without output is stale")
	}
	h.Beat()
	if p, _ = r.Get(h.ID()); p.Stale {
		t.Fatal("a beat makes it live again")
	}
	if r.Running() != 1 {
		t.Fatal("one running")
	}
	h.Finish(0, false)
	p, _ = r.Get(h.ID())
	if p.State != domain.ProcessDone || p.Exit != 0 || p.Long || p.Stale || p.Elapsed(c.now.Add(time.Hour)) != 91*time.Second {
		t.Fatalf("finished: %+v", p)
	}
	h.Finish(1, false)
	if p, _ = r.Get(h.ID()); p.State != domain.ProcessDone {
		t.Fatal("a second finish changes nothing")
	}
}

func TestStates(t *testing.T) {
	c := &clock{now: time.Unix(0, 0)}
	r := newRegistry(c)
	failed := r.Start("a", "false", "", nil)
	failed.Finish(1, false)
	timedOut := r.Start("a", "sleep", "", nil)
	timedOut.Finish(-1, true)
	for h, want := range map[*Handle]domain.ProcessState{failed: domain.ProcessFailed, timedOut: domain.ProcessKilled} {
		if p, _ := r.Get(h.ID()); p.State != want {
			t.Errorf("%s: %s, want %s", h.ID(), p.State, want)
		}
	}
}

func TestKillOnlyOurs(t *testing.T) {
	r := newRegistry(&clock{})
	killed := 0
	h := r.Start("a", "sleep 100", "", func() { killed++ })
	if err := r.Kill("nope"); !errors.Is(err, ErrUnknown) {
		t.Fatalf("an unknown process is never touched: %v", err)
	}
	if err := r.Kill(h.ID()); err != nil || killed != 1 {
		t.Fatalf("kill: %v, %d", err, killed)
	}
	h.Finish(-1, false)
	if p, _ := r.Get(h.ID()); p.State != domain.ProcessKilled {
		t.Fatalf("a killed process ends killed: %s", p.State)
	}
	if err := r.Kill(h.ID()); !errors.Is(err, ErrEnded) || killed != 1 {
		t.Fatalf("an ended process is not killed again: %v", err)
	}
}

func TestBoundedAndCut(t *testing.T) {
	r := newRegistry(&clock{})
	running := r.Start("a", "a very long command line indeed", "", nil)
	for i := range 5 {
		r.Start("a", fmt.Sprint("job ", i), "", nil).Finish(0, false)
	}
	list := r.List()
	if len(list) != 3 || list[0].ID != running.ID() {
		t.Fatalf("running ones stay, ended ones are capped: %d", len(list))
	}
	if list[1].Command != "job 3" || list[2].Command != "job 4" {
		t.Fatalf("the newest ended stay: %q %q", list[1].Command, list[2].Command)
	}
	if got := list[0].Command; got != "a very long…" {
		t.Fatalf("cut: %q", got)
	}
	// A handle whose process was forgotten writes and finishes quietly.
	gone := &Handle{r: r, id: "gone"}
	if n, err := gone.Write([]byte("x")); n != 1 || err != nil {
		t.Fatal("writes never fail")
	}
	gone.Beat()
	gone.Finish(0, false)
	if r.Version() == 0 {
		t.Fatal("changes count")
	}
}

func TestConcurrent(t *testing.T) {
	r := New(OptionsFrom(config.Defaults().Processes))
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			h := r.Start("a", "x", "", nil)
			_, _ = h.Write([]byte("out"))
			_ = r.List()
			h.Finish(0, false)
		})
	}
	wg.Wait()
	if r.Running() != 0 {
		t.Fatal("all ended")
	}
}
