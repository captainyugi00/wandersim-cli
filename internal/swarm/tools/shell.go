package tools

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/governor"
)

// Slots is the slice of the governor the shell tool needs.
type Slots interface {
	Acquire(ctx context.Context, c governor.Class, n int64) (governor.Release, error)
}

// ErrTimedOut is returned when a command outlives its timeout.
var ErrTimedOut = errors.New("command timed out")

// waitDelay bounds how long output pipes may stay open after the
// process is killed, so a stray grandchild cannot hold the tool.
const waitDelay = time.Second

// Shell returns the shell tool, running commands in dir. Each command
// holds a CPU slot while it runs.
func Shell(dir string, slots Slots, cfg config.Tools) Tool {
	s := shell{dir: dir, slots: slots, cfg: cfg, argv: cfg.ShellFor(runtime.GOOS)}
	return tool[shellArgs]{"shell", s.run}
}

type shell struct {
	dir   string
	slots Slots
	cfg   config.Tools
	argv  []string
}

type shellArgs struct {
	Command        string `json:"command"`
	TimeoutSeconds int    `json:"timeout_seconds"`
}

func (s shell) run(ctx context.Context, _ domain.AgentID, a shellArgs) (string, error) {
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
	err = cmd.Run()
	text := out.String()
	switch {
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
