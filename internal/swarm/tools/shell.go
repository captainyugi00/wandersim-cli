package tools

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/governor"
	"github.com/captainyugi00/wandersim-cli/internal/mw/procs"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/chat"
)

// Slots is the slice of the governor the shell tool needs.
type Slots interface {
	Acquire(ctx context.Context, c governor.Class, n int64) (governor.Release, error)
}

// Errors.
var (
	// ErrTimedOut is returned when a command outlives its timeout.
	ErrTimedOut = errors.New("command timed out")
	// ErrStopped is returned when the user stopped the command.
	ErrStopped = errors.New("command stopped by the user")
)

// noExit is the exit status of a command that has none: it did not
// start, or a signal ended it.
const noExit = -1

// waitDelay bounds how long output pipes may stay open after the
// process is killed, so a stray grandchild cannot hold the tool.
const waitDelay = time.Second

// shellName is the shell tool's name.
const shellName domain.ToolName = "shell"

// noOutput is what the model reads for a command that wrote nothing.
const noOutput = "(no output)"

// Shell returns the shell tool, running commands in dir through host's
// shell. Each command holds a CPU slot while it runs, and is registered
// with procs, when set, so the shell can show it and the user can stop
// it. Its output streams into the running turn as it comes, and its
// result says which output went to stderr and how it exited. Its
// description names the shell, so the model writes commands in the
// right syntax.
func Shell(dir string, slots Slots, cfg config.Tools, procs *procs.Registry, host Host) Tool {
	return shellTool{shell: shell{dir: dir, slots: slots, cfg: cfg, argv: host.Argv, procs: procs}, host: host}
}

// describe fills the catalogue's description, whose verbs are the
// shell's command line, then its family's name.
func (h Host) describe(catalogue string) string {
	return fmt.Sprintf(catalogue, h.Line(), h.Family.Name)
}

type shellTool struct {
	shell
	host Host
}

func (shellTool) Name() domain.ToolName { return shellName }

func (t shellTool) Run(ctx context.Context, c Call) (string, error) {
	out, _, err := t.RunOutput(ctx, c)
	return out, err
}

// RunOutput implements outputTool.
func (t shellTool) RunOutput(ctx context.Context, c Call) (string, *domain.CommandOutput, error) {
	var args shellArgs
	if err := decode(c.Args, &args); err != nil {
		return "", nil, err
	}
	return t.run(ctx, c, args)
}

func (t shellTool) describe(catalogue string) string { return t.host.describe(catalogue) }

type shell struct {
	dir   string
	slots Slots
	cfg   config.Tools
	argv  []string
	procs *procs.Registry
}

type shellArgs struct {
	Command        string `json:"command"`
	TimeoutSeconds int    `json:"timeout_seconds"`
}

func (s shell) run(ctx context.Context, c Call, a shellArgs) (string, *domain.CommandOutput, error) {
	if strings.TrimSpace(a.Command) == "" {
		return "", nil, fmt.Errorf("%w: command is empty", ErrBadArgs)
	}
	timeout := s.cfg.ShellTimeout.Std()
	if t := time.Duration(a.TimeoutSeconds) * time.Second; t > 0 && t < timeout {
		timeout = t
	}
	release, err := s.slots.Acquire(ctx, governor.ClassCPU, 1)
	if err != nil {
		return "", nil, err
	}
	defer release()
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	argv := append(append([]string(nil), s.argv[1:]...), a.Command)
	cmd := exec.CommandContext(ctx, s.argv[0], argv...) //nolint:gosec // running the model's command is this tool's purpose, behind the permission gate
	cmd.Dir = s.dir
	cmd.WaitDelay = waitDelay
	out := &capped{limit: int(s.cfg.ShellMaxOutput)}
	stdout, stderr := out.stream(false), out.stream(true)
	cmd.Stdout, cmd.Stderr = stdout, stderr
	var stopped atomic.Bool
	if s.procs != nil {
		h := s.procs.StartCall(c.Agent, c.ID, a.Command, s.dir, func() {
			stopped.Store(true)
			cancel()
		})
		cmd.Stdout, cmd.Stderr = io.MultiWriter(stdout, h), io.MultiWriter(stderr, h)
		defer func() { h.Finish(exitCode(cmd, err), ctx.Err() != nil) }()
	}
	err = s.exec(ctx, cmd, out, c.ID)
	text, spans := out.output()
	detail := &domain.CommandOutput{Len: len(text), Stderr: spans, Exit: exitCode(cmd, err)}
	text += out.note()
	switch {
	case stopped.Load():
		return text, detail, ErrStopped
	case ctx.Err() != nil && errors.Is(ctx.Err(), context.DeadlineExceeded):
		return text, detail, fmt.Errorf("%w after %s", ErrTimedOut, timeout)
	case err != nil:
		return text, detail, err
	}
	if text == "" {
		text = noOutput
	}
	return text, detail, nil
}

