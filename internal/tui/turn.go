package tui

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"slices"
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
	id     int
	src    source
	entry  *LiveEntry
	next   func() (domain.Chunk, error, bool)
	stop   func()
	ctx    context.Context
	cancel context.CancelFunc
	// cause ends the turn's context with a cause, such as
	// domain.ErrBackground.
	cause       context.CancelCauseFunc
	interrupted bool
	// asking is the open permission question, if any.
	asking *pendingAsk
	// pending are chunks pulled since the last frame, applied together
	// on the next animation tick or other message.
	pending []domain.Chunk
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
	m.turn = m.open(src)
	m.failed = nil
	return tea.Batch(m.turn.pull(), m.animate(m.turn.entry), m.opts.Prompts.listen(m.turn.ctx, m.turn.id))
}

// streamAside runs src beside the turn, as for /btw while a turn runs:
// its answer streams into an entry of its own below the turn's, and
// neither waits for the other.
func (m *Model) streamAside(src source) tea.Cmd {
	t := m.open(src)
	m.asides = append(m.asides, t)
	return tea.Batch(t.pull(), m.animate(t.entry))
}

// open starts pulling src and shows its live entry at the bottom.
func (m *Model) open(src source) *turn {
	ctx, cause := context.WithCancelCause(m.opts.context())
	// A turn that ends on its own leaves work it started knowing why.
	cancel := func() { cause(domain.ErrTurnEnded) }
	m.turnSeq++
	entry := m.newEntry()
	next, stop := iter.Pull2(src(ctx))
	m.transcript.Append(entry)
	m.transcript.Bottom()
	return &turn{id: m.turnSeq, src: src, entry: entry, next: next, stop: stop, ctx: ctx, cancel: cancel, cause: cause}
}

// onAsideChunk applies a side stream's chunk. A side stream ends on its
// own: it fails without a retry and never drains the queue.
func (m *Model) onAsideChunk(t *turn, msg chunkMsg) tea.Cmd {
	var (
		state   turnState
		failure string
	)
	switch {
	case !msg.more:
		state = stateDone
	case msg.err != nil && t.interrupted && errors.Is(msg.err, context.Canceled):
		state = stateInterrupted
	case msg.err != nil:
		state, failure = stateFailed, msg.err.Error()
	default:
		t.entry.apply(msg.chunk, m.opts.now())
		return t.pull()
	}
	t.cancel()
	t.stop()
	t.entry.finish(state, failure)
	m.asides = slices.DeleteFunc(m.asides, func(a *turn) bool { return a == t })
	m.refreshInfo()
	return nil
}

// aside is the side stream numbered id, if it still runs.
func (m *Model) aside(id int) *turn {
	if i := slices.IndexFunc(m.asides, func(a *turn) bool { return a.id == id }); i >= 0 {
		return m.asides[i]
	}
	return nil
}

// newEntry starts an assistant turn's live entry.
func (m *Model) newEntry() *LiveEntry {
	e := newLiveEntry(&m.opts.Text, &m.showThinking)
	e.swarmRows = m.opts.UI.SwarmRows
	e.blockGap = m.opts.UI.Layout.BlockGap
	e.render = m.opts.Markdown
	e.work = newWorkLine(m.opts.UI, m.opts.Text.Working, m.info.Effort, m.opts.Pick, m.opts.now())
	if keys := m.opts.Keys.Keys(ActBackground); len(keys) > 0 {
		e.backgroundKey = keys[0]
	}
	e.outputs, e.ui, e.outputKey = m.opts.Outputs, m.opts.UI, m.keyName(ActToggleOutput)
	return e
}

// onChunk applies a pulled chunk and asks for the next one.
func (m *Model) onChunk(msg chunkMsg) tea.Cmd {
	if a := m.aside(msg.id); a != nil {
		return m.onAsideChunk(a, msg)
	}
	t := m.turn
	if t == nil || msg.id != t.id {
		return nil
	}
	if msg.more && msg.err == nil && m.ticking {
		// Coalesce: a tick is due within one frame and applies every
		// chunk pulled by then, so the entry changes, and re-renders,
		// at most once a frame however fast the model streams.
		t.pending = append(t.pending, msg.chunk)
		return t.pull()
	}
	m.flushChunks()
	var state turnState
	switch {
	case !msg.more:
		m.endTurn(stateDone, "")
		state = stateDone
	case msg.err != nil && t.interrupted && errors.Is(msg.err, context.Canceled):
		m.endTurn(stateInterrupted, "")
		state = stateInterrupted
	case msg.err != nil:
		// An API error is named by its card's title; the card below says
		// what to do.
		card, api := m.guidance(msg.err)
		var reason any = msg.err
		if api {
			reason = card.Title
		}
		m.endTurn(stateFailed, fmt.Sprintf(m.opts.Text.Failed, reason, m.keyName(ActRetry)))
		if api {
			m.transcript.Append(card)
		}
		m.failed = t.src
		state = stateFailed
	default:
		t.entry.apply(msg.chunk, m.opts.now())
		return t.pull()
	}
	return tea.Batch(m.afterLoopRun(state), m.drain(state), m.woken(state))
}

// flushChunks applies the chunks held for the next frame.
func (m *Model) flushChunks() {
	t := m.turn
	if t == nil || len(t.pending) == 0 {
		return
	}
	now := m.opts.now()
	for _, c := range t.pending {
		t.entry.apply(c, now)
	}
	clear(t.pending)
	t.pending = t.pending[:0]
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
// error, which finishes the turn as interrupted. With no turn running
// it stops the side streams instead, so esc twice stops both.
func (m *Model) interrupt() {
	if m.turn != nil {
		m.turn.interrupted = true
		m.turn.cause(domain.ErrInterrupted)
		return
	}
	for _, a := range m.asides {
		a.interrupted = true
		a.cause(domain.ErrInterrupted)
	}
}

// background ends a running swarm's turn and lets the swarm go on: the
// turn's context ends with domain.ErrBackground, which the router reads
// as "keep the run". Other turns are left alone.
func (m *Model) background() tea.Cmd {
	t := m.turn
	if t == nil || !t.entry.swarming() {
		return nil
	}
	t.cause(domain.ErrBackground)
	m.endTurn(stateBackground, "")
	return tea.Batch(m.afterLoopRun(stateBackground), m.drain(stateBackground), m.woken(stateBackground))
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

// animTick schedules the next frame on the wall clock's frame grid
// (tea.Every), not one interval after this frame was handled
// (tea.Tick): a frame handled late does not push every later one back,
// so the spinner keeps a steady beat while the loop is busy.
func (m *Model) animTick() tea.Cmd {
	gen := m.animGen
	return tea.Every(time.Second/time.Duration(max(1, m.opts.UI.FPS)), func(time.Time) tea.Msg { return animTick{gen: gen} })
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
	liveHero := m.tickHero(now)
	liveWorld := m.tickWorld(now)
	if len(live) == 0 && !livePanel && !liveHero && !liveWorld {
		m.ticking = false
		m.animGen++
		return tea.Batch(m.waitPanel(), m.waitWorld())
	}
	return m.animTick()
}
