package tui

import (
	"context"
	"fmt"
	"strconv"

	tea "charm.land/bubbletea/v2"

	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/commands"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/consent"
)

// Offer implements consent.Offerer: it puts a finished run's branch in
// the running turn and blocks until the user picks what to do with it
// (and, for apply now, the merge is done) or the turn ends.
func (p *Prompts) Offer(ctx context.Context, o consent.Offer) (consent.Reply, error) {
	a := &ask{offer: &o, replied: make(chan consent.Reply, 1)}
	return pose(ctx, p, a, a.replied)
}

// offerChoices are the card's options, in consent.Next order.
var offerChoices = []consent.Next{consent.NextApply, consent.NextReview, consent.NextKeep}

// offerCard offers a finished run's branch: apply now, review in /diff,
// or keep it.
type offerCard struct {
	o      consent.Offer
	choice int
	// applying is set while the chosen merge runs.
	applying   bool
	reply      *consent.Reply
	unanswered bool
	first      int
}

func (c *offerCard) open() bool { return c.reply == nil && !c.unanswered }

// offerDone carries a finished apply back to the card that started it.
type offerDone struct {
	card    *offerCard
	entry   *LiveEntry
	applied consent.Applied
}

// onOffer shows the offer in the running turn. An apply that already
// happened (swarm.apply auto) is shown and answered at once.
func (m *Model) onOffer(a *ask) tea.Cmd {
	t := m.turn
	card := &offerCard{o: *a.offer}
	t.entry.blocks = append(t.entry.blocks, &block{kind: blockOffer, offer: card})
	t.entry.touch()
	m.transcript.Bottom()
	if done := a.offer.Done; done != nil {
		card.reply = &consent.Reply{Next: consent.NextApply, Applied: *done}
		a.replied <- *card.reply
		return m.opts.Prompts.listen(t.ctx, t.id)
	}
	t.asking = &pendingAsk{ask: a, offer: card}
	return nil
}

// settleOffer answers the open offer and listens for the next question.
func (m *Model) settleOffer(r consent.Reply) tea.Cmd {
	t := m.turn
	p := t.asking
	p.offer.reply = &r
	p.ask.replied <- r
	t.asking = nil
	t.entry.touch()
	return m.opts.Prompts.listen(t.ctx, t.id)
}

// pickOffer acts on choice: apply now runs the merge off the update
// loop; review opens /diff; keep keeps the branch.
func (m *Model) pickOffer(c *offerCard, choice int) tea.Cmd {
	next := offerChoices[choice]
	switch next {
	case consent.NextApply:
		if c.o.Apply == nil {
			return m.settleOffer(consent.Reply{Next: consent.NextKeep})
		}
		c.applying, c.choice = true, choice
		m.turn.entry.touch()
		ctx, apply, entry := m.turn.ctx, c.o.Apply, m.turn.entry
		return func() tea.Msg { return offerDone{card: c, entry: entry, applied: apply(ctx)} }
	case consent.NextReview:
		return tea.Batch(m.settleOffer(consent.Reply{Next: next}), m.openCommand(commands.DiffName))
	case consent.NextKeep:
	}
	return m.settleOffer(consent.Reply{Next: consent.NextKeep})
}

// onOfferDone ends an apply: its card shows how it went.
func (m *Model) onOfferDone(msg offerDone) tea.Cmd {
	reply := consent.Reply{Next: consent.NextApply, Applied: msg.applied}
	if t := m.turn; t != nil && t.asking != nil && t.asking.offer == msg.card {
		return m.settleOffer(reply)
	}
	// The turn ended while the merge ran: the card still says how it went.
	msg.card.reply, msg.card.unanswered = &reply, false
	msg.entry.touch()
	return nil
}

// offerKey handles a key while an offer is open: up and down pick,
// digits and enter answer, esc keeps the branch. Keys wait while the
// merge runs.
func (m *Model) offerKey(msg tea.KeyPressMsg, act Action, bound bool) (tea.Cmd, bool) {
	c := m.turn.asking.offer
	if c.applying {
		return nil, true
	}
	if n, err := strconv.Atoi(msg.Text); err == nil && n >= 1 && n <= len(offerChoices) {
		return m.pickOffer(c, n-1), true
	}
	if !bound {
		return nil, true
	}
	switch act {
	case ActUp:
		c.choice = (c.choice + len(offerChoices) - 1) % len(offerChoices)
	case ActDown:
		c.choice = (c.choice + 1) % len(offerChoices)
	case ActSubmit:
		return m.pickOffer(c, c.choice), true
	case ActInterrupt:
		return m.pickOffer(c, len(offerChoices)-1), true
	default:
		return nil, false
	}
	m.turn.entry.touch()
	return nil, true
}

// clickOffer answers when one of the card's options is clicked.
func (m *Model) clickOffer(c *offerCard, line int) (tea.Cmd, bool) {
	if i := line - c.first; !c.applying && i >= 0 && i < len(offerChoices) {
		return m.pickOffer(c, i), true
	}
	return nil, false
}

// offerLines renders the offer; once answered it shrinks to what
// became of the branch, wrapped so a refusal reads whole.
func (e *LiveEntry) offerLines(k *kit.Kit, c *offerCard, width, at int) []string {
	g := k.Glyphs()
	if !c.open() {
		mark, tone, label := g.Cross, kit.ToneMuted, e.text.Unanswered
		if r := c.reply; r != nil {
			switch r.Next {
			case consent.NextApply:
				mark, tone, label = g.Cross, kit.ToneDanger, r.Applied.Text
				if r.Applied.OK {
					mark, tone = g.Check, kit.ToneSuccess
				}
			case consent.NextReview:
				mark, label = g.Section, fmt.Sprintf(e.text.OfferReviewing, c.o.Branch, c.o.Label)
			case consent.NextKeep:
				mark, label = g.Section, fmt.Sprintf(e.text.OfferKept, c.o.Branch, c.o.Label)
			}
		}
		return k.Wrap(label, width, kit.ToneMuted, k.Paint(tone, mark)+" ", "  ")
	}
	out := k.Wrap(fmt.Sprintf(e.text.OfferQuestion, c.o.Label, c.o.Branch), width, kit.ToneStrong, k.Paint(kit.TonePrimary, g.Question)+" ", "  ")
	c.first = at + len(out)
	labels := []string{e.text.OfferApply, e.text.OfferReview, e.text.OfferKeep}
	out = append(out, choiceRows(k, labels, c.choice, width)...)
	hint := e.text.OfferHint
	if c.applying {
		hint = e.text.OfferApplying
	}
	return append(out, k.Truncate("  "+k.Paint(kit.ToneDim, hint), width))
}
