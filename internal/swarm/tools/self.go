package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/governor"
	"github.com/captainyugi00/wandersim-cli/internal/mw/journal"
	"github.com/captainyugi00/wandersim-cli/internal/mw/liveness"
	"github.com/captainyugi00/wandersim-cli/internal/mw/meter"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
)

// The self-awareness tools let an agent see and report on the CLI it
// runs in: the middleware's live state, the other agents, recent events.
// Each call holds a CPU slot from the governor; the report tools publish
// the event the UI renders.

// Agents lists the agents the liveness tracker follows.
type Agents interface{ Agents() []liveness.Status }

// Gauges reads the governor's slots.
type Gauges interface{ Snapshot() governor.Snapshot }

// Meters reads the meter.
type Meters interface{ Snapshot() meter.Snapshot }

// History reads the event journal.
type History interface {
	Since(seq uint64, limit int, keep func(domain.Event) bool) ([]journal.Entry, uint64)
}

// Publisher receives the events the report tools publish.
type Publisher interface{ Publish(e domain.Event) int }

// Runtime is what the self-awareness tools read and publish to.
type Runtime struct {
	Slots    Slots
	Agents   Agents
	Governor Gauges
	Meter    Meters
	Journal  History
	Events   Publisher
	Clock    ports.Clock
	Limits   config.Introspection
	// Mail, when set, delivers send_message into the recipient's
	// mailbox; a message it refuses (no such agent, full box) fails.
	Mail Mail
}

// Mail posts letters into agents' mailboxes.
type Mail interface {
	Post(from, to domain.AgentID, text string) error
}

// Self returns the self-awareness tools over rt.
func Self(rt Runtime) []Tool {
	s := self{rt: rt}
	return []Tool{
		s.governed(callTool[statusArgs]{"report_status", s.reportStatus}),
		s.governed(callTool[progressArgs]{"report_progress", s.reportProgress}),
		s.governed(callTool[messageArgs]{"send_message", s.sendMessage}),
		s.governed(callTool[noArgs]{"list_agents", s.listAgents}),
		s.governed(callTool[eventsArgs]{"read_events", s.readEvents}),
		s.governed(callTool[noArgs]{"runtime_status", s.runtimeStatus}),
	}
}

type self struct{ rt Runtime }

// governedTool runs its tool while holding one CPU slot.
type governedTool struct {
	Tool
	slots Slots
}

func (s self) governed(t Tool) Tool { return governedTool{Tool: t, slots: s.rt.Slots} }

func (g governedTool) Run(ctx context.Context, c Call) (string, error) {
	release, err := g.slots.Acquire(ctx, governor.ClassCPU, 1)
	if err != nil {
		return "", err
	}
	defer release()
	return g.Tool.Run(ctx, c)
}

func (s self) meta(c Call) domain.Meta {
	return domain.Meta{At: s.rt.Clock.Now(), Session: c.Session, Agent: c.Agent}
}

// asJSON renders v for the model.
func asJSON(v any) (string, error) {
	b, err := json.MarshalIndent(v, "", " ")
	return string(b), err
}

type noArgs struct{}

type statusArgs struct {
	Status domain.AgentStatus `json:"status"`
	Note   string             `json:"note"`
}

// reportStatus publishes the agent's status. Ending the agent is the
// runtime's job, so terminal statuses are refused.
func (s self) reportStatus(_ context.Context, c Call, a statusArgs) (string, error) {
	if !a.Status.Valid() || a.Status.Terminal() {
		return "", fmt.Errorf("%w: status %s cannot be reported", ErrBadArgs, a.Status)
	}
	s.rt.Events.Publish(domain.AgentStatusChanged{Meta: s.meta(c), Status: a.Status, Note: a.Note})
	return "status: " + a.Status.String(), nil
}

type progressArgs struct {
	Done  int    `json:"done"`
	Total int    `json:"total"`
	Note  string `json:"note"`
}

func (s self) reportProgress(_ context.Context, c Call, a progressArgs) (string, error) {
	if a.Total <= 0 || a.Done < 0 || a.Done > a.Total {
		return "", fmt.Errorf("%w: need 0 <= done <= total and total > 0", ErrBadArgs)
	}
	s.rt.Events.Publish(domain.AgentProgressed{Meta: s.meta(c), Done: a.Done, Total: a.Total, Note: a.Note})
	return fmt.Sprintf("progress: %d/%d", a.Done, a.Total), nil
}

type messageArgs struct {
	To   domain.AgentID `json:"to"`
	Text string         `json:"text"`
}

func (s self) sendMessage(_ context.Context, c Call, a messageArgs) (string, error) {
	if a.To == "" || strings.TrimSpace(a.Text) == "" {
		return "", fmt.Errorf("%w: to and text are required", ErrBadArgs)
	}
	if a.To == c.Agent {
		return "", fmt.Errorf("%w: cannot message yourself", ErrBadArgs)
	}
	if s.rt.Mail != nil {
		if err := s.rt.Mail.Post(c.Agent, a.To, a.Text); err != nil {
			return "", err
		}
	}
	s.rt.Events.Publish(domain.AgentSaid{Meta: s.meta(c), To: a.To, Text: a.Text})
	return "sent to " + string(a.To), nil
}

