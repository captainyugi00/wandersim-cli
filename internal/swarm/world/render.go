package world

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/brand/pixel"
	"github.com/captainyugi00/wandersim-cli/internal/brand/theme"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

// paletteFor returns the content bound to th, cached per theme.
func (w *World) paletteFor(th theme.Theme) *palette {
	if w.pal == nil || w.pal.th.Name != th.Name {
		w.pal = w.c.palette(th)
	}
	return w.pal
}

// Draw paints the world on c, which must match the size given to Resize.
func (w *World) Draw(c *pixel.Canvas, k *kit.Kit) {
	p := w.paletteFor(k.Theme())
	c.Clear(p.bg)
	for _, r := range w.shownRooms {
		w.drawRoom(c, k, p, r)
	}
	w.drawBuf = w.drawBuf[:0]
	for _, r := range w.shownRooms {
		for _, a := range r.seated {
			if a.shown && a.room == r {
				w.drawBuf = append(w.drawBuf, a)
			}
		}
	}
	// Painter's order: agents further down stand in front.
	slices.SortFunc(w.drawBuf, func(a, b *agent) int {
		if c := cmp.Compare(a.y, b.y); c != 0 {
			return c
		}
		return cmp.Compare(a.order, b.order)
	})
	for _, a := range w.drawBuf {
		w.drawAgent(c, p, a)
	}
	// Bubbles never cover each other; the selected agent speaks first.
	if s := w.selected; s != nil && s.shown {
		w.drawBubble(c, k, p, s)
	}
	for _, a := range w.drawBuf {
		if a != w.selected {
			w.drawBubble(c, k, p, a)
		}
	}
}

func (w *World) drawRoom(c *pixel.Canvas, k *kit.Kit, p *palette, r *room) {
	sp := w.c.sp
	c.Tile(sp.floorTile.At(0), r.x, r.y, r.w, r.h, p.base)
	c.Tile(sp.wallTopTile.At(0), r.x, r.y, r.w, sp.wallTop.H, p.base)
	c.Tile(sp.wallBotTile.At(0), r.x, r.y+r.h-sp.wallBottom.H, r.w, sp.wallBottom.H, p.base)
	c.Tile(sp.wallSideTile.At(0), r.x, r.y, sp.wallSide.W, r.h, p.base)
	c.Tile(sp.wallSideTile.At(0), r.x+r.w-sp.wallSide.W, r.y, sp.wallSide.W, r.h, p.base)
	// The door: a gap in the left wall where newcomers walk in.
	c.Tile(sp.floorTile.At(0), r.x, r.doorY, sp.wallSide.W, sp.agent.H, p.base)
	t := w.c.file.Text
	title := r.name
	if r.total > 0 {
		title = fmt.Sprintf(t.Progress, r.name, r.done, r.total)
	}
	row := r.y / pixel.PixelsPerCell
	inner := r.w - 2*w.c.file.Layout.Margin
	c.Text(r.x+w.c.file.Layout.Margin, row, clip(" "+title+" ", inner, k), p.title[0], p.title[1])
	last := r.x + w.c.file.Layout.Margin
	for _, d := range r.desks {
		anim := sp.deskIdle
		if d.worker != nil && d.worker.shown && !d.worker.moving() && d.worker.room == r {
			anim = sp.deskBusy
		}
		c.Draw(anim.At(w.steps), d.x, d.y, p.base)
		label := clip(string(d.cat), sp.desk.W, k)
		c.Text(d.x+(sp.desk.W-utf8.RuneCountInString(label))/2, row+1, label, p.label[0], p.label[1])
		last = d.x + sp.desk.W
	}
	// A plant fills the corner when the desks leave room for it.
	if px := r.x + r.w - sp.wallSide.W - w.c.file.Layout.Margin - sp.plant.W; px >= last+w.c.file.Layout.DeskGap {
		c.Draw(sp.plantIdle.At(0), px, r.y+sp.wallTop.H, p.base)
	}
	hidden := 0
	for _, n := range r.hidden {
		hidden += n
	}
	if hidden > 0 {
		g := k.Glyphs()
		crowd := fmt.Sprintf(t.Crowd, hidden, g.Select, r.hidden[bucketActive], g.Check, r.hidden[bucketDone],
			g.Cross, r.hidden[bucketFailed])
		c.Text(r.x+w.c.file.Layout.Margin, (r.y+r.h-sp.wallBottom.H)/pixel.PixelsPerCell, clip(" "+crowd+" ", inner, k),
			p.counter[0], p.counter[1])
	}
}

