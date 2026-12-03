package obscura

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"

	"github.com/captainyugi00/wandersim-cli/internal/adapters/proc"
)

// stderrTail bounds how much of obscura's stderr is kept for errors.
const stderrTail = 4 << 10

// errExited is the exit reason of a process that exited cleanly.
var errExited = errors.New("obscura exited")

// execStarter runs real processes.
type execStarter struct{}

// Start implements Starter.
func (execStarter) Start(life context.Context, c Command) (Process, error) {
	cmd := exec.CommandContext(life, c.Path, c.Args...) //nolint:gosec // the binary is the user's obscura, from config or PATH
	cmd.Env = append(os.Environ(), c.Env...)
	keepWithParent(cmd)
	p := &process{cmd: cmd, stderr: proc.NewTail(stderrTail), done: make(chan struct{})}
	cmd.Stderr = p.stderr
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	go p.wait()
	return p, nil
}

// process is one running obscura.
type process struct {
	cmd    *exec.Cmd
	stderr *proc.Tail
	done   chan struct{}
	err    error // set before done closes
}

// wait reaps the process; it is the only goroutine a process owns.
func (p *process) wait() {
	err := p.cmd.Wait()
	if err == nil {
		err = errExited
	}
	p.err = fmt.Errorf("%w%s", err, p.stderr.Suffix())
	close(p.done)
}

// Done implements Process.
func (p *process) Done() <-chan struct{} { return p.done }

// Err implements Process.
func (p *process) Err() error { return p.err }

// Kill implements Process.
func (p *process) Kill() {
	if p.cmd.Process != nil {
		_ = p.cmd.Process.Kill()
	}
}
