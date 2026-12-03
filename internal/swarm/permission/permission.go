// Package permission decides whether an agent's tool call may run. Rules
// from the configuration decide first (deny wins over allow), then
// grants the user gave earlier in the session, and otherwise, for
// effects that need consent, the user is asked. Every decision is
// recorded for the session and published as an event.
package permission

import (
	"context"
	"slices"
	"sync"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/chat"
)

// Request is a question for the user about one tool call.
type Request struct {
	Agent  domain.AgentID
	Call   domain.ToolCall
	Effect domain.ToolEffect
}

// Asker puts a request in front of the user and waits for the answer. It
// returns ctx's error if the turn ends first.
type Asker interface {
	Ask(ctx context.Context, r Request) (domain.Decision, error)
}

// Record is one decision, kept for the session.
type Record struct {
	Request  Request
	Decision domain.Decision
	Source   domain.DecisionSource
}

// Publisher receives decision events.
type Publisher interface{ Publish(e domain.Event) int }

// Gate holds one session's rules, grants and history.
type Gate struct {
	rules   *RuleSet
	asker   Asker
	events  Publisher
	clock   ports.Clock
	session domain.SessionID

	mu      sync.Mutex
	granted map[domain.ToolName]bool
	records []Record
}

// NewGate returns a gate for one session.
func NewGate(rules *RuleSet, asker Asker, events Publisher, clock ports.Clock, session domain.SessionID) *Gate {
	return &Gate{rules: rules, asker: asker, events: events, clock: clock, session: session, granted: map[domain.ToolName]bool{}}
}

// Decide returns the decision for r, asking the user only when no rule
// or grant settles it.
func (g *Gate) Decide(ctx context.Context, r Request) (domain.Decision, error) {
	d, src, settled := g.settled(r)
	if !settled {
		var err error
		if d, err = g.asker.Ask(ctx, r); err != nil {
			return domain.Deny, err
		}
		src = domain.ByUser
	}
	g.record(r, d, src)
	return d, nil
}

// settled applies rules and grants.
func (g *Gate) settled(r Request) (domain.Decision, domain.DecisionSource, bool) {
	name := r.Call.Name
	switch g.rules.Rule(name) {
	case RuleDeny:
		return domain.Deny, domain.ByRule, true
	case RuleAllow:
		return domain.AllowOnce, domain.ByRule, true
	case RuleDefault:
		if !g.rules.Asks(r.Effect) {
			return domain.AllowOnce, domain.ByRule, true
		}
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.granted[name] {
		return domain.AllowAlways, domain.ByGrant, true
	}
	return 0, 0, false
}

func (g *Gate) record(r Request, d domain.Decision, src domain.DecisionSource) {
	g.mu.Lock()
	if d == domain.AllowAlways {
		g.granted[r.Call.Name] = true
	}
	g.records = append(g.records, Record{Request: r, Decision: d, Source: src})
	g.mu.Unlock()
	if g.events != nil {
		g.events.Publish(domain.PermissionDecided{
			Meta: domain.Meta{At: g.clock.Now(), Session: g.session, Agent: r.Agent},
			Call: r.Call, Decision: d, Source: src,
		})
	}
}

// Records returns the session's decisions, oldest first.
func (g *Gate) Records() []Record {
	g.mu.Lock()
	defer g.mu.Unlock()
	return slices.Clone(g.records)
}

// Granted reports whether the user answered "always" for the tool in
// this session.
func (g *Gate) Granted(name domain.ToolName) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.granted[name]
}

// Revoke drops an "always" grant.
func (g *Gate) Revoke(name domain.ToolName) {
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.granted, name)
}

// deniedResult is what the model is told when a call is refused.
const deniedResult = "the user denied this tool call"

// Guard wraps tools so every call passes the gate first. A refused call
// returns an error result to the model instead of running.
func Guard(tools chat.Tools, g *Gate, agent domain.AgentID) chat.Tools {
	if tools == nil {
		return nil
	}
	return &guarded{inner: tools, gate: g, agent: agent}
}

type guarded struct {
	inner chat.Tools
	gate  *Gate
	agent domain.AgentID
}

func (t *guarded) Specs() []domain.ToolSpec { return t.inner.Specs() }

func (t *guarded) Run(ctx context.Context, call domain.ToolCall) domain.ToolResult {
	effect := domain.EffectExec // unknown tools are treated as the riskiest local effect
	if i := slices.IndexFunc(t.inner.Specs(), func(s domain.ToolSpec) bool { return s.Name == call.Name }); i >= 0 {
		effect = t.inner.Specs()[i].Effect
	}
	d, err := t.gate.Decide(ctx, Request{Agent: t.agent, Call: call, Effect: effect})
	if err != nil {
		return domain.ToolResult{CallID: call.ID, Content: err.Error(), IsError: true}
	}
	if !d.Allowed() {
		return domain.ToolResult{CallID: call.ID, Content: deniedResult, IsError: true}
	}
	return t.inner.Run(ctx, call)
}