// exec runs cmd, showing its new output in the running turn every
// tools.shell_stream until it exits. It shows from this goroutine, the
// tool's, as chat.Show requires; one more waits for the command.
func (s shell) exec(ctx context.Context, cmd *exec.Cmd, out *capped, call domain.ToolCallID) error {
	if err := cmd.Start(); err != nil {
		return err
	}
	waited := make(chan error, 1)
	go func() { waited <- cmd.Wait() }()
	f := follower{show: chat.Show(ctx), call: call, live: true}
	tick := time.NewTicker(s.cfg.ShellStream.Std())
	defer tick.Stop()
	for {
		select {
		case err := <-waited:
			f.flush(out)
			return err
		case <-tick.C:
			f.flush(out)
		}
	}
}

// follower shows a command's output in its turn as it grows.
type follower struct {
	show func(domain.Chunk) bool
	call domain.ToolCallID
	// sent is how much of the output was shown; live is false once
	// the turn stopped taking chunks.
	sent int
	live bool
}

// flush shows the output written since the last flush, one chunk per
// run of one stream.
func (f *follower) flush(out *capped) {
	if !f.live {
		return
	}
	parts, sent := out.since(f.sent)
	f.sent = sent
	for _, p := range parts {
		if f.live = f.show(domain.ToolOutputChunk{Call: f.call, Text: p.text, Stderr: p.stderr}); !f.live {
			return
		}
	}
}

// capped keeps the first limit bytes written to either stream, marking
// stderr's, and counts the rest.
type capped struct {
	mu      sync.Mutex
	buf     strings.Builder
	stderr  []domain.Span
	limit   int
	dropped int
}

// stream is the writer of one stream into c.
func (c *capped) stream(stderr bool) io.Writer { return streamWriter{c: c, stderr: stderr} }

type streamWriter struct {
	c      *capped
	stderr bool
}

func (w streamWriter) Write(p []byte) (int, error) {
	c := w.c
	c.mu.Lock()
	defer c.mu.Unlock()
	from := c.buf.Len()
	keep := min(len(p), c.limit-from)
	c.buf.Write(p[:keep])
	c.dropped += len(p) - keep
	if w.stderr && keep > 0 {
		if n := len(c.stderr); n > 0 && c.stderr[n-1].To == from {
			c.stderr[n-1].To += keep
		} else {
			c.stderr = append(c.stderr, domain.Span{From: from, To: from + keep})
		}
	}
	return len(p), nil
}

// Write keeps p as stdout.
func (c *capped) Write(p []byte) (int, error) { return c.stream(false).Write(p) }

// String is what was kept, then the note of what was dropped.
func (c *capped) String() string {
	text, _ := c.output()
	return text + c.note()
}

// exitCode is the command's exit status once it ran, or noExit.
func exitCode(cmd *exec.Cmd, err error) int {
	if cmd.ProcessState == nil {
		return noExit
	}
	if code := cmd.ProcessState.ExitCode(); code >= 0 || err == nil {
		return code
	}
	return noExit
}

// output is what was kept, and where stderr's part of it is.
func (c *capped) output() (string, []domain.Span) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.buf.String(), append([]domain.Span(nil), c.stderr...)
}

// note says how much output was dropped, if any.
func (c *capped) note() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.dropped > 0 {
		return fmt.Sprintf("\n(%d more bytes of output dropped)", c.dropped)
	}
	return ""
}

// part is a run of output from one stream.
type part struct {
	text   string
	stderr bool
}

// since splits the output kept after byte from into runs of one
// stream, and returns where it ends.
func (c *capped) since(from int) ([]part, int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	text := c.buf.String()
	end := len(text)
	var out []part
	add := func(to int, stderr bool) {
		if to > from {
			out = append(out, part{text: text[from:to], stderr: stderr})
			from = to
		}
	}
	for _, sp := range c.stderr {
		if sp.To <= from {
			continue
		}
		add(sp.From, false)
		add(sp.To, true)
	}
	add(end, false)
	return out, end
}
