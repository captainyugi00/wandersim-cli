package app

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/plan"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/router"
)

// liveProject is a tiny module with one bug: Add subtracts, and the
// test says so.
var liveProject = map[string]string{
	"go.mod":       "module example.com/calc\n\ngo 1.22\n",
	"calc.go":      "package calc\n\n// Add returns the sum of a and b.\nfunc Add(a, b int) int {\n\treturn a - b\n}\n",
	"calc_test.go": "package calc\n\nimport \"testing\"\n\nfunc TestAdd(t *testing.T) {\n\tif got := Add(2, 3); got != 5 {\n\t\tt.Fatalf(\"Add(2, 3) = %d, want 5\", got)\n\t}\n}\n",
}

// liveTask is the task both live swarms get.
const liveTask = "Fix the bug in calc.go so that go test passes."

// TestLiveSwarmFixesABug runs a swarm on the real wandersim API: the
// step agents read the project, fix the bug in their worktrees, the
// real verifiers run go build, vet and test, and the run's branch holds
// the fix. The plan is written by hand, then by the CLI's own planner
// (the model). It runs only with WANDERSIM_API_IT=1 and a key:
//
//	WANDERSIM_API_IT=1 go test -run LiveSwarm -v ./internal/app
//
// WANDERSIM_MODEL__DEFAULT picks the model, like any setting.
func TestLiveSwarmFixesABug(t *testing.T) {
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
	for _, tt := range []struct {
		name string
		plan func(t *testing.T, r swarmRig) plan.Plan
	}{
		{"hand-planned", handPlan},
		{"model-planned", modelPlan(cfg)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := newSwarmRigAt(t, cfg, true, liveProject)
			runLiveSwarm(t, r, tt.plan(t, r))
		})
	}
}

// handPlan is the plan a good planner should produce for liveTask.
func handPlan(t *testing.T, r swarmRig) plan.Plan {
	t.Helper()
	p, err := plan.Build(liveTask, []plan.Step{
		{ID: "survey", Category: plan.Explore, Brief: "read calc.go and calc_test.go and say what is wrong"},
		{ID: "fix", Category: plan.Implement, Brief: "fix Add in calc.go so TestAdd passes", Deps: []domain.StepID{"survey"}, Scope: []string{"calc.go"}},
		{ID: "check", Category: plan.Verify, Brief: "run the tests and confirm they pass", Deps: []domain.StepID{"fix"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.sw.suite.Validate(p); err != nil {
		t.Fatal(err)
	}
	return p
}

// modelPlan plans liveTask with the backend's planner, as the shell
// does: in wandersim mode, the model through the stack's provider.
func modelPlan(cfg config.Config) func(t *testing.T, r swarmRig) plan.Plan {
	return func(t *testing.T, r swarmRig) plan.Plan {
		t.Helper()
		var spent domain.Usage
		pl, err := r.rt.backend.planner(plannerDeps{
			cfg: cfg, provider: r.rt.provider, gov: r.rt.gov, check: r.sw.suite.Validate,
			spend: func(u domain.Usage) { spent = spent.Add(u) },
			call:  func() plan.Call { return plan.Call{Model: cfg.Model.Default, Effort: domain.EffortMedium} },
		})
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		start := time.Now()
		p, err := pl.Plan(ctx, plan.Request{Task: liveTask})
		if err != nil {
			t.Fatalf("planning: %v", err)
		}
		t.Logf("planned in %s, usage %+v", time.Since(start).Round(time.Second), spent)
		for _, l := range p.Layers {
			for _, s := range l.Steps {
				t.Logf("plan %s %-10s %-9s deps=%v scope=%v %q", l.ID, s.ID, s.Category, s.Deps, s.Scope, s.Brief)
			}
		}
		return p
	}
}

// runLiveSwarm runs p and checks the run's branch fixes the bug.
func runLiveSwarm(t *testing.T, r swarmRig, p plan.Plan) {
	t.Helper()
	sub, err := r.rt.events.Subscribe(eventBuffer, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	start := time.Now()
	var (
		usage domain.Usage
		cost  domain.Micros
		tools = map[domain.ToolName]int{}
	)
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		for ev := range sub.C() {
			switch e := ev.(type) {
			case domain.ToolStarted:
				tools[e.Call.Name]++
			case domain.UsageRecorded:
				usage, cost = usage.Add(e.Usage), cost+e.Cost
			}
		}
	}()
	res, runErr := r.sw.labelled("main-session", "", liveLabel, nil).Run(ctx, p)
	sub.Close()
	<-drained
	t.Logf("ran in %s, tools %v, usage %+v, cost %d micros", time.Since(start).Round(time.Second), tools, usage, cost)
	for _, l := range res.Layers {
		for _, s := range l.Steps {
			t.Logf("step %s: attempts=%d err=%v report=%+v\nanswer: %s", s.Step.ID, s.Attempts, s.Err, s.Report, oneLine(s.Answer))
		}
	}
	if runErr != nil {
		t.Fatalf("run: %v", runErr)
	}
	// The run's merged work is on its own branch; the workspace is
	// untouched until the user merges it.
	if !res.Work.Changed || res.Work.Branch == "" {
		t.Fatalf("no merged work: %+v", res.Work)
	}
	body := runGit(t, r.workspace, "show", res.Work.Branch+":calc.go")
	if !strings.Contains(body, "a + b") {
		t.Errorf("calc.go not fixed on %s:\n%s", res.Work.Branch, body)
	}
	// Apply it as /merge does: through the landing and the worktree
	// manager, with the run's own merge commit.
	land, err := newLanding(r.rt.cfg, r.trees, nil, r.sw.text.Commit)
	if err != nil {
		t.Fatal(err)
	}
	land.Land(router.Landing{Label: liveLabel, Branch: res.Work.Branch, Passed: true})
	m, err := land.Merge(ctx, liveLabel)
	if err != nil {
		t.Fatalf("merge %s: %v", res.Work.Branch, err)
	}
	text, _ := land.report(liveLabel, m, nil)
	t.Logf("/merge: %s", text)
	test := exec.CommandContext(ctx, "go", "test", "./...")
	test.Dir = r.workspace
	if out, err := test.CombinedOutput(); err != nil {
		t.Errorf("go test after merging %s: %v\n%s", res.Work.Branch, err, out)
	}
	t.Logf("git log:\n%s", runGit(t, r.workspace, "log", "--graph", "--format=%h %s", "-12"))
	t.Logf("commits:\n%s", runGit(t, r.workspace, "log", "--format=----- %h%n%B", "-12"))
}

// liveLabel labels the live runs, as the run manager would.
const liveLabel = "fix bug calc.go"

func oneLine(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > 300 {
		return s[:300] + "…"
	}
	return s
}
