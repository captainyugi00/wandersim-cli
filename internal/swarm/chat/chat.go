// Package chat runs one agent's conversation turns. A turn streams the
// model's answer through the middleware, runs any tool calls it makes
// and feeds the results back, and persists every message to the session.
// The yielded chunks are the turn as it happens, token by token.
package chat

import (
	"context"
	"errors"
	"iter"
	"slices"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/session"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
)

// Tools runs tool calls. A nil Tools answers every call with an error,
// so the model learns tools are unavailable and carries on.
type Tools interface {
	Specs() []domain.ToolSpec
	Run(ctx context.Context, call domain.ToolCall) domain.ToolResult
}

// showKey carries the running turn's show function to a tool.
type showKey struct{}

// WithShow returns ctx carrying show, for tools run under it: the turn
// that runs them sets it, and tests may. A nil show hides ctx's turn
// from work that outlives it.
func WithShow(ctx context.Context, show func(domain.Chunk) bool) context.Context {
	return context.WithValue(ctx, showKey{}, show)
}

// Show returns where a running tool streams chunks into its agent's
// turn, such as a swarm's progress. It returns false once the turn's
// consumer has stopped. Call it only on the goroutine running the tool.
// Outside a turn, it shows nothing and returns true.
func Show(ctx context.Context) func(domain.Chunk) bool {
	if show, ok := ctx.Value(showKey{}).(func(domain.Chunk) bool); ok && show != nil {
		return show
	}
	return func(domain.Chunk) bool { return true }
}

// Publisher receives agent events.
type Publisher interface{ Publish(e domain.Event) int }

// errNoTools is what the model is told when no tool runner is wired.
const errNoTools = "tool execution is not available in this session"

// ErrStepLimit is returned when a turn exceeds its step budget.
var ErrStepLimit = errors.New("chat: turn exceeded its step limit")

// Settings are a conversation's per-turn choices. They are a value: the
// owner swaps them (a /model or /effort command) between turns.
type Settings struct {
	Model  domain.Model
	Effort domain.Effort
	// Prompt is the system prompt the user chose for the model, sent as
	// written after the built-in one; empty means none.
	Prompt string
	// System is what the CLI adds after it: the runtime manual.
	System   string
	MaxSteps int
	// Goal is the session's goal, kept in the system prompt.
	Goal string
	// Env is the environment block: the conversation fills it from Env
	// once per turn, so it is current and stays the same for the turn.
	Env string
}

// Conversation is one agent talking to one model inside a session.
type Conversation struct {
	Session  *session.Session
	Provider ports.Provider
	Agent    domain.AgentID
	Tools    Tools
	Events   Publisher
	Clock    ports.Clock
	IDs      ports.IDSource
	// Prompts frame what the CLI adds to requests, such as the goal.
	Prompts Prompts
	// Env, when set, describes where the agent runs (OS, shell,
	// directory, git, date, model) for the system prompt.
	Env func(ctx context.Context, model domain.ModelID) string
	// Inbox, when set, is the agent's mailbox. Its letters join the
	// conversation at turn boundaries: before each model call, and after
	// an answer, which then continues the turn.
	Inbox Inbox
}

// Inbox hands over the letters waiting for an agent.
type Inbox interface {
	// Take empties the mailbox and returns its letters, oldest first.
	Take() []domain.Letter
}

// Mark appends a context boundary. A compact mark carries the summary
// that stands in for everything before it.
func (c *Conversation) Mark(ctx context.Context, s Settings, mark domain.Mark, summary string) error {
	m := c.message(domain.RoleSystem)
	m.Mark, m.Text = mark, summary
	return c.Session.Append(ctx, c.Agent, s.Model, m)
}

// request builds a model call for msgs under settings s.
func (c *Conversation) request(s Settings, msgs []domain.Message) domain.Request {
	req := domain.Request{Model: s.Model.ID, System: c.system(s), Messages: msgs, Effort: s.Effort}
	if c.Tools != nil {
		req.Tools = c.Tools.Specs()
	}
	return req
}

// Transcript returns the session's whole transcript.
func (c *Conversation) Transcript(ctx context.Context) ([]domain.Message, error) {
	_, msgs, err := c.Session.Transcript(ctx)
	return msgs, err
}

