package app

import (
	"context"
	"iter"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/tools"
)

// TestLiveModelChoosesASwarm drives the main agent through the wired
// shell's runner on the real wandersim API with the prompt that once
// started nothing: the model must call the swarm tool on its own and get
// the run started; asked something else meanwhile it answers, and the
// run's report wakes it. It runs only with WANDERSIM_API_IT=1 and a key:
//
//	WANDERSIM_API_IT=1 WANDERSIM_MODEL__DEFAULT=kimi-k2.7-code go test -run LiveModelChooses -v ./internal/app
func TestLiveModelChoosesASwarm(t *testing.T) {
	if os.Getenv(config.LiveTestEnv) != "1" {
		t.Skip("set " + config.LiveTestEnv + "=1 to call the real API")
	}
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not installed")
	}
	cfg, err := config.Load(config.Env{})
	if err != nil {
		t.Fatal(err)
	}
	if liveKey == "" {
		t.Skip(cfg.API.KeyEnv + " is not set")
	}
	t.Setenv(cfg.API.KeyEnv, liveKey)
	cfg.UI.Animations = false
	// No one is at the keyboard to answer the consent card.
	cfg.Swarm.AskFirst = false
	// Nor the permission prompts: a step agent that runs go test would
	// wait on one until the test times out.
	cfg.Permissions.Ask = nil

	state, workspace := t.TempDir(), t.TempDir()
	files := map[string]string{"README.md": "# calc\n\nA tiny calculator package.\n"}
	for name, body := range liveProject {
		files[name] = body
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(workspace, filepath.FromSlash(name)), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	initRepo(t, workspace)
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Minute)
	defer cancel()
	sh, err := newShell(ctx, cfg, dirs{State: state, Workspace: workspace, Settings: filepath.Join(state, settingsFile)})
	if err != nil {
		t.Fatal(err)
	}
	defer sh.close()

	start := time.Now()
	calls, result, answer := liveTurn(t, sh.runner.Send(ctx, spawnPrompt))
	snap := sh.rt.meter.Snapshot()
	t.Logf("turn took %s; usage %+v; cost %s", time.Since(start).Round(time.Second), snap.Usage, snap.Cost)
	for _, c := range calls {
		t.Logf("tool call %s %s", c.Name, oneLine(string(c.Args)))
	}
	if result == nil {
		t.Fatalf("the model never called a spawn tool; it answered:\n%s", answer)
	}
	t.Logf("started (error=%v):\n%s", result.IsError, result.Content)
	t.Logf("answer:\n%s", answer)
	swarmed := false
	for _, c := range calls {
		swarmed = swarmed || c.Name == tools.SwarmTool
	}
	if !swarmed {
		t.Fatal("asked for a swarm, the model must call the swarm tool")
	}
	if result.IsError {
		t.Fatalf("the swarm failed: %s", result.Content)
	}

	// The turn ended with the run going: the user talks meanwhile.
	live := len(sh.runs.Live())
	start = time.Now()
	_, _, side := liveTurn(t, sh.runner.Send(ctx, "While that runs: what is 6 times 7? Answer in one line."))
	t.Logf("mid-run answer after %s, %d run(s) live when asked:\n%s", time.Since(start).Round(time.Second), live, side)
	if !strings.Contains(side, "42") {
		t.Fatalf("the model must answer during the run: %q", side)
	}

	// The run's report wakes the model.
	progress := time.NewTicker(time.Minute)
	defer progress.Stop()
	for !sh.reports.Pending() {
		select {
		case <-sh.reports.Reports():
		case <-progress.C:
			for _, r := range sh.rt.roster.Runs() {
				t.Logf("run %s %s: %d agents, %d active, %d done, %d failed, %d stale, %d tokens",
					r.Label, r.Status, r.Agents, r.Active, r.Done, r.Failed, r.Stale, r.Tokens)
			}
		case <-ctx.Done():
			t.Fatalf("the run never reported: %+v", sh.rt.roster.Runs())
		}
	}
	start = time.Now()
	_, _, woken := liveTurn(t, sh.reports.Wake(ctx))
	snap = sh.rt.meter.Snapshot()
	t.Logf("woken turn took %s; total cost %s; it said:\n%s", time.Since(start).Round(time.Second), snap.Cost, woken)
	if strings.TrimSpace(woken) == "" {
		t.Fatal("the report must get an answer from the model")
	}
}

// liveTurn collects a turn's tool calls, its spawn tool's result and
// its answer.
func liveTurn(t *testing.T, turn iter.Seq2[domain.Chunk, error]) (calls []domain.ToolCall, result *domain.ToolResult, answer string) {
	t.Helper()
	var text strings.Builder
	for c, err := range turn {
		if err != nil {
			t.Fatalf("turn: %v", err)
		}
		switch c := c.(type) {
		case domain.ToolCallChunk:
			calls = append(calls, c.Call)
		case domain.ToolResultChunk:
			for _, call := range calls {
				if call.ID == c.Result.CallID && tools.Spawning(call.Name) {
					r := c.Result
					result = &r
				}
			}
		case domain.RunReported:
			t.Logf("run %s %s: %s", c.Label, c.Status, c.Summary)
		case domain.TextDelta:
			text.WriteString(c.Text)
		}
	}
	return calls, result, text.String()
}
