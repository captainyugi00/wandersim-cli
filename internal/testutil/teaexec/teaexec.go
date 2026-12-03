// Package teaexec runs a Bubble Tea model's commands in tests the way the
// real program does: each command in its own goroutine, every Update on
// the test's goroutine. Commands that block on each other (a stream
// waiting for an answer that another command delivers) then behave as
// they do in the shell.
package teaexec

import (
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

// timeout bounds every wait; a stuck model fails the test instead of
// hanging the suite.
const timeout = 5 * time.Second

// Runner drives one model.
type Runner struct {
	tb      testing.TB
	m       tea.Model
	msgs    chan tea.Msg
	running int
}

// New returns a runner for m. At cleanup it calls stop, which must make
// every command still running return, then collects them, so none
// outlives the test.
func New(tb testing.TB, m tea.Model, stop func()) *Runner {
	r := &Runner{tb: tb, m: m, msgs: make(chan tea.Msg)}
	tb.Cleanup(func() {
		if stop != nil {
			stop()
		}
		r.drain()
	})
	return r
}

func (r *Runner) spawn(cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	r.running++
	go func() { r.msgs <- cmd() }()
}

// Run starts cmd and feeds messages into the model until done reports
// true or no command is left running. A nil done waits for all.
func (r *Runner) Run(cmd tea.Cmd, done func() bool) {
	r.tb.Helper()
	r.spawn(cmd)
	for r.running > 0 && (done == nil || !done()) {
		select {
		case msg := <-r.msgs:
			r.running--
			r.deliver(msg)
		case <-time.After(timeout):
			r.tb.Fatalf("teaexec: stuck with %d commands running", r.running)
		}
	}
}

// Send delivers msg as if it came from the terminal, then runs what follows.
func (r *Runner) Send(msg tea.Msg, done func() bool) {
	r.tb.Helper()
	_, next := r.m.Update(msg)
	r.Run(next, done)
}

func (r *Runner) deliver(msg tea.Msg) {
	switch msg := msg.(type) {
	case nil:
	case tea.BatchMsg:
		for _, c := range msg {
			r.spawn(c)
		}
	default:
		_, next := r.m.Update(msg)
		r.spawn(next)
	}
}

func (r *Runner) drain() {
	for ; r.running > 0; r.running-- {
		select {
		case <-r.msgs:
		case <-time.After(timeout):
			r.tb.Errorf("teaexec: %d commands never finished", r.running)
			return
		}
	}
}
