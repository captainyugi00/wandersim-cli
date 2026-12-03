package commands

import (
	"context"

	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
)

// ClearName is the /clear command's name.
const ClearName Name = "clear"

// ClearHost is what /clear resets.
type ClearHost interface {
	Clear(ctx context.Context) error
}

// Clear starts a fresh context and empties the screen. The transcript on
// disk keeps everything.
func Clear(host ClearHost) Command {
	return Func{N: ClearName, F: func(ctx context.Context, spec Spec, _ Invocation) Outcome {
		if err := host.Clear(ctx); err != nil {
			return Notice{Text: err.Error(), Tone: kit.ToneDanger}
		}
		return Batch{Reset{}, Notice{Text: spec.Msg("done"), Tone: kit.ToneMuted}}
	}}
}
