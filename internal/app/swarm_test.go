package app

import (
	"context"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/adapters/wandersim"
	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/checkpoint"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/chat"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/plan"
)

// quickCheck is a verifier command that passes at once on every shell.
const quickCheck = "exit 0"

// eventBuffer holds every event of a small swarm run.
const eventBuffer = 1 << 16

// swarmRig is a stack with a workspace, coding tools and a swarm.
type swarmRig struct {
	rt        *stack
	sw        *swarm
	trees     *agentTrees
	workspace string
}

// newSwarmRig builds a rig. With repo, the workspace is a git
// repository and the swarm gives runs and writing agents worktrees.
func newSwarmRig(t *testing.T, cfg config.Config, repo bool) swarmRig {
	t.Helper()
	cfg.Swarm.Verify = map[string]string{"build": quickCheck, "lint": quickCheck, "test": quickCheck}
	return newSwarmRigAt(t, cfg, repo, nil)
}

// newSwarmRigAt is newSwarmRig with cfg's own verifier commands and
// files, by slash-separated path, added to the workspace.
func newSwarmRigAt(t *testing.T, cfg config.Config, repo bool, files map[string]string) swarmRig {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	state, workspace := t.TempDir(), t.TempDir()
	files = maps.Clone(files)
	if files == nil {
		files = map[string]string{}
	}
	files["README.md"] = "# demo\n"
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(workspace, filepath.FromSlash(name)), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if repo {
		initRepo(t, workspace)
	}
	rt, err := newStack(ctx, cfg, state)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.close)
	kit, err := newToolkit(cfg, rt, &spawnHost{})
	if err != nil {
		t.Fatal(err)
	}
	set, br, err := kit.rooted(workspace, checkpoint.New(filepath.Join(state, checkpointDir), rt.clock))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = br.Close() })
	var trees *agentTrees
	if repo {
		var closeTrees func()
		trees, closeTrees, err = newWorktrees(ctx, cfg, rt, dirs{State: state, Workspace: workspace})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(closeTrees)
	}
	// The configured model, as the shell's main agent has and its step
	// agents inherit: a live run on WANDERSIM_MODEL__DEFAULT runs its
	// steps on that model, not on the catalogue's first (#224).
	model, err := rt.model(cfg.Model.Default)
	if err != nil {
		t.Fatal(err)
	}
	prompts, err := chat.LoadPrompts(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	settings := swarmSettings(chat.Settings{Model: model, Effort: domain.EffortMedium, Goal: "main goal"}, cfg.Swarm)
	sw, err := newSwarm(rt, state, workspace, br, trees, stepAgents{
		tools: kit.at(set),
		manual: func(id domain.AgentID) (string, error) {
			return runtimeManual(cfg, id, set.For(id).Specs(), nil)
		},
		settings: func() chat.Settings { return settings },
		prompts:  prompts,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(sw.close)
	return swarmRig{rt: rt, sw: sw, trees: trees, workspace: workspace}
}

// gitIdentity commits test fixtures without the user's git config.
var gitIdentity = []string{"-c", "user.name=test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false"}

// initRepo makes dir a repository with its files committed, skipping
// the test when git is not installed.
func initRepo(t *testing.T, dir string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	runGit(t, dir, "init", "-q", "-b", "main")
	runGit(t, dir, "add", ".")
	runGit(t, dir, append(gitIdentity, "commit", "-q", "--no-verify", "-m", "init")...)
}

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.CommandContext(t.Context(), "git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return string(out)
}

// mustScripted is the mock mode's planner, for rigs on the mock provider.
func mustScripted(t *testing.T) plan.Planner {
	t.Helper()
	pl, err := scriptedPlanner(plannerDeps{})
	if err != nil {
		t.Fatal(err)
	}
	return pl
}

func (r swarmRig) plan(t *testing.T, task string, agents int) plan.Plan {
	t.Helper()
	p, err := mustScripted(t).Plan(context.Background(), plan.Request{Task: task, Agents: agents})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.sw.suite.Validate(p); err != nil {
		t.Fatal(err)
	}
	return p
}

// TestSwarmRunsAPlan runs a scripted plan end to end on the mock
// provider: every step agent reads the README, is verified, and passes.
func TestSwarmRunsAPlan(t *testing.T) {
	cfg := mockConfig()
	cfg.Mock.TokenDelay = config.Duration(stressTokenDelay)
	r := newSwarmRig(t, cfg, false)
	sub, err := r.rt.events.Subscribe(eventBuffer, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()
	res, err := r.sw.labelled("main-session", "", "", nil).Run(context.Background(), r.plan(t, "fix the parser", 8))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Layers) != 4 {
		t.Fatalf("%d layers", len(res.Layers))
	}
	for _, l := range res.Layers {
		for _, s := range l.Steps {
			if s.Err != nil || s.Answer == "" {
				t.Fatalf("step %s: %v (answer %q)", s.Step.ID, s.Err, s.Answer)
			}
		}
	}
	sessions, err := r.sw.store.List(context.Background())
	if err != nil || len(sessions) != 8 {
		t.Fatalf("%d step sessions on disk (%v)", len(sessions), err)
	}
	if listed, _ := r.rt.store.List(context.Background()); len(listed) != 0 {
		t.Fatalf("step sessions leaked into /resume's store: %d", len(listed))
	}
	seen := map[string]bool{}
	for len(sub.C()) > 0 {
		switch e := (<-sub.C()).(type) {
		case domain.LayerChanged:
			seen["layer"] = true
		case domain.AgentStatusChanged:
			seen[e.Status.String()] = true
		case domain.AgentSaid:
			seen["said"] = true
		case domain.ToolStarted:
			seen["tool"] = true
		case domain.PlanReady:
			seen["plan"] = true
		case domain.AgentStreamed:
			seen["stream"] = true
		}
	}
	for _, k := range []string{"layer", "idle", "working", "verifying", "done", "said", "stream", "tool", "plan"} {
		if !seen[k] {
			t.Errorf("no %s event published", k)
		}
	}
}

// TestSwarmStepsRunOnTheConfiguredModel: step agents ask for the model
// the config names, not the catalogue's first. When they did, a live
// run on another model sent its steps to a model whose upstream was
// down while its planner and main agent worked (#224).
func TestSwarmStepsRunOnTheConfiguredModel(t *testing.T) {
	catalogue, err := wandersim.LoadCatalogue(assets.FS())
	if err != nil || len(catalogue) < 2 {
		t.Fatalf("catalogue: %d models (%v)", len(catalogue), err)
	}
	cfg := mockConfig()
	cfg.Model.Default = catalogue[len(catalogue)-1].ID
	r := newSwarmRig(t, cfg, false)
	if _, err := r.sw.labelled("main-session", "", "", nil).Run(context.Background(), r.plan(t, "fix the parser", 2)); err != nil {
		t.Fatal(err)
	}
	sessions, err := r.sw.store.List(context.Background())
	if err != nil || len(sessions) == 0 {
		t.Fatalf("%d step sessions (%v)", len(sessions), err)
	}
	for _, s := range sessions {
		if s.Model != cfg.Model.Default {
			t.Errorf("step session %s on %s, want %s", s.ID, s.Model, cfg.Model.Default)
		}
	}
}

// TestThousandAgentSwarmStaysInBudget runs a 1000-agent plan through the
// executor on the real middleware and the mock provider. Each agent is a
// conversation in its own disk-backed session that streams a reply,
// calls read_file and is verified. Goroutines stay bounded by the worker
// cap and the live heap within budget.
func TestThousandAgentSwarmStaysInBudget(t *testing.T) {
	if testing.Short() {
		t.Skip("stress test")
	}
	thousandAgentSwarm(t, false)
}

// TestThousandAgentSwarmWithWorktrees is the same run in a repository:
// every implement and test agent (about 1000) gets a worktree, queued
// under worktree.max_active, and each git command holds a CPU slot, so
// git adds at most its per-command goroutines times the CPU slots.
// Windows spends hundreds of milliseconds starting each git process,
// which turns the run into minutes; the CI budget job runs it on Linux.
func TestThousandAgentSwarmWithWorktrees(t *testing.T) {
	if testing.Short() {
		t.Skip("stress test")
	}
	if runtime.GOOS == "windows" {
		t.Skip("git process start-up makes this run take minutes on Windows")
	}
	thousandAgentSwarm(t, true)
}

// gitGoroutines is what one running git command adds: its stdout and
// stderr copiers, its context watcher, and about one more while it
// exits. Measured on Linux CI with every worker busy and every CPU slot
// running git, where three per command fell short.
const gitGoroutines = 4

func thousandAgentSwarm(t *testing.T, repo bool) {
	t.Helper()
	cfg := mockConfig()
	cfg.Mock.TokenDelay = config.Duration(stressTokenDelay)
	r := newSwarmRig(t, cfg, repo)
	p := r.plan(t, "fix the bug", stressAgents)

	runtime.GC()
	baseline := r.rt.meter.Snapshot().Goroutines
	peaks := samplePeaks(r.rt.meter)
	start := time.Now()
	res, err := r.sw.labelled("main-session", "", "", nil).Run(context.Background(), p)
	elapsed := time.Since(start)
	peaks.finish()
	if err != nil {
		t.Fatal(err)
	}
	passed := 0
	for _, l := range res.Layers {
		for _, s := range l.Steps {
			if s.Err == nil && s.Report.Passed() {
				passed++
			}
		}
	}
	if passed != stressAgents {
		t.Fatalf("%d of %d steps passed", passed, stressAgents)
	}
	if n := len(r.rt.meter.Snapshot().PerAgent); n != stressAgents {
		t.Fatalf("metered %d agents, want %d", n, stressAgents)
	}
	ceiling := baseline + uint64(cfg.Runtime.Workers) + stressGoroutineSlack
	worktrees := 0
	if repo {
		ceiling += uint64(cfg.Runtime.Slots.CPU * gitGoroutines)
		for _, l := range p.Layers {
			for _, s := range l.Steps {
				if slices.Contains(r.sw.writers, s.Category) {
					worktrees++
				}
			}
		}
		if left := r.trees.List(); len(left) != 0 {
			t.Errorf("%d worktrees left after the run", len(left))
		}
	}
	t.Logf("%d-agent swarm (%d worktrees) in %v (%d layers): peak %d goroutines (ceiling %d), peak live heap %.1f MiB (ceiling %d MiB)",
		stressAgents, worktrees, elapsed.Round(time.Millisecond), len(res.Layers), peaks.goroutines.Load(), ceiling,
		float64(peaks.heap.Load())/(1<<20), stressHeapCeiling>>20)
	if peaks.goroutines.Load() > ceiling {
		t.Errorf("peak goroutines %d exceed %d", peaks.goroutines.Load(), ceiling)
	}
	if peaks.heap.Load() > stressHeapCeiling {
		t.Errorf("peak live heap %d exceeds %d", peaks.heap.Load(), stressHeapCeiling)
	}
}