// Rewind appends a boundary that returns the context to just before the
// message to.
func (c *Conversation) Rewind(ctx context.Context, s Settings, to domain.MessageID) error {
	m := c.message(domain.RoleSystem)
	m.Mark, m.Target = domain.MarkRewind, to
	return c.Session.Append(ctx, c.Agent, s.Model, m)
}

// Footprint estimates the context the next turn would start with.
func (c *Conversation) Footprint(ctx context.Context, s Settings) (domain.Footprint, error) {
	_, history, err := c.Session.Transcript(ctx)
	if err != nil {
		return domain.Footprint{}, err
	}
	return c.request(c.current(ctx, s), domain.Context(history)).Footprint(), nil
}

// Spend meters usage no stored message carries, such as a swarm's
// planning call, as this agent's at s's model.
func (c *Conversation) Spend(s Settings, u domain.Usage) { c.Session.Spend(c.Agent, s.Model, u) }

// Aside streams a one-off answer to instruction over the current
// context: a summary for /compact, a side question for /btw. No tools are
// offered and nothing is stored; the call's usage is metered.
func (c *Conversation) Aside(ctx context.Context, s Settings, instruction string) iter.Seq2[domain.Chunk, error] {
	return func(yield func(domain.Chunk, error) bool) {
		s = c.current(ctx, s)
		_, history, err := c.Session.Transcript(ctx)
		if err != nil {
			yield(nil, err)
			return
		}
		ask := c.message(domain.RoleUser)
		ask.Text = instruction
		req := domain.Request{
			Model: s.Model.ID, System: c.system(s), Effort: s.Effort,
			Messages: append(slices.Clip(domain.Context(history)), ask),
		}
		for chunk, err := range c.Provider.Stream(ctx, req) {
			if err == nil {
				c.publish(chunk)
			}
			if u, ok := chunk.(domain.UsageChunk); ok {
				c.Session.Spend(c.Agent, s.Model, u.Usage)
			}
			if !yield(chunk, err) || err != nil {
				return
			}
		}
	}
}

// Send runs a turn for the user's text under settings s.
func (c *Conversation) Send(ctx context.Context, s Settings, text string) iter.Seq2[domain.Chunk, error] {
	return func(yield func(domain.Chunk, error) bool) {
		s = c.current(ctx, s)
		_, history, err := c.Session.Transcript(ctx)
		if err != nil {
			yield(nil, err)
			return
		}
		user := c.message(domain.RoleUser)
		user.Text = text
		if err := c.Session.Append(ctx, c.Agent, s.Model, user); err != nil {
			yield(nil, err)
			return
		}
		c.loop(ctx, s, append(slices.Clip(domain.Context(history)), user), c.take(), yield)
	}
}

// Wake runs a turn with no message from the user: the letters waiting
// in the agent's mailbox, such as a run's report, join the conversation
// and the model answers them. With none waiting it does nothing.
func (c *Conversation) Wake(ctx context.Context, s Settings) iter.Seq2[domain.Chunk, error] {
	return func(yield func(domain.Chunk, error) bool) {
		s = c.current(ctx, s)
		_, history, err := c.Session.Transcript(ctx)
		if err != nil {
			yield(nil, err)
			return
		}
		if mail := c.take(); len(mail) > 0 {
			c.loop(ctx, s, slices.Clip(domain.Context(history)), mail, yield)
		}
	}
}

// loop runs a turn's model calls over msgs, delivering mail first, and
// the tool calls they make, until the model stops or s.MaxSteps runs
// out.
func (c *Conversation) loop(ctx context.Context, s Settings, msgs []domain.Message, mail []domain.Letter, yield func(domain.Chunk, error) bool) {
	var err error
	for range s.MaxSteps {
		if msgs, err = c.deliver(ctx, s, msgs, mail); err != nil {
			yield(nil, err)
			return
		}
		reply, stop, ok := c.step(ctx, s, msgs, yield)
		if !ok {
			return
		}
		msgs = append(msgs, reply)
		if stop != domain.StopToolUse || len(reply.ToolCalls) == 0 {
			// Letters that arrived during the answer get one of their
			// own: the turn goes on.
			if mail = c.take(); len(mail) == 0 {
				return
			}
			continue
		}
		results, ok := c.runTools(ctx, s, reply.ToolCalls, yield)
		if !ok {
			return
		}
		msgs = append(msgs, results...)
		mail = c.take()
	}
	yield(nil, ErrStepLimit)
}