// frame is the agent's current pose.
func (w *World) frame(a *agent) *pixel.Frame {
	sp := w.c.sp
	if a.moving() {
		return sp.walk[a.dir].At(a.anim)
	}
	switch a.status {
	case domain.AgentThinking, domain.AgentWorking, domain.AgentVerifying:
		if a.desk != none {
			return sp.work.At(a.anim)
		}
		return sp.walk[a.dir].At(0)
	case domain.AgentTalking:
		return sp.talk.At(a.anim)
	case domain.AgentDone:
		return sp.done.At(0)
	case domain.AgentFailed:
		return sp.failed.At(0)
	case domain.AgentIdle:
		if w.now.Before(a.bubbleEnd) {
			return sp.talk.At(a.anim)
		}
		return sp.idle.At(a.anim)
	default:
		return sp.idle.At(a.anim)
	}
}

func (w *World) drawAgent(c *pixel.Canvas, p *palette, a *agent) {
	sp := w.c.sp
	paint := p.variants[a.variant]
	if a.status == domain.AgentFailed {
		paint = p.failed[a.variant]
	}
	c.Draw(w.frame(a), a.x, a.y, paint)
	ix := a.x + (sp.agent.W-sp.icons.W)/2
	iy := a.y - sp.icons.H
	var icon *pixel.Anim
	switch a.status {
	case domain.AgentDone:
		icon = sp.iconDone
	case domain.AgentFailed:
		icon = sp.iconFailed
	case domain.AgentThinking:
		icon = sp.iconThink
	case domain.AgentIdle, domain.AgentWorking, domain.AgentTalking, domain.AgentVerifying:
	}
	if icon != nil && !a.moving() {
		c.Draw(icon.At(a.anim), ix, iy, p.base)
		iy -= sp.icons.H
	}
	if a == w.selected {
		c.Draw(sp.cursor.At(w.steps), ix, iy, p.base)
	}
}

// drawBubble shows what a said, above its head, while it lasts.
func (w *World) drawBubble(c *pixel.Canvas, k *kit.Kit, p *palette, a *agent) {
	if !w.now.Before(a.bubbleEnd) || a.bubble == "" {
		return
	}
	g := k.Glyphs()
	text := clip(" "+g.Arrow+" "+string(a.bubbleTo)+" "+a.bubble+" ", w.cfg.BubbleWidth, k)
	n := utf8.RuneCountInString(text)
	r := a.room
	cx := a.x + w.c.sp.agent.W/2 - n/2
	cx = max(r.x, min(cx, r.x+r.w-n))
	cy := a.y/pixel.PixelsPerCell - 1
	if cy < r.y/pixel.PixelsPerCell {
		cy = (a.y + w.c.sp.agent.H) / pixel.PixelsPerCell
	}
	if c.TextFree(cx, cy, n) {
		c.Text(cx, cy, text, p.bubble[0], p.bubble[1])
	}
}

// clip shortens s to width cells, ending in an ellipsis when cut.
func clip(s string, width int, k *kit.Kit) string {
	if width <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= width {
		return s
	}
	ell := []rune(k.Glyphs().Ellipsis)
	if len(ell) >= width {
		return string(r[:width])
	}
	return string(r[:width-len(ell)]) + string(ell)
}

// Summary is the world's one-line census.
func (w *World) Summary(k *kit.Kit) string {
	t := w.c.file.Text
	parts := []string{fmt.Sprintf(t.Summary, len(w.order))}
	if w.demo {
		parts = append([]string{t.Demo}, parts...)
	}
	if w.hiddenRooms > 0 {
		parts = append(parts, fmt.Sprintf(t.RoomsHidden, w.hiddenRooms))
	}
	parts = append(parts,
		fmt.Sprintf(t.Working, w.counts[bucketActive]),
		fmt.Sprintf(t.Done, w.counts[bucketDone]),
		fmt.Sprintf(t.Failed, w.counts[bucketFailed]),
	)
	return k.Join(kit.ToneMuted, parts...)
}

