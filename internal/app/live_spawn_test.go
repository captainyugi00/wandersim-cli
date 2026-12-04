package app

import (
	"context"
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
// the run's report back. It runs only with WANDERSIM_API_IT=1 and a key:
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
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	sh, err := newShell(ctx, cfg, dirs{State: state, Workspace: workspace, Settings: filepath.Join(state, settingsFile)})
	if err != nil {
		t.Fatal(err)
	}
	defer sh.close()

	start := time.Now()
	var (
		calls  []domain.ToolCall
		result *domain.ToolResult
		answer strings.Builder
	)
	for c, err := range sh.runner.Send(ctx, spawnPrompt) {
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
		case domain.TextDelta:
			answer.WriteString(c.Text)
		}
	}
	snap := sh.rt.meter.Snapshot()
	t.Logf("turn took %s; usage %+v; cost %s", time.Since(start).Round(time.Second), snap.Usage, snap.Cost)
	for _, c := range calls {
		t.Logf("tool call %s %s", c.Name, oneLine(string(c.Args)))
	}
	if result == nil {
		t.Fatalf("the model never called a spawn tool; it answered:\n%s", answer.String())
	}
	t.Logf("report (error=%v):\n%s", result.IsError, result.Content)
	t.Logf("answer:\n%s", answer.String())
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
}
