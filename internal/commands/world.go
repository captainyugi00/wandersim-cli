package commands

import (
	"context"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

// WorldName is the /world command's name.
const WorldName Name = "world"

// worldDemo is the mode argument that plays the synthetic swarm.
const worldDemo = "demo"

// Scene is a live picture of the swarm that /world shows: it renders in
// the space it is given, advances on ticks, idles when still and wakes
// on news.
type Scene interface {
	Lines(k *kit.Kit, width, height int) []string
	Resize(width, height int)
	Tick(now time.Time)
	Animating() bool
	Wait(ctx context.Context) bool
	Close()
	// Select moves the selection between agents; ToggleThinking shows
	// or hides the selected agent's thinking.
	Select(delta int)
	ToggleThinking()
	// Selected is the selected agent, if any.
	Selected() domain.AgentID
}

// WorldHost builds scenes: one following the live swarm, or a demo of n
// synthetic agents. Focus opens the live agent focus view on an agent.
type WorldHost interface {
	Live() (Scene, error)
	Demo(n int) (Scene, error)
	Focus(ctx context.Context, agent domain.AgentID) Outcome
}

// keyThinking, typed in the world, shows or hides the selected agent's
// thinking. It is a control, not copy.
const keyThinking = "t"

// DemoLimits bound /world demo's crowd size.
type DemoLimits struct {
	Default, Max int
}

// World opens the swarm world: live, or a demo crowd.
func World(host WorldHost, limits DemoLimits) Command {
	return Func{N: WorldName, F: func(_ context.Context, spec Spec, inv Invocation) Outcome {
		var (
			scene Scene
			err   error
		)
		demo := inv.Arg(spec, "mode") == worldDemo
		if demo {
			n := limits.Default
			if inv.Arg(spec, "agents") != "" {
				n = inv.Number(spec, "agents")
			}
			if n < 1 || n > limits.Max {
				return Notice{Text: spec.Msg("limit", limits.Max), Tone: kit.ToneDanger}
			}
			scene, err = host.Demo(n)
		} else {
			scene, err = host.Live()
		}
		if err != nil {
			return Notice{Text: spec.Msg("failed", err), Tone: kit.ToneDanger}
		}
		v := &worldView{scene: scene, spec: spec}
		if !demo {
			v.host = host
		}
		return Open{View: v}
	}}
}

// worldView frames a scene with the panel's title line and maps the
// shell's navigation onto it: up and down pick an agent, enter focuses
// it (in the live world; it toggles thinking in a demo), t toggles
// thinking, esc closes.
type worldView struct {
	scene Scene
	spec  Spec
	// host focuses agents; nil in a demo, whose agents are made up.
	host   WorldHost
	height int
}

func (v *worldView) Lines(k *kit.Kit, width int) []string {
	return append([]string{panelHead(k, v.spec, width)}, v.scene.Lines(k, width, max(0, v.height-1))...)
}

func (v *worldView) Nav(ctx context.Context, n Nav) (Outcome, bool) {
	switch n {
	case NavUp:
		v.scene.Select(-1)
	case NavDown:
		v.scene.Select(1)
	case NavSelect:
		if id := v.scene.Selected(); v.host != nil && id != "" {
			v.scene.Close()
			return v.host.Focus(ctx, id), true
		}
		v.scene.ToggleThinking()
	case NavCancel:
		v.scene.Close()
		return None{}, true
	case NavErase:
	}
	return nil, false
}

func (v *worldView) Type(text string) {
	if text == keyThinking {
		v.scene.ToggleThinking()
	}
}

// Tick implements Ticker.
func (v *worldView) Tick(now time.Time) { v.scene.Tick(now) }

// Animating implements Animator.
func (v *worldView) Animating() bool { return v.scene.Animating() }

// Wait implements Waker.
func (v *worldView) Wait(ctx context.Context) bool { return v.scene.Wait(ctx) }

// Close implements Closer.
func (v *worldView) Close() { v.scene.Close() }

// Resize implements Sizer.
func (v *worldView) Resize(width, height int) {
	v.height = height
	v.scene.Resize(width, max(0, height-1))
}
