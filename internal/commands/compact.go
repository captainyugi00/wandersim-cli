package commands

import (
	"context"
	"iter"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

// CompactName is the /compact command's name.
const CompactName Name = "compact"

// CompactHost summarizes the context.
type CompactHost interface {
	Compact(ctx context.Context, focus string) iter.Seq2[domain.Chunk, error]
}

// Compact replaces the context with a summary the model writes, streamed
// like a turn. The optional focus says what the summary should keep.
func Compact(host CompactHost) Command {
	return Func{N: CompactName, F: func(_ context.Context, spec Spec, inv Invocation) Outcome {
		focus := inv.Arg(spec, "focus")
		return Stream{Run: func(ctx context.Context) iter.Seq2[domain.Chunk, error] { return host.Compact(ctx, focus) }}
	}}
}
