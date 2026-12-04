package app

import (
	"context"
	"encoding/json"
	"iter"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/roster"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/tools"
)

// spawnPrompt is the prompt on which spawnCaller's main agent calls its
// tool.
const spawnPrompt = "Use an agent swarm in order to understand what's this repo"

// spawnCaller is a model that, as the main agent, calls one spawn tool
// on spawnPrompt and otherwise just answers; step agents get the next
// provider (the mock). It records every request.
type spawnCaller struct {
	next ports.Provider
	tool domain.ToolName
	args string
	// calls are more prompts on which the main agent calls a tool.
	calls map[string]domain.ToolCall
	// hold, when set, keeps step agents from answering until closed.
	hold chan struct{}

	mu    sync.Mutex
	main  []domain.Request
	steps []domain.Request
}

func (p *spawnCaller) Models(ctx context.Context) ([]domain.Model, error) { return p.next.Models(ctx) }

func (p *spawnCaller) Stream(ctx context.Context, req domain.Request) iter.Seq2[domain.Chunk, error] {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !strings.Contains(req.System, "agent `"+string(mainAgent)+"`") {
		p.steps = append(p.steps, req)
		next, hold := p.next.Stream(ctx, req), p.hold
		return func(yield func(domain.Chunk, error) bool) {
			if hold != nil {
				select {
				case <-hold:
				case <-ctx.Done():
					yield(nil, ctx.Err())
					return
				}
			}
			next(yield)
		}
	}
	p.main = append(p.main, req)
	chunks := []domain.Chunk{domain.TextDelta{Text: "noted"}, domain.DoneChunk{Reason: domain.StopEnd}}
	last := req.Messages[len(req.Messages)-1]
	call, ok := p.calls[last.Text]
	if last.Role == domain.RoleUser && last.Text == spawnPrompt {
		call, ok = domain.ToolCall{ID: "call-1", Name: p.tool, Args: json.RawMessage(p.args)}, true
	}
	if ok && last.Role == domain.RoleUser {
		chunks = []domain.Chunk{domain.ToolCallChunk{Call: call}, domain.DoneChunk{Reason: domain.StopToolUse}}
	}
	return func(yield func(domain.Chunk, error) bool) {
		for _, c := range chunks {
			if !yield(c, nil) {
				return
			}
		}
	}
}

func (p *spawnCaller) requests() (main, steps []domain.Request) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.main), slices.Clone(p.steps)
}

// spawnShell is the wired shell in mock mode whose main agent is a
// spawnCaller calling tool with args. Swarms start without the card.
func spawnShell(t *testing.T, tool domain.ToolName, args string) (*shell, *spawnCaller) {
	t.Helper()
	cfg := mockConfig()
	cfg.UI.Animations = false
	cfg.Mock.TokenDelay = config.Duration(time.Microsecond)
	cfg.Swarm.AskFirst = false
	cfg.Swarm.Verify = map[string]string{"build": quickCheck, "lint": quickCheck, "test": quickCheck}
	d := testDirs(t)
	rt, err := newStack(context.Background(), cfg, d.State)
	if err != nil {
		t.Fatal(err)
	}
	caller := &spawnCaller{next: rt.provider, tool: tool, args: args}
	rt.provider = caller
	sh, err := shellOn(context.Background(), rt, cfg, d)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(sh.close)
	return sh, caller
}

// turn runs text through the shell's runner, as the prompt line does.
func turn(t *testing.T, sh *shell, text string) []domain.Chunk {
	t.Helper()
	var out []domain.Chunk
	for c, err := range sh.runner.Send(context.Background(), text) {
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, c)
	}
	return out
}

// toolResult is the turn's result for the spawn call.
func toolResult(t *testing.T, chunks []domain.Chunk) domain.ToolResult {
	t.Helper()
	for _, c := range chunks {
		if r, ok := c.(domain.ToolResultChunk); ok {
			return r.Result
		}
	}
	t.Fatalf("no tool result in %v", chunks)
	return domain.ToolResult{}
}

// spawnReport is the part of a spawn tool's report the tests read.
type spawnReport struct {
	Run     domain.RunID `json:"run"`
	Label   string       `json:"label"`
	Status  string       `json:"status"`
	Summary string       `json:"summary"`
	Note    string       `json:"note"`
	Plan    []struct {
		Steps []struct {
			Category string `json:"category"`
		} `json:"steps"`
	} `json:"plan"`
	Layers []struct {
		Steps []struct {
			Category string `json:"category"`
			Passed   bool   `json:"passed"`
		} `json:"steps"`
	} `json:"layers"`
}

func decodeReport(t *testing.T, content string) spawnReport {
	t.Helper()
	var r spawnReport
	if err := json.Unmarshal([]byte(content), &r); err != nil {
		t.Fatalf("report %q: %v", content, err)
	}
	return r
}

