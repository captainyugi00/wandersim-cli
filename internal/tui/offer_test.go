package tui

import (
	"context"
	"fmt"
	"iter"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/commands"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/consent"
	"github.com/captainyugi00/wandersim-cli/internal/testutil/golden"
	"github.com/captainyugi00/wandersim-cli/internal/testutil/teaexec"
)

// offering is a Runner whose swarm call ends with the offer card, then
// says what the user picked.
type offering struct {
	prompts *Prompts
	offer   consent.Offer
}

func (o offering) Send(ctx context.Context, _ string) iter.Seq2[domain.Chunk, error] {
	return func(yield func(domain.Chunk, error) bool) {
		if !yield(domain.ToolCallChunk{Call: swarmCall}, nil) {
			return
		}
		r, err := o.prompts.Offer(ctx, o.offer)
		if err != nil {
			yield(nil, err)
			return
		}
		if !yield(domain.ToolResultChunk{Result: domain.ToolResult{CallID: swarmCall.ID}}, nil) {
			return
		}
		yield(domain.TextDelta{Text: fmt.Sprintf("next=%d ok=%v", r.Next, r.Applied.OK)}, nil)
	}
}

// applier counts applies and answers with applied.
type applier struct {
	calls   atomic.Int32
	applied consent.Applied
}

func (a *applier) apply(context.Context) consent.Applied {
	a.calls.Add(1)
	return a.applied
}

const offerBranch = "wandersim/01J9Z/01J9ZRUN"

func offerModel(t *testing.T, o consent.Offer, done func(h harness) bool) (*Model, harness) {
	t.Helper()
	prompts := NewPrompts()
	m := testModel(t, offering{prompts: prompts, offer: o})
	m.opts.Prompts = prompts
	h := harness{m: m, Runner: teaexec.New(t, m, func() { m.interrupt() })}
	press(m, "g", "o")
	h.Send(keyMsg("enter"), func() bool { return done(h) })
	return m, h
}

func newOffer(a *applier) consent.Offer {
	return consent.Offer{Label: "fix bug calc.go", Branch: offerBranch, Apply: a.apply}
}

var mergedCalc = consent.Applied{OK: true, Text: "merged “fix bug calc.go” into main at 3f2a91c · changed calc.go · branch deleted"}

func TestOfferCardGolden(t *testing.T) {
	a := &applier{applied: mergedCalc}
	m, h := offerModel(t, newOffer(a), harness.asking)
	golden.Assert(t, "offer_open", screen(m))
	h.answer("enter")
	golden.Assert(t, "offer_applied", screen(m))

	a = &applier{applied: consent.Applied{Text: "not merged: “fix bug calc.go” conflicts with your checkout in calc.go. " +
		"The merge was aborted and your files are as they were: review the run in /diff, or merge " + offerBranch + " in git and resolve them."}}
	m, h = offerModel(t, newOffer(a), harness.asking)
	h.answer("enter")
	golden.Assert(t, "offer_conflict", screen(m))
}

// TestOfferAutoApplied: swarm.apply auto shows what it did, asking
// nothing.
func TestOfferAutoApplied(t *testing.T) {
	a := &applier{}
	o := newOffer(a)
	o.Done = &mergedCalc
	m, _ := offerModel(t, o, harness.idle)
	s := screen(m)
	if a.calls.Load() != 0 || !strings.Contains(s, "merged “fix bug calc.go” into main") || !strings.Contains(s, "next=0 ok=true") {
		t.Fatalf("auto apply:\n%s", s)
	}
	golden.Assert(t, "offer_auto", s)
}

// mergeRuns is /merge's host with two finished runs.
type mergeRuns struct{}

func (mergeRuns) MergeRuns() []commands.MergeRun {
	return []commands.MergeRun{{Label: "fix bug calc.go", Branch: "b2"}, {Label: "add docs", Branch: "b1"}}
}

func (mergeRuns) Merge(context.Context, string) (commands.Merged, error) {
	return commands.Merged{}, nil
}

// TestTabCompletesRunLabels: tab after /merge fills in a run's label,
// and again cycles to the next.
func TestTabCompletesRunLabels(t *testing.T) {
	cat, err := commands.LoadCatalogue(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	set, err := commands.NewSet(map[commands.Name]commands.Entry{commands.MergeName: cat[commands.MergeName]}, commands.Merge(mergeRuns{}, 8))
	if err != nil {
		t.Fatal(err)
	}
	m := testModel(t, fullTurn())
	m.opts.Commands = set
	typeText(m, "/merge a")
	press(m, "tab")
	if v := m.editor.Value(); v != "/merge add docs" {
		t.Fatalf("tab: %q", v)
	}
	press(m, "tab")
	if v := m.editor.Value(); v != "/merge fix bug calc.go" {
		t.Fatalf("second tab: %q", v)
	}
}

func TestOfferAnswers(t *testing.T) {
	tests := []struct {
		name    string
		keys    []string
		want    string
		applies int32
		shows   string
	}{
		{"enter applies", []string{"enter"}, "next=0 ok=true", 1, "merged “fix bug calc.go”"},
		{"1 applies", []string{"1"}, "next=0 ok=true", 1, "branch deleted"},
		{"down reviews", []string{"down", "enter"}, "next=1 ok=false", 0, "kept " + offerBranch + " for review in /diff"},
		{"3 keeps", []string{"3"}, "next=2 ok=false", 0, "kept " + offerBranch + " · /merge fix bug calc.go"},
		{"up wraps to keep", []string{"up", "enter"}, "next=2 ok=false", 0, "applies it later"},
		{"esc keeps", []string{"esc"}, "next=2 ok=false", 0, "applies it later"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := &applier{applied: mergedCalc}
			m, h := offerModel(t, newOffer(a), harness.asking)
			last := len(tt.keys) - 1
			for _, k := range tt.keys[:last] {
				h.press(k)
			}
			h.answer(tt.keys[last])
			s := screen(m)
			if !strings.Contains(s, tt.want) || !strings.Contains(s, tt.shows) || a.calls.Load() != tt.applies {
				t.Fatalf("want %q and %q, %d applies (got %d):\n%s", tt.want, tt.shows, tt.applies, a.calls.Load(), s)
			}
		})
	}
}
