package commands

import (
	"context"
	"maps"

	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/procs"
)

// KillName is the /kill command's name.
const KillName Name = "kill"

// KillHost lists the commands our agents started and stops one. It
// knows only those, so /kill can never stop anything else.
type KillHost interface {
	List() []procs.Process
	Get(id domain.ProcessID) (procs.Process, bool)
	Kill(id domain.ProcessID) error
}

// choiceStop and choiceKeep answer /kill's question.
const (
	choiceStop = "stop"
	choiceKeep = "keep"
)

// Kill stops a command an agent started, always after asking: "/kill"
// picks one of the running commands, "/kill <id>" names it.
func Kill(host KillHost, rows int) Command {
	return Func{N: KillName, F: func(_ context.Context, spec Spec, inv Invocation) Outcome {
		if id := domain.ProcessID(inv.Arg(spec, "id")); id != "" {
			return confirmKill(host, spec, id)
		}
		var running []Choice
		for _, p := range host.List() {
			if !p.State.Ended() {
				running = append(running, Choice{Value: string(p.ID), Label: spec.Msg("row", p.ID, p.Command), Detail: string(p.Agent)})
			}
		}
		if len(running) == 0 {
			return Notice{Text: spec.Msg("none"), Tone: kit.ToneMuted}
		}
		return Open{View: ChooseWindow(spec, running, "", rows, func(_ context.Context, id string) Outcome {
			return confirmKill(host, spec, domain.ProcessID(id))
		})}
	}}
}

// confirmKill asks before it stops id.
func confirmKill(host KillHost, spec Spec, id domain.ProcessID) Outcome {
	p, ok := host.Get(id)
	switch {
	case !ok:
		return Notice{Text: spec.Msg("unknown", id), Tone: kit.ToneDanger}
	case p.State.Ended():
		return Notice{Text: spec.Msg("ended", id, p.State), Tone: kit.ToneMuted}
	}
	ask := spec
	ask.Messages = maps.Clone(spec.Messages)
	ask.Messages["title"], ask.Messages["hint"] = spec.Msg("confirm", p.ID, p.Command, p.Agent), spec.Msg("confirm_hint")
	choices := []Choice{{Value: choiceKeep, Label: spec.Msg("keep")}, {Value: choiceStop, Label: spec.Msg("stop")}}
	return Open{View: Choose(ask, choices, choiceKeep, func(_ context.Context, v string) Outcome {
		if v != choiceStop {
			return None{}
		}
		if err := host.Kill(id); err != nil {
			return Notice{Text: err.Error(), Tone: kit.ToneDanger}
		}
		return Notice{Text: spec.Msg("stopped", id), Tone: kit.ToneMuted}
	})}
}
