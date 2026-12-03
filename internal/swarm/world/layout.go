package world

import (
	"slices"

	"github.com/captainyugi00/wandersim-cli/internal/brand/pixel"
)

// Resize sets the pixel area the world lays out in.
func (w *World) Resize(width, height int) {
	height += height % pixel.PixelsPerCell
	if width != w.w || height != w.h {
		w.w, w.h = width, height
		w.layoutDirty, w.busy = true, true
	}
}

// minRoomHeight is the least height that fits the walls, a desk with its
// worker, and one row of floor.
func (w *World) minRoomHeight() int {
	sp, l := w.c.sp, w.c.file.Layout
	h := sp.wallTop.H + sp.desk.H - l.Stand + sp.agent.H + l.RowGap + sp.agent.H + sp.wallBottom.H
	return h + h%pixel.PixelsPerCell
}

// layout picks the rooms to show and places them in a grid: as many
// columns as fit at the minimum room width, and as many rows as fit at
// the minimum room height. Rooms that do not fit are counted.
func (w *World) layout() {
	w.layoutDirty = false
	defer w.hideUnshown()
	w.shownRooms = w.shownRooms[:0]
	for _, r := range w.rooms {
		if r == w.lobby && len(r.members) == 0 && len(w.rooms) > 1 {
			continue
		}
		if r.planned || len(r.members) > 0 || r == w.lobby {
			w.shownRooms = append(w.shownRooms, r)
		}
	}
	for _, r := range w.rooms {
		r.shown, r.dirty = false, true
	}
	cols := max(1, min(len(w.shownRooms), w.w/w.cfg.MinRoomWidth))
	rows := max(1, (len(w.shownRooms)+cols-1)/cols)
	if fit := max(1, w.h/w.minRoomHeight()); rows > fit {
		rows = fit
	}
	w.hiddenRooms = max(0, len(w.shownRooms)-cols*rows)
	w.shownRooms = w.shownRooms[:len(w.shownRooms)-w.hiddenRooms]
	if len(w.shownRooms) == 0 || w.w <= 0 || w.h <= 0 {
		return
	}
	rows = (len(w.shownRooms) + cols - 1) / cols
	rh := w.h / rows
	rh -= rh % pixel.PixelsPerCell
	for i, r := range w.shownRooms {
		col, row := i%cols, i/cols
		inRow := min(cols, len(w.shownRooms)-row*cols)
		x0, x1 := col*w.w/inRow, (col+1)*w.w/inRow
		w.place(r, x0, row*rh, x1-x0, rh)
	}
}

// hideUnshown takes the agents of rooms that did not fit off the floor.
func (w *World) hideUnshown() {
	for _, r := range w.rooms {
		if r.shown {
			continue
		}
		for _, a := range r.seated {
			if a.room == r {
				a.shown = false
			}
		}
		r.seated = r.seated[:0]
	}
}

// contains reports whether pixel x,y is inside the room.
func (r *room) contains(x, y int) bool {
	return x >= r.x && y >= r.y && x < r.x+r.w && y < r.y+r.h
}

// place lays room r out at x,y with size w×h: desks along the top wall,
// floor slots in a grid below, the door on the left.
func (w *World) place(r *room, x, y, width, height int) {
	sp, l := w.c.sp, w.c.file.Layout
	r.shown, r.x, r.y, r.w, r.h = true, x, y, width, height
	ix := x + sp.wallSide.W + l.Margin
	iw := width - 2*(sp.wallSide.W+l.Margin)
	deskY := y + sp.wallTop.H
	r.desks = r.desks[:0]
	pitch := sp.desk.W + l.DeskGap
	fit := max(0, (iw+l.DeskGap)/pitch)
	for i, c := range r.cats {
		if i >= fit {
			break
		}
		dx := ix + i*pitch
		stand := point{x: dx + (sp.desk.W-sp.agent.W)/2, y: deskY + sp.desk.H - l.Stand}
		r.desks = append(r.desks, desk{x: dx, y: deskY, cat: c, stand: stand})
	}
	floorY := deskY + sp.desk.H - l.Stand + sp.agent.H + l.RowGap
	floorEnd := y + height - sp.wallBottom.H
	r.slots = r.slots[:0]
	sx, sy := sp.agent.W+l.SlotGap, sp.agent.H+l.RowGap
	for fy := floorY; fy+sp.agent.H <= floorEnd; fy += sy {
		for fx := ix; fx+sp.agent.W <= ix+iw; fx += sx {
			r.slots = append(r.slots, point{x: fx, y: fy})
		}
	}
	r.doorX, r.doorY = x+sp.wallSide.W, min(floorY, floorEnd-sp.agent.H)
}

