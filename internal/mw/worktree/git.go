package worktree

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/mw/governor"
)

// ErrGit wraps every failed git command.
var ErrGit = errors.New("worktree: git")

// waitDelay is how long a killed git process gets to release its pipes.
const waitDelay = time.Second

// gitEnv keeps git from prompting or taking optional locks the user's
// own git commands would then wait for.
var gitEnv = []string{"GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0"}

// runner runs git commands, each holding a CPU slot, counted as an open
// handle and bounded by a timeout.
type runner struct {
	bin     string
	timeout time.Duration
	slots   Slots
	handles func() func()
}

func newRunner(cfg config.Worktree, slots Slots, handles func() func()) runner {
	return runner{bin: cfg.Git, timeout: cfg.GitTimeout.Std(), slots: slots, handles: handles}
}

// run runs git in dir and returns its standard output.
func (r runner) run(ctx context.Context, dir string, args ...string) (string, error) {
	out, _, err := r.capped(ctx, dir, 0, args...)
	return out, err
}

// capped runs git in dir, keeping at most limit bytes of its output
// (all of it when limit is 0); cut reports that output was dropped.
func (r runner) capped(ctx context.Context, dir string, limit int64, args ...string) (out string, cut bool, err error) {
	release, err := r.slots.Acquire(ctx, governor.ClassCPU, 1)
	if err != nil {
		return "", false, err
	}
	defer release()
	if r.handles != nil {
		defer r.handles()()
	}
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, r.bin, append([]string{"-C", dir}, args...)...) //nolint:gosec // the git binary comes from the user's config
	cmd.Env = append(os.Environ(), gitEnv...)
	cmd.WaitDelay = waitDelay
	stdout := &limited{limit: limit}
	var stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = stdout, &stderr
	if err := cmd.Run(); err != nil {
		return stdout.buf.String(), stdout.cut, fmt.Errorf("%w %s: %w: %s", ErrGit, args[0], err, strings.TrimSpace(stderr.String()))
	}
	return stdout.buf.String(), stdout.cut, nil
}

// limited keeps the first limit bytes written to it, or all with limit
// 0, and notes whether it dropped any.
type limited struct {
	buf   bytes.Buffer
	limit int64
	cut   bool
}

func (l *limited) Write(p []byte) (int, error) {
	keep := int64(len(p))
	if l.limit > 0 {
		keep = max(0, min(keep, l.limit-int64(l.buf.Len())))
	}
	l.buf.Write(p[:keep])
	l.cut = l.cut || keep < int64(len(p))
	return len(p), nil
}

// line runs git and returns its output's first line, trimmed.
func (r runner) line(ctx context.Context, dir string, args ...string) (string, error) {
	out, err := r.run(ctx, dir, args...)
	first, _, _ := strings.Cut(out, "\n")
	return strings.TrimSpace(first), err
}
