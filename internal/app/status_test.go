package app

import (
	"path/filepath"
	"testing"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/roster"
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
		workspace: filepath.Join("home", "me", "wandersim-cli"), roster: r, backend: mockBackend{},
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
	if in.Asks == nil || len(in.Asks) != 0 {
		t.Fatal("no ask rules says nothing asks, rather than hiding the item")
	}
}
