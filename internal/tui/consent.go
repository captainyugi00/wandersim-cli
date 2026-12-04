package tui

import (
	"context"
	"fmt"
	"math"
	"strconv"

	tea "charm.land/bubbletea/v2"

	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/consent"
)

// Consent implements consent.Asker: it puts the swarm question in the
// running turn and blocks until the user answers or the turn ends.
func (p *Prompts) Consent(ctx context.Context, q consent.Question) (consent.Answer, error) {
	a := &ask{question: &q, agreed: make(chan consent.Answer, 1)}
	return pose(ctx, p, a, a.agreed)
}

// pose hands a to the shell and waits for its answer on reply, or for
// ctx to end.
func pose[T any](ctx context.Context, p *Prompts, a *ask, reply <-chan T) (T, error) {
	var zero T
	select {
	case p.asks <- a:
	case <-ctx.Done():
		return zero, ctx.Err()
	}
	select {
	case ans := <-reply:
		return ans, nil
	case <-ctx.Done():
		return zero, ctx.Err()
	}
}

// Consent card choices, in display order.
const (
	choiceSwarm = iota
	choiceSingle
	consentChoices
)

// maxAgentCount keeps a typed agent count from overflowing; the count
// is otherwise unlimited.
const maxAgentCount = math.MaxInt32

// decimal is the base typed agent counts are read in.
const decimal = 10

// consentCard asks whether an agentic prompt runs as a swarm, and with
// how many agents.
type consentCard struct {
	q      consent.Question
	choice int
	agents int
	// typed is set once a digit replaced the proposed count, so later
	// digits append.
	typed      bool
	answer     *consent.Answer
	unanswered bool
	first      int
}

func (c *consentCard) open() bool { return c.answer == nil && !c.unanswered }

// onConsent shows the swarm question in the running turn.
func (m *Model) onConsent(a *ask) {
	t := m.turn
	card := &consentCard{q: *a.question, agents: max(a.question.Agents, 1)}
	t.entry.blocks = append(t.entry.blocks, &block{kind: blockConsent, consent: card})
	t.entry.touch()
	t.asking = &pendingAsk{ask: a, consent: card}
	m.transcript.Bottom()
}

// agree resolves the open swarm question and listens for the next one.
func (m *Model) agree(ans consent.Answer) tea.Cmd {
	t := m.turn
	p := t.asking
	p.consent.answer = &ans
	p.ask.agreed <- ans
	t.asking = nil
	t.entry.touch()
	return m.opts.Prompts.listen(t.ctx, t.id)
}

// choose answers with choice.
func (m *Model) choose(c *consentCard, choice int) tea.Cmd {
	if choice == choiceSwarm {
		return m.agree(consent.Answer{Swarm: true, Agents: c.agents})
	}
	return m.agree(consent.Answer{})
}

// consentKey handles a key while the swarm question is open: up and
// down pick, left and right or digits set the agent count, enter
// answers and esc keeps the single agent.
func (m *Model) consentKey(msg tea.KeyPressMsg, act Action, bound bool) (tea.Cmd, bool) {
	c := m.turn.asking.consent
	if d, err := strconv.Atoi(msg.Text); err == nil && len(msg.Text) == 1 {
		if !c.typed {
			c.agents, c.typed = 0, true
		}
		if c.agents <= (maxAgentCount-d)/decimal {
			c.agents = c.agents*decimal + d
		}
		c.choice = choiceSwarm
		m.turn.entry.touch()
		return nil, true
	}
	if !bound {
		return nil, true
	}
	switch act {
	case ActUp, ActDown:
		c.choice = (c.choice + 1) % consentChoices
	case ActLeft:
		c.agents = max(c.agents-1, 1)
	case ActRight:
		c.agents = min(c.agents+1, maxAgentCount)
	case ActBackspace:
		c.agents, c.typed = c.agents/decimal, true
	case ActSubmit:
		if c.choice == choiceSwarm && c.agents < 1 {
			return nil, true
		}
		return m.choose(c, c.choice), true
	case ActInterrupt:
		return m.agree(consent.Answer{}), true
	default:
		return nil, false
	}
	m.turn.entry.touch()
	return nil, true
}

// clickConsent answers when one of the card's options is clicked.
func (m *Model) clickConsent(c *consentCard, line int) (tea.Cmd, bool) {
	if i := line - c.first; i >= 0 && i < consentChoices && (i != choiceSwarm || c.agents > 0) {
		return m.choose(c, i), true
	}
	return nil, false
}

