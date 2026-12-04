package app

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/chat"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/tools"
)

// liveBrowseTask is what the user asks; the model can only answer it by
// browsing.
const liveBrowseTask = "open https://wandersim.lol/ and tell me the page title"

// allowAll consents to every browser action, as a user who says yes.
type allowAll struct{}

func (allowAll) Site(context.Context, domain.AgentID, domain.ToolCall, string) error { return nil }

func (allowAll) Confirm(context.Context, domain.AgentID, domain.ToolCall, string, string) error {
	return nil
}

// TestLiveBrowseReadsTheTitle asks the real model to read a page title,
// with the obscura `wandersim setup` installed under the real state
// directory (or browser.obscura, or PATH), and the system prompt the
// CLI really sends. The model must call a browser tool, and its answer
// must name the title. It runs only with WANDERSIM_API_IT=1 and a key:
//
//	WANDERSIM_API_IT=1 go test -run LiveBrowse -v ./internal/app
func TestLiveBrowseReadsTheTitle(t *testing.T) {
	if os.Getenv(config.LiveTestEnv) != "1" {
		t.Skip("set " + config.LiveTestEnv + "=1 to call the real API")
	}
	cfg, err := config.Load(config.Env{})
	if err != nil {
		t.Fatal(err)
	}
	if liveKey == "" {
		t.Skip(cfg.API.KeyEnv + " is not set")
	}
	t.Setenv(cfg.API.KeyEnv, liveKey)
	// The browser setup installed for this user, found as the shell does
	// although the test keeps its other state in a temporary directory.
	home, _ := os.UserHomeDir()
	cfg.Browser.InstallDir = cfg.Browser.ResolveInstallDir(home, cfg.State.ResolveDir(home))
	mine, err := newBrowserKit(cfg.Browser, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mine.locate(); err != nil {
		t.Skipf("no obscura: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	d := testDirs(t)
	rt, err := newStack(ctx, cfg, d.State)
	if err != nil {
		t.Fatal(err)
	}
	defer rt.close()
	if !rt.browsing.available() {
		t.Fatal("obscura was found but the stack says it is not available")
	}
	env, err := newEnvironment(ctx, rt, nil, d.Workspace)
	if err != nil {
		t.Fatal(err)
	}
	kit, err := newToolkit(cfg, rt, &spawnHost{})
	if err != nil {
		t.Fatal(err)
	}
	set, br, err := kit.rooted(d.Workspace, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = br.Close() }()
	model, err := rt.model(cfg.Model.Default)
	if err != nil {
		t.Fatal(err)
	}
	sess, err := rt.startSession(ctx, model.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	toolset := rt.browsing.visible(set.Consenting(sess.ID(), mainAgent, allowAll{}))
	guide, err := runtimeManual(cfg, mainAgent, toolset.Specs(), nil)
	if err != nil {
		t.Fatal(err)
	}
	builtin, err := chat.LoadPrompts(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	calls := &firstShell{Tools: toolset, stop: func() {}}
	conv := &chat.Conversation{
		Session: sess, Provider: rt.provider, Agent: mainAgent, Events: rt.events, Clock: rt.clock, IDs: rt.ids,
		Prompts: builtin, Tools: calls, Env: env.at(""),
	}
	settings := chat.Settings{Model: model, Effort: domain.EffortLow, System: guide, MaxSteps: cfg.Swarm.MaxSteps}
	t.Logf("model %s, environment:\n%s", model.ID, env.at("")(ctx, model.ID))
	var usage domain.Usage
	var answer strings.Builder
	for ch, err := range conv.Send(ctx, settings, liveBrowseTask) {
		if err != nil {
			t.Fatal(err)
		}
		switch c := ch.(type) {
		case domain.UsageChunk:
			usage = usage.Add(c.Usage)
		case domain.TextDelta:
			answer.WriteString(c.Text)
		}
	}
	snap := rt.meter.Snapshot()
	t.Logf("calls %v", calls.names())
	t.Logf("usage %+v, cost %v", usage, snap.Cost)
	t.Logf("answer: %s", answer.String())
	browsed := false
	for _, n := range calls.names() {
		browsed = browsed || tools.Browsing(n)
	}
	if !browsed {
		t.Fatalf("the model answered without the browser (calls %v)", calls.names())
	}
	if !strings.Contains(strings.ToLower(answer.String()), "wandersim") {
		t.Fatalf("the answer does not name the title: %s", answer.String())
	}
}