type agentView struct {
	Session  domain.SessionID `json:"session"`
	Agent    domain.AgentID   `json:"agent"`
	Liveness domain.Liveness  `json:"liveness"`
	Silent   string           `json:"silent"`
	Held     bool             `json:"waiting,omitempty"`
	You      bool             `json:"you,omitempty"`
}

func (s self) listAgents(_ context.Context, c Call, _ noArgs) (string, error) {
	list := s.rt.Agents.Agents()
	out := struct {
		You    domain.AgentID `json:"you"`
		Agents []agentView    `json:"agents"`
	}{You: c.Agent, Agents: make([]agentView, 0, len(list))}
	for _, a := range list {
		out.Agents = append(out.Agents, agentView{
			Session: a.Session, Agent: a.Agent, Liveness: a.Liveness, Silent: a.Silent.Round(time.Second).String(),
			Held: a.Held, You: a.Session == c.Session && a.Agent == c.Agent,
		})
	}
	return asJSON(out)
}

type eventsArgs struct {
	After uint64         `json:"after"`
	Agent domain.AgentID `json:"agent"`
	Limit int            `json:"limit"`
}

type eventView struct {
	Seq   uint64          `json:"seq"`
	Kind  string          `json:"kind"`
	Event json.RawMessage `json:"event,omitempty"`
	// Truncated marks an event too large to show whole.
	Truncated bool `json:"truncated,omitempty"`
}

// readEvents returns recent events of the caller's session, newest last.
func (s self) readEvents(_ context.Context, c Call, a eventsArgs) (string, error) {
	limit := s.rt.Limits.MaxEvents
	if a.Limit > 0 {
		limit = min(a.Limit, limit)
	}
	keep := func(e domain.Event) bool {
		m := e.EventMeta()
		return (c.Session == "" || m.Session == c.Session) && (a.Agent == "" || m.Agent == a.Agent)
	}
	entries, cursor := s.rt.Journal.Since(a.After, limit, keep)
	out := struct {
		Cursor uint64      `json:"cursor"`
		Events []eventView `json:"events"`
	}{Cursor: cursor, Events: make([]eventView, 0, len(entries))}
	for _, e := range entries {
		v := eventView{Seq: e.Seq, Kind: strings.TrimPrefix(fmt.Sprintf("%T", e.Event), "domain.")}
		raw, err := json.Marshal(e.Event)
		if err != nil || len(raw) > int(s.rt.Limits.MaxEventSize) {
			v.Truncated = true
		} else {
			v.Event = raw
		}
		out.Events = append(out.Events, v)
	}
	return asJSON(out)
}

type slotView struct {
	Capacity int64 `json:"capacity"`
	InUse    int64 `json:"in_use"`
	Waiting  int64 `json:"waiting"`
}

type poolView struct {
	Max     int   `json:"max_workers"`
	Workers int64 `json:"workers"`
	Busy    int64 `json:"busy"`
	Queued  int   `json:"queued"`
}

func view(u governor.Usage) slotView {
	return slotView{Capacity: u.Capacity, InUse: u.InFlight, Waiting: u.Waiting}
}

// runtimeStatus reports the middleware's live state: governor slots,
// pool, memory and the meter's gauges.
func (s self) runtimeStatus(_ context.Context, _ Call, _ noArgs) (string, error) {
	g, m := s.rt.Governor.Snapshot(), s.rt.Meter.Snapshot()
	slots := make(map[string]slotView, len(g.Classes))
	for c, u := range g.Classes {
		slots[c.String()] = view(u)
	}
	byState := map[domain.Liveness]int{}
	for _, a := range s.rt.Agents.Agents() {
		byState[a.Liveness]++
	}
	pool := poolView{Max: g.Pool.Max, Workers: g.Pool.Workers, Busy: g.Pool.Busy, Queued: g.Pool.Queued}
	return asJSON(struct {
		Slots      map[string]slotView     `json:"slots"`
		Memory     slotView                `json:"memory_bytes"`
		Pool       poolView                `json:"pool"`
		Goroutines uint64                  `json:"goroutines"`
		HeapBytes  uint64                  `json:"heap_bytes"`
		Handles    int64                   `json:"open_handles"`
		Tokens     domain.Usage            `json:"tokens"`
		Cost       string                  `json:"cost"`
		Agents     map[domain.Liveness]int `json:"agents"`
	}{
		Slots: slots, Memory: view(g.Memory), Pool: pool, Goroutines: m.Goroutines, HeapBytes: m.HeapBytes,
		Handles: m.Handles, Tokens: m.Usage, Cost: m.Cost.String(), Agents: byState,
	})
}
