package app

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/checkpoint"
)

// On the wired stack, an agent can report its status and then read it
// back as an event, see the middleware's live state, and its manual
// names every tool it has.
func TestSelfAwarenessOnTheWiredStack(t *testing.T) {
	cfg := config.Defaults()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	rt, err := newStack(ctx, cfg, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer rt.close()
	const sid = domain.SessionID("s")
	cps := checkpoint.New(filepath.Join(t.TempDir(), checkpointDir), rt.clock)
	cps.Bind(sid)
	set, broker, err := newTools(cfg, rt, t.TempDir(), cps)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = broker.Close() }()
	agent := set.In(sid, mainAgent)
	run := func(name domain.ToolName, args string) string {
		t.Helper()
		res := agent.Run(ctx, domain.ToolCall{ID: "c", Name: name, Args: json.RawMessage(args)})
		if res.IsError {
			t.Fatalf("%s: %s", name, res.Content)
		}
		return res.Content
	}

	run("report_status", `{"status":"working","note":"reading"}`)
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(run("read_events", `{}`), `"AgentStatusChanged"`) {
		if time.Now().After(deadline) {
			t.Fatal("reported status never reached the journal")
		}
		time.Sleep(time.Millisecond)
	}
	if out := run("runtime_status", `{}`); !strings.Contains(out, `"model"`) || !strings.Contains(out, `"goroutines"`) {
		t.Fatalf("runtime_status = %s", out)
	}

	guide, err := runtimeManual(cfg, mainAgent, agent.Specs(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range agent.Specs() {
		if !strings.Contains(guide, "`"+string(s.Name)+"`") {
			t.Errorf("manual lacks %s", s.Name)
		}
	}
}
