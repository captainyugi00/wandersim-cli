package tools

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/governor"
	"github.com/captainyugi00/wandersim-cli/internal/mw/journal"
	"github.com/captainyugi00/wandersim-cli/internal/mw/liveness"
	"github.com/captainyugi00/wandersim-cli/internal/mw/meter"
)

// countingSlots records every slot taken and returned.
type countingSlots struct {
	mu       sync.Mutex
	taken    map[governor.Class]int
	returned int
}

func (c *countingSlots) Acquire(_ context.Context, cl governor.Class, _ int64) (governor.Release, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.taken == nil {
		c.taken = map[governor.Class]int{}
	}
	c.taken[cl]++
	return func() {
		c.mu.Lock()
		c.returned++
		c.mu.Unlock()
	}, nil
}

type recorder struct {
	mu     sync.Mutex
	events []domain.Event
}

func (r *recorder) Publish(e domain.Event) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, e)
	return 1
}

type agentsList []liveness.Status

func (a agentsList) Agents() []liveness.Status { return a }

type gauges struct{}

func (gauges) Snapshot() governor.Snapshot {
	return governor.Snapshot{
		Classes: map[governor.Class]governor.Usage{governor.ClassCPU: {Capacity: 8, InFlight: 3, Waiting: 1}},
		Memory:  governor.Usage{Capacity: 1 << 20},
		Pool:    governor.PoolStats{Max: 32, Workers: 2, Busy: 1, Queued: 4},
	}
}

type meters struct{}

func (meters) Snapshot() meter.Snapshot {
	return meter.Snapshot{Goroutines: 42, Usage: domain.Usage{InputTokens: 7}, Cost: 15_000}
}

const (
	testSession = domain.SessionID("s1")
	testAgent   = domain.AgentID("main")
)

// selfRuntime is a Runtime over fakes and a real journal.
func selfRuntime(t *testing.T) (Runtime, *countingSlots, *recorder, *journal.Journal) {
	t.Helper()
	j := journal.New(16)
	t.Cleanup(j.Close)
	slots, rec := &countingSlots{}, &recorder{}
	return Runtime{
		Slots: slots, Governor: gauges{}, Meter: meters{}, Journal: j, Events: rec, Clock: clock{},
		Agents: agentsList{
			{Key: liveness.Key{Session: testSession, Agent: testAgent}, Liveness: domain.Live, Silent: 1500 * time.Millisecond},
			{Key: liveness.Key{Session: testSession, Agent: "w1"}, Liveness: domain.Stale, Silent: 4 * time.Minute},
		},
		Limits: config.Defaults().Introspection,
	}, slots, rec, j
}

func selfCall(t *testing.T, tools []Tool, name domain.ToolName, args any) (string, error) {
	t.Helper()
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	for _, tl := range tools {
		if tl.Name() == name {
			return tl.Run(context.Background(), Call{Session: testSession, Agent: testAgent, Args: raw})
		}
	}
	t.Fatalf("no tool %s", name)
	return "", nil
}

func TestReportTools(t *testing.T) {
	rt, slots, rec, _ := selfRuntime(t)
	tools := Self(rt)
	tests := []struct {
		name    domain.ToolName
		args    any
		wantErr bool
		want    domain.Event
	}{
		{
			"report_status",
			obj{"status": "working", "note": "tests"},
			false,
			domain.AgentStatusChanged{Status: domain.AgentWorking, Note: "tests"},
		},
		{"report_status", obj{"status": "done"}, true, nil},
		{"report_status", obj{"status": "sleeping"}, true, nil},
		{
			"report_progress",
			obj{"done": 2, "total": 5, "note": "half"},
			false,
			domain.AgentProgressed{Done: 2, Total: 5, Note: "half"},
		},
		{"report_progress", obj{"done": 6, "total": 5}, true, nil},
		{"report_progress", obj{"done": 0, "total": 0}, true, nil},
		{
			"send_message",
			obj{"to": "w1", "text": "take the tests"},
			false,
			domain.AgentSaid{To: "w1", Text: "take the tests"},
		},
		{"send_message", obj{"to": "main", "text": "me"}, true, nil},
		{"send_message", obj{"to": "w1", "text": " "}, true, nil},
	}
	for _, tt := range tests {
		rec.events = nil
		_, err := selfCall(t, tools, tt.name, tt.args)
		if (err != nil) != tt.wantErr {
			t.Fatalf("%s %v: err = %v", tt.name, tt.args, err)
		}
		if tt.want == nil {
			if len(rec.events) != 0 {
				t.Fatalf("%s: a refused call published %v", tt.name, rec.events)
			}
			continue
		}
		if len(rec.events) != 1 {
			t.Fatalf("%s: events = %v", tt.name, rec.events)
		}
		got := rec.events[0]
		if m := got.EventMeta(); m.Session != testSession || m.Agent != testAgent {
			t.Fatalf("%s: meta = %+v", tt.name, m)
		}
		if strip(got) != tt.want {
			t.Fatalf("%s: event = %+v, want %+v", tt.name, got, tt.want)
		}
	}
	if slots.taken[governor.ClassCPU] != len(tests) || slots.returned != len(tests) {
		t.Fatalf("every call must hold a CPU slot: %+v", slots)
	}
}

