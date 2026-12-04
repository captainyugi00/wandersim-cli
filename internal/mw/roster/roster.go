// Package roster keeps what every agent is doing, from the event bus:
// its status, liveness, layer and latest note, and a log of what it
// said, thought and did, in the order it happened. Views read it to show
// any agent at once, without refetching: switching agents costs a copy
// of one bounded log. Each log is capped in bytes (oldest text dropped
// first) and the roster tracks at most MaxAgents agents, forgetting
// finished ones first, so memory stays bounded with thousands of agents.
//
// It also groups agents by swarm run (Meta.Run, RunChanged): Runs lists
// every run with its label, status and agent counts, and RunAgents reads
// one window of a run's agents, so a view of thousands of agents copies
// only the rows it shows. At most MaxRuns runs are kept, ended ones
// forgotten first with their agents.
package roster

import (
	"context"
	"slices"
	"strings"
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
	Agent   domain.AgentID
	Session domain.SessionID
	// Run is the swarm run the agent works in; empty outside a swarm.
	Run domain.RunID
	// Step is the plan step the agent runs.
	Step     domain.StepID
	Status   domain.AgentStatus
	Liveness domain.Liveness
	Layer    domain.LayerID
	// Category is the step's kind of work, from the plan.
	Category string
	// Note is the latest status note or progress note.
	Note        string
	Done, Total int
	// Activity is what the agent does now: its latest tool call, or the
	// tail of what it is saying, cut to PreviewRunes on one line.
	Activity string
	// Tokens and Cost add up the agent's metered model calls.
	Tokens int64
	// Usage is the same metered calls' tokens by kind.
	Usage domain.Usage
	Cost  domain.Micros
	// Started is when the agent was first heard from, Last when it was
	// last heard from, and Ended when it finished (zero while it runs).
	Started, Last, Ended time.Time
	// Version grows with every change to the agent.
	Version uint64
}

// Elapsed is how long the agent has run: to its end once it ended, to
// now while it runs.
func (s Summary) Elapsed(now time.Time) time.Duration { return elapsed(s.Started, s.Ended, now) }

func elapsed(start, end, now time.Time) time.Duration {
	if start.IsZero() {
		return 0
	}
	if end.IsZero() {
		end = now
	}
	return max(0, end.Sub(start))
}

// Run is one swarm run and where its agents stand.
type Run struct {
	Run     domain.RunID
	Session domain.SessionID
	Label   string
	Task    string
	Status  domain.RunStatus
	// Note is the run's summary once it ended.
	Note string
	// Started is when the run was announced; Ended when it ended.
	Started, Ended time.Time
	// Agents counts the run's agents; Active those not yet ended, Done
	// and Failed those that ended so, Stale those gone quiet or reaped.
	Agents, Active, Done, Failed, Stale int
	Tokens                              int64
	Cost                                domain.Micros
}

// Elapsed is how long the run has run.
func (r Run) Elapsed(now time.Time) time.Duration { return elapsed(r.Started, r.Ended, now) }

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
	// MaxRuns caps the runs tracked.
	MaxRuns int
	// PreviewRunes caps a tool call's argument preview.
	PreviewRunes int
}

// OptionsFrom builds options from the roster config section.
func OptionsFrom(c config.Roster) Options {
	return Options{History: int(c.History), MaxAgents: c.MaxAgents, MaxRuns: c.MaxRuns, PreviewRunes: c.PreviewRunes}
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
	runs    map[domain.RunID]*run
	runIDs  []domain.RunID
	version uint64
	// watchers are signalled after every change, one per watching view.
	watchers  map[int]chan struct{}
	nextWatch int
}

// run is a run's announced state and its agents, in the order they
// joined.
type run struct {
	Run
	agents []domain.AgentID
}

