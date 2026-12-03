package tui

import (
	"bytes"
	"context"
	"image/png"
	"sync"

	tea "charm.land/bubbletea/v2"

	"github.com/captainyugi00/wandersim-cli/internal/brand/pixel"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

// PageFeed carries browser actions from the agents' tools to the shell.
// Publish never blocks: past limit unread frames the oldest are dropped,
// so a fast agent never waits on the screen.
type PageFeed struct {
	mu      sync.Mutex
	pending []domain.PageFrame
	limit   int
	wake    chan struct{}
}

// NewPageFeed returns a feed that keeps at most limit unread frames.
func NewPageFeed(limit int) *PageFeed {
	return &PageFeed{limit: max(limit, 1), wake: make(chan struct{}, 1)}
}

// Publish queues a frame for the shell.
func (f *PageFeed) Publish(p domain.PageFrame) {
	f.mu.Lock()
	f.pending = append(f.pending, p)
	if over := len(f.pending) - f.limit; over > 0 {
		f.pending = append(f.pending[:0], f.pending[over:]...)
	}
	f.mu.Unlock()
	select {
	case f.wake <- struct{}{}:
	default:
	}
}

func (f *PageFeed) take() []domain.PageFrame {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := f.pending
	f.pending = nil
	return out
}

// pageFrame is a frame ready for the pane, its screenshot decoded and
// reduced to luminance.
type pageFrame struct {
	agent  domain.AgentID
	tab    domain.TabID
	url    string
	title  string
	action string
	shot   pixel.Gray
}

// pageMsg brings frames to the model.
type pageMsg struct{ frames []pageFrame }

// listen waits for frames and prepares them off the update loop:
// decoding and reducing a screenshot is the costly part of a frame. It
// ends with ctx.
func (f *PageFeed) listen(ctx context.Context, shotWidth int) tea.Cmd {
	return func() tea.Msg {
		for {
			if raw := f.take(); len(raw) > 0 {
				frames := make([]pageFrame, 0, len(raw))
				for _, p := range raw {
					frames = append(frames, prepare(p, shotWidth))
				}
				return pageMsg{frames: frames}
			}
			select {
			case <-f.wake:
			case <-ctx.Done():
				return nil
			}
		}
	}
}

// prepare decodes a frame's screenshot and reduces it to at most
// shotWidth pixels across. A shot that does not decode is left out.
func prepare(p domain.PageFrame, shotWidth int) pageFrame {
	out := pageFrame{agent: p.Agent, tab: p.Tab, url: p.URL, title: p.Title, action: p.Action}
	if len(p.Shot) == 0 {
		return out
	}
	img, err := png.Decode(bytes.NewReader(p.Shot))
	if err != nil {
		return out
	}
	b := img.Bounds()
	w := min(shotWidth, b.Dx())
	out.shot = pixel.Reduce(img, w, max(1, b.Dy()*w/max(1, b.Dx())))
	return out
}
