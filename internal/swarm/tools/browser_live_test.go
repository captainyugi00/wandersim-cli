package tools

import (
	"slices"
	"sync"
	"testing"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

// pageSink records what the live page view would get.
type pageSink struct {
	mu  sync.Mutex
	got []domain.PageFrame
}

func (p *pageSink) Publish(f domain.PageFrame) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.got = append(p.got, f)
}

func TestActionsFeedTheLivePageView(t *testing.T) {
	for _, live := range []bool{true, false} {
		sink := &pageSink{}
		fb, _, tools := browserSetWith(t, func(o *BrowserOptions) {
			o.Pages = sink
			o.Config.LiveView = live
		})
		fb.pages[fb.scripts.Locate] = `{"found":true,"x":1,"y":2,"tag":"button","label":"Go"}`
		fb.pages[fb.scripts.ReadPage] = `{"url":"https://example.com/","title":"Example","lines":[]}`
		steps := []struct{ tool, args string }{
			{"browser_navigate", `{"url":"https://example.com"}`},
			{"browser_click", `{"ref":"1"}`},
			{"browser_read_page", `{}`},
			{"browser_screenshot", `{}`},
		}
		for _, s := range steps {
			if _, err := browse(t, tools, "a1", domain.ToolName(s.tool), s.args); err != nil {
				t.Fatal(err)
			}
		}
		actions := make([]string, 0, len(sink.got))
		for _, f := range sink.got {
			actions = append(actions, f.Action)
			if f.Agent != "a1" || f.Tab != "T1" || f.URL != "https://example.com" || f.Title != "Title of https://example.com" {
				t.Fatalf("frame %+v", f)
			}
		}
		want := []string{"open https://example.com", `clicked button "Go" at (1, 2)`, "read page", "screenshot"}
		if !slices.Equal(actions, want) {
			t.Fatalf("actions = %q, want %q", actions, want)
		}
		shots := []bool{live, live, false, true}
		for i, f := range sink.got {
			if (len(f.Shot) > 0) != shots[i] {
				t.Fatalf("live=%v: frame %d (%s) shot = %d bytes", live, i, f.Action, len(f.Shot))
			}
		}
	}
}
