package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/checkpoint"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/chat"
)

// liveShellTask is what the user asks; nothing in it names a shell.
const liveShellTask = "count the lines in all .go files here"

// posixOnly matches POSIX commands and syntax that Windows PowerShell
// 5.1 cannot run.
var posixOnly = regexp.MustCompile(`(^|[\s|;(])(find|wc|head|tail|xargs|cat)(\s|$)|\$\(|&&|\|\|`)

// TestLiveFirstShellCallFitsTheShell asks the real model a question it
// answers with the shell, with the system prompt the CLI really sends:
// the built-in prompt, the manual and the environment. On Windows its
// first shell command must be PowerShell, not POSIX. It runs only with
// WANDERSIM_API_IT=1 and a key:
//
//	WANDERSIM_API_IT=1 go test -run LiveFirstShellCall -v ./internal/app
//
// WANDERSIM_MODEL__DEFAULT picks the model, like any setting.
func TestLiveFirstShellCallFitsTheShell(t *testing.T) {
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
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	d := testDirs(t)
	for name, body := range liveProject {
		if err := os.WriteFile(filepath.Join(d.Workspace, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	initRepo(t, d.Workspace)
	rt, err := newStack(ctx, cfg, d.State)
	if err != nil {
		t.Fatal(err)
	}
	defer rt.close()
	trees, closeTrees, err := newWorktrees(ctx, cfg, rt, d)
	if err != nil {
		t.Fatal(err)
	}
	defer closeTrees()
	env, err := newEnvironment(ctx, rt, trees, d.Workspace)
	if err != nil {
		t.Fatal(err)
	}
	kit, err := newToolkit(cfg, rt, &spawnHost{})
	if err != nil {
		t.Fatal(err)
	}
	set, br, err := kit.rooted(d.Workspace, checkpoint.New(filepath.Join(d.State, checkpointDir), rt.clock))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = br.Close() }()
	guide, err := runtimeManual(cfg, mainAgent, set.For(mainAgent).Specs(), nil)
	if err != nil {
		t.Fatal(err)
	}
	builtin, err := chat.LoadPrompts(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	model, err := rt.model(cfg.Model.Default)
	if err != nil {
		t.Fatal(err)
	}
	sess, err := rt.startSession(ctx, model.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()

	// The turn stops once the first shell command has run.
	turn, stop := context.WithCancel(ctx)
	defer stop()
	shells := &firstShell{Tools: set.For(mainAgent), stop: stop}
	conv := &chat.Conversation{
		Session: sess, Provider: rt.provider, Agent: mainAgent, Events: rt.events, Clock: rt.clock, IDs: rt.ids,
		Prompts: builtin, Tools: shells, Env: env.at(""),
	}
	settings := chat.Settings{Model: model, Effort: domain.EffortLow, System: guide, MaxSteps: cfg.Swarm.MaxSteps}
	t.Logf("model %s, environment:\n%s", model.ID, env.at("")(ctx, model.ID))
	var usage domain.Usage
	for ch, err := range conv.Send(turn, settings, liveShellTask) {
		if err != nil {
			break
		}
		if u, ok := ch.(domain.UsageChunk); ok {
			usage = usage.Add(u.Usage)
		}
	}
	t.Logf("usage %+v, calls %v", usage, shells.names())
	cmd, ok := shells.first()
	if !ok {
		t.Skipf("the model answered without the shell (calls %v)", shells.names())
	}
	t.Logf("first shell command: %s", cmd)
	if runtime.GOOS == "windows" && posixOnly.MatchString(cmd) {
		t.Fatalf("POSIX syntax sent to PowerShell: %s", cmd)
	}
}

// firstShell runs tools and records them, and ends the turn once the
// first shell command has run.
type firstShell struct {
	chat.Tools
	stop func()

	mu    sync.Mutex
	calls []domain.ToolCall
}

func (f *firstShell) Run(ctx context.Context, call domain.ToolCall) domain.ToolResult {
	f.mu.Lock()
	f.calls = append(f.calls, call)
	f.mu.Unlock()
	res := f.Tools.Run(ctx, call)
	if call.Name == "shell" {
		f.stop()
	}
	return res
}

func (f *firstShell) names() []domain.ToolName {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]domain.ToolName, 0, len(f.calls))
	for _, c := range f.calls {
		out = append(out, c.Name)
	}
	return out
}

// first is the command of the first shell call.
func (f *firstShell) first() (string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.calls {
		if c.Name != "shell" {
			continue
		}
		var args struct {
			Command string `json:"command"`
		}
		if err := json.Unmarshal(c.Args, &args); err != nil {
			return string(c.Args), true
		}
		return args.Command, true
	}
	return "", false
}
