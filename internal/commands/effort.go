package commands

import (
	"context"

	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

// EffortName is the /effort command's name.
const EffortName Name = "effort"

// EffortHost is what /effort changes.
type EffortHost interface {
	Effort() domain.Effort
	SetEffort(ctx context.Context, e domain.Effort) error
}

// Effort sets reasoning effort: directly with a level, or from a choice
// view describing each level.
func Effort(host EffortHost) Command {
	return Func{N: EffortName, F: func(ctx context.Context, spec Spec, inv Invocation) Outcome {
		set := func(ctx context.Context, level string) Outcome {
			e, err := domain.ParseEffort(level)
			if err == nil {
				err = host.SetEffort(ctx, e)
			}
			if err != nil {
				return Notice{Text: err.Error(), Tone: kit.ToneDanger}
			}
			return Notice{Text: spec.Msg("set", e), Tone: kit.ToneSuccess}
		}
		if level := inv.Arg(spec, "level"); level != "" {
			return set(ctx, level)
		}
		choices := make([]Choice, 0, len(domain.Efforts()))
		for _, e := range domain.Efforts() {
			choices = append(choices, Choice{Value: e.String(), Label: e.String(), Detail: spec.Msg("detail_" + e.String())})
		}
		return Open{View: Choose(spec, choices, host.Effort().String(), set)}
	}}
}
