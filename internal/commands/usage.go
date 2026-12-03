package commands

import (
	"context"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

// UsageName is the /usage command's name.
const UsageName Name = "usage"

// Reading is one sample of what /usage shows.
type Reading struct {
	Usage      domain.Usage
	Cost       domain.Micros
	Goroutines int64
	HeapBytes  uint64
	// GoBytes is all memory the Go runtime has mapped, the bulk of RSS.
	GoBytes uint64
	Handles int64
	// Budget is the configured memory budget the bars are measured
	// against.
	Budget uint64
}

// UsageHost reads the meters.
type UsageHost interface {
	Reading() Reading
}

// Panel sizes the receipt-style views.
type Panel struct {
	// Width caps the panel; it never exceeds the terminal.
	Width int
	// BarWidth is the width of meter bars.
	BarWidth int
	// Refresh is how often live panels reread their source.
	Refresh time.Duration
}

// Usage opens a live receipt of tokens, cost and the process's
// resources. It rereads the meters every Refresh while open.
func Usage(host UsageHost, p Panel) Command {
	return Func{N: UsageName, F: func(_ context.Context, spec Spec, _ Invocation) Outcome {
		return Open{View: &usageView{host: host, spec: spec, panel: p, reading: host.Reading()}}
	}}
}

type usageView struct {
	host    UsageHost
	spec    Spec
	panel   Panel
	reading Reading
	last    time.Time
}

// Tick implements Ticker.
func (v *usageView) Tick(now time.Time) {
	if now.Sub(v.last) < v.panel.Refresh {
		return
	}
	v.last, v.reading = now, v.host.Reading()
}

func (v *usageView) Type(string) {}

func (v *usageView) Nav(_ context.Context, n Nav) (Outcome, bool) {
	if n == NavCancel || n == NavSelect {
		return None{}, true
	}
	return nil, false
}

func (v *usageView) Lines(k *kit.Kit, width int) []string {
	w := min(width, v.panel.Width)
	r := v.reading
	u := r.Usage
	m := v.spec.Msg
	bar := func(n uint64) string {
		return k.PlainBar(float64(n)/float64(max(1, r.Budget)), v.panel.BarWidth) + " " + kit.Bytes(n)
	}
	rows := []kit.ReceiptRow{
		{Key: m("input"), Value: kit.Count(u.InputTokens), Note: m("cached", kit.Count(u.CachedInputTokens))},
		{Key: m("output"), Value: kit.Count(u.OutputTokens)},
		{Key: m("thinking"), Value: kit.Count(u.ThinkingTokens)},
		{Rule: true},
		{Key: m("total"), Value: kit.Count(u.Total()), Strong: true},
		{Key: m("cost"), Value: r.Cost.String(), Strong: true},
		{Rule: true},
		{Key: m("heap"), Value: bar(r.HeapBytes)},
		{Key: m("memory"), Value: bar(r.GoBytes), Note: m("budget", kit.Bytes(r.Budget))},
		{Key: m("goroutines"), Value: kit.Count(r.Goroutines)},
		{Key: m("handles"), Value: kit.Count(r.Handles)},
	}
	head := k.Paint(kit.TonePrimary, k.Glyphs().Section) + " " + k.Paint(kit.ToneStrong, m("title")) + " " +
		k.Paint(kit.ToneMuted, "("+m("hint")+")")
	return append([]string{k.Truncate(head, width)}, splitLines(k.Receipt(rows, w))...)
}
