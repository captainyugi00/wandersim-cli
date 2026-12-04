package app

import (
	"context"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/commands"
	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/bus"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/world"
)

// worldHost builds /world's scenes: live ones subscribe to the event
// bus, demo ones play a synthetic swarm.
type worldHost struct {
	content *world.Content
	cfg     config.Config
	events  *bus.Bus[domain.Event]
	// focus opens /agents on an agent; set once the commands exist.
	focus func(ctx context.Context, agent domain.AgentID) commands.Outcome
}

// Focus implements commands.WorldHost.
func (h *worldHost) Focus(ctx context.Context, agent domain.AgentID) commands.Outcome {
	if h.focus == nil {
		return commands.None{}
	}
	return h.focus(ctx, agent)
}

func newWorldHost(cfg config.Config, events *bus.Bus[domain.Event]) (*worldHost, error) {
	c, err := world.LoadContent(assets.FS())
	if err != nil {
		return nil, err
	}
	return &worldHost{content: c, cfg: cfg, events: events}, nil
}

func (h *worldHost) limits() commands.DemoLimits {
	return commands.DemoLimits{Default: h.cfg.World.Demo.Agents, Max: h.cfg.World.Demo.MaxAgents}
}

func (h *worldHost) options() world.SceneOptions {
	return world.SceneOptions{Content: h.content, Config: h.cfg.World, FPS: h.cfg.UI.FPS}
}

// Live implements commands.WorldHost: a scene fed by the bus from now on.
func (h *worldHost) Live() (commands.Scene, error) {
	sub, err := h.events.Subscribe(h.cfg.Bus.SubscriberBuffer, nil)
	if err != nil {
		return nil, err
	}
	o := h.options()
	o.Feed, o.Unsubscribe = sub.C(), sub.Close
	return world.NewScene(o), nil
}

// Demo implements commands.WorldHost: n synthetic agents on a made-up
// plan.
func (h *worldHost) Demo(n int) (commands.Scene, error) {
	d := world.NewDemo(h.content, h.cfg.World.Demo, n)
	plan := d.Plan()
	o := h.options()
	o.Plan, o.Source, o.Demo = &plan, d, true
	return world.NewScene(o), nil
}
