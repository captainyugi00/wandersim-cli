package roster

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"go.uber.org/goleak"

	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/bus"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

func meta(agent domain.AgentID) domain.Meta {
	return domain.Meta{At: time.Unix(5, 0), Session: "s1", Agent: agent}
}

func newRoster() *Roster { return New(Options{History: 64, MaxAgents: 3, PreviewRunes: 10}) }

func TestApplyBuildsTheLog(t *testing.T) {
	r := newRoster()
	a := domain.AgentID("run/a")
	for _, e := range []domain.Event{
		domain.AgentStatusChanged{Meta: meta(a), Status: domain.AgentWorking, Note: "brief"},
		domain.AgentStreamed{Meta: meta(a), Chunk: domain.ThinkingDelta{Text: "hm"}},
		domain.AgentStreamed{Meta: meta(a), Chunk: domain.ThinkingDelta{Text: "m"}},
		domain.AgentStreamed{Meta: meta(a), Chunk: domain.TextDelta{Text: "he"}},
		domain.AgentStreamed{Meta: meta(a), Chunk: domain.TextDelta{Text: "llo"}},
		domain.AgentStreamed{Meta: meta(a), Chunk: domain.ToolCallChunk{Call: domain.ToolCall{Name: "grep", Args: []byte(`{"pattern":"a very long pattern"}`)}}},
		domain.AgentStreamed{Meta: meta(a), Chunk: domain.ToolResultChunk{Result: domain.ToolResult{Content: "boom", IsError: true}}},
		domain.AgentStreamed{Meta: meta(a), Chunk: domain.UsageChunk{}},
		domain.AgentSaid{Meta: meta(a), To: "run/b", Text: "yours"},
		domain.MailDelivered{Meta: meta(a), From: domain.You, Text: "hi"},
		domain.LayerChanged{Meta: meta(a), Layer: "layer-2"},
		domain.AgentLivenessChanged{Meta: meta(a), Liveness: domain.Stale},
		domain.AgentProgressed{Meta: meta(a), Done: 1, Total: 4, Note: "quarter"},
		domain.FileWritten{Meta: meta(a), Path: "x"},
	} {
		r.Apply(e)
	}
	got, ok := r.Get(a)
	if !ok {
		t.Fatal("agent not tracked")
	}
	want := []Entry{
		{Kind: KindStatus, Status: domain.AgentWorking, Text: "brief"},
		{Kind: KindThinking, Text: "hmm"},
		{Kind: KindText, Text: "hello"},
		{Kind: KindTool, Tool: "grep", Text: "a very lon"},
		{Kind: KindResult, Text: "boom", Failed: true},
		{Kind: KindSaid, Peer: "run/b", Text: "yours"},
		{Kind: KindMail, Peer: domain.You, Text: "hi"},
	}
	if len(got.Entries) != len(want) {
		t.Fatalf("entries %+v", got.Entries)
	}
	for i := range want {
		if got.Entries[i] != want[i] {
			t.Fatalf("entry %d = %+v, want %+v", i, got.Entries[i], want[i])
		}
	}
	s := got.Summary
	if s.Status != domain.AgentWorking || s.Layer != "layer-2" || s.Liveness != domain.Stale || s.Session != "s1" ||
		s.Done != 1 || s.Total != 4 || s.Note != "quarter" || !s.Last.Equal(time.Unix(5, 0)) {
		t.Fatalf("summary %+v", s)
	}
}

func TestPlanReadyListsEveryAgentUpFront(t *testing.T) {
	r := newRoster()
	r.Apply(domain.PlanReady{Layers: []domain.LayerProgress{
		{Layer: "layer-1", Steps: []domain.StepProgress{{Agent: "r/a", Category: "explore", Brief: "look"}}},
		{Layer: "layer-2", Steps: []domain.StepProgress{{Agent: "r/b", Category: "test", Brief: "check"}}},
	}})
	list := r.List()
	if len(list) != 2 || list[0].Agent != "r/a" || list[1].Layer != "layer-2" || list[1].Category != "test" ||
		list[1].Note != "check" || list[0].Status != domain.AgentIdle {
		t.Fatalf("list %+v", list)
	}
	// Events without an agent are not tracked.
	r.Apply(domain.LayerChanged{Layer: "layer-1"})
	if len(r.List()) != 2 {
		t.Fatal("an agentless event added an agent")
	}
}

