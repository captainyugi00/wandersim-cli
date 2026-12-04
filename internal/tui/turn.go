package tui

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

// Runner runs a conversation turn for submitted text. Its chunks arrive
// in the shell one message each, the moment they are produced.
type Runner interface {
	Send(ctx context.Context, text string) iter.Seq2[domain.Chunk, error]
}

// RunnerFunc adapts a function to Runner.
type RunnerFunc func(ctx context.Context, text string) iter.Seq2[domain.Chunk, error]

// Send implements Runner.
func (f RunnerFunc) Send(ctx context.Context, text string) iter.Seq2[domain.Chunk, error] {
	return f(ctx, text)
}

// turn is the running stream. The provider's iterator is pulled one
// chunk per command, so each chunk becomes one Update with no buffering
// and no goroutine of our own.
// source starts a stream of chunks: a prompt's turn, or a command's.
type source func(ctx context.Context) iter.Seq2[domain.Chunk, error]

type turn struct {
	id          int
	src         source
	entry       *LiveEntry
	next        func() (domain.Chunk, error, bool)
	stop        func()
	ctx         context.Context
	cancel      context.CancelFunc
	interrupted bool
	// asking is the open permission question, if any.
	asking *pendingAsk
}

// chunkMsg carries one pulled chunk.
type chunkMsg struct {
	id    int
	chunk domain.Chunk
	err   error
	more  bool
}

func (t *turn) pull() tea.Cmd {
	id, next := t.id, t.next
	return func() tea.Msg {
		c, err, more := next()
		return chunkMsg{id: id, chunk: c, err: err, more: more}
	}
}

// startTurn runs text and shows its answer as a live entry.
func (m *Model) startTurn(text string) tea.Cmd {
	if m.opts.Runner == nil {
		return nil
	}
	return m.stream(func(ctx context.Context) iter.Seq2[domain.Chunk, error] { return m.opts.Runner.Send(ctx, text) })
}

// stream runs src as the current turn, shown as a live entry.
func (m *Model) stream(src source) tea.Cmd {
	ctx, cancel := context.WithCancel(m.opts.context())
	m.turnSeq++
	entry := m.newEntry()
	next, stop := iter.Pull2(src(ctx))
	m.turn = &turn{id: m.turnSeq, src: src, entry: entry, next: next, stop: stop, ctx: ctx, cancel: cancel}
	m.transcript.Append(entry)
	m.transcript.Bottom()
	m.failed = nil
	return tea.Batch(m.turn.pull(), m.animate(entry), m.opts.Prompts.listen(ctx, m.turnSeq))
}

// newEntry starts an assistant turn's live entry.
func (m *Model) newEntry() *LiveEntry {
	e := newLiveEntry(&m.opts.Text, &m.showThinking)
	e.swarmRows = m.opts.UI.SwarmRows
	e.render = m.opts.Markdown
	return e
}

// onChunk applies a pulled chunk and asks for the next one.
func (m *Model) onChunk(msg chunkMsg) tea.Cmd {
	t := m.turn
	if t == nil || msg.id != t.id {
		return nil
	}
	switch {
	case !msg.more:
		m.endTurn(stateDone, "")
		return m.afterLoopRun(stateDone)
	case msg.err != nil:
		if t.interrupted && errors.Is(msg.err, context.Canceled) {
			m.endTurn(stateInterrupted, "")
			return m.afterLoopRun(stateInterrupted)
		}
		// An API error is named by its card's title; the card below says
		// what to do.
		card, api := m.guidance(msg.err)
		var reason any = msg.err
		if api {
			reason = card.Title
		}
		m.endTurn(stateFailed, fmt.Sprintf(m.opts.Text.Failed, reason, m.retryKey()))
		if api {
			m.transcript.Append(card)
		}
		m.failed = t.src
		return m.afterLoopRun(stateFailed)
	}
	t.entry.apply(msg.chunk, m.opts.now())
	return t.pull()
}

func (m *Model) endTurn(state turnState, failure string) {
	t := m.turn
	// Cancel first: an open question then returns, and the stream's
	// iterator can finish.
	t.cancel()
	t.stop()
	t.entry.finish(state, failure)
	m.turn = nil
	m.refreshInfo()
}

// interrupt stops the running turn; its stream ends with the context's
// error, which finishes the turn as interrupted.
func (m *Model) interrupt() {
	if m.turn != nil {
		m.turn.interrupted = true
		m.turn.cancel()
	}
}

func (m *Model) retryKey() string {
	if keys := m.opts.Keys.Keys(ActRetry); len(keys) > 0 {
		return keys[0]
	}
	return ActRetry.String()
}

// animTick drives spinners and the rise motion while anything moves.
type animTick struct{ gen int }

// animate registers e for ticks, starting them if they were idle.
func (m *Model) animate(e *LiveEntry) tea.Cmd {
	m.animated = append(m.animated, e)
	return m.startTicks()
}

// startTicks starts the animation ticks if they are idle.
func (m *Model) startTicks() tea.Cmd {
	if m.ticking || !m.opts.UI.Animations {
		return nil
	}
	m.ticking = true
	return m.animTick()
}

func (m *Model) animTick() tea.Cmd {
	gen := m.animGen
	return tea.Tick(time.Second/time.Duration(max(1, m.opts.UI.FPS)), func(time.Time) tea.Msg { return animTick{gen: gen} })
}

// onAnim advances every animated entry and stops ticking once all are
// still, so an idle shell costs nothing.
func (m *Model) onAnim(msg animTick) tea.Cmd {
	if msg.gen != m.animGen {
		return nil
	}
	now := m.opts.now()
	live := m.animated[:0]
	for _, e := range m.animated {
		e.tick(now, m.opts.UI.RiseDuration.Std())
		if e.animating() || e.runningTools() {
			live = append(live, e)
		}
	}
	m.animated = live
	livePanel := m.tickPanel(now)
	if len(live) == 0 && !livePanel {
		m.ticking = false
		m.animGen++
		return m.waitPanel()
	}
	return m.animTick()
}