// offers reports whether req offers the named tool.
func offers(req domain.Request, name domain.ToolName) bool {
	return slices.ContainsFunc(req.Tools, func(s domain.ToolSpec) bool { return s.Name == name })
}

// wake runs the main agent's turn on the waiting reports, as the shell
// does when it is idle.
func wake(t *testing.T, sh *shell) []domain.Chunk {
	t.Helper()
	if !sh.reports.Pending() {
		t.Fatal("no report waits")
	}
	var out []domain.Chunk
	for c, err := range sh.reports.Wake(context.Background()) {
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, c)
	}
	return out
}

// letterIn is the report letter for label among msgs, if any.
func letterIn(msgs []domain.Message, label string) (domain.Message, bool) {
	i := slices.IndexFunc(msgs, func(m domain.Message) bool {
		return m.Role == domain.RoleUser && strings.Contains(m.Text, label) && strings.Contains(m.Text, `"status":"done"`)
	})
	if i < 0 {
		return domain.Message{}, false
	}
	return msgs[i], true
}

// TestModelStartsASwarm: the model calls the swarm tool on its own; the
// plan runs as a real swarm under the run manager, beside the turn: the
// tool returns at once with the run's id, label and plan, and the turn
// ends. When the run ends its report waits; the woken turn shows its
// outcome and delivers the report, and the model answers it. Step
// agents get no spawn tools at swarm.nesting 0.
func TestModelStartsASwarm(t *testing.T) {
	sh, caller := spawnShell(t, tools.SwarmTool, `{"task":"map this repository","agents":3}`)
	chunks := turn(t, sh, spawnPrompt)
	res := toolResult(t, chunks)
	if res.IsError {
		t.Fatalf("swarm call failed: %s", res.Content)
	}
	rep := decodeReport(t, res.Content)
	if rep.Run == "" || rep.Label == "" || rep.Note == "" || len(rep.Plan) == 0 || len(rep.Layers) != 0 {
		t.Fatalf("the tool must return once the run started: %s", res.Content)
	}
	labelled := slices.ContainsFunc(chunks, func(c domain.Chunk) bool {
		p, ok := c.(domain.SwarmProgress)
		return ok && p.Call == "call-1" && p.Label == rep.Label
	})
	if !labelled {
		t.Fatal("the turn must name the run on the call's line")
	}
	main, _ := caller.requests()
	if len(main) != 2 || main[1].Messages[len(main[1].Messages)-1].ToolResult.Content != res.Content {
		t.Fatalf("the model's next call must carry the started report: %d calls", len(main))
	}
	if !offers(main[0], tools.SwarmTool) || !offers(main[0], tools.AgentTool) || !offers(main[0], tools.WaitRunTool) ||
		!strings.Contains(main[0].System, "Other agents you can start") {
		t.Fatal("the main agent is offered the spawn tools and told about them")
	}
	waitRun(t, sh, rep.Run)
	woken := wake(t, sh)
	if !slices.ContainsFunc(woken, func(c domain.Chunk) bool {
		r, ok := c.(domain.RunReported)
		return ok && r.Run == rep.Run && r.Status == domain.RunDone && strings.Contains(r.Summary, "3 agents verified")
	}) {
		t.Fatalf("the woken turn must show the run's outcome: %v", woken)
	}
	main, stepReqs := caller.requests()
	if len(main) != 3 {
		t.Fatalf("the woken turn must call the model once: %d calls", len(main))
	}
	letter, ok := letterIn(main[2].Messages, rep.Label)
	if !ok || strings.Count(letter.Text, `"agent":`) != 3 || strings.Contains(letter.Text, `"passed":false`) {
		t.Fatalf("the model must read the run's report: %+v", main[2].Messages[len(main[2].Messages)-1])
	}
	if sh.reports.Pending() {
		t.Fatal("the report is delivered once")
	}
	if len(stepReqs) == 0 {
		t.Fatal("no step agent ran")
	}
	for _, req := range stepReqs {
		if offers(req, tools.SwarmTool) || offers(req, tools.AgentTool) || offers(req, tools.WaitRunTool) ||
			strings.Contains(req.System, "Other agents you can start") {
			t.Fatal("step agents must not be offered the spawn tools at swarm.nesting 0")
		}
	}
	turn(t, sh, "what did they find?")
	main, _ = caller.requests()
	if _, ok := letterIn(main[len(main)-1].Messages, rep.Label); !ok {
		t.Fatal("the follow-up turn must see the report")
	}
}

