package tui

import (
	"context"
	"fmt"
	"strconv"

	tea "charm.land/bubbletea/v2"

	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/consent"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/permission"
)

// Prompts carries permission questions from a running turn to the
// shell. It implements permission.Asker: Ask blocks until the user
// answers in the shell or the turn ends.
type Prompts struct{ asks chan *ask }

// NewPrompts returns an empty bridge.
func NewPrompts() *Prompts { return &Prompts{asks: make(chan *ask)} }

// ask is one question from a turn: a tool permission, or, when
// question is set, whether to run the prompt as a swarm.
type ask struct {
	req   permission.Request
	reply chan domain.Decision

	question *consent.Question
	agreed   chan consent.Answer
}

// decline answers a question nobody will see: deny, or single agent.
func (a *ask) decline() {
	if a.question != nil {
		a.agreed <- consent.Answer{}
		return
	}
	a.reply <- domain.Deny
}

// Ask implements permission.Asker.
func (p *Prompts) Ask(ctx context.Context, r permission.Request) (domain.Decision, error) {
	a := &ask{req: r, reply: make(chan domain.Decision, 1)}
	select {
	case p.asks <- a:
	case <-ctx.Done():
		return domain.Deny, ctx.Err()
	}
	select {
	case d := <-a.reply:
		return d, nil
	case <-ctx.Done():
		return domain.Deny, ctx.Err()
	}
}

// askMsg delivers a question for turn id.
type askMsg struct {
	id  int
	ask *ask
}

// listen waits for the turn's next question; it returns nil once the
// turn's context ends, so no command outlives its turn.
func (p *Prompts) listen(ctx context.Context, id int) tea.Cmd {
	if p == nil {
		return nil
	}
	return func() tea.Msg {
		select {
		case a := <-p.asks:
			return askMsg{id: id, ask: a}
		case <-ctx.Done():
			return nil
		}
	}
}

// askCard is a permission question inside a turn.
type askCard struct {
	req    permission.Request
	choice int
	// answer is set once decided; unanswered marks a turn that ended first.
	answer     *domain.Decision
	unanswered bool
	// first is the rendered line of the first option, from the latest
	// render, so a click can find it.
	first int
}

func (c *askCard) open() bool { return c.answer == nil && !c.unanswered }

// onAsk shows a question in the running turn.
func (m *Model) onAsk(msg askMsg) {
	t := m.turn
	if t == nil || msg.id != t.id {
		msg.ask.decline()
		return
	}
	if msg.ask.question != nil {
		m.onConsent(msg.ask)
		return
	}
	card := &askCard{req: msg.ask.req}
	t.entry.blocks = append(t.entry.blocks, &block{kind: blockAsk, ask: card})
	t.entry.touch()
	t.asking = &pendingAsk{ask: msg.ask, card: card}
	m.transcript.Bottom()
}

// pendingAsk is the open question: card for a permission, consent for
// the swarm question.
type pendingAsk struct {
	ask     *ask
	card    *askCard
	consent *consentCard
}

// answer resolves the open question and listens for the next one.
func (m *Model) answer(d domain.Decision) tea.Cmd {
	t := m.turn
	p := t.asking
	p.card.answer = &d
	p.ask.reply <- d
	t.asking = nil
	t.entry.touch()
	return m.opts.Prompts.listen(t.ctx, t.id)
}

// askKey handles a key while a question is open. It reports whether the
// key belonged to the question.
func (m *Model) askKey(msg tea.KeyPressMsg, act Action, bound bool) (tea.Cmd, bool) {
	if m.turn.asking.consent != nil {
		return m.consentKey(msg, act, bound)
	}
	card := m.turn.asking.card
	options := card.req.Choices()
	if n, err := strconv.Atoi(msg.Text); err == nil && n >= 1 && n <= len(options) {
		return m.answer(options[n-1]), true
	}
	if !bound {
		return nil, true
	}
	switch act {
	case ActUp:
		card.choice = (card.choice + len(options) - 1) % len(options)
	case ActDown:
		card.choice = (card.choice + 1) % len(options)
	case ActSubmit:
		return m.answer(options[card.choice]), true
	case ActInterrupt:
		return m.answer(domain.Deny), true
	default:
		return nil, false
	}
	m.turn.entry.touch()
	return nil, true
}

// clickAsk answers the open question when one of its options is clicked.
func (m *Model) clickAsk(e Entry, line int) (tea.Cmd, bool) {
	t := m.turn
	if t == nil || t.asking == nil || e != t.entry {
		return nil, false
	}
	if t.asking.consent != nil {
		return m.clickConsent(t.asking.consent, line)
	}
	i := line - t.asking.card.first
	if options := t.asking.card.req.Choices(); i >= 0 && i < len(options) {
		return m.answer(options[i]), true
	}
	return nil, false
}

// askLines renders a question: what the tool wants, the options with the
// selection marked, and the keys. Once answered it shrinks to one line.
func (e *LiveEntry) askLines(k *kit.Kit, c *askCard, width, at int) []string {
	g := k.Glyphs()
	name := string(c.req.Call.Name)
	if !c.open() {
		label := e.text.Unanswered
		if c.answer != nil {
			switch *c.answer {
			case domain.AllowOnce, domain.AllowAlways:
				// A grant is a quiet note, not a tool line: the tool's
				// own line follows it.
				label = e.text.AllowedOnce
				if *c.answer == domain.AllowAlways {
					label = e.text.AllowedAlways
				}
				return []string{k.Truncate(k.Paint(kit.ToneDim, g.Note+" "+name+" "+label), width)}
			case domain.Deny:
				label = e.text.Denied
			}
		}
		return []string{k.Truncate(k.Paint(kit.ToneDanger, g.Cross)+" "+k.Paint(kit.ToneStrong, name)+" "+k.Paint(kit.ToneMuted, label), width)}
	}
	question, subject := fmt.Sprintf(e.text.PermissionQuestion, name), name
	switch {
	case c.req.Note != "":
		question = fmt.Sprintf(e.text.ConfirmQuestion, name, c.req.Site, c.req.Note)
	case c.req.Site != "":
		question, subject = fmt.Sprintf(e.text.SiteQuestion, name, c.req.Site), c.req.Site
	}
	out := []string{k.Truncate(k.Paint(kit.TonePrimary, g.Question)+" "+
		k.Paint(kit.ToneStrong, question)+" "+
		k.Paint(kit.ToneMuted, compactArgs(c.req.Call.Args)), width)}
	c.first = at + len(out)
	for i, d := range c.req.Choices() {
		label := e.decisionLabel(d, subject)
		prefix, tone := "  ", kit.ToneMuted
		if i == c.choice {
			prefix, tone = g.Select+" ", kit.ToneText
		}
		row := k.Paint(kit.TonePrimary, prefix) + k.Paint(kit.ToneDim, strconv.Itoa(i+1)+" ") + k.Paint(tone, label)
		out = append(out, k.Truncate("  "+row, width))
	}
	return append(out, k.Truncate("  "+k.Paint(kit.ToneDim, e.text.PermissionHint), width))
}

// decisionLabel names an answer; subject is the tool or site "always"
// covers.
func (e *LiveEntry) decisionLabel(d domain.Decision, subject string) string {
	switch d {
	case domain.AllowOnce:
		return e.text.AllowOnce
	case domain.AllowAlways:
		return fmt.Sprintf(e.text.AllowAlways, subject)
	case domain.Deny:
		return e.text.Deny
	}
	return d.String()
}
