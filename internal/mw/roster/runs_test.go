package roster

import (
	"strconv"
	"testing"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

func runMeta(run domain.RunID, agent domain.AgentID, at int64) domain.Meta {
	return domain.Meta{At: time.Unix(at, 0), Session: "s1", Agent: agent, Run: run}
}

// TestRunsGroupAgents: two runs' events interleave; each agent lands in
// its own run, counts and spend add up per run, and a window reads only
// the rows asked for.
func TestRunsGroupAgents(t *testing.T) {
	r := New(Options{History: 64, MaxAgents: 16, MaxRuns: 4, PreviewRunes: 12})
	for _, run := range []domain.RunID{"r1", "r2"} {
		r.Apply(domain.RunChanged{Meta: runMeta(run, "", 1), Label: "fix " + string(run), Status: domain.RunPlanning})
		r.Apply(domain.PlanReady{Meta: runMeta(run, "", 2), Layers: []domain.LayerProgress{{
			Layer: "layer-1", Steps: []domain.StepProgress{
				{Step: "a", Agent: domain.AgentID(run + "/a"), Category: "explore"},
				{Step: "b", Agent: domain.AgentID(run + "/b"), Category: "test"},
			},
		}}})
	}
	r.Apply(domain.AgentStatusChanged{Meta: runMeta("r1", "r1/a", 3), Status: domain.AgentWorking})
	r.Apply(domain.AgentStatusChanged{Meta: runMeta("r2", "r2/a", 3), Status: domain.AgentDone})
	r.Apply(domain.AgentStatusChanged{Meta: runMeta("r2", "r2/b", 4), Status: domain.AgentFailed})
	// The agent's own stream carries no run: it is attributed through
	// the agent.
	r.Apply(domain.AgentStreamed{Meta: meta("r1/a"), Chunk: domain.ToolCallChunk{Call: domain.ToolCall{Name: "grep", Args: []byte(`{"p":"x"}`)}}})
	r.Apply(domain.UsageRecorded{Meta: meta("r1/a"), Usage: domain.Usage{InputTokens: 10, OutputTokens: 5}, Cost: 7})
	r.Apply(domain.AgentLivenessChanged{Meta: meta("r1/b"), Liveness: domain.Stale})
	r.Apply(domain.RunChanged{Meta: runMeta("r2", "", 9), Label: "fix r2", Status: domain.RunFailed, Note: "boom"})

	runs := r.Runs()
	if len(runs) != 2 || runs[0].Run != "r1" || runs[1].Run != "r2" {
		t.Fatalf("runs %+v", runs)
	}
	one, two := runs[0], runs[1]
	if one.Agents != 2 || one.Active != 2 || one.Stale != 1 || one.Tokens != 15 || one.Cost != 7 || one.Label != "fix r1" {
		t.Fatalf("run 1 %+v", one)
	}
	if two.Done != 1 || two.Failed != 1 || two.Status != domain.RunFailed || two.Note != "boom" ||
		two.Elapsed(time.Unix(100, 0)) != 8*time.Second {
		t.Fatalf("run 2 %+v", two)
	}
	rows, total := r.RunAgents("r1", 1, 5)
	if total != 2 || len(rows) != 1 || rows[0].Agent != "r1/b" || rows[0].Step != "b" || rows[0].Run != "r1" {
		t.Fatalf("window %+v of %d", rows, total)
	}
	rows, _ = r.RunAgents("r1", 0, 1)
	a := rows[0]
	if a.Activity != "grep x" || a.Tokens != 15 || a.Usage.OutputTokens != 5 || a.Started.Unix() != 3 {
		t.Fatalf("agent %+v", a)
	}
	if rows, total := r.RunAgents("nope", 0, 5); rows != nil || total != 0 {
		t.Fatal("an unknown run has no agents")
	}
	if got, ok := r.GetRun("r2"); !ok || got.Agents != 2 {
		t.Fatalf("GetRun %+v %v", got, ok)
	}
}

// TestActivityFollowsSpeech: a streamed answer's activity is its tail,
// on one line, at most PreviewRunes long.
func TestActivityFollowsSpeech(t *testing.T) {
	r := New(Options{History: 1024, MaxAgents: 4, MaxRuns: 1, PreviewRunes: 8})
	for _, d := range []string{"hello\nthere ", "general kenobi"} {
		r.Apply(domain.AgentStreamed{Meta: meta("a"), Chunk: domain.TextDelta{Text: d}})
	}
	got, _ := r.Get("a")
	if got.Activity != "l kenobi" {
		t.Fatalf("activity %q", got.Activity)
	}
}

// TestRunsAreBounded: past MaxRuns the oldest ended run goes, with its
// agents.
func TestRunsAreBounded(t *testing.T) {
	r := New(OptionsFrom(config.Roster{History: 64, MaxAgents: 64, MaxRuns: 2, PreviewRunes: 8}))
	for i := range 3 {
		run := domain.RunID("r" + strconv.Itoa(i))
		status := domain.RunRunning
		if i == 1 {
			status = domain.RunDone
		}
		r.Apply(domain.RunChanged{Meta: runMeta(run, "", 1), Status: status})
		r.Apply(domain.AgentStatusChanged{Meta: runMeta(run, domain.AgentID(run+"/a"), 2), Status: domain.AgentWorking})
	}
	runs := r.Runs()
	if len(runs) != 2 || runs[0].Run != "r0" || runs[1].Run != "r2" {
		t.Fatalf("runs %+v", runs)
	}
	if _, ok := r.Get("r1/a"); ok {
		t.Fatal("an evicted run's agents must go with it")
	}
	if len(r.List()) != 2 {
		t.Fatalf("agents %+v", r.List())
	}
}