// consentLines renders the swarm question; once answered it shrinks to
// one line.
func (e *LiveEntry) consentLines(k *kit.Kit, c *consentCard, width, at int) []string {
	g := k.Glyphs()
	if !c.open() {
		mark, tone, label := g.Cross, kit.ToneMuted, e.text.Unanswered
		if c.answer != nil {
			mark, label = g.Check, e.text.ConsentSingled
			if c.answer.Swarm {
				tone, label = kit.ToneSuccess, fmt.Sprintf(e.text.ConsentSwarmed, kit.Count(int64(c.answer.Agents)))
			}
		}
		return []string{k.Truncate(k.Paint(tone, mark)+" "+k.Paint(kit.ToneMuted, label), width)}
	}
	out := []string{k.Truncate(k.Paint(kit.TonePrimary, g.Question)+" "+k.Paint(kit.ToneStrong, e.text.ConsentQuestion), width)}
	c.first = at + len(out)
	labels := []string{
		fmt.Sprintf(e.text.ConsentSwarm, kit.Count(int64(c.agents))),
		e.text.ConsentSingle,
	}
	out = append(out, choiceRows(k, labels, c.choice, width)...)
	return append(out, k.Truncate("  "+k.Paint(kit.ToneDim, e.text.ConsentHint), width))
}

// choiceRows renders a card's numbered options, the chosen one marked:
// the rows the permission, consent and offer cards share.
func choiceRows(k *kit.Kit, labels []string, choice, width int) []string {
	g := k.Glyphs()
	out := make([]string, 0, len(labels))
	for i, label := range labels {
		prefix, tone := "  ", kit.ToneMuted
		if i == choice {
			prefix, tone = g.Select+" ", kit.ToneText
		}
		row := k.Paint(kit.TonePrimary, prefix) + k.Paint(kit.ToneDim, strconv.Itoa(i+1)+" ") + k.Paint(tone, label)
		out = append(out, k.Truncate("  "+row, width))
	}
	return out
}

// swarmLines renders a swarm's progress: a line per layer, then its
// steps, at most rows of them.
func (e *LiveEntry) swarmLines(k *kit.Kit, p domain.SwarmProgress, width, rows int) []string {
	g := k.Glyphs()
	var out []string
	for _, l := range p.Layers {
		mark, tone := e.statusMark(k, l.Status)
		head := k.Paint(tone, mark) + " " + k.Paint(kit.ToneStrong, string(l.Layer)) + " " +
			k.Paint(kit.ToneMuted, fmt.Sprintf(e.text.SwarmLayer, l.Done, l.Total))
		out = append(out, k.Truncate(head, width))
		for i, s := range l.Steps {
			if rows > 0 && i == rows {
				out = append(out, k.Truncate("    "+k.Paint(kit.ToneDim, fmt.Sprintf(e.text.SwarmMore, len(l.Steps)-rows)), width))
				break
			}
			mark, tone := e.statusMark(k, s.Status)
			note := s.Note
			if note == "" {
				note = s.Brief
			}
			row := "  " + k.Paint(kit.ToneDim, g.Box.Vertical) + " " + k.Paint(tone, mark) + " " +
				k.Paint(kit.ToneText, string(s.Step)) + " " + k.Paint(kit.ToneMuted, note)
			out = append(out, k.Truncate(row, width))
		}
	}
	return out
}

// statusMark is an agent or layer status's mark and tone; running ones
// spin.
func (e *LiveEntry) statusMark(k *kit.Kit, s domain.AgentStatus) (string, kit.Tone) {
	return agentMark(k, s, e.spinner(k))
}

// agentMark is an agent status's mark and tone, with active as the mark
// of one at work.
func agentMark(k *kit.Kit, s domain.AgentStatus, active string) (string, kit.Tone) {
	g := k.Glyphs()
	switch s {
	case domain.AgentDone:
		return g.Check, kit.ToneSuccess
	case domain.AgentFailed:
		return g.Cross, kit.ToneDanger
	case domain.AgentIdle:
		return g.Section, kit.ToneDim
	case domain.AgentThinking, domain.AgentWorking, domain.AgentVerifying, domain.AgentTalking:
		return active, kit.TonePrimary
	}
	return g.Section, kit.ToneDim
}
