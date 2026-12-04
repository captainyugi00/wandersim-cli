package app

import (
	"context"
	"path/filepath"
	"slices"

	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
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

// Backend implements backend. A key source that fails shows as the API,
// where the failure will surface.
func (b apiBackend) Backend() tui.Backend {
	if api, err := upstream.UsesAPI(context.Background(), b.mode, b.keys); api || err != nil {
		return tui.BackendAPI
	}
	return tui.BackendMock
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
