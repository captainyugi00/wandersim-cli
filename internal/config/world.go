package config

import "github.com/captainyugi00/wandersim-cli/internal/enum"

// World configures the swarm world, the pixel-art view of agents at
// work (/world).
type World struct {
	// FPS caps how often the world steps and redraws; it never exceeds
	// ui.fps, which paces the shell's animation ticks.
	FPS int `json:"fps"`
	// Rows is the height of the pixel area, in cells, when the terminal
	// leaves room; MinRows is the least it shrinks to.
	Rows    int `json:"rows"`
	MinRows int `json:"min_rows"`
	// DialogueRows is how many message lines the dialogue box shows.
	DialogueRows int `json:"dialogue_rows"`
	// Colors is the color depth the world draws in.
	Colors ColorDepth `json:"colors"`
	// MinRoomWidth is the narrowest a room may get, in cells; rooms wrap
	// into more rows rather than shrink past it.
	MinRoomWidth int `json:"min_room_width"`
	// MaxRoomAgents caps the agents drawn per room; the rest are counted.
	MaxRoomAgents int `json:"max_room_agents"`
	// WalkSpeed is how many pixels an agent walks per step.
	WalkSpeed int `json:"walk_speed"`
	// BubbleDuration is how long a speech bubble stays up.
	BubbleDuration Duration `json:"bubble_duration"`
	// BubbleWidth caps a speech bubble, in cells.
	BubbleWidth int `json:"bubble_width"`
	// History is how many characters of messages each agent keeps for the
	// dialogue box.
	History int `json:"history"`
	// DrainLimit caps the events applied per frame, so a burst cannot
	// stall the shell; the rest wait for the next frame.
	DrainLimit int `json:"drain_limit"`
	// MaxCatchUp caps the steps one frame takes after a stall.
	MaxCatchUp int `json:"max_catch_up"`
	// Demo drives /world demo with synthetic events.
	Demo WorldDemo `json:"demo"`
}

// WorldDemo configures the synthetic swarm /world demo plays.
type WorldDemo struct {
	// Agents is the default crowd size; /world demo <n> overrides it.
	Agents int `json:"agents"`
	// MaxAgents caps what /world demo <n> accepts.
	MaxAgents int `json:"max_agents"`
	// Layers is how many layers the demo plan has.
	Layers int `json:"layers"`
	// Runs is how many swarms /workflows demo plays by default, and
	// MaxRuns caps what /workflows demo <n> <runs> accepts.
	Runs    int `json:"runs"`
	MaxRuns int `json:"max_runs"`
	// Interval is the pause between one agent's synthetic events.
	Interval Duration `json:"interval"`
	Seed     uint64   `json:"seed"`
}

// ColorDepth is how many colors a pixel view may use.
type ColorDepth uint8

// Color depths.
const (
	ColorTrue ColorDepth = iota
	Color256
)

var colorDepths = enum.New[ColorDepth]("color depth", "truecolor", "ansi256")

func (d ColorDepth) String() string                { return colorDepths.Name(d) }
func (d ColorDepth) Valid() bool                   { return colorDepths.Valid(d) }
func (d ColorDepth) MarshalText() ([]byte, error)  { return []byte(d.String()), nil }
func (d *ColorDepth) UnmarshalText(b []byte) error { return colorDepths.Unmarshal(d, b) }

func (w World) validate(v *validator) {
	v.positive("world.fps", w.FPS)
	v.positive("world.min_rows", w.MinRows)
	if w.Rows < w.MinRows {
		v.fail("world.rows", "must be at least world.min_rows")
	}
	v.positive("world.dialogue_rows", w.DialogueRows)
	if !w.Colors.Valid() {
		v.fail("world.colors", "unknown color depth")
	}
	v.positive("world.min_room_width", w.MinRoomWidth)
	v.positive("world.max_room_agents", w.MaxRoomAgents)
	v.positive("world.walk_speed", w.WalkSpeed)
	v.positiveDur("world.bubble_duration", w.BubbleDuration)
	v.positive("world.bubble_width", w.BubbleWidth)
	v.positive("world.history", w.History)
	v.positive("world.drain_limit", w.DrainLimit)
	v.positive("world.max_catch_up", w.MaxCatchUp)
	v.positive("world.demo.agents", w.Demo.Agents)
	if w.Demo.MaxAgents < w.Demo.Agents {
		v.fail("world.demo.max_agents", "must be at least world.demo.agents")
	}
	v.positive("world.demo.layers", w.Demo.Layers)
	v.positive("world.demo.runs", w.Demo.Runs)
	if w.Demo.MaxRuns < w.Demo.Runs {
		v.fail("world.demo.max_runs", "must be at least world.demo.runs")
	}
	v.positiveDur("world.demo.interval", w.Demo.Interval)
}
