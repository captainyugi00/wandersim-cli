package world

import (
	"context"
	"sync"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/brand/pixel"
	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

// Source produces events on its own clock, such as the demo swarm. Due
// returns the events due at now.
type Source interface {
	Due(now time.Time) []domain.Event
	// Running reports whether more events will come.
	Running() bool
}

// SceneOptions wires a scene.
type SceneOptions struct {
	Content *Content
	Config  config.World
	// FPS is the shell's frame rate; the world steps at the lower of it
	// and Config.FPS.
	FPS int
	// Feed is the live event stream, usually a bus subscription; nil for
	// none. Unsubscribe releases it when the scene closes.
	Feed        <-chan domain.Event
	Unsubscribe func()
	// Plan lays out the rooms up front, when known.
	Plan *Plan
	// Source adds events of its own, such as the demo's.
	Source Source
	// Demo marks the scene's agents as made up: its census line starts
	// with the demo marker, so a demo is never taken for a real swarm.
	Demo bool
	// Accept, when set, keeps only the feed's events it returns true
	// for, such as one swarm run's out of the whole bus.
	Accept func(domain.Event) bool
}

// accepts reports whether the scene shows e.
func (o SceneOptions) accepts(e domain.Event) bool { return o.Accept == nil || o.Accept(e) }

// Scene is a world on screen: it drains the feed on every tick, steps
// the world at the capped frame rate, and renders through a pixel
// encoder that only re-encodes changed rows. It implements the /world
// view's commands.Scene.
type Scene struct {
	opts  SceneOptions
	world *World
	frame time.Duration

	mu      sync.Mutex
	pending []domain.Event

	stop     chan struct{}
	stopOnce sync.Once

	last    time.Time
	started bool
	version uint64

	canvas *pixel.Canvas
	enc    *pixel.Encoder
	cache  struct {
		version       uint64
		k             *kit.Kit
		width, height int
		lines         []string
	}
}

// NewScene returns a scene showing a fresh world.
func NewScene(o SceneOptions) *Scene {
	fps := max(1, min(o.Config.FPS, max(1, o.FPS)))
	s := &Scene{
		opts: o, world: New(o.Content, o.Config), frame: time.Second / time.Duration(fps),
		stop: make(chan struct{}), canvas: pixel.NewCanvas(0, 0),
	}
	if o.Plan != nil {
		s.world.SetPlan(*o.Plan)
	}
	s.world.demo = o.Demo
	return s
}

// World returns the scene's world, for tests and benchmarks.
func (s *Scene) World() *World { return s.world }

// Tick applies waiting events and steps the world when a frame is due.
func (s *Scene) Tick(now time.Time) {
	if !s.started {
		s.started, s.last = true, now
		s.world.now = now
	}
	applied := s.drain(now)
	steps := 0
	for now.Sub(s.last) >= s.frame && steps < s.opts.Config.MaxCatchUp {
		s.last = s.last.Add(s.frame)
		steps++
		s.world.Step(s.last)
	}
	if now.Sub(s.last) >= s.frame {
		// Too far behind: drop the backlog rather than replay it.
		s.last = now
	}
	if applied > 0 || steps > 0 {
		s.version++
	}
}

// drain applies up to Config.DrainLimit events: the woken one, then the
// feed's, then the source's.
func (s *Scene) drain(now time.Time) int {
	limit := s.opts.Config.DrainLimit
	s.mu.Lock()
	queued := s.pending
	s.pending = nil
	s.mu.Unlock()
	n := 0
	for _, e := range queued {
		s.world.Apply(e)
		n++
	}
	for n < limit && s.opts.Feed != nil {
		select {
		case e, ok := <-s.opts.Feed:
			if !ok {
				return n
			}
			if s.opts.accepts(e) {
				s.world.Apply(e)
				n++
			}
			continue
		default:
		}
		break
	}
	if s.opts.Source != nil {
		for _, e := range s.opts.Source.Due(now) {
			s.world.Apply(e)
			n++
		}
	}
	return n
}

// Animating reports whether the scene needs frames: the world moves, or
// the source has more to say.
func (s *Scene) Animating() bool {
	s.mu.Lock()
	queued := len(s.pending) > 0
	s.mu.Unlock()
	return queued || s.world.Animating() || (s.opts.Source != nil && s.opts.Source.Running())
}

// Wait blocks until an event arrives, the scene closes or ctx ends. It
// reports whether the shell should tick again.
func (s *Scene) Wait(ctx context.Context) bool {
	for {
		select {
		case e, ok := <-s.opts.Feed:
			if !ok {
				return false
			}
			if !s.opts.accepts(e) {
				continue
			}
			s.mu.Lock()
			s.pending = append(s.pending, e)
			s.mu.Unlock()
			return true
		case <-s.stop:
			return false
		case <-ctx.Done():
			return false
		}
	}
}

// Prime applies events at once, before the first frame: the state a
// scene opened late starts from.
func (s *Scene) Prime(events []domain.Event) {
	for _, e := range events {
		s.world.Apply(e)
	}
	s.version++
}

// Close releases the feed and wakes a pending Wait.
func (s *Scene) Close() {
	s.stopOnce.Do(func() {
		close(s.stop)
		if s.opts.Unsubscribe != nil {
			s.opts.Unsubscribe()
		}
	})
}

// Select moves the selection; ToggleThinking shows or hides thinking.
func (s *Scene) Select(delta int) {
	s.world.Select(delta)
	s.version++
}

// Pick selects agent id, if the world has it.
func (s *Scene) Pick(id domain.AgentID) {
	if s.world.Pick(id) {
		s.version++
	}
}

// Selected is the selected agent, or "" when none is.
func (s *Scene) Selected() domain.AgentID {
	if s.world.selected == nil {
		return ""
	}
	return s.world.selected.id
}

// ToggleThinking shows or hides thinking in the dialogue box.
func (s *Scene) ToggleThinking() {
	s.world.ToggleThinking()
	s.version++
}

// Resize fits the world to width cells and height rows (0: the
// configured size), so it lays out and walks between frames.
func (s *Scene) Resize(width, height int) {
	rows, _ := s.worldRows(height)
	s.world.Resize(width, rows*pixel.PixelsPerCell)
}

// worldRows is how many rows the pixel area gets out of height, and
// whether the dialogue box still fits under it. The scene never takes
// more than height: when the world would drop below its minimum, the
// dialogue box gives up its rows first.
func (s *Scene) worldRows(height int) (rows int, dialogue bool) {
	cfg := s.opts.Config
	if height <= 0 {
		return cfg.Rows, true
	}
	if avail := height - s.chromeRows(); avail >= cfg.MinRows {
		return min(cfg.Rows, avail), true
	}
	return max(1, min(cfg.Rows, height-censusRows)), false
}

// Height is how many lines Lines renders in height rows (0: the
// configured size).
func (s *Scene) Height(height int) int {
	rows, dialogue := s.worldRows(height)
	if dialogue {
		return rows + s.chromeRows()
	}
	return rows + censusRows
}

// censusRows is the census line above the world.
const censusRows = 1

// chromeRows are the rows around the pixel area: the census line and
// the dialogue box with its borders.
func (s *Scene) chromeRows() int {
	const borders = 2
	return censusRows + s.opts.Config.DialogueRows + borders
}

// Lines renders the census, the world and the dialogue box in width
// cells and at most height rows (0: the configured size). Rendering is
// memoized on the scene's version, so an unchanged scene costs nothing
// and the same state always renders the same lines.
func (s *Scene) Lines(k *kit.Kit, width, height int) []string {
	c := &s.cache
	if c.lines != nil && c.version == s.version && c.k == k && c.width == width && c.height == height {
		return c.lines
	}
	rows, dialogue := s.worldRows(height)
	s.Resize(width, height)
	if s.world.layoutDirty {
		// A new size lays out now, so the frame is never drawn stale.
		s.world.layout()
	}
	for _, r := range s.world.shownRooms {
		if r.dirty {
			s.world.seat(r)
		}
	}
	s.canvas.Resize(width, rows*pixel.PixelsPerCell)
	if s.enc == nil || c.k != k {
		s.enc = pixel.NewEncoder(pixel.ProfileFor(s.opts.Config.Colors), k.Glyphs().HalfBlock)
	}
	s.world.Draw(s.canvas, k)
	lines := make([]string, 0, rows+s.chromeRows())
	lines = append(lines, k.Truncate(s.world.Summary(k), width))
	lines = append(lines, s.enc.Encode(s.canvas)...)
	if dialogue {
		lines = append(lines, s.world.Dialogue(k, width, s.opts.Config.DialogueRows)...)
	}
	c.version, c.k, c.width, c.height, c.lines = s.version, k, width, height, lines
	return lines
}
