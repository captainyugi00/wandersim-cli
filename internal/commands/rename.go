package commands

import (
	"context"
	"strings"

	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
)

// RenameName is the /rename command's name.
const RenameName Name = "rename"

// RenameHost is what /rename changes.
type RenameHost interface {
	Rename(ctx context.Context, name string) error
}

// Rename sets the session's display name, shown in the header and in
// /resume.
func Rename(host RenameHost) Command {
	return Func{N: RenameName, F: func(ctx context.Context, spec Spec, inv Invocation) Outcome {
		name := strings.Join(strings.Fields(inv.Arg(spec, "name")), " ")
		if name == "" {
			return Notice{Text: spec.Msg("empty"), Tone: kit.ToneDanger}
		}
		if err := host.Rename(ctx, name); err != nil {
			return Notice{Text: err.Error(), Tone: kit.ToneDanger}
		}
		return Notice{Text: spec.Msg("set", name), Tone: kit.ToneSuccess}
	}}
}
