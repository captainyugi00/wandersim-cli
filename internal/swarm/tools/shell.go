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

// Shell returns the shell tool, running commands in dir through host's
// shell. Each command holds a CPU slot while it runs, and is registered
// with procs, when set, so the shell can show it and the user can stop
// it. Its description names the shell, so the model writes commands in
// the right syntax.
func Shell(dir string, slots Slots, cfg config.Tools, procs *procs.Registry, host Host) Tool {
	s := shell{dir: dir, slots: slots, cfg: cfg, argv: host.Argv, procs: procs}
	return described{Tool: tool[shellArgs]{"shell", s.run}, describe: host.describe}
}

// describe fills the catalogue's description, whose verbs are the
// shell's command line, then its family's name.
func (h Host) describe(catalogue string) string {
	return fmt.Sprintf(catalogue, h.Line(), h.Family.Name)
}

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

func (s shell) run(ctx context.Context, agent domain.AgentID, a shellArgs) (string, error) {
	if strings.TrimSpace(a.Command) == "" {
		return "", fmt.Errorf("%w: command is empty", ErrBadArgs)
	}
	timeout := s.cfg.ShellTimeout.Std()
	if t := time.Duration(a.TimeoutSeconds) * time.Second; t > 0 && t < timeout {
		timeout = t
	}
	release, err := s.slots.Acquire(ctx, governor.ClassCPU, 1)
	if err != nil {
		return "", err
	}
	defer release()
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	argv := append(append([]string(nil), s.argv[1:]...), a.Command)
	cmd := exec.CommandContext(ctx, s.argv[0], argv...) //nolint:gosec // running the model's command is this tool's purpose, behind the permission gate
	cmd.Dir = s.dir
	cmd.WaitDelay = waitDelay
	out := &capped{limit: int(s.cfg.ShellMaxOutput)}
	cmd.Stdout, cmd.Stderr = out, out
	var stopped atomic.Bool
	if s.procs != nil {
		h := s.procs.Start(agent, a.Command, s.dir, func() {
			stopped.Store(true)
			cancel()
		})
		tee := io.MultiWriter(out, h)
		cmd.Stdout, cmd.Stderr = tee, tee
		defer func() { h.Finish(exitCode(cmd, err), ctx.Err() != nil) }()
	}
	err = cmd.Run()
	text := out.String()
	switch {
	case stopped.Load():
		return text, ErrStopped
	case ctx.Err() != nil && errors.Is(ctx.Err(), context.DeadlineExceeded):
		return text, fmt.Errorf("%w after %s", ErrTimedOut, timeout)
	case err != nil:
		return text, err
	}
	if text == "" {
		text = "(no output)"
	}
	return text, nil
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

// capped keeps the first limit bytes written and counts the rest.
type capped struct {
	mu      sync.Mutex
	buf     strings.Builder
	limit   int
	dropped int
}

func (c *capped) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	keep := min(len(p), c.limit-c.buf.Len())
	c.buf.Write(p[:keep])
	c.dropped += len(p) - keep
	return len(p), nil
}

func (c *capped) String() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.dropped > 0 {
		return c.buf.String() + fmt.Sprintf("\n(%d more bytes of output dropped)", c.dropped)
	}
	return c.buf.String()
}
