package verify

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/plan"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/tools"
)

// Built-in verifier names that are not configured commands.
const (
	FileExistsName plan.VerifierName = "file-exists"
	DiffScopeName  plan.VerifierName = "diff-scope"
)

// Runner runs a shell command for agent in dir (the shared workspace
// when empty) and returns its output; an error means the command failed.
type Runner interface {
	Run(ctx context.Context, agent domain.AgentID, dir, command string) (string, error)
}

// ShellRunner runs commands through the shell tool shell returns for a
// directory; the tool holds a CPU slot from the governor while a
// command runs.
func ShellRunner(shell func(dir string) tools.Tool) Runner { return shellRunner{shell} }

type shellRunner struct{ shell func(dir string) tools.Tool }

func (s shellRunner) Run(ctx context.Context, agent domain.AgentID, dir, command string) (string, error) {
	args, err := json.Marshal(struct {
		Command string `json:"command"`
	}{command})
	if err != nil {
		return "", err
	}
	return s.shell(dir).Run(ctx, tools.Call{Agent: agent, Args: args})
}

// Commands returns a command verifier per entry of commands (verifier
// name to shell command, from config swarm.verify), in name order.
func Commands(commands map[string]string, r Runner) []Verifier {
	out := make([]Verifier, 0, len(commands))
	for _, name := range slices.Sorted(maps.Keys(commands)) {
		out = append(out, command{name: plan.VerifierName(name), cmd: commands[name], run: r})
	}
	return out
}

// command passes when its shell command exits 0. Arguments, if any,
// replace the configured command (a step can narrow "go test ./..." to
// its own package).
type command struct {
	name plan.VerifierName
	cmd  string
	run  Runner
}

func (c command) Name() plan.VerifierName { return c.name }

func (c command) Verify(ctx context.Context, t Target, args []string) Verdict {
	cmd := c.cmd
	if len(args) > 0 {
		cmd = strings.Join(args, " ")
	}
	out, err := c.run.Run(ctx, t.Agent, t.Dir, cmd)
	if err != nil {
		return Verdict{Detail: strings.TrimSpace(out + "\n" + err.Error())}
	}
	return Verdict{Passed: true}
}

// Stater describes workspace paths; the file broker implements it.
type Stater interface {
	Stat(rel string) (fs.FileInfo, error)
}

// FileExists passes when every path in its arguments exists, in the
// target's checkout or else in ws.
func FileExists(ws Stater) Verifier { return fileExists{ws} }

type fileExists struct{ ws Stater }

func (fileExists) Name() plan.VerifierName { return FileExistsName }

func (f fileExists) Verify(_ context.Context, t Target, args []string) Verdict {
	stat := f.ws.Stat
	if t.Dir != "" {
		// fs.Stat on a DirFS rejects paths that leave the checkout.
		dir := os.DirFS(t.Dir)
		stat = func(p string) (fs.FileInfo, error) { return fs.Stat(dir, p) }
	}
	var missing []string
	for _, p := range args {
		if _, err := stat(p); err != nil {
			missing = append(missing, p)
		}
	}
	if len(missing) > 0 {
		return Verdict{Detail: fmt.Sprintf("%v: %s", ErrMissing, strings.Join(missing, ", "))}
	}
	return Verdict{Passed: true}
}

// DiffScope passes when every path the agent changed matches the step's
// scope or one of the check's arguments (globs; "**" crosses
// directories). With neither, the step is unbounded and passes.
func DiffScope() Verifier { return diffScope{} }

type diffScope struct{}

func (diffScope) Name() plan.VerifierName { return DiffScopeName }

func (diffScope) Verify(_ context.Context, t Target, args []string) Verdict {
	allowed := append(slices.Clone(t.Step.Scope), args...)
	if len(allowed) == 0 {
		return Verdict{Passed: true}
	}
	var outside []string
	for _, p := range t.Changed {
		if !slices.ContainsFunc(allowed, func(g string) bool { return tools.MatchGlob(g, p) }) {
			outside = append(outside, p)
		}
	}
	if len(outside) > 0 {
		return Verdict{Detail: fmt.Sprintf("%v %s: %s", ErrOutside, strings.Join(allowed, ", "), strings.Join(outside, ", "))}
	}
	return Verdict{Passed: true}
}
