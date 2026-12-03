// Package roster keeps what every agent is doing, from the event bus:
// its status, liveness, layer and latest note, and a log of what it
// said, thought and did, in the order it happened. Views read it to show
// any agent at once, without refetching: switching agents costs a copy
// of one bounded log. Each log is capped in bytes (oldest text dropped
// first) and the roster tracks at most MaxAgents agents, forgetting
// finished ones first, so memory stays bounded with thousands of agents.
package roster

import (
	"context"
	"slices"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/enum"
	"github.com/captainyugi00/wandersim-cli/internal/mw/bus"
)

// Kind is what one log entry is.
type Kind uint8

// Entry kinds.
const (
	// KindText is answer text; consecutive deltas join one entry.
	KindText Kind = iota
	// KindThinking is reasoning text; consecutive deltas join.
	KindThinking
	// KindTool is a tool call: Tool and Text (its arguments' preview).
	KindTool
	// KindResult is a tool call's outcome; Failed marks an error.
	KindResult
	// KindStatus is a status change: Status and its note in Text.
	KindStatus
	// KindSaid is a message the agent sent to Peer (none: a verdict).
	KindSaid
	// KindMail is a letter from Peer (domain.You: the user) that joined
	// the agent's conversation.
	KindMail
)

var kinds = enum.New[Kind]("entry", "text", "thinking", "tool", "result", "status", "said", "mail")

func (k Kind) String() string { return kinds.Name(k) }

// streamed reports whether deltas of the kind join the previous entry.
func (k Kind) streamed() bool { return k == KindText || k == KindThinking }

// Entry is one thing an agent said, thought or did.
type Entry struct {
	Kind   Kind
	Text   string
	Peer   domain.AgentID
	Tool   domain.ToolName
	Status domain.AgentStatus
	Failed bool
}

// Summary is where one agent stands.
type Summary struct {
	Agent    domain.AgentID
	Session  domain.SessionID
	Status   domain.AgentStatus
	Liveness domain.Liveness
	Layer    domain.LayerID
	// Category is the step's kind of work, from the plan.
	Category string
	// Note is the latest status note or progress note.
	Note        string
	Done, Total int
	// Last is when the agent was last heard from.
	Last time.Time
	// Version grows with every change to the agent.
	Version uint64
}

// Agent is one agent's summary and its log, oldest first.
type Agent struct {
	Summary
	Entries []Entry
}

// Options bound the roster.
type Options struct {
	// History caps one agent's log, in bytes of text.
	History int
	// MaxAgents caps the agents tracked.
	MaxAgents int
	// PreviewRunes caps a tool call's argument preview.
	PreviewRunes int
}

// OptionsFrom builds options from the roster config section.
func OptionsFrom(c config.Roster) Options {
	return Options{History: int(c.History), MaxAgents: c.MaxAgents, PreviewRunes: c.PreviewRunes}
}

// entry is an Entry whose text grows without copying.
type entry struct {
	Entry
	text []byte
}

type agent struct {
	Summary
	log  []entry
	size int
}

// Roster is every agent's state. It is safe for concurrent use.
type Roster struct {
	o      Options
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
	// changed is signalled after every change, for one waiting view.
	changed chan struct{}

	mu      sync.Mutex
	agents  map[domain.AgentID]*agent
	order   []domain.AgentID
	version uint64
}

// New returns an empty roster.
func New(o Options) *Roster {
	o.MaxAgents = max(1, o.MaxAgents)
	ctx, cancel := context.WithCancel(context.Background())
	return &Roster{
		o: o, ctx: ctx, cancel: cancel, changed: make(chan struct{}, 1),
		agents: map[domain.AgentID]*agent{},
	}
}

// Follow applies every event from events until it closes or the roster
// closes.
func (r *Roster) Follow(events <-chan domain.Event) {
	r.wg.Go(func() { bus.Drain(events, r.ctx.Done(), r.Apply) })
}

// Close stops following and waits.
func (r *Roster) Close() {
	r.cancel()
	r.wg.Wait()
}

// Changed is signalled after changes; a view waits on it for news.
func (r *Roster) Changed() <-chan struct{} { return r.changed }

// Version grows with every change.
func (r *Roster) Version() uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.version
}

// List returns every tracked agent's summary, in the order they
// appeared.
func (r *Roster) List() []Summary {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]Summary, 0, len(r.order))
	for _, id := range r.order {
		out = append(out, r.agents[id].Summary)
	}
	return out
}

// Get returns one agent with a copy of its log.
func (r *Roster) Get(id domain.AgentID) (Agent, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	a, ok := r.agents[id]
	if !ok {
		return Agent{}, false
	}
	out := Agent{Summary: a.Summary, Entries: make([]Entry, len(a.log))}
	for i, e := range a.log {
		out.Entries[i] = e.Entry
		out.Entries[i].Text = string(e.text)
	}
	return out, true
}

