package tui

import (
	"fmt"
	"math/rand/v2"
	"time"
	"unicode/utf8"

	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

// The working line is the live turn's last line while it runs (#217):
// a calm spinner, a verb picked for the turn, then elapsed time, the
// turn's tokens by kind and what it is doing, in the primary tone.
//
//	✶ Wandering… (12s · ↑ 18.4k in (12.1k cached) · ↓ 1.2k out · ∴ 340 thinking · writing)
//
// Everything it shows is a function of state set in Update: the clock
// reading of the last tick or chunk, and the counts. A tick redraws the
// entry only when something the line shows moved.

// workLine is a turn's working line state.
type workLine struct {
	start, now time.Time
	verb       string
	effort     domain.Effort
	motion     kit.WorkingMotion
	// countFrames is how many frames a count takes to catch up.
	countFrames int
	// usage is the exact usage of the turn's finished model calls; the
	// runes are streamed since the last usage report, and estimated.
	usage                domain.Usage
	outRunes, thinkRunes int
	// shown is the counts as drawn, easing toward goal, the target they
	// last saw, with left frames to go.
	shown, goal domain.Usage
	left        int
	// retryAt is when the stream broke and began its retry delay.
	retryAt time.Time
	// key is what the line showed at the last tick.
	key workKey
}

// workKey is everything about the line that moves with time.
type workKey struct {
	glyph, shimmer int
	second         int64
	shown          domain.Usage
	retry          int64
}

// WorkingMotion is the working line's pace from the UI config, for
// every view that draws the line.
func WorkingMotion(ui config.UI) kit.WorkingMotion {
	return kit.WorkingMotion{
		Glyph: ui.Working.GlyphInterval.Std(), Shimmer: ui.Working.ShimmerInterval.Std(),
		Band: ui.Working.ShimmerWidth, Animate: ui.Animations,
	}
}

// newWorkLine starts a turn's line at now.
func newWorkLine(ui config.UI, text kit.WorkingText, effort domain.Effort, pick func(int) int, now time.Time) workLine {
	w := workLine{
		start: now, now: now, effort: effort, countFrames: max(1, ui.Working.CountFrames),
		motion: WorkingMotion(ui),
	}
	if n := len(text.Verbs); n > 0 {
		if pick == nil {
			pick = rand.IntN
		}
		w.verb = text.Verbs[pick(n)%n]
	}
	return w
}

// target is the turn's tokens: exact usage plus the estimate of what
// streamed since.
func (w *workLine) target() domain.Usage {
	t := w.usage
	t.OutputTokens += domain.EstimateRunes(w.outRunes)
	t.ThinkingTokens += domain.EstimateRunes(w.thinkRunes)
	return t
}

// count folds a chunk into the counts.
func (w *workLine) count(c domain.Chunk, now time.Time) {
	w.now = now
	switch c := c.(type) {
	case domain.TextDelta:
		w.outRunes += utf8.RuneCountInString(c.Text)
	case domain.ThinkingDelta:
		w.thinkRunes += utf8.RuneCountInString(c.Text)
	case domain.ToolCallChunk:
		w.outRunes += utf8.RuneCount(c.Call.Args) + utf8.RuneCountInString(string(c.Call.Name))
	case domain.UsageChunk:
		w.usage = w.usage.Add(c.Usage)
		w.outRunes, w.thinkRunes = 0, 0
	case domain.Reconnecting:
		w.retryAt = now
	}
	if !w.motion.Animate {
		w.shown = w.target()
	}
}

// settle shows the exact counts, for a turn that ended.
func (w *workLine) settle() { w.shown, w.goal, w.left = w.target(), w.target(), 0 }

// ease moves a drawn count an even share of the way to its target,
// with left frames to go: on the last it lands exactly.
func ease(shown, target int64, left int) int64 {
	return shown + (target-shown)/int64(max(1, left))
}

// advance moves the line to now and reports whether what it shows
// changed. retrying is the retry delay still to wait, if any.
func (w *workLine) advance(now time.Time, retry time.Duration) bool {
	w.now = now
	t := w.target()
	if t != w.goal {
		// A new target: count to it over the next countFrames frames.
		w.goal, w.left = t, w.countFrames
	}
	if w.left > 0 {
		f := w.left
		w.shown = domain.Usage{
			InputTokens:       ease(w.shown.InputTokens, t.InputTokens, f),
			CachedInputTokens: ease(w.shown.CachedInputTokens, t.CachedInputTokens, f),
			OutputTokens:      ease(w.shown.OutputTokens, t.OutputTokens, f),
			ThinkingTokens:    ease(w.shown.ThinkingTokens, t.ThinkingTokens, f),
		}
		w.left--
	}
	k := workKey{second: int64(w.elapsed() / time.Second), shown: w.shown, retry: ceilSeconds(retry)}
	if w.motion.Animate {
		k.glyph = w.glyphStep()
		k.shimmer = kit.ShimmerStep(w.elapsed(), w.motion.Shimmer, utf8.RuneCountInString(w.verb), w.motion.Band)
	}
	moved := k != w.key
	w.key = k
	return moved
}

func (w *workLine) elapsed() time.Duration { return max(0, w.now.Sub(w.start)) }

// glyphStep counts the spinner intervals since the turn started; it
// moves exactly when the spinner's glyph does.
func (w *workLine) glyphStep() int {
	if w.motion.Glyph <= 0 {
		return 0
	}
	return int(w.elapsed() / w.motion.Glyph)
}

// glyph is the spinner glyph shown now, of n: the working line's own
// motion, which running tool cards and swarm marks share.
func (w *workLine) glyph(n int) int {
	if !w.motion.Animate {
		return max(0, n-1)
	}
	return kit.GlyphStep(w.elapsed(), w.motion.Glyph, n)
}

// ceilSeconds is d in whole seconds, rounded up.
func ceilSeconds(d time.Duration) int64 {
	if d <= 0 {
		return 0
	}
	return int64((d + time.Second - 1) / time.Second)
}

// retryLeft is how long the turn still waits before it retries.
func (e *LiveEntry) retryLeft() time.Duration {
	if e.state != stateReconnecting {
		return 0
	}
	return max(0, e.reconnect.Delay-e.work.now.Sub(e.work.retryAt))
}

// working reports whether the turn shows its working line.
func (e *LiveEntry) working() bool {
	return e.state == stateStreaming || e.state == stateReconnecting
}

// workState is the phrase for what the turn does now.
func (e *LiveEntry) workState() string {
	t := &e.text.Working
	if e.waiting() {
		return t.StatePermission
	}
	if e.state == stateReconnecting {
		format := t.StateRetrying
		if e.reconnect.Upstream {
			format = t.StateUpstream
		}
		return fmt.Sprintf(format, kit.Span(time.Duration(ceilSeconds(e.retryLeft()))*time.Second), e.reconnect.Attempt)
	}
	running, name := 0, ""
	for _, b := range e.blocks {
		if b.kind == blockTool && b.card.status == toolRunning {
			running++
			name = string(b.card.call.Name)
		}
	}
	switch {
	case running == 1:
		return fmt.Sprintf(t.StateRunning, name)
	case running > 1:
		return fmt.Sprintf(t.StateRunningMany, running)
	}
	if n := len(e.blocks); n > 0 && e.blocks[n-1].kind == blockText {
		return t.StateWriting
	}
	return fmt.Sprintf(t.StateThinking, e.work.effort)
}

// waiting reports whether the turn waits on the user: a permission,
// swarm or branch question is open.
func (e *LiveEntry) waiting() bool {
	for _, b := range e.blocks {
		switch b.kind {
		case blockAsk:
			if b.ask.open() {
				return true
			}
		case blockConsent:
			if b.consent.open() {
				return true
			}
		case blockOffer:
			if b.offer.open() {
				return true
			}
		case blockThinking, blockText, blockTool, blockNote, blockSwarm:
		}
	}
	return false
}

// workingLine renders the line.
func (e *LiveEntry) workingLine(k *kit.Kit, width int) string {
	u := e.work.shown
	return k.WorkingLine(kit.Working{
		Verb: e.work.verb, Elapsed: e.work.elapsed(),
		In: u.InputTokens, Cached: u.CachedInputTokens, Out: u.OutputTokens, Thinking: u.ThinkingTokens,
		State: e.workState(),
	}, e.work.motion, e.text.Working, width)
}
