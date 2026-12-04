package commands

import (
	"context"
	"iter"

	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

// BtwName is the /btw command's name.
const BtwName Name = "btw"

// BtwHost answers side questions.
type BtwHost interface {
	Btw(ctx context.Context, question string) iter.Seq2[domain.Chunk, error]
}

// Btw asks a side question. The answer streams like a turn, but neither
// the question nor the answer joins the conversation, so it may stream
// beside a running turn.
func Btw(host BtwHost) Command {
	return Func{N: BtwName, F: func(_ context.Context, spec Spec, inv Invocation) Outcome {
		q := inv.Arg(spec, "question")
		return Batch{
			Stream{Run: func(ctx context.Context) iter.Seq2[domain.Chunk, error] { return host.Btw(ctx, q) }, Aside: true},
			Notice{Text: spec.Msg("aside"), Tone: kit.ToneMuted},
		}
	}}
}
