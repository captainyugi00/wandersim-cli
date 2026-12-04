package app

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/mw/procs"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/roster"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
	"github.com/captainyugi00/wandersim-cli/internal/tui"
)

// swarmRoster has run r1 going with two working agents and one done,
// run r0 done, and the main agent at work outside any run.
func swarmRoster(t *testing.T) *roster.Roster {
	t.Helper()
	r := roster.New(roster.Options{MaxAgents: 8, MaxRuns: 4})
	t.Cleanup(r.Close)
	r.Apply(domain.RunChanged{Meta: domain.Meta{Run: "r0", At: time.Unix(1000, 0)}, Label: "old", Status: domain.RunDone})
	r.Apply(domain.RunChanged{Meta: domain.Meta{Run: "r1"}, Label: "rename close", Status: domain.RunRunning})
	r.Apply(domain.AgentStatusChanged{Meta: domain.Meta{Agent: mainAgent}, Status: domain.AgentWorking})
	for id, st := range map[domain.AgentID]domain.AgentStatus{
		"r1/a1": domain.AgentWorking, "r1/a2": domain.AgentDone, "r1/a3": domain.AgentWorking,
	} {
		r.Apply(domain.AgentStatusChanged{Meta: domain.Meta{Agent: id, Run: "r1"}, Status: st})
	}
	return r
}

func TestStatusFacts(t *testing.T) {
	reg := procs.New(procs.OptionsFrom(config.Defaults().Processes))
	reg.Start("r1/a1", "go test ./...", "", nil)
	f := statusFacts{
		workspace: filepath.Join("home", "me", "wandersim-cli"), roster: swarmRoster(t), procs: reg,
		backend: apiBackend{mode: domain.ProviderAuto, keys: noKeys()},
		theme:   func() string { return "forest" },
	}
	var in tui.Info
	f.fill(&in)
	if in.Workspace != "wandersim-cli" || in.Theme != "forest" || in.Backend != tui.BackendMock || !in.Key.Empty() {
		t.Fatalf("info = %+v", in)
	}
	if in.Agents != 2 || in.Swarms != 1 || in.Commands != 1 {
		t.Fatalf("running: %d agents in %d swarms and %d commands, want 2 in 1 and 1", in.Agents, in.Swarms, in.Commands)
	}
	key := apiBackend{mode: domain.ProviderAuto, keys: testKey("ws_live_0123456789")}
	if key.Backend() != tui.BackendAPI || key.Key().String() != "ws_…6789" {
		t.Fatalf("auto with a key: %s, key %s", key.Backend(), key.Key())
	}
	if (apiBackend{mode: domain.ProviderWandersim, keys: noKeys()}).Backend() != tui.BackendAPI {
		t.Fatal("wandersim mode always names the API")
	}
	if in.Asks == nil || len(in.Asks) != 0 {
		t.Fatal("no ask rules says nothing asks, rather than hiding the item")
	}
}

// testKey is a KeySource with one key, or none when empty.
type testKey string

func (k testKey) APIKey(context.Context) (domain.APIKey, error) {
	if k == "" {
		return "", ports.ErrNoAPIKey
	}
	return domain.APIKey(k), nil
}

func noKeys() testKey { return "" }
