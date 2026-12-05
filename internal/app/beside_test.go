package app

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/runs"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/tools"
)

// waitDone reports whether every run ends within limit.
func waitDone(live []*runs.Run, limit time.Duration) bool {
	timer := time.NewTimer(limit)
	defer timer.Stop()
	for _, r := range live {
		select {
		case <-r.Done():
		case <-timer.C:
			return false
		}
	}
	return true
}

// heldShell is a spawnShell starting a swarm, whose step agents wait
// until release is called, so its runs stay live while the test talks
// to the agent.
func heldShell(t *testing.T) (sh *shell, caller *spawnCaller, release func()) {
	t.Helper()
	sh, caller = spawnShell(t, tools.SwarmTool, `{"task":"map this repository"}`)
	hold := make(chan struct{})
	caller.mu.Lock()
	caller.hold = hold
	caller.calls = map[string]domain.ToolCall{}
	caller.mu.Unlock()
	var once bool
	release = func() {
		if !once {
			once = true
			close(hold)
		}
	}
	t.Cleanup(release)
	return sh, caller, release
}

// TestUserTalksWhileTheSwarmRuns: the swarm tool returns while the run
// is still live, the turn ends, and a message sent meanwhile gets its
// answer at once, with no report yet. When the run ends its report
// wakes the agent.
func TestUserTalksWhileTheSwarmRuns(t *testing.T) {
	sh, caller, release := heldShell(t)
	rep := decodeReport(t, toolResult(t, turn(t, sh, spawnPrompt)).Content)
	if len(sh.runs.Live()) != 1 {
		t.Fatal("the run must still be live when the turn ends")
	}
	chunks := turn(t, sh, "while it runs: what is 2+2?")
	if textOf(chunks) != "noted" || len(sh.runs.Live()) != 1 || sh.reports.Pending() {
		t.Fatalf("the agent must answer during the run: %q", textOf(chunks))
	}
	main, _ := caller.requests()
	if _, ok := letterIn(main[len(main)-1].Messages, rep.Label); ok {
		t.Fatal("no report before the run ends")
	}
	release()
	waitRun(t, sh, rep.Run)
	wake(t, sh)
	main, _ = caller.requests()
	if _, ok := letterIn(main[len(main)-1].Messages, rep.Label); !ok {
		t.Fatal("the run's report must wake the agent")
	}
}

// TestReportHeldDuringATurn: a run that ends while the agent's turn
// runs waits for the turn to end; that turn does not see it.
func TestReportHeldDuringATurn(t *testing.T) {
	sh, caller, release := heldShell(t)
	rep := decodeReport(t, toolResult(t, turn(t, sh, spawnPrompt)).Content)
	live := sh.runs.Live()
	var (
		mid   []domain.Chunk
		ended bool
		err   error
	)
	for c, e := range sh.runner.Send(t.Context(), "busy turn") {
		if e != nil {
			err = e
			break
		}
		if mid == nil {
			// The run ends while this turn is under way. No Fatal in
			// here: it would stop the goroutine inside the turn.
			release()
			ended = waitDone(live, time.Minute)
		}
		mid = append(mid, c)
	}
	if err != nil || !ended {
		t.Fatalf("the run must end during the turn: ended %v, %v", ended, err)
	}
	waitRun(t, sh, rep.Run)
	main, _ := caller.requests()
	if _, ok := letterIn(main[len(main)-1].Messages, rep.Label); ok || !sh.reports.Pending() {
		t.Fatal("the report must wait for the running turn to end")
	}
	wake(t, sh)
	main, _ = caller.requests()
	if _, ok := letterIn(main[len(main)-1].Messages, rep.Label); !ok {
		t.Fatal("the woken turn must deliver it")
	}
}

// TestWaitRunAndTheUserSpeaking: wait_run blocks on a live run and
// returns its report once it ends, delivered once; a second wait ends
// as soon as the user speaks, leaving the run going.
func TestWaitRunAndTheUserSpeaking(t *testing.T) {
	sh, caller, release := heldShell(t)
	rep := decodeReport(t, toolResult(t, turn(t, sh, spawnPrompt)).Content)
	args, _ := json.Marshal(map[string]any{"run": rep.Run, "seconds": 60})
	caller.mu.Lock()
	caller.calls["wait for it"] = domain.ToolCall{ID: "call-wait", Name: tools.WaitRunTool, Args: args}
	caller.mu.Unlock()

	spoke := make(chan bool, 1)
	go func() {
		deadline := time.Now().Add(time.Minute)
		for time.Now().Before(deadline) {
			if sh.reports.Interject() {
				spoke <- true
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		spoke <- false
	}()
	res := toolResult(t, turn(t, sh, "wait for it"))
	if !<-spoke || res.IsError || !strings.Contains(res.Content, "user sent a message") || len(sh.runs.Live()) != 1 {
		t.Fatalf("the user's message must end the wait, not the run: %s", res.Content)
	}

	go func() {
		time.Sleep(50 * time.Millisecond)
		release()
	}()
	res = toolResult(t, turn(t, sh, "wait for it"))
	if got := decodeReport(t, res.Content); res.IsError || got.Status != domain.RunDone.String() || len(got.Layers) == 0 {
		t.Fatalf("wait_run must return the run's report (error %v, status %q): %.200s", res.IsError, got.Status, res.Content)
	}
	waitRun(t, sh, rep.Run)
	if sh.reports.Pending() {
		t.Fatal("a report wait_run returned is not delivered again")
	}
}

// TestTwoRunsBesideTheConversation: two runs go on at once; each one's
// report reaches the agent.
func TestTwoRunsBesideTheConversation(t *testing.T) {
	sh, caller, release := heldShell(t)
	caller.mu.Lock()
	caller.calls["one more"] = domain.ToolCall{ID: "call-2", Name: tools.AgentTool, Args: json.RawMessage(`{"brief":"list the files","category":"explore"}`)}
	caller.mu.Unlock()
	first := decodeReport(t, toolResult(t, turn(t, sh, spawnPrompt)).Content)
	second := decodeReport(t, toolResult(t, turn(t, sh, "one more")).Content)
	if len(sh.runs.Live()) != 2 || first.Run == second.Run {
		t.Fatalf("two runs must go on at once: %d live", len(sh.runs.Live()))
	}
	release()
	waitRun(t, sh, first.Run)
	waitRun(t, sh, second.Run)
	woken := wake(t, sh)
	reported := 0
	for _, c := range woken {
		if _, ok := c.(domain.RunReported); ok {
			reported++
		}
	}
	main, _ := caller.requests()
	msgs := main[len(main)-1].Messages
	_, one := letterIn(msgs, first.Label)
	_, two := letterIn(msgs, second.Label)
	if reported != 2 || !one || !two {
		t.Fatalf("both reports must reach the agent: %d shown", reported)
	}
}
