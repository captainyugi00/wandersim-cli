package commands

import (
	"context"
	"strings"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
)

// LoopName is the /loop command's name.
const LoopName Name = "loop"

// LoopLimits bound the loops /loop starts.
type LoopLimits struct {
	MinInterval  time.Duration
	SelfPacedGap time.Duration
	MaxRuns      int
}

// LoopCmd starts a loop: "/loop 5m <prompt>" runs every five minutes,
// "/loop <prompt>" runs again a short gap after each run ends, and
// "/loop stop" ends it.
func LoopCmd(lim LoopLimits) Command {
	return Func{N: LoopName, F: func(_ context.Context, spec Spec, inv Invocation) Outcome {
		line := strings.TrimSpace(inv.Arg(spec, "prompt"))
		if line == spec.Msg("stop") {
			return LoopStop{}
		}
		every := time.Duration(0)
		if first, rest, ok := strings.Cut(line, " "); ok || first != "" {
			if d, err := time.ParseDuration(first); err == nil {
				every, line = d, strings.TrimSpace(rest)
			}
		}
		switch {
		case line == "":
			return Notice{Text: spec.Msg("empty"), Tone: kit.ToneDanger}
		case every != 0 && every < lim.MinInterval:
			return Notice{Text: spec.Msg("too_fast", lim.MinInterval), Tone: kit.ToneDanger}
		}
		return Loop{Prompt: line, Every: every, Gap: lim.SelfPacedGap, MaxRuns: lim.MaxRuns}
	}}
}
