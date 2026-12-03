package commands

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

// RewindName is the /rewind command's name.
const RewindName Name = "rewind"

// Turn is a prompt /rewind can return to.
type Turn struct {
	ID   domain.MessageID
	Text string
	At   time.Time
	// Files is how many files changed since the prompt.
	Files int
}

// RewindHost lists rewind points and rewinds.
type RewindHost interface {
	Turns(ctx context.Context) ([]Turn, error)
	// Rewind returns to just before the prompt: it restores files and
	// returns the context as it now is, and the restored files.
	Rewind(ctx context.Context, id domain.MessageID) ([]domain.Message, []string, error)
	Now() time.Time
}

// Rewind lists the prompts in the current context, newest first, and
// returns to just before the one picked: files changed since are
// restored, and the conversation drops that prompt and what followed.
func Rewind(host RewindHost, rows int) Command {
	return Func{N: RewindName, F: func(ctx context.Context, spec Spec, _ Invocation) Outcome {
		turns, err := host.Turns(ctx)
		if err != nil {
			return Notice{Text: err.Error(), Tone: kit.ToneDanger}
		}
		if len(turns) == 0 {
			return Notice{Text: spec.Msg("none"), Tone: kit.ToneMuted}
		}
		now := host.Now()
		labels := make(map[string]string, len(turns))
		choices := make([]Choice, 0, len(turns))
		for _, t := range slices.Backward(turns) {
			label := strings.Join(strings.Fields(t.Text), " ")
			labels[string(t.ID)] = label
			choices = append(choices, Choice{
				Value: string(t.ID), Label: label, Detail: spec.Msg("detail", kit.Ago(now.Sub(t.At)), t.Files),
			})
		}
		return Open{View: ChooseWindow(spec, choices, "", rows, func(ctx context.Context, id string) Outcome {
			msgs, files, err := host.Rewind(ctx, domain.MessageID(id))
			if err != nil {
				return Notice{Text: err.Error(), Tone: kit.ToneDanger}
			}
			note := spec.Msg("done", labels[id])
			if len(files) > 0 {
				note = spec.Msg("done_files", labels[id], len(files), strings.Join(files, ", "))
			}
			return Batch{Replay{Messages: msgs}, Notice{Text: note, Tone: kit.ToneSuccess}}
		})}
	}}
}
