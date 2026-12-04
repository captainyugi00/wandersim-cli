package world

import (
	"cmp"
	"fmt"
	"hash/fnv"
	"slices"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

// dir is the way an agent faces.
type dir uint8

const (
	dirDown dir = iota
	dirUp
	dirLeft
	dirRight
	dirCount
)

// bucket groups statuses for drawing order and crowd counters. Lower
// buckets are drawn first when a room is full.
type bucket uint8

const (
	bucketActive bucket = iota
	bucketFailed
	bucketIdle
	bucketDone
	bucketCount
)

func bucketOf(s domain.AgentStatus) bucket {
	switch s {
	case domain.AgentThinking, domain.AgentWorking, domain.AgentTalking, domain.AgentVerifying:
		return bucketActive
	case domain.AgentFailed:
		return bucketFailed
	case domain.AgentDone:
		return bucketDone
	case domain.AgentIdle:
		return bucketIdle
	default:
		return bucketIdle
	}
}

// none marks an agent without a desk or floor slot.
const none = -1

// agent is one agent: its status and place, and, while drawn, where it
// stands and where it is walking.
type agent struct {
	id      domain.AgentID
	order   int
	variant int
	status  domain.AgentStatus
	room    *room
	cat     Category

	shown  bool
	x, y   int
	tx, ty int
	dir    dir
	anim   int
	desk   int
	slot   int

	bubble    string
	bubbleTo  domain.AgentID
	bubbleEnd time.Time

	log log
}

func (a *agent) moving() bool { return a.x != a.tx || a.y != a.ty }

// room is one layer's room.
type room struct {
	id      domain.LayerID
	name    string
	cats    []Category
	members []*agent
	planned bool
	done    int
	total   int
	dirty   bool

	// Layout, valid while shown.
	shown      bool
	x, y, w, h int
	desks      []desk
	slots      []point
	doorX      int
	doorY      int
	seated     []*agent
	hidden     [bucketCount]int
}

type point struct{ x, y int }

// desk is one category's desk and where its worker stands.
type desk struct {
	x, y   int
	cat    Category
	stand  point
	worker *agent
}

// assignment is where the plan puts an agent.
type assignment struct {
	layer domain.LayerID
	cat   Category
}

// World is the simulation. It is not safe for concurrent use: the
// shell owns it and drives it from Update.
type World struct {
	c   *Content
	cfg config.World

	rooms    []*room
	byLayer  map[domain.LayerID]*room
	lobby    *room
	agents   map[domain.AgentID]*agent
	order    []*agent
	assigned map[domain.AgentID]assignment
	counts   [bucketCount]int

	selected     *agent
	showThinking bool
	// demo marks a world of made-up agents, so its census says so.
	demo bool

	now   time.Time
	steps int
	w, h  int

	layoutDirty bool
	// busy is set while anything moves or animates, and by every event
	// until the next step settles it.
	busy bool

	shownRooms  []*room
	hiddenRooms int
	sortBuf     []*agent
	drawBuf     []*agent
	pal         *palette
}

// New returns an empty world drawn with c and bounded by cfg.
func New(c *Content, cfg config.World) *World {
	w := &World{
		c: c, cfg: cfg,
		byLayer: map[domain.LayerID]*room{}, agents: map[domain.AgentID]*agent{},
		assigned: map[domain.AgentID]assignment{}, layoutDirty: true,
	}
	w.lobby = &room{name: c.file.Text.Lobby}
	w.rooms = append(w.rooms, w.lobby)
	return w
}

// SetPlan lays the world out from p: a room per layer, in order, with a
// desk per category, and agents moved to their assigned layers.
func (w *World) SetPlan(p Plan) {
	for _, l := range p.Layers {
		r := w.room(l.ID)
		if l.Name != "" {
			r.name = l.Name
		}
		r.cats, r.planned, r.dirty = l.categories(), true, true
		for _, s := range l.Steps {
			if s.Agent == "" {
				continue
			}
			w.assigned[s.Agent] = assignment{layer: l.ID, cat: s.Category}
			if a, ok := w.agents[s.Agent]; ok {
				a.cat = s.Category
				w.move(a, r)
			}
		}
	}
	w.layoutDirty, w.busy = true, true
}

// room returns the room of layer id, creating it.
func (w *World) room(id domain.LayerID) *room {
	if r, ok := w.byLayer[id]; ok {
		return r
	}
	r := &room{id: id, name: string(id), dirty: true}
	w.byLayer[id] = r
	w.rooms = append(w.rooms, r)
	w.layoutDirty = true
	return r
}

// agent returns agent id, creating it in its assigned room.
func (w *World) agent(id domain.AgentID) *agent {
	if a, ok := w.agents[id]; ok {
		return a
	}
	a := &agent{id: id, order: len(w.order), desk: none, slot: none}
	a.variant = lookOf(id, w.c.lookCount())
	w.agents[id] = a
	w.order = append(w.order, a)
	w.counts[bucketOf(a.status)]++
	r := w.lobby
	if as, ok := w.assigned[id]; ok {
		r, a.cat = w.room(as.layer), as.cat
	}
	w.move(a, r)
	if w.selected == nil {
		w.selected = a
	}
	return a
}

// move puts a in room r.
func (w *World) move(a *agent, r *room) {
	if a.room == r {
		return
	}
	if old := a.room; old != nil {
		if i := slices.Index(old.members, a); i >= 0 {
			old.members = slices.Delete(old.members, i, i+1)
		}
		old.dirty = true
		if len(old.members) == 0 {
			w.layoutDirty = true
		}
	}
	a.room, a.shown, a.desk, a.slot = r, false, none, none
	r.members = append(r.members, a)
	r.dirty = true
	if len(r.members) == 1 {
		w.layoutDirty = true
	}
}

func (w *World) setStatus(a *agent, s domain.AgentStatus) {
	if a.status == s {
		return
	}
	w.counts[bucketOf(a.status)]--
	w.counts[bucketOf(s)]++
	a.status = s
	a.room.dirty = true
}

// Apply folds one event into the world.
func (w *World) Apply(e domain.Event) {
	w.busy = true
	t := w.c.file.Text
	switch e := e.(type) {
	case domain.PlanReady:
		w.SetPlan(FromProgress(e.Layers))
		return
	case domain.LayerChanged:
		r := w.room(e.Layer)
		r.done, r.total = e.Done, e.Total
		if e.Agent != "" {
			w.move(w.agent(e.Agent), r)
		}
		return
	case domain.AgentStatusChanged, domain.AgentStreamed, domain.AgentSaid, domain.ToolStarted:
	default:
		// Usage, files, permissions and the like do not move anyone.
		return
	}
	id := e.EventMeta().Agent
	if id == "" {
		return
	}
	a := w.agent(id)
	switch e := e.(type) {
	case domain.AgentStatusChanged:
		w.setStatus(a, e.Status)
		if e.Note != "" {
			a.log.write(segNote, e.Note, w.cfg.History)
		}
	case domain.AgentStreamed:
		switch c := e.Chunk.(type) {
		case domain.TextDelta:
			a.log.write(segText, c.Text, w.cfg.History)
		case domain.ThinkingDelta:
			a.log.write(segThinking, c.Text, w.cfg.History)
		default:
		}
	case domain.AgentSaid:
		a.bubble, a.bubbleTo, a.bubbleEnd = e.Text, e.To, w.now.Add(w.cfg.BubbleDuration.Std())
		a.log.write(segSaid, fmt.Sprintf(t.Said, e.To, e.Text), w.cfg.History)
		if e.To != "" {
			to := w.agent(e.To)
			to.log.write(segHeard, fmt.Sprintf(t.Heard, id, e.Text), w.cfg.History)
			w.face(a, to)
			w.face(to, a)
		}
	case domain.ToolStarted:
		if bucketOf(a.status) != bucketActive {
			w.setStatus(a, domain.AgentWorking)
		}
		a.log.write(segTool, fmt.Sprintf(t.Tool, e.Call.Name), w.cfg.History)
	default:
	}
}

// face turns a toward b when both stand still in the same room.
func (w *World) face(a, b *agent) {
	if !a.shown || !b.shown || a.room != b.room || a.moving() {
		return
	}
	dx, dy := b.x-a.x, b.y-a.y
	switch {
	case abs(dx) >= abs(dy) && dx < 0:
		a.dir = dirLeft
	case abs(dx) >= abs(dy):
		a.dir = dirRight
	case dy < 0:
		a.dir = dirUp
	default:
		a.dir = dirDown
	}
}

func abs(n int) int { return max(n, -n) }

// Step advances the world one frame at time now.
func (w *World) Step(now time.Time) {
	w.now = now
	w.steps++
	if w.layoutDirty {
		w.layout()
	}
	busy := false
	for _, r := range w.shownRooms {
		if r.dirty {
			w.seat(r)
			busy = true
		}
		for _, a := range r.seated {
			if w.walk(a) || animates(a) || now.Before(a.bubbleEnd) {
				a.anim++
				busy = true
			}
		}
	}
	w.busy = busy
}

// animates reports whether a standing agent's pose moves.
func animates(a *agent) bool {
	switch a.status {
	case domain.AgentThinking, domain.AgentWorking, domain.AgentTalking, domain.AgentVerifying:
		return true
	case domain.AgentIdle, domain.AgentDone, domain.AgentFailed:
		return false
	default:
		return false
	}
}

// walk moves a one step toward its target: down first when the target is
// lower, so agents cross the room on the floor rather than over desks.
func (w *World) walk(a *agent) bool {
	if !a.moving() {
		return false
	}
	speed := w.cfg.WalkSpeed
	toward := func(from, to int) int {
		if from < to {
			return min(to, from+speed)
		}
		return max(to, from-speed)
	}
	switch {
	case a.ty > a.y:
		a.y, a.dir = toward(a.y, a.ty), dirDown
	case a.x != a.tx:
		a.dir = dirRight
		if a.tx < a.x {
			a.dir = dirLeft
		}
		a.x = toward(a.x, a.tx)
	default:
		a.y, a.dir = toward(a.y, a.ty), dirUp
	}
	return true
}

// Animating reports whether the world still changes without new events.
func (w *World) Animating() bool { return w.busy || w.layoutDirty }

// Select moves the selection delta agents along the join order.
func (w *World) Select(delta int) {
	n := len(w.order)
	if n == 0 {
		return
	}
	i := 0
	if w.selected != nil {
		i = w.selected.order
	}
	prev := w.selected
	w.selected = w.order[((i+delta)%n+n)%n]
	for _, a := range []*agent{prev, w.selected} {
		if a != nil {
			a.room.dirty = true
		}
	}
	w.busy = true
}

// Pick selects agent id and reports whether the selection changed.
func (w *World) Pick(id domain.AgentID) bool {
	a, ok := w.agents[id]
	if !ok || a == w.selected {
		return false
	}
	if prev := w.selected; prev != nil {
		prev.room.dirty = true
	}
	w.selected = a
	a.room.dirty = true
	w.busy = true
	return true
}

// ToggleThinking shows or hides thinking in the dialogue box.
func (w *World) ToggleThinking() { w.showThinking = !w.showThinking }

// rank orders a room's agents for its seats: the selection first, then
// working, failed, idle and done agents, each in join order.
func (w *World) rank(a, b *agent) int {
	if (a == w.selected) != (b == w.selected) {
		if a == w.selected {
			return -1
		}
		return 1
	}
	if c := cmp.Compare(bucketOf(a.status), bucketOf(b.status)); c != 0 {
		return c
	}
	return cmp.Compare(a.order, b.order)
}

// lookOf picks one of n looks for id. It depends only on the ID, so an
// agent looks the same in every session, room and redraw.
func lookOf(id domain.AgentID, n int) int {
	h := fnv.New32a()
	_, _ = h.Write([]byte(id))
	return int(h.Sum32()>>1) % n
}