// take empties the agent's mailbox, if it has one.
func (c *Conversation) take() []domain.Letter {
	if c.Inbox == nil {
		return nil
	}
	return c.Inbox.Take()
}

// deliver records each letter as a user message in the transcript,
// publishes MailDelivered for it, and adds it to msgs.
func (c *Conversation) deliver(ctx context.Context, s Settings, msgs []domain.Message, mail []domain.Letter) ([]domain.Message, error) {
	for _, l := range mail {
		m := c.message(domain.RoleUser)
		m.Text = c.Prompts.letter(l)
		if err := c.Session.Append(context.WithoutCancel(ctx), c.Agent, s.Model, m); err != nil {
			return msgs, err
		}
		msgs = append(msgs, m)
		c.emit(domain.MailDelivered{Meta: c.meta(), From: l.From, Text: l.Text})
	}
	return msgs, nil
}

// step streams one model call, forwarding every chunk, and persists the
// reply, partial if the call failed. ok is false once the turn is over.
func (c *Conversation) step(ctx context.Context, s Settings, msgs []domain.Message, yield func(domain.Chunk, error) bool) (domain.Message, domain.StopReason, bool) {
	req := c.request(s, msgs)
	var acc domain.Accumulator
	var failure error
	stopped := false
	for chunk, err := range c.Provider.Stream(ctx, req) {
		if err != nil {
			failure = err
			break
		}
		acc.Add(chunk)
		c.publish(chunk)
		if !yield(chunk, nil) {
			stopped = true
			break
		}
	}
	reply := acc.Message(domain.NewID[domain.MessageID](c.IDs.NewID()), c.Clock.Now())
	if reply.Text != "" || reply.Thinking != "" || len(reply.ToolCalls) > 0 || reply.Usage.Total() > 0 {
		// Keep what arrived, even from a failed or interrupted call: the
		// user saw it.
		if err := c.Session.Append(context.WithoutCancel(ctx), c.Agent, s.Model, reply); err != nil && failure == nil {
			failure = err
		}
	}
	switch {
	case stopped:
		return reply, acc.Stop(), false
	case failure != nil:
		yield(nil, failure)
		return reply, acc.Stop(), false
	}
	return reply, acc.Stop(), true
}

// runTools executes calls in order, yielding each result as it lands.
func (c *Conversation) runTools(ctx context.Context, s Settings, calls []domain.ToolCall, yield func(domain.Chunk, error) bool) ([]domain.Message, bool) {
	out := make([]domain.Message, 0, len(calls))
	for _, call := range calls {
		res := domain.ToolResult{CallID: call.ID, Content: errNoTools, IsError: true}
		// live is false once the turn's consumer stopped taking chunks
		// a tool showed; nothing more is yielded then.
		live := true
		if c.Tools != nil {
			started := c.Clock.Now()
			c.emit(domain.ToolStarted{Meta: c.meta(), Call: call})
			show := func(ch domain.Chunk) bool {
				live = live && yield(ch, nil)
				return live
			}
			res = c.Tools.Run(WithShow(ctx, show), call)
			res.CallID = call.ID
			c.emit(domain.ToolFinished{Meta: c.meta(), Result: res, Took: c.Clock.Now().Sub(started)})
		}
		msg := c.message(domain.RoleTool)
		msg.ToolResult = &res
		if err := c.Session.Append(context.WithoutCancel(ctx), c.Agent, s.Model, msg); err != nil {
			if live {
				yield(nil, err)
			}
			return nil, false
		}
		if !live {
			return nil, false
		}
		out = append(out, msg)
		chunk := domain.ToolResultChunk{Result: res}
		c.publish(chunk)
		if !yield(chunk, nil) {
			return nil, false
		}
	}
	return out, true
}

func (c *Conversation) message(role domain.Role) domain.Message {
	return domain.Message{ID: domain.NewID[domain.MessageID](c.IDs.NewID()), Role: role, At: c.Clock.Now()}
}

func (c *Conversation) publish(chunk domain.Chunk) {
	c.emit(domain.AgentStreamed{Meta: c.meta(), Chunk: chunk})
}

// emit publishes e, if events are wired.
func (c *Conversation) emit(e domain.Event) {
	if c.Events != nil {
		c.Events.Publish(e)
	}
}

func (c *Conversation) meta() domain.Meta {
	return domain.Meta{At: c.Clock.Now(), Session: c.Session.ID(), Agent: c.Agent}
}
