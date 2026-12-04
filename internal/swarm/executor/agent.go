package executor

import (
	"context"
	"slices"
	"strings"
	"sync"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/chat"
)

// Conversation is a step agent backed by a chat conversation: the
// shape every step agent takes in the CLI. Close closes its session.
type Conversation struct {
	Conv     *chat.Conversation
	Settings chat.Settings
	Done     func()

	// spent is the usage of every turn so far.
	spent domain.Usage
}

var (
	_ Agent   = (*Conversation)(nil)
	_ Spender = (*Conversation)(nil)
)

// Spender is an agent that knows what its turns cost; a step's result
// carries it.
type Spender interface {
	Spent() (domain.Usage, domain.Micros)
}

// Spent implements Spender: every turn's usage, priced at the agent's
// model.
func (c *Conversation) Spent() (domain.Usage, domain.Micros) {
	return c.spent, c.Settings.Model.Cost(c.spent)
}

// Work runs one turn and returns the answer's text.
func (c *Conversation) Work(ctx context.Context, prompt string) (string, error) {
	var answer strings.Builder
	// fresh is set once a model step is over: the next text starts a new
	// answer (after tool results, or after mail continued the turn).
	fresh := false
	for ch, err := range c.Conv.Send(ctx, c.Settings, prompt) {
		if err != nil {
			return answer.String(), err
		}
		switch d := ch.(type) {
		case domain.TextDelta:
			if fresh {
				answer.Reset()
				fresh = false
			}
			answer.WriteString(d.Text)
		case domain.ToolResultChunk, domain.DoneChunk:
			fresh = true
		case domain.UsageChunk:
			c.spent = c.spent.Add(d.Usage)
		}
	}
	return answer.String(), nil
}

// Close ends the agent.
func (c *Conversation) Close() {
	if c.Done != nil {
		c.Done()
	}
}

// Changes records which paths each agent wrote, from the file broker's
// FileWritten events. Install it as one of the broker's publishers.
type Changes struct {
	mu    sync.Mutex
	paths map[domain.AgentID][]string
}

var _ ChangeLog = (*Changes)(nil)

// NewChanges returns an empty log.
func NewChanges() *Changes { return &Changes{paths: map[domain.AgentID][]string{}} }

// Publish records FileWritten events and ignores the rest.
func (c *Changes) Publish(e domain.Event) int {
	w, ok := e.(domain.FileWritten)
	if !ok || w.Agent == "" {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !slices.Contains(c.paths[w.Agent], w.Path) {
		c.paths[w.Agent] = append(c.paths[w.Agent], w.Path)
	}
	return 1
}

// Changed returns the paths agent wrote, in first-write order.
func (c *Changes) Changed(agent domain.AgentID) []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.paths[agent])
}

// Forget drops agent's record.
func (c *Changes) Forget(agent domain.AgentID) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.paths, agent)
}
