package commands

import (
	"context"
	"strings"

	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
)

// GoalName is the /goal command's name.
const GoalName Name = "goal"

// GoalHost keeps the session's goal.
type GoalHost interface {
	Goal() string
	SetGoal(ctx context.Context, goal string) error
}

// Goal shows, sets or clears the session's goal. The goal shows in the
// header and rides in every request's system prompt.
func Goal(host GoalHost) Command {
	return Func{N: GoalName, F: func(ctx context.Context, spec Spec, inv Invocation) Outcome {
		text := strings.Join(strings.Fields(inv.Arg(spec, "goal")), " ")
		switch text {
		case "":
			if g := host.Goal(); g != "" {
				return Notice{Text: spec.Msg("current", g), Tone: kit.ToneMuted}
			}
			return Notice{Text: spec.Msg("none"), Tone: kit.ToneMuted}
		case spec.Msg("clear_word"):
			text = ""
		}
		if err := host.SetGoal(ctx, text); err != nil {
			return Notice{Text: err.Error(), Tone: kit.ToneDanger}
		}
		if text == "" {
			return Notice{Text: spec.Msg("cleared"), Tone: kit.ToneMuted}
		}
		return Notice{Text: spec.Msg("set", text), Tone: kit.ToneSuccess}
	}}
}