// Dialogue renders the box under the world: the selected agent's name,
// status and place, then the tail of what it said, rows lines tall.
func (w *World) Dialogue(k *kit.Kit, width, rows int) []string {
	g := k.Glyphs()
	b := g.Box
	inner := max(0, width-2*utf8.RuneCountInString(b.Vertical)-2)
	var head string
	var body []string
	a := w.selected
	if a == nil {
		body = []string{k.Paint(kit.ToneMuted, clip(w.c.file.Text.Empty, inner, k))}
	} else {
		place := a.room.name
		if a.cat != "" {
			place += "/" + string(a.cat)
		}
		head = fmt.Sprintf(w.c.file.Text.Who, a.id, a.status, place)
		body = w.dialogueLines(k, a, inner)
	}
	if len(body) > rows {
		body = body[len(body)-rows:]
	}
	for len(body) < rows {
		body = append(body, "")
	}
	cells := utf8.RuneCountInString
	top := k.Paint(kit.ToneDim, b.TopLeft+b.Horizontal)
	used := cells(b.TopLeft+b.Horizontal) + cells(b.TopRight)
	if head != "" {
		head = " " + clip(head, max(0, inner-2), k) + " "
		top += k.Paint(kit.ToneStrong, head)
		used += cells(head)
	}
	top += k.Paint(kit.ToneDim, strings.Repeat(b.Horizontal, max(0, width-used))+b.TopRight)
	out := []string{top}
	side := k.Paint(kit.ToneDim, b.Vertical)
	for _, l := range body {
		out = append(out, side+" "+l+strings.Repeat(" ", max(0, inner-kit.Width(l)))+" "+side)
	}
	bottom := b.BottomLeft + strings.Repeat(b.Horizontal, max(0, width-utf8.RuneCountInString(b.BottomLeft+b.BottomRight))) + b.BottomRight
	return append(out, k.Paint(kit.ToneDim, bottom))
}

// dialogueLines wraps a's log to width, oldest first.
func (w *World) dialogueLines(k *kit.Kit, a *agent, width int) []string {
	if width <= 0 {
		return nil
	}
	g := k.Glyphs()
	var out []string
	for _, s := range a.log.segs {
		tone, prefix := kit.ToneText, ""
		switch s.kind {
		case segThinking:
			if !w.showThinking {
				continue
			}
			tone = kit.ToneThinking
		case segNote:
			tone, prefix = kit.ToneMuted, g.Section+" "
		case segTool:
			tone, prefix = kit.ToneMuted, g.Tree.Closed
		case segSaid:
			tone, prefix = kit.TonePrimary, g.Arrow+" "
		case segHeard:
			tone, prefix = kit.ToneMuted, g.Select+" "
		case segText:
		}
		wrapped := wrap(prefix+strings.TrimSpace(string(s.text)), width)
		for _, l := range wrapped {
			out = append(out, k.Paint(tone, l))
		}
	}
	return out
}

// wrap breaks s into lines of at most width cells, at spaces when it can.
func wrap(s string, width int) []string {
	var out []string
	for _, para := range strings.Split(s, "\n") {
		line := []rune{}
		for _, word := range strings.Fields(para) {
			wr := []rune(word)
			for len(wr) > width {
				if len(line) > 0 {
					out = append(out, string(line))
					line = line[:0]
				}
				out = append(out, string(wr[:width]))
				wr = wr[width:]
			}
			switch {
			case len(line) == 0:
				line = append(line, wr...)
			case len(line)+1+len(wr) <= width:
				line = append(append(line, ' '), wr...)
			default:
				out = append(out, string(line))
				line = append(line[:0], wr...)
			}
		}
		if len(line) > 0 {
			out = append(out, string(line))
		}
	}
	return out
}
