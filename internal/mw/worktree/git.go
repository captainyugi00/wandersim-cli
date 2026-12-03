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

// run runs git in dir and returns its standard output.
func (r runner) run(ctx context.Context, dir string, args ...string) (string, error) {
	release, err := r.slots.Acquire(ctx, governor.ClassCPU, 1)
	if err != nil {
		return "", err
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
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return stdout.String(), fmt.Errorf("%w %s: %w: %s", ErrGit, args[0], err, strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), nil
}

// line runs git and returns its output's first line, trimmed.
func (r runner) line(ctx context.Context, dir string, args ...string) (string, error) {
	out, err := r.run(ctx, dir, args...)
	first, _, _ := strings.Cut(out, "\n")
	return strings.TrimSpace(first), err
}
