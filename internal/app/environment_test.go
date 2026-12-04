package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/worktree"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/chat"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/executor"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/manual"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/plan"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/tools"
	"github.com/captainyugi00/wandersim-cli/internal/testutil/golden"
)

// testEnvironment is the environment of a machine running goos, with
// the default shell configured for it, on a fixed day. Nothing is read
// from the host.
func testEnvironment(t *testing.T, goos, workspace string) *environment {
	t.Helper()
	tmpl, err := manual.LoadEnv(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	shells, err := tools.LoadShells(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	return &environment{
		tmpl: tmpl, host: shells.HostFor(config.Defaults().Tools, goos), goos: goos, arch: "amd64",
		clock: fixedClock{time.Date(2026, 12, 4, 15, 0, 0, 0, time.UTC)}, workspace: workspace,
	}
}

// TestSystemPromptPerOS renders what a model reads before the user's
// prompt and the manual: the built-in prompt, then the environment,
// for Windows with PowerShell and obscura installed, and for Linux with
// sh and no browser.
func TestSystemPromptPerOS(t *testing.T) {
	builtin, err := chat.LoadPrompts(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		goos, workspace string
		git             manual.Git
		browser         manual.Browser
	}{
		{"windows", `C:\Users\me\project`, manual.Git{Repo: true, Branch: "main", Known: true, Dirty: true}, manual.Browser{Available: true, Version: "v0.2.8"}},
		{"linux", "/home/me/project", manual.Git{Repo: true, Branch: "main", Known: true}, manual.Browser{}},
	}
	for _, tt := range tests {
		e := testEnvironment(t, tt.goos, tt.workspace)
		f := e.facts(context.Background(), "", "kimi-k2.7-code")
		f.Git, f.Browser = tt.git, tt.browser
		env, err := e.tmpl.Render(f)
		if err != nil {
			t.Fatal(err)
		}
		golden.Assert(t, "system_prompt_"+tt.goos, builtin.Default+"\n\n"+env+"\n")
	}
}

// TestEnvironmentGit covers every git line: outside a repository, on a
// branch before the status is read, clean, dirty and detached.
func TestEnvironmentGit(t *testing.T) {
	e := testEnvironment(t, "linux", "/w")
	tests := []struct {
		git  manual.Git
		want string
	}{
		{manual.Git{}, "- Git: not a git repository"},
		{manual.Git{Repo: true, Branch: "main"}, "- Git: branch main\n"},
		{manual.Git{Repo: true, Branch: "main", Known: true}, "- Git: branch main, clean"},
		{manual.Git{Repo: true, Branch: "dev", Known: true, Dirty: true}, "- Git: branch dev, uncommitted changes"},
		{gitOf(worktree.Target{Worktree: worktree.Worktree{Branch: "HEAD"}}), "- Git: detached HEAD\n"},
		{manual.Git{Repo: true}, "- Git: a repository\n"},
	}
	for _, tt := range tests {
		f := e.facts(context.Background(), "", "m")
		f.Git = tt.git
		out, err := e.tmpl.Render(f)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out, tt.want) {
			t.Errorf("%+v: no %q in\n%s", tt.git, tt.want, out)
		}
	}
	if g := e.git(context.Background(), "/w"); g.Repo {
		t.Fatal("without a worktree manager there is no repository")
	}
}

// TestEnvironmentFollowsTheWorkspace runs the environment over a real
// repository: the branch and status come from the diff tracker, and an
// edit turns the next turn's status dirty. A step agent's directory is
// its own.
func TestEnvironmentFollowsTheWorkspace(t *testing.T) {
	ctx := context.Background()
	d := testDirs(t)
	initRepo(t, d.Workspace)
	cfg := mockConfig()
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
	ws := env.at("")
	if got := ws(ctx, "glm"); strings.Contains(got, "not a git repository") || !strings.Contains(got, "- Model: glm") ||
		!strings.Contains(got, "- Workspace: "+d.Workspace) || !strings.Contains(got, rt.host.Line()) {
		t.Fatalf("before the tracker reads the workspace:\n%s", got)
	}
	if err := trees.diffs.Refresh(ctx, worktree.WorkspaceID); err != nil {
		t.Fatal(err)
	}
	if got := ws(ctx, "glm"); !strings.Contains(got, "- Git: branch main, clean") {
		t.Fatalf("clean:\n%s", got)
	}
	if err := os.WriteFile(filepath.Join(d.Workspace, "README.md"), []byte("# edited\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := trees.diffs.Refresh(ctx, worktree.WorkspaceID); err != nil {
		t.Fatal(err)
	}
	if got := ws(ctx, "glm"); !strings.Contains(got, "- Git: branch main, uncommitted changes") {
		t.Fatalf("dirty:\n%s", got)
	}
	step := filepath.Join(d.State, "elsewhere")
	if got := env.at(step)(ctx, "glm"); !strings.Contains(got, "- Workspace: "+step) {
		t.Fatalf("a step agent works in its own directory:\n%s", got)
	}
}

// TestEnvironmentOutsideARepository says so, and asks git only once.
func TestEnvironmentOutsideARepository(t *testing.T) {
	ctx := context.Background()
	d := testDirs(t)
	cfg := mockConfig()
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
	if got := env.at("")(ctx, domain.ModelID("glm")); !strings.Contains(got, "- Git: not a git repository") {
		t.Fatalf("%s", got)
	}
	if !env.notRepo.Load() {
		t.Fatal("the answer is remembered")
	}
}

// TestStepAgentsGetThePromptAndEnvironment spawns a step agent: it
// starts from the built-in prompt, keeps the user's, and reads the
// environment of the directory it works in.
func TestStepAgentsGetThePromptAndEnvironment(t *testing.T) {
	rig := newSwarmRig(t, mockConfig(), false)
	agents := rig.sw.agents
	user := agents.settings()
	user.Prompt = "mine"
	agents.settings = func() chat.Settings { return swarmSettings(user, rig.rt.cfg.Swarm) }
	var asked []string
	agents.env = func(dir string) func(context.Context, domain.ModelID) string {
		asked = append(asked, dir)
		return func(context.Context, domain.ModelID) string { return "env of " + dir }
	}
	a, err := agents.Spawn(context.Background(), "step-1", plan.Step{}, "")
	if err != nil {
		t.Fatal(err)
	}
	conv, ok := a.(*executor.Conversation)
	if !ok {
		t.Fatalf("%T", a)
	}
	defer conv.Done()
	if conv.Conv.Prompts.Default == "" || conv.Settings.Prompt != "mine" {
		t.Fatalf("built-in %q, user %q", conv.Conv.Prompts.Default, conv.Settings.Prompt)
	}
	if conv.Conv.Env == nil || conv.Conv.Env(context.Background(), "m") != "env of " || len(asked) != 1 {
		t.Fatalf("the environment is the agent's directory's: %v", asked)
	}
}