// post records letters and refuses those for "gone".
type post struct{ letters []string }

var errGone = errors.New("no such agent")

func (p *post) Post(from, to domain.AgentID, text string) error {
	if to == "gone" {
		return errGone
	}
	p.letters = append(p.letters, string(from)+">"+string(to)+":"+text)
	return nil
}

func TestSendMessageDeliversIntoTheMailbox(t *testing.T) {
	rt, _, rec, _ := selfRuntime(t)
	mail := &post{}
	rt.Mail = mail
	tools := Self(rt)
	if _, err := selfCall(t, tools, "send_message", obj{"to": "w1", "text": "hi"}); err != nil {
		t.Fatal(err)
	}
	if len(mail.letters) != 1 || mail.letters[0] != "main>w1:hi" || len(rec.events) != 1 {
		t.Fatalf("letters %v, events %v", mail.letters, rec.events)
	}
	if _, err := selfCall(t, tools, "send_message", obj{"to": "gone", "text": "hi"}); !errors.Is(err, errGone) {
		t.Fatalf("refused letter: %v", err)
	}
	if len(rec.events) != 1 {
		t.Fatalf("a refused letter published %v", rec.events)
	}
}

// strip clears the meta so events compare by payload.
func strip(e domain.Event) domain.Event {
	switch e := e.(type) {
	case domain.AgentStatusChanged:
		e.Meta = domain.Meta{}
		return e
	case domain.AgentProgressed:
		e.Meta = domain.Meta{}
		return e
	case domain.AgentSaid:
		e.Meta = domain.Meta{}
		return e
	default:
		return e
	}
}

func TestListAgentsAndRuntimeStatus(t *testing.T) {
	rt, _, _, _ := selfRuntime(t)
	tools := Self(rt)
	out, err := selfCall(t, tools, "list_agents", obj{})
	if err != nil {
		t.Fatal(err)
	}
	var agents struct {
		You    string `json:"you"`
		Agents []struct {
			Agent, Liveness, Silent string
			You                     bool
		} `json:"agents"`
	}
	if err := json.Unmarshal([]byte(out), &agents); err != nil {
		t.Fatal(err)
	}
	if agents.You != "main" || len(agents.Agents) != 2 || !agents.Agents[0].You || agents.Agents[0].Silent != "2s" ||
		agents.Agents[1].Liveness != "stale" || agents.Agents[1].You {
		t.Fatalf("list_agents = %s", out)
	}
	out, err = selfCall(t, tools, "runtime_status", obj{})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"cpu"`, `"in_use": 3`, `"waiting": 1`, `"queued": 4`, `"goroutines": 42`, `"stale": 1`, `"$0.015"`} {
		if !strings.Contains(out, want) {
			t.Errorf("runtime_status lacks %s:\n%s", want, out)
		}
	}
	if _, err := selfCall(t, tools, "runtime_status", obj{"extra": 1}); err == nil {
		t.Fatal("unknown arguments must be refused")
	}
}

func TestReadEvents(t *testing.T) {
	rt, _, _, j := selfRuntime(t)
	rt.Limits.MaxEvents = 3
	rt.Limits.MaxEventSize = 200
	tools := Self(rt)
	mine := domain.Meta{Session: testSession, Agent: testAgent}
	j.Record(domain.AgentSaid{Meta: domain.Meta{Session: "other"}, Text: "elsewhere"})
	j.Record(domain.AgentStatusChanged{Meta: mine, Status: domain.AgentWorking})
	j.Record(domain.AgentSaid{Meta: domain.Meta{Session: testSession, Agent: "w1"}, To: "main", Text: "hi"})
	j.Record(domain.AgentSaid{Meta: mine, To: "w1", Text: strings.Repeat("x", 300)})

	type result struct {
		Cursor uint64 `json:"cursor"`
		Events []struct {
			Seq       uint64          `json:"seq"`
			Kind      string          `json:"kind"`
			Event     json.RawMessage `json:"event"`
			Truncated bool            `json:"truncated"`
		} `json:"events"`
	}
	read := func(args any) result {
		t.Helper()
		out, err := selfCall(t, tools, "read_events", args)
		if err != nil {
			t.Fatal(err)
		}
		var r result
		if err := json.Unmarshal([]byte(out), &r); err != nil {
			t.Fatal(err)
		}
		return r
	}
	r := read(obj{})
	if r.Cursor != 4 || len(r.Events) != 3 || r.Events[0].Kind != "AgentStatusChanged" || r.Events[0].Seq != 2 {
		t.Fatalf("read_events = %+v", r)
	}
	if !r.Events[2].Truncated || r.Events[2].Event != nil || r.Events[1].Truncated {
		t.Fatalf("large events must be summarised: %+v", r)
	}
	if r := read(obj{"agent": "w1"}); len(r.Events) != 1 || r.Events[0].Seq != 3 {
		t.Fatalf("agent filter: %+v", r)
	}
	if r := read(obj{"after": 3, "limit": 10}); len(r.Events) != 1 || r.Events[0].Seq != 4 {
		t.Fatalf("cursor: %+v", r)
	}
}