// TestOneSubAgent: the agent tool runs one step of its category.
func TestOneSubAgent(t *testing.T) {
	sh, caller := spawnShell(t, tools.AgentTool, `{"brief":"list the files in the workspace","category":"explore"}`)
	res := toolResult(t, turn(t, sh, spawnPrompt))
	rep := decodeReport(t, res.Content)
	if res.IsError || len(rep.Plan) != 1 || len(rep.Plan[0].Steps) != 1 || rep.Plan[0].Steps[0].Category != "explore" {
		t.Fatalf("report %s", res.Content)
	}
	waitRun(t, sh, rep.Run)
	wake(t, sh)
	main, _ := caller.requests()
	if letter, ok := letterIn(main[len(main)-1].Messages, rep.Label); !ok || !strings.Contains(letter.Text, `"category":"explore"`) {
		t.Fatalf("the sub-agent's report must reach the model: %+v", main[len(main)-1].Messages)
	}
}

// TestReportJoinsTheUsersTurn: with nothing woken (swarm.wake_on_report
// off, or the user typing first), a run's report joins the user's next
// turn, after their message.
func TestReportJoinsTheUsersTurn(t *testing.T) {
	sh, caller := spawnShell(t, tools.SwarmTool, `{"task":"map this repository"}`)
	rep := decodeReport(t, toolResult(t, turn(t, sh, spawnPrompt)).Content)
	waitRun(t, sh, rep.Run)
	chunks := turn(t, sh, "anything new?")
	if !slices.ContainsFunc(chunks, func(c domain.Chunk) bool { _, ok := c.(domain.RunReported); return ok }) {
		t.Fatal("the user's turn must show the run's outcome")
	}
	main, _ := caller.requests()
	got := main[len(main)-1].Messages
	letter, ok := letterIn(got, rep.Label)
	if !ok || got[len(got)-1].Text != letter.Text || got[len(got)-2].Text != "anything new?" {
		t.Fatalf("the run's report must follow the user's message: %+v", got)
	}
}

// TestMockDemosASwarm: without a key, the scripted mock still shows a
// swarm: its swarm scene calls the tool, which plans with the scripted
// planner and runs real step agents beside the conversation; the woken
// turn on the report gets the mock's answer to it.
func TestMockDemosASwarm(t *testing.T) {
	cfg := mockConfig()
	cfg.UI.Animations = false
	cfg.Mock.TokenDelay = config.Duration(time.Microsecond)
	cfg.Swarm.AskFirst = false
	cfg.Swarm.Verify = map[string]string{"build": quickCheck, "lint": quickCheck, "test": quickCheck}
	sh, err := newShell(context.Background(), cfg, testDirs(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(sh.close)
	chunks := turn(t, sh, "use a swarm on this repo")
	res := toolResult(t, chunks)
	rep := decodeReport(t, res.Content)
	if res.IsError || len(rep.Plan) == 0 {
		t.Fatalf("mock swarm: %s", res.Content)
	}
	if text := textOf(chunks); !strings.Contains(text, "beside our conversation") {
		t.Fatalf("the mock answers after the tool: %q", text)
	}
	waitRun(t, sh, rep.Run)
	if text := textOf(wake(t, sh)); !strings.Contains(text, "reported back") {
		t.Fatalf("the mock answers the report: %q", text)
	}
	if len(sh.runs.Live()) != 0 {
		t.Fatal("the report must not start another swarm")
	}
}

// textOf is the answer text in chunks.
func textOf(chunks []domain.Chunk) string {
	var text strings.Builder
	for _, c := range chunks {
		if d, ok := c.(domain.TextDelta); ok {
			text.WriteString(d.Text)
		}
	}
	return text.String()
}

// TestKeywordsStartNoSwarm: a prompt full of the words that used to
// route to a swarm goes to the main agent, and nothing starts unless it
// calls a tool.
func TestKeywordsStartNoSwarm(t *testing.T) {
	sh, caller := spawnShell(t, tools.SwarmTool, `{"task":"x"}`)
	chunks := turn(t, sh, "fix bug refactor implement rename test build")
	main, steps := caller.requests()
	if len(main) != 1 || len(steps) != 0 || len(sh.runs.Live()) != 0 || len(sh.rt.roster.Runs()) != 0 {
		t.Fatalf("main=%d steps=%d live=%d", len(main), len(steps), len(sh.runs.Live()))
	}
	if slices.ContainsFunc(chunks, func(c domain.Chunk) bool { _, ok := c.(domain.SwarmProgress); return ok }) {
		t.Fatal("no swarm progress without a tool call")
	}
}

// waitRun waits until the roster shows run done.
func waitRun(t *testing.T, sh *shell, run domain.RunID) {
	status := domain.RunDone
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		i := slices.IndexFunc(sh.rt.roster.Runs(), func(r roster.Run) bool { return r.Run == run })
		if i >= 0 && sh.rt.roster.Runs()[i].Status == status && len(sh.runs.Live()) == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("run %s never reached %s: %+v", run, status, sh.rt.roster.Runs())
		}
		select {
		case <-sh.rt.roster.Changed():
		case <-time.After(20 * time.Millisecond):
		}
	}
}