// seat chooses which of a room's agents are drawn and where each one
// goes: workers to their category's desk, everyone else to a floor
// slot. Agents keep their desk or slot while they can, so a change
// moves few people. The rest are counted by bucket.
func (w *World) seat(r *room) {
	r.dirty = false
	capacity := min(w.cfg.MaxRoomAgents, len(r.desks)+len(r.slots))
	w.sortBuf = append(w.sortBuf[:0], r.members...)
	slices.SortFunc(w.sortBuf, w.rank)
	n := min(capacity, len(w.sortBuf))
	r.seated = append(r.seated[:0], w.sortBuf[:n]...)
	clear(r.hidden[:])
	for _, a := range w.sortBuf[n:] {
		r.hidden[bucketOf(a.status)]++
		a.shown, a.desk, a.slot = false, none, none
	}
	for i := range r.desks {
		r.desks[i].worker = nil
	}
	takenSlot := make([]bool, len(r.slots))
	var unplaced []*agent
	// Keep what is still valid.
	for _, a := range r.seated {
		switch {
		case a.desk != none && a.desk < len(r.desks) && bucketOf(a.status) == bucketActive &&
			r.desks[a.desk].cat == a.cat && r.desks[a.desk].worker == nil:
			r.desks[a.desk].worker = a
		case a.desk == none && a.slot != none && a.slot < len(r.slots) && !takenSlot[a.slot] && !w.wantsDesk(r, a):
			takenSlot[a.slot] = true
		default:
			a.desk, a.slot = none, none
			unplaced = append(unplaced, a)
		}
	}
	for _, a := range unplaced {
		if d := w.freeDesk(r, a); d != none {
			r.desks[d].worker, a.desk = a, d
			continue
		}
		for i := range r.slots {
			if !takenSlot[i] {
				takenSlot[i], a.slot = true, i
				break
			}
		}
	}
	for _, a := range r.seated {
		if !a.shown || !r.contains(a.x, a.y) {
			// Newcomers walk in through the door, each on a spot of
			// its own so arrivals never stack into one sprite.
			a.x, a.y = w.spawn(r, a)
			a.shown = true
		}
		switch {
		case a.desk != none:
			s := r.desks[a.desk].stand
			a.tx, a.ty = s.x, s.y
		case a.slot != none:
			s := r.slots[a.slot]
			a.tx, a.ty = s.x, s.y
		default:
			a.tx, a.ty = a.x, a.y
		}
	}
}

// wantsDesk reports whether a works and its category's desk is free.
func (w *World) wantsDesk(r *room, a *agent) bool { return w.freeDesk(r, a) != none }

// freeDesk returns the free desk for a's category, if a works.
func (w *World) freeDesk(r *room, a *agent) int {
	if bucketOf(a.status) != bucketActive {
		return none
	}
	for i, d := range r.desks {
		if d.cat == a.cat && d.worker == nil {
			return i
		}
	}
	return none
}

// spawn finds where newcomer a appears in r: the door when it is free,
// else the free spot nearest to it on the floor, so arrivals never
// stack into one sprite. A room with no free spot uses the door.
func (w *World) spawn(r *room, a *agent) (x, y int) {
	sp, l := w.c.sp, w.c.file.Layout
	top := r.y + sp.wallTop.H
	right := r.x + r.w - sp.wallSide.W - sp.agent.W
	bottom := r.y + r.h - sp.wallBottom.H - sp.agent.H
	x, y = r.doorX, r.doorY
	best := -1
	for cy := top; cy <= bottom; cy += pixel.PixelsPerCell {
		for cx := r.doorX; cx <= right; cx += l.SlotGap {
			d := cx - r.doorX + abs(cy-r.doorY)
			if (best < 0 || d < best) && !w.covered(r, a, cx, cy) {
				x, y, best = cx, cy, d
			}
		}
	}
	return x, y
}

// covered reports whether a sprite of a's size at x,y would overlap
// another agent shown in r.
func (w *World) covered(r *room, a *agent, x, y int) bool {
	sw, sh := w.c.sp.agent.W, w.c.sp.agent.H
	for _, o := range r.seated {
		if o == a || !o.shown || !r.contains(o.x, o.y) {
			continue
		}
		if x < o.x+sw && o.x < x+sw && y < o.y+sh && o.y < y+sh {
			return true
		}
	}
	return false
}
