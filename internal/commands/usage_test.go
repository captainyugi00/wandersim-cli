package commands

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/testutil/golden"
)

// meters returns a reading whose goroutine count rises on every read.
type meters struct{ reads int64 }

func (m *meters) Reading() Reading {
	m.reads++
	return Reading{
		Usage:      domain.Usage{InputTokens: 12_345, CachedInputTokens: 2_000, OutputTokens: 678, ThinkingTokens: 90},
		Cost:       4_210,
		Goroutines: 40 + m.reads, HeapBytes: 3 << 20, GoBytes: 12 << 20, Handles: 3, Budget: 256 << 20,
	}
}

func TestUsageLive(t *testing.T) {
	cat, err := LoadCatalogue(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	src := &meters{}
	s, err := NewSet(subset(cat, UsageName), Usage(src, Panel{Width: 56, BarWidth: 8, Refresh: time.Second}))
	if err != nil {
		t.Fatal(err)
	}
	o, ok := mustRun(t, s, "/usage").(Open)
	if !ok {
		t.Fatal("/usage opens a panel")
	}
	golden.Assert(t, "usage_panel", render(t, o.View))

	tk, ok := o.View.(Ticker)
	if !ok {
		t.Fatal("the panel is live")
	}
	start := time.Unix(100, 0)
	tk.Tick(start)
	tk.Tick(start.Add(100 * time.Millisecond))
	if src.reads != 2 {
		t.Fatalf("reads are throttled to the refresh interval: %d", src.reads)
	}
	tk.Tick(start.Add(2 * time.Second))
	if src.reads != 3 || !strings.Contains(render(t, o.View), "43") {
		t.Fatalf("a refresh shows the new reading:\n%s", render(t, o.View))
	}
	if _, done := o.View.Nav(context.Background(), NavCancel); !done {
		t.Fatal("esc closes it")
	}
}
