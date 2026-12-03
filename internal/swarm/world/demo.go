package world

import (
	"fmt"
	"math/rand/v2"
	"strconv"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

// demoStage is where a demo agent is in its little script.
type demoStage uint8

const (
	stageThink demoStage = iota
	stageWork
	stageReport
	stageTest
	stageHandoff
	stageFinish
	stageOver
)

// stagesBeforeStart staggers layers: layer n starts about this many
// steps of the interval after layer n-1, so work flows down the plan.
const stagesBeforeStart = 3

// categoriesPerLayer is how many desks each demo room gets.
const categoriesPerLayer = 3

type demoAgent struct {
	id    domain.AgentID
	layer int
	peer  domain.AgentID
	stage demoStage
	next  time.Duration
}

// Demo is a synthetic swarm: agents across the layers of a made-up plan
// think, work, hand off to each other and finish, on a seeded schedule.
// It shows the world before a real executor exists.
type Demo struct {
	text   DemoText
	cfg    config.WorldDemo
	plan   Plan
	agents []demoAgent
	rng    *rand.Rand

	start    time.Time
	started  bool
	finished int
	done     []int
	total    []int
	buf      []domain.Event
}

// NewDemo returns a demo of n agents.
func NewDemo(c *Content, cfg config.WorldDemo, n int) *Demo {
	d := &Demo{text: c.Demo(), cfg: cfg, rng: rand.New(rand.NewPCG(cfg.Seed, uint64(n)))} //nolint:gosec // a seeded, replayable show, not a secret
	layers := max(1, cfg.Layers)
	d.done, d.total = make([]int, layers), make([]int, layers)
	cats := d.text.Categories
	for l := range layers {
		name := d.text.Layers[l%len(d.text.Layers)]
		if l >= len(d.text.Layers) {
			name += strconv.Itoa(l / len(d.text.Layers))
		}
		d.plan.Layers = append(d.plan.Layers, Layer{ID: domain.LayerID(name), Name: name})
	}
	for i := range n {
		l := i % layers
		id := domain.AgentID(fmt.Sprintf(d.text.Agent, i))
		cat := cats[(l*categoriesPerLayer+(i/layers)%categoriesPerLayer)%len(cats)]
		layer := &d.plan.Layers[l]
		layer.Steps = append(layer.Steps, Step{ID: domain.StepID(id), Category: cat, Agent: id})
		d.total[l]++
		interval := cfg.Interval.Std()
		start := time.Duration(l*stagesBeforeStart)*interval + d.jitter(stagesBeforeStart*interval)
		d.agents = append(d.agents, demoAgent{id: id, layer: l, next: start})
	}
	for i := range d.agents {
		peer := (i + layers) % n
		if peer == i {
			peer = (i + 1) % n
		}
		d.agents[i].peer = d.agents[peer].id
	}
	return d
}

func (d *Demo) jitter(span time.Duration) time.Duration {
	if span <= 0 {
		return 0
	}
	return time.Duration(d.rng.Int64N(int64(span)))
}

// Plan is the demo's plan, for the world's layout.
func (d *Demo) Plan() Plan { return d.plan }

// Running implements Source.
func (d *Demo) Running() bool { return d.finished < len(d.agents) }

func (d *Demo) pick(list []string) string { return list[d.rng.IntN(len(list))] }

// Due implements Source. The returned slice is reused by the next call.
func (d *Demo) Due(now time.Time) []domain.Event {
	d.buf = d.buf[:0]
	if !d.started {
		d.started, d.start = true, now
		for l, layer := range d.plan.Layers {
			d.buf = append(d.buf, domain.LayerChanged{Meta: d.meta(now, ""), Layer: layer.ID, Total: d.total[l]})
		}
	}
	elapsed := now.Sub(d.start)
	interval := d.cfg.Interval.Std()
	for i := range d.agents {
		a := &d.agents[i]
		if a.stage == stageOver || a.next > elapsed {
			continue
		}
		d.act(now, a)
		a.stage++
		a.next = elapsed + interval/2 + d.jitter(interval)
	}
	return d.buf
}

func (d *Demo) meta(now time.Time, id domain.AgentID) domain.Meta {
	return domain.Meta{At: now, Session: domain.SessionID(d.text.Session), Agent: id}
}

// act emits a's events for its current stage.
func (d *Demo) act(now time.Time, a *demoAgent) {
	m := d.meta(now, a.id)
	t := d.text
	status := func(s domain.AgentStatus, note string) {
		d.buf = append(d.buf, domain.AgentStatusChanged{Meta: m, Status: s, Note: note})
	}
	stream := func(c domain.Chunk) { d.buf = append(d.buf, domain.AgentStreamed{Meta: m, Chunk: c}) }
	tool := func() {
		call := domain.ToolCall{ID: domain.ToolCallID(string(a.id) + strconv.Itoa(int(a.stage))), Name: domain.ToolName(d.pick(t.Tools))}
		d.buf = append(d.buf, domain.ToolStarted{Meta: m, Call: call})
	}
	switch a.stage {
	case stageThink:
		status(domain.AgentThinking, "")
		stream(domain.ThinkingDelta{Text: d.pick(t.Thoughts) + " "})
	case stageWork:
		status(domain.AgentWorking, "")
		tool()
	case stageReport:
		stream(domain.TextDelta{Text: d.pick(t.Lines) + " "})
	case stageTest:
		status(domain.AgentVerifying, "")
		tool()
	case stageHandoff:
		status(domain.AgentTalking, "")
		d.buf = append(d.buf, domain.AgentSaid{Meta: m, To: a.peer, Text: d.pick(t.Handoffs)})
	case stageFinish:
		if d.rng.Float64() < t.FailRate {
			status(domain.AgentFailed, d.pick(t.Failures))
		} else {
			status(domain.AgentDone, "")
		}
		d.finished++
		d.done[a.layer]++
		st := domain.AgentWorking
		if d.done[a.layer] == d.total[a.layer] {
			st = domain.AgentDone
		}
		layer := d.plan.Layers[a.layer].ID
		d.buf = append(d.buf, domain.LayerChanged{
			Meta: d.meta(now, ""), Layer: layer, Status: st, Done: d.done[a.layer], Total: d.total[a.layer],
		})
	case stageOver:
	}
}
