package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/plan"
)

// exploredPackages are the CLI's own middleware packages the live
// explore swarm reads: a medium codebase, flattened into one directory.
var exploredPackages = []string{"upstream", "resilience", "governor", "liveness", "roster", "bus", "mailbox", "worktree"}

// TestLiveExploreSwarmSurvivesUpstream runs a read-only explore swarm,
// one agent per package, on the real wandersim API and reports every
// upstream error the agents hit, how the retries absorbed them, what the
// account gate's limit did, and what the run cost. A partial run passes:
// the point is that one agent's outage no longer sinks the others. It
// runs only with WANDERSIM_API_IT=1 and a key:
//
//	WANDERSIM_API_IT=1 go test -run LiveExploreSwarm -v -timeout 30m ./internal/app
func TestLiveExploreSwarmSurvivesUpstream(t *testing.T) {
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
	cfg.UI.Animations = false
	files := map[string]string{}
	steps := make([]plan.Step, 0, len(exploredPackages))
	for _, pkg := range exploredPackages {
		dir := filepath.Join("..", "mw", pkg)
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") {
				continue
			}
			body, err := os.ReadFile(filepath.Join(dir, e.Name()))
			if err != nil {
				t.Fatal(err)
			}
			name := pkg + "__" + e.Name()
			files[name] = string(body)
			names = append(names, name)
		}
		steps = append(steps, plan.Step{
			ID: domain.StepID(pkg), Category: plan.Explore,
			Brief: "read " + strings.Join(names, ", ") + " and explain what the " + pkg + " package does, its main types and how they fit together, in under 200 words",
		})
	}
	r := newSwarmRigAt(t, cfg, true, files)
	p, err := plan.Build("Map this Go middleware: what each package does and how they fit together.", steps)
	if err != nil {
		t.Fatal(err)
	}

	sub, err := r.rt.events.Subscribe(eventBuffer, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()
	var (
		mu         sync.Mutex
		usage      domain.Usage
		cost       domain.Micros
		reconnects = map[string]int{}
		limits     []int
	)
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		last := r.rt.gate.Limit()
		for ev := range sub.C() {
			mu.Lock()
			switch e := ev.(type) {
			case domain.AgentStreamed:
				if rc, ok := e.Chunk.(domain.Reconnecting); ok {
					reconnects[rc.Reason]++
				}
			case domain.UsageRecorded:
				usage, cost = usage.Add(e.Usage), cost+e.Cost
			}
			if l := r.rt.gate.Limit(); l != last {
				limits, last = append(limits, l), l
			}
			mu.Unlock()
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Minute)
	defer cancel()
	start := time.Now()
	res, runErr := r.sw.labelled("main-session", "", "explore middleware", nil).Run(ctx, p)
	sub.Close()
	<-drained

	t.Logf("model %s, ran in %s, err %v", cfg.Model.Default, time.Since(start).Round(time.Second), runErr)
	t.Logf("usage %+v, cost %s", usage, cost)
	t.Logf("gate: limit changes %v, now %+v, peak %d", limits, r.rt.gate.State(), r.rt.gate.Peak())
	for reason, n := range reconnects {
		t.Logf("upstream retries: %d x %s", n, reason)
	}
	passed := 0
	for _, l := range res.Layers {
		for _, s := range l.Steps {
			if s.Err == nil {
				passed++
			}
			t.Logf("step %s: attempts=%d err=%v note=%q\nanswer: %s", s.Step.ID, s.Attempts, s.Err, s.Note, oneLine(s.Answer))
		}
	}
	switch {
	case runErr == nil, errors.Is(runErr, domain.ErrPartial):
	default:
		t.Fatalf("run: %v", runErr)
	}
	if passed == 0 {
		t.Fatal("no step passed")
	}
}
