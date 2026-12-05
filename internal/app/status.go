package app

import (
	"context"
	"path/filepath"
	"slices"

	"github.com/captainyugi00/wandersim-cli/internal/commands"
	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/procs"
	"github.com/captainyugi00/wandersim-cli/internal/mw/roster"
	"github.com/captainyugi00/wandersim-cli/internal/mw/upstream"
	"github.com/captainyugi00/wandersim-cli/internal/mw/worktree"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
	"github.com/captainyugi00/wandersim-cli/internal/tui"
)

// traced is /status's host: the effective configuration as it was
// loaded, with where each setting came from.
type traced []config.Traced

// Settings implements commands.StatusHost.
func (t traced) Settings() []config.Traced { return t }

// gatedStatus is /status's host with the account gate's live state.
type gatedStatus struct {
	traced
	gate *upstream.Gate
}

// Gate implements commands.GateHost.
func (s gatedStatus) Gate() commands.GateState {
	g := s.gate.State()
	return commands.GateState{Limit: g.Limit, Max: g.Max, InFlight: g.InFlight, Waiting: g.Waiting}
}

// backend reports which provider answers and the API key it uses.
type backend interface {
	Backend() tui.Backend
	Key() domain.APIKey
}

// apiBackend reads the provider mode and the key source the provider
// switch uses, so the bar names the provider the next call goes to.
type apiBackend struct {
	mode domain.ProviderMode
	keys ports.KeySource
}

// Backend implements backend: the mode alone decides, as it does for
// the switch; there is no fallback to show.
func (b apiBackend) Backend() tui.Backend {
	switch b.mode {
	case domain.ProviderMock:
		return tui.BackendMock
	case domain.ProviderWandersim:
		return tui.BackendAPI
	default:
		return tui.BackendAPI
	}
}

// Key implements backend; the key only ever prints redacted.
func (b apiBackend) Key() domain.APIKey {
	key, err := b.keys.APIKey(context.Background())
	if err != nil {
		return ""
	}
	return key
}

// statusFacts fills the status bar's view of the workspace and of what
// runs: workspace and branch, and live swarm and agent counts.
type statusFacts struct {
	workspace string
	trees     *agentTrees
	roster    *roster.Roster
	procs     *procs.Registry
	backend   backend
	asks      []domain.ToolEffect
	theme     func() string
}

func (f statusFacts) fill(in *tui.Info) {
	in.Backend, in.Key = f.backend.Backend(), f.backend.Key()
	in.Asks = slices.Clone(f.asks)
	if in.Asks == nil {
		in.Asks = []domain.ToolEffect{}
	}
	in.Theme = f.theme()
	in.Workspace = filepath.Base(f.workspace)
	in.Branch = f.branch()
	in.Swarms, in.Agents, in.Commands = f.running()
}

// branch is the workspace's branch from the diff tracker, which runs no
// git to answer.
func (f statusFacts) branch() string {
	if f.trees == nil {
		return ""
	}
	for _, t := range f.trees.diffs.Targets() {
		if t.ID == worktree.WorkspaceID {
			return t.Branch
		}
	}
	return ""
}

// running counts the swarm runs still going and their active agents,
// and the commands the agents are running.
func (f statusFacts) running() (swarms, agents, cmds int) {
	if f.procs != nil {
		cmds = f.procs.Running()
	}
	if f.roster == nil {
		return swarms, agents, cmds
	}
	for _, r := range f.roster.Runs() {
		if !r.Status.Terminal() {
			swarms++
			agents += r.Active
		}
	}
	return swarms, agents, cmds
}
