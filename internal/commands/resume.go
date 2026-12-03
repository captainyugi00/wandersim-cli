package commands

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
)

// ResumeName is the /resume command's name.
const ResumeName Name = "resume"

// ResumeHost lists stored sessions and switches to one.
type ResumeHost interface {
	Sessions(ctx context.Context) ([]ports.SessionMeta, error)
	ID() domain.SessionID
	Resume(ctx context.Context, id domain.SessionID) ([]domain.Message, error)
	Now() time.Time
}

// Resume lists past sessions, newest first, and reopens the one picked:
// its transcript replays on screen and its settings become current.
// Empty sessions are left out. An optional query starts the filter.
func Resume(host ResumeHost, rows int) Command {
	return Func{N: ResumeName, F: func(ctx context.Context, spec Spec, inv Invocation) Outcome {
		all, err := host.Sessions(ctx)
		if err != nil {
			return Notice{Text: err.Error(), Tone: kit.ToneDanger}
		}
		all = slices.DeleteFunc(slices.Clone(all), func(m ports.SessionMeta) bool { return m.Messages == 0 })
		if !slices.ContainsFunc(all, func(m ports.SessionMeta) bool { return m.ID != host.ID() }) {
			return Notice{Text: spec.Msg("none"), Tone: kit.ToneMuted}
		}
		slices.SortStableFunc(all, func(a, b ports.SessionMeta) int { return b.Updated.Compare(a.Updated) })
		now := host.Now()
		labels := make(map[string]string, len(all))
		choices := make([]Choice, 0, len(all))
		for _, m := range all {
			label := strings.Join(strings.Fields(cmp.Or(m.Name, m.Preview)), " ")
			label = cmp.Or(label, spec.Msg("untitled"))
			labels[string(m.ID)] = label
			choices = append(choices, Choice{
				Value: string(m.ID), Label: label,
				Detail: spec.Msg("detail", kit.Ago(now.Sub(m.Updated)), m.Messages, m.Model),
			})
		}
		current := string(host.ID())
		v := ChooseWindow(spec, choices, current, rows, func(ctx context.Context, id string) Outcome {
			if id == current {
				return None{}
			}
			msgs, err := host.Resume(ctx, domain.SessionID(id))
			if err != nil {
				return Notice{Text: err.Error(), Tone: kit.ToneDanger}
			}
			return Batch{Replay{Messages: msgs}, Notice{Text: spec.Msg("resumed", labels[id]), Tone: kit.ToneMuted}}
		})
		if q := inv.Arg(spec, "query"); q != "" {
			v.Type(q)
		}
		return Open{View: v}
	}}
}
