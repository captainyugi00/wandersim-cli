package app

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/roster"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
	"github.com/captainyugi00/wandersim-cli/internal/tui"
)

func TestStatusFacts(t *testing.T) {
	r := roster.New(roster.Options{MaxAgents: 8})
	defer r.Close()
	for id, st := range map[domain.AgentID]domain.AgentStatus{
		mainAgent: domain.AgentWorking, "a1": domain.AgentWorking, "a2": domain.AgentDone, "a3": domain.AgentWorking,
	} {
		r.Apply(domain.AgentStatusChanged{Meta: domain.Meta{Agent: id}, Status: st})
	}
	f := statusFacts{
		workspace: filepath.Join("home", "me", "wandersim-cli"), roster: r, backend: apiBackend{mode: domain.ProviderAuto, keys: noKeys()},
		theme: func() string { return "forest" },
	}
	var in tui.Info
	f.fill(&in)
	if in.Workspace != "wandersim-cli" || in.Theme != "forest" || in.Backend != tui.BackendMock || !in.Key.Empty() {
		t.Fatalf("info = %+v", in)
	}
	if in.Agents != 2 || in.Swarms != 1 {
		t.Fatalf("running: %d agents in %d swarms, want 2 in 1", in.Agents, in.Swarms)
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
