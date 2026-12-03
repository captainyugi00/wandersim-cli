package tui

import (
	"fmt"
	"strings"

	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/brand/pixel"
	"github.com/captainyugi00/wandersim-cli/internal/brand/theme"
	"github.com/captainyugi00/wandersim-cli/internal/config"
)

// pageView is the live page pane: what the browsing agents see, the
// action log, and step-through over recent frames. It renders in
// Update and caches its lines, so View only copies them.
type pageView struct {
	frames []pageFrame
	// at is the shown frame; following keeps it on the newest.
	at        int
	following bool
	hidden    bool
	// seq counts frames ever added, so a full history still re-renders.
	seq int

	canvas *pixel.Canvas
	enc    *pixel.Encoder
	shades []theme.Color
	kit    *kit.Kit

	lines []string
	key   paneKey
}

// paneKey is everything the cached lines depend on.
type paneKey struct {
	seq, at, width, height int
	kit                    *kit.Kit
}

// add appends frames, keeping the newest limit. A frame without a
// screenshot shows its tab's last one.
func (p *pageView) add(frames []pageFrame, limit int) {
	if len(p.frames) == 0 {
		p.following = true
	}
	for _, f := range frames {
		if f.shot.W == 0 {
			f.shot = p.lastShot(f)
		}
		p.frames = append(p.frames, f)
		p.seq++
	}
	if over := len(p.frames) - max(limit, 1); over > 0 {
		p.frames = append(p.frames[:0], p.frames[over:]...)
		p.at = max(0, p.at-over)
	}
	if p.following {
		p.at = len(p.frames) - 1
	}
}

func (p *pageView) lastShot(f pageFrame) pixel.Gray {
	for i := len(p.frames) - 1; i >= 0; i-- {
		if p.frames[i].tab == f.tab && p.frames[i].shot.W > 0 {
			return p.frames[i].shot
		}
	}
	return pixel.Gray{}
}

// step moves through the history; reaching the newest frame follows
// again. It shows a hidden pane.
func (p *pageView) step(delta int) {
	if len(p.frames) == 0 {
		return
	}
	p.hidden = false
	p.at = min(len(p.frames)-1, max(0, p.at+delta))
	p.following = p.at == len(p.frames)-1
}

func (p *pageView) toggle() {
	if len(p.frames) > 0 {
		p.hidden = !p.hidden
	}
}

func (p *pageView) visible() bool { return !p.hidden && len(p.frames) > 0 }

// render refreshes the cached pane for a size; it does nothing when the
// pane is unchanged.
func (p *pageView) render(k *kit.Kit, text *Text, cfg config.PageView, width, height int) {
	key := paneKey{seq: p.seq, at: p.at, width: width, height: height, kit: k}
	if !p.visible() || width <= 0 || height <= 0 || key == p.key {
		return
	}
	p.key = key
	if p.kit != k {
		p.kit = k
		p.enc = pixel.NewEncoder(pixel.ProfileFor(cfg.Colors), k.Glyphs().HalfBlock)
		p.shades = shadesOf(k.Theme(), cfg.Shades)
		p.canvas = pixel.NewCanvas(0, 0)
	}
	f := p.frames[p.at]
	status := text.PageLive
	if !p.following {
		status = fmt.Sprintf(text.PageStep, p.at+1, len(p.frames))
	}
	title := f.title
	if title == "" {
		title = text.PageUntitled
	}
	out := make([]string, 0, height)
	out = append(out,
		k.Spread(k.Truncate(k.Paint(kit.ToneStrong, title), max(0, width-kit.Width(status)-1)), "", k.Paint(kit.ToneMuted, status), width),
		k.Truncate(k.Paint(kit.ToneMuted, f.url), width))
	logRows := min(cfg.LogRows, p.at+1)
	imageRows := height - len(out) - logRows - 1
	if f.shot.W > 0 && imageRows > 0 {
		out = append(out, p.image(f.shot, width, imageRows)...)
	}
	for len(out) < height-logRows-1 {
		out = append(out, "")
	}
	out = append(out, k.Rule(width))
	arrow := k.Glyphs().Arrow
	for i := p.at - logRows + 1; i <= p.at; i++ {
		tone := kit.ToneMuted
		if i == p.at {
			tone = kit.ToneText
		}
		line := string(p.frames[i].agent) + " " + arrow + " " + p.frames[i].action
		out = append(out, k.Truncate(k.Paint(tone, line), width))
	}
	p.lines = out[:min(len(out), height)]
}

// image draws a screenshot in theme shades, fitted to cols×rows cells.
func (p *pageView) image(g pixel.Gray, cols, rows int) []string {
	w, h := pixel.Fit(g.W, g.H, cols, rows)
	if w == 0 {
		return nil
	}
	p.canvas.Resize(w, h)
	p.canvas.Clear(p.shades[len(p.shades)-1])
	p.canvas.Shade(g.Scale(w, h), 0, 0, p.shades)
	return append([]string(nil), p.enc.Encode(p.canvas)...)
}

// shadesOf ramps from the theme's darker to its lighter base color, so
// a page reads in the theme's palette whether the theme is dark or
// light.
func shadesOf(th theme.Theme, steps int) []theme.Color {
	dark, light := th.Color(theme.Background), th.Color(theme.Foreground)
	if pixel.Luminance(dark) > pixel.Luminance(light) {
		dark, light = light, dark
	}
	return pixel.Shades(dark, light, steps)
}

// besides lays the pane to the right of body lines of bodyWidth cells,
// with a separator between.
func besides(body, pane []string, bodyWidth int, sep string) []string {
	out := make([]string, len(body))
	for i, l := range body {
		right := ""
		if i < len(pane) {
			right = pane[i]
		}
		out[i] = l + strings.Repeat(" ", max(0, bodyWidth-kit.Width(l))) + sep + right
	}
	return out
}