func TestHistoryIsCapped(t *testing.T) {
	r := newRoster()
	a := domain.AgentID("a")
	r.Apply(domain.AgentSaid{Meta: meta(a), Text: strings.Repeat("x", 40)})
	for range 10 {
		r.Apply(domain.AgentStreamed{Meta: meta(a), Chunk: domain.TextDelta{Text: strings.Repeat("é", 5)}})
	}
	got, _ := r.Get(a)
	size := 0
	for _, e := range got.Entries {
		size += len(e.Text)
	}
	if size > 64 || got.Entries[len(got.Entries)-1].Kind != KindText {
		t.Fatalf("log of %d bytes: %+v", size, got.Entries)
	}
	for _, e := range got.Entries {
		if !strings.HasPrefix(e.Text, "é") && e.Kind == KindText {
			t.Fatalf("text cut inside a rune: %q", e.Text)
		}
	}
}

func TestFinishedAgentsAreForgottenFirst(t *testing.T) {
	r := newRoster()
	r.Apply(domain.AgentStatusChanged{Meta: meta("a"), Status: domain.AgentWorking})
	r.Apply(domain.AgentStatusChanged{Meta: meta("b"), Status: domain.AgentDone})
	r.Apply(domain.AgentStatusChanged{Meta: meta("c"), Status: domain.AgentWorking})
	r.Apply(domain.AgentStatusChanged{Meta: meta("d"), Status: domain.AgentWorking})
	ids := func() []domain.AgentID {
		list := r.List()
		out := make([]domain.AgentID, 0, len(list))
		for _, s := range list {
			out = append(out, s.Agent)
		}
		return out
	}
	if got := ids(); len(got) != 3 || got[0] != "a" || got[1] != "c" || got[2] != "d" {
		t.Fatalf("after evicting the finished one: %v", got)
	}
	r.Apply(domain.AgentStatusChanged{Meta: meta("e"), Status: domain.AgentWorking})
	if got := ids(); len(got) != 3 || got[0] != "c" {
		t.Fatalf("with none finished the oldest goes: %v", got)
	}
	if _, ok := r.Get("a"); ok {
		t.Fatal("forgotten agent still readable")
	}
}

func TestFollowSignalsChanges(t *testing.T) {
	b := bus.New[domain.Event]()
	defer b.Close()
	sub, err := b.Subscribe(8, nil)
	if err != nil {
		t.Fatal(err)
	}
	r := New(OptionsFrom(config.Defaults().Roster))
	r.Follow(sub.C())
	defer r.Close()
	v := r.Version()
	b.Publish(domain.AgentStatusChanged{Meta: meta("a"), Status: domain.AgentWorking})
	select {
	case <-r.Changed():
	case <-time.After(time.Second):
		t.Fatal("no change signalled")
	}
	if r.Version() == v || len(r.List()) != 1 {
		t.Fatal("event not applied")
	}
	if kinds := KindMail.String(); kinds != "mail" {
		t.Fatalf("kind name %q", kinds)
	}
}

// BenchmarkStream1000 streams one token to each of 1 000 agents: the
// roster's cost per event under a full swarm.
func BenchmarkStream1000(b *testing.B) {
	const agents = 1000
	r := New(OptionsFrom(config.Defaults().Roster))
	defer r.Close()
	events := make([]domain.Event, agents)
	for i := range events {
		events[i] = domain.AgentStreamed{Meta: meta(domain.AgentID("run/s" + strconv.Itoa(i))), Chunk: domain.TextDelta{Text: "token "}}
	}
	b.ReportAllocs()
	for b.Loop() {
		for _, e := range events {
			r.Apply(e)
		}
	}
}