// New returns an empty roster.
func New(o Options) *Roster {
	o.MaxAgents = max(1, o.MaxAgents)
	o.MaxRuns = max(1, o.MaxRuns)
	ctx, cancel := context.WithCancel(context.Background())
	return &Roster{
		o: o, ctx: ctx, cancel: cancel, changed: make(chan struct{}, 1),
		agents: map[domain.AgentID]*agent{}, runs: map[domain.RunID]*run{},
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

// Watch returns a channel signalled after changes, for a view that
// watches beside the one on Changed, and the func that stops it.
func (r *Roster) Watch() (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.watchers == nil {
		r.watchers = map[int]chan struct{}{}
	}
	id := r.nextWatch
	r.nextWatch++
	r.watchers[id] = ch
	return ch, func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		delete(r.watchers, id)
	}
}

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

// Runs returns every tracked run, oldest first, with its agent counts.
// It costs one pass over the runs' agents.
func (r *Roster) Runs() []Run {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]Run, 0, len(r.runIDs))
	for _, id := range r.runIDs {
		out = append(out, r.count(r.runs[id]))
	}
	return out
}

// GetRun returns one run with its counts.
func (r *Roster) GetRun(id domain.RunID) (Run, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	rn, ok := r.runs[id]
	if !ok {
		return Run{}, false
	}
	return r.count(rn), true
}

// count fills a run's agent counts and spend from its agents.
func (r *Roster) count(rn *run) Run {
	out := rn.Run
	out.Agents = len(rn.agents)
	for _, id := range rn.agents {
		a := r.agents[id]
		switch a.Status {
		case domain.AgentDone:
			out.Done++
		case domain.AgentFailed:
			out.Failed++
		case domain.AgentIdle, domain.AgentThinking, domain.AgentWorking, domain.AgentTalking, domain.AgentVerifying:
			out.Active++
		}
		if a.Liveness != domain.Live {
			out.Stale++
		}
		out.Tokens += a.Tokens
		out.Cost += a.Cost
	}
	return out
}

// RunAgents returns at most limit of run's agents from offset on, in
// the order they joined, and how many the run has: a view copies only
// the rows it shows.
func (r *Roster) RunAgents(id domain.RunID, offset, limit int) ([]Summary, int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	rn, ok := r.runs[id]
	if !ok {
		return nil, 0
	}
	total := len(rn.agents)
	offset = min(max(0, offset), total)
	end := min(total, offset+max(0, limit))
	out := make([]Summary, 0, end-offset)
	for _, a := range rn.agents[offset:end] {
		out = append(out, r.agents[a].Summary)
	}
	return out, total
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
		for _, ch := range r.watchers {
			select {
			case ch <- struct{}{}:
			default:
			}
		}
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
	switch e := e.(type) {
	case domain.PlanReady:
		for _, l := range e.Layers {
			for _, s := range l.Steps {
				m := e.Meta
				m.Agent = s.Agent
				_, known := r.agents[s.Agent]
				a := r.agent(s.Agent, m)
				a.Layer, a.Step, a.Category, a.Note = l.Layer, s.Step, s.Category, s.Brief
				if !known {
					// Planned is not started: the clock starts with
					// the agent's own first event.
					a.Started, a.Last = time.Time{}, time.Time{}
				}
			}
		}
		return len(e.Layers) > 0
	case domain.RunChanged:
		rn := r.run(e.Run, e.Meta)
		if rn == nil {
			return false
		}
		rn.Label, rn.Task, rn.Status, rn.Note = e.Label, e.Task, e.Status, e.Note
		if e.Status.Terminal() {
			rn.Ended = e.At
		}
		return true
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
		a.Ended = time.Time{}
		if e.Status.Terminal() {
			a.Ended = m.At
		}
		r.write(a, Entry{Kind: KindStatus, Status: e.Status}, e.Note)
	case domain.AgentStreamed:
		r.chunk(r.agent(m.Agent, m), e.Chunk)
	case domain.AgentSaid:
		a := r.agent(m.Agent, m)
		r.write(a, Entry{Kind: KindSaid, Peer: e.To}, e.Text)
		a.Activity = r.line(e.Text)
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
	case domain.UsageRecorded:
		a := r.agent(m.Agent, m)
		a.Tokens += e.Usage.Total()
		a.Usage = a.Usage.Add(e.Usage)
		a.Cost += e.Cost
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
		r.speaking(a)
	case domain.ThinkingDelta:
		r.write(a, Entry{Kind: KindThinking}, c.Text)
		r.speaking(a)
	case domain.ToolCallChunk:
		preview := c.Call.Preview(r.o.PreviewRunes)
		r.write(a, Entry{Kind: KindTool, Tool: c.Call.Name}, preview)
		a.Activity = r.line(string(c.Call.Name) + " " + preview)
	case domain.ToolResultChunk:
		r.write(a, Entry{Kind: KindResult, Failed: c.Result.IsError}, c.Result.Content)
	default:
		a.Version++
	}
}