// Apply records e.
func (r *Roster) Apply(e domain.Event) {
	r.mu.Lock()
	changed := r.apply(e)
	if changed {
		r.version++
	}
	r.mu.Unlock()
	if changed {
		select {
		case r.changed <- struct{}{}:
		default:
		}
	}
}

func (r *Roster) apply(e domain.Event) bool {
	if p, ok := e.(domain.PlanReady); ok {
		for _, l := range p.Layers {
			for _, s := range l.Steps {
				a := r.agent(s.Agent, p.Meta)
				a.Layer, a.Category, a.Note = l.Layer, s.Category, s.Brief
			}
		}
		return len(p.Layers) > 0
	}
	m := e.EventMeta()
	if m.Agent == "" {
		return false
	}
	switch e := e.(type) {
	case domain.AgentStatusChanged:
		a := r.agent(m.Agent, m)
		a.Status = e.Status
		if e.Note != "" {
			a.Note = e.Note
		}
		r.write(a, Entry{Kind: KindStatus, Status: e.Status}, e.Note)
	case domain.AgentStreamed:
		r.chunk(r.agent(m.Agent, m), e.Chunk)
	case domain.AgentSaid:
		r.write(r.agent(m.Agent, m), Entry{Kind: KindSaid, Peer: e.To}, e.Text)
	case domain.MailDelivered:
		r.write(r.agent(m.Agent, m), Entry{Kind: KindMail, Peer: e.From}, e.Text)
	case domain.LayerChanged:
		r.agent(m.Agent, m).Layer = e.Layer
	case domain.AgentLivenessChanged:
		r.agent(m.Agent, m).Liveness = e.Liveness
	case domain.AgentProgressed:
		a := r.agent(m.Agent, m)
		a.Done, a.Total = e.Done, e.Total
		if e.Note != "" {
			a.Note = e.Note
		}
	default:
		// Tool calls arrive as chunks; files, usage and the like are
		// other views' business.
		return false
	}
	return true
}

// chunk records a streamed chunk.
func (r *Roster) chunk(a *agent, c domain.Chunk) {
	switch c := c.(type) {
	case domain.TextDelta:
		r.write(a, Entry{Kind: KindText}, c.Text)
	case domain.ThinkingDelta:
		r.write(a, Entry{Kind: KindThinking}, c.Text)
	case domain.ToolCallChunk:
		r.write(a, Entry{Kind: KindTool, Tool: c.Call.Name}, c.Call.Preview(r.o.PreviewRunes))
	case domain.ToolResultChunk:
		r.write(a, Entry{Kind: KindResult, Failed: c.Result.IsError}, c.Result.Content)
	default:
		a.Version++
	}
}

// agent returns id's state, tracking it first if it is new.
func (r *Roster) agent(id domain.AgentID, m domain.Meta) *agent {
	a, ok := r.agents[id]
	if !ok {
		if len(r.order) >= r.o.MaxAgents {
			r.evict()
		}
		a = &agent{Summary: Summary{Agent: id, Status: domain.AgentIdle}}
		r.agents[id] = a
		r.order = append(r.order, id)
	}
	if m.Session != "" {
		a.Session = m.Session
	}
	if m.At.After(a.Last) {
		a.Last = m.At
	}
	a.Version++
	return a
}

// evict forgets the oldest finished agent, or the oldest one when none
// has finished.
func (r *Roster) evict() {
	i := slices.IndexFunc(r.order, func(id domain.AgentID) bool {
		a := r.agents[id]
		return a.Status.Terminal() || a.Liveness == domain.Reaped
	})
	if i < 0 {
		i = 0
	}
	delete(r.agents, r.order[i])
	r.order = slices.Delete(r.order, i, i+1)
}

// write appends text to a's log, joining a streamed run, and drops the
// oldest text past the history cap. Entries without text (a status with
// no note) are kept too.
func (r *Roster) write(a *agent, e Entry, text string) {
	a.Version++
	if n := len(a.log); n > 0 && e.Kind.streamed() && a.log[n-1].Kind == e.Kind {
		a.log[n-1].text = append(a.log[n-1].text, text...)
	} else {
		if e.Kind.streamed() && text == "" {
			return
		}
		a.log = append(a.log, entry{Entry: e, text: []byte(text)})
	}
	a.size += len(text)
	for a.size > r.o.History && len(a.log) > 0 {
		first := &a.log[0]
		over := a.size - r.o.History
		if over < len(first.text) {
			// Cut the oldest entry at a rune boundary.
			for over < len(first.text) && !utf8.RuneStart(first.text[over]) {
				over++
			}
			first.text = first.text[over:]
			a.size -= over
			break
		}
		a.size -= len(first.text)
		a.log = a.log[1:]
	}
}
