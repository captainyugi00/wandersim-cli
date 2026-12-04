package app

import (
	"path/filepath"
	"slices"

	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/roster"
	"github.com/captainyugi00/wandersim-cli/internal/mw/worktree"
	"github.com/captainyugi00/wandersim-cli/internal/tui"
)

// traced is /status's host: the effective configuration as it was
// loaded, with where each setting came from.
type traced []config.Traced

// Settings implements commands.StatusHost.
func (t traced) Settings() []config.Traced { return t }

// backend reports which provider answers and the API key it uses. Until
// the wandersim provider is wired, the mock answers without a key.
type backend interface {
	Backend() tui.Backend
	Key() domain.APIKey
}

// mockBackend is the mock provider, which needs no key.
type mockBackend struct{}

func (mockBackend) Backend() tui.Backend { return tui.BackendMock }
func (mockBackend) Key() domain.APIKey   { return "" }

// statusFacts fills the status bar's view of the workspace and of what
// runs: workspace and branch, and live swarm and agent counts.
type statusFacts struct {
	workspace string
	trees     *agentTrees
	roster    *roster.Roster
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
	in.Swarms, in.Agents = f.running()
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

// running counts step agents still at work and the swarms they belong
// to; the main agent is not one of them.
func (f statusFacts) running() (swarms, agents int) {
	if f.roster == nil {
		return 0, 0
	}
	for _, a := range f.roster.List() {
		if a.Agent == mainAgent || a.Status.Terminal() || a.Liveness == domain.Reaped {
			continue
		}
		agents++
	}
	if agents > 0 {
		swarms = 1
	}
	return swarms, agents
}