// speaking sets a's activity to the tail of what it is saying now. It
// reads at most PreviewRunes runes' worth of bytes, so a long answer
// costs what a short one does.
func (r *Roster) speaking(a *agent) {
	n := len(a.log)
	if n == 0 {
		return
	}
	text := a.log[n-1].text
	if limit := r.o.PreviewRunes * utf8.UTFMax; len(text) > limit {
		text = text[len(text)-limit:]
		for len(text) > 0 && !utf8.RuneStart(text[0]) {
			text = text[1:]
		}
	}
	line := []rune(strings.Join(strings.Fields(string(text)), " "))
	if over := len(line) - r.o.PreviewRunes; over > 0 {
		line = line[over:]
	}
	a.Activity = string(line)
}

// line flattens text to one line of at most PreviewRunes runes.
func (r *Roster) line(text string) string {
	line := []rune(strings.Join(strings.Fields(text), " "))
	if len(line) > r.o.PreviewRunes {
		line = line[:r.o.PreviewRunes]
	}
	return string(line)
}

// agent returns id's state, tracking it first if it is new. An event of
// a run puts the agent in that run.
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
	if a.Started.IsZero() {
		a.Started = m.At
	}
	if m.Session != "" {
		a.Session = m.Session
	}
	if m.Run != "" && a.Run == "" {
		if rn := r.run(m.Run, m); rn != nil {
			a.Run = m.Run
			rn.agents = append(rn.agents, id)
		}
	}
	if m.At.After(a.Last) {
		a.Last = m.At
	}
	a.Version++
	return a
}

// run returns id's state, tracking it first if it is new; nil for no
// run.
func (r *Roster) run(id domain.RunID, m domain.Meta) *run {
	if id == "" {
		return nil
	}
	rn, ok := r.runs[id]
	if !ok {
		if len(r.runIDs) >= r.o.MaxRuns {
			r.evictRun()
		}
		rn = &run{Run: Run{Run: id, Session: m.Session, Started: m.At}}
		r.runs[id] = rn
		r.runIDs = append(r.runIDs, id)
	}
	return rn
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
	id := r.order[i]
	if rn := r.runs[r.agents[id].Run]; rn != nil {
		if j := slices.Index(rn.agents, id); j >= 0 {
			rn.agents = slices.Delete(rn.agents, j, j+1)
		}
	}
	delete(r.agents, id)
	r.order = slices.Delete(r.order, i, i+1)
}

// evictRun forgets the oldest ended run, or the oldest one when none
// has ended, with its agents.
func (r *Roster) evictRun() {
	i := slices.IndexFunc(r.runIDs, func(id domain.RunID) bool { return r.runs[id].Status.Terminal() })
	if i < 0 {
		i = 0
	}
	rn := r.runs[r.runIDs[i]]
	gone := make(map[domain.AgentID]bool, len(rn.agents))
	for _, id := range rn.agents {
		gone[id] = true
		delete(r.agents, id)
	}
	r.order = slices.DeleteFunc(r.order, func(id domain.AgentID) bool { return gone[id] })
	delete(r.runs, rn.Run.Run)
	r.runIDs = slices.Delete(r.runIDs, i, i+1)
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
