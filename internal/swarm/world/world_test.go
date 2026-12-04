package world

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/charmbracelet/x/ansi"
	"go.uber.org/goleak"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/brand/pixel"
	"github.com/captainyugi00/wandersim-cli/internal/brand/theme"
	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/plan"
	"github.com/captainyugi00/wandersim-cli/internal/testutil/golden"
	"github.com/captainyugi00/wandersim-cli/internal/testutil/kittest"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

const (
	testWidth = 96
	testFPS   = 30
)

var epoch = time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)

func content(t testing.TB) *Content {
	t.Helper()
	c, err := LoadContent(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func cfg() config.World { return config.Defaults().World }

// legend dumps a canvas one character per pixel, by theme token.
func legend(c *pixel.Canvas, th theme.Theme) string {
	names := map[theme.Color]byte{}
	const keys = "0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"
	for i, tok := range theme.Required() {
		if _, ok := names[th.Color(tok)]; !ok {
			names[th.Color(tok)] = keys[i]
		}
	}
	var b strings.Builder
	for y := range c.Height() {
		for x := range c.Width() {
			b.WriteByte(names[c.At(x, y)])
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func plain(lines []string) string {
	var b strings.Builder
	for _, l := range lines {
		b.WriteString(ansi.Strip(l))
		b.WriteByte('\n')
	}
	return b.String()
}

// run ticks the scene at the shell's frame rate for d.
func run(s *Scene, from time.Time, d time.Duration) time.Time {
	step := time.Second / testFPS
	for t := time.Duration(0); t <= d; t += step {
		s.Tick(from.Add(t))
	}
	return from.Add(d)
}

func demoScene(t testing.TB, n int) *Scene {
	t.Helper()
	c := content(t)
	d := NewDemo(c, cfg().Demo, n)
	plan := d.Plan()
	s := NewScene(SceneOptions{Content: c, Config: cfg(), FPS: testFPS, Plan: &plan, Source: d, Demo: true})
	s.Resize(testWidth, 0)
	return s
}

// The demo, part way through: rooms per layer, desks per category,
// workers at desks, a bubble, the crowd counters and the dialogue box.
func TestDemoGolden(t *testing.T) {
	for _, name := range kittest.Themes {
		t.Run(string(name), func(t *testing.T) {
			k := kittest.New(t, name)
			s := demoScene(t, 40)
			run(s, epoch, 4*time.Second)
			lines := s.Lines(k, testWidth, 0)
			if name == "mono" {
				golden.Assert(t, "demo_text", plain(lines))
				golden.Assert(t, "demo_pixels", legend(s.canvas, k.Theme()))
			}
			for i, l := range lines {
				if w := ansi.StringWidth(l); w > testWidth {
					t.Fatalf("line %d is %d cells wide", i, w)
				}
			}
		})
	}
}

// The world, empty: one commons room and the hint in the dialogue box.
func TestEmptyWorldGolden(t *testing.T) {
	k := kittest.New(t, "mono")
	s := NewScene(SceneOptions{Content: content(t), Config: cfg(), FPS: testFPS})
	s.Tick(epoch)
	lines := s.Lines(k, testWidth, 0)
	golden.Assert(t, "empty_text", plain(lines))
	golden.Assert(t, "empty_pixels", legend(s.canvas, k.Theme()))
	s.Tick(epoch.Add(time.Second))
	if s.Animating() {
		t.Fatal("an empty world must not animate")
	}
}

func meta(id domain.AgentID) domain.Meta { return domain.Meta{At: epoch, Agent: id} }

func TestEventsDriveAgents(t *testing.T) {
	k := kittest.New(t, "forest")
	c := content(t)
	w := New(c, cfg())
	w.SetPlan(Plan{Layers: []Layer{{ID: "l1", Name: "build", Steps: []Step{
		{ID: "s1", Category: "edit", Agent: "a"}, {ID: "s2", Category: "test", Agent: "b"},
	}}}})
	w.Resize(testWidth, 36)
	for _, e := range []domain.Event{
		domain.AgentStatusChanged{Meta: meta("a"), Status: domain.AgentWorking, Note: "on it"},
		domain.AgentStreamed{Meta: meta("a"), Chunk: domain.TextDelta{Text: "patching "}},
		domain.AgentStreamed{Meta: meta("a"), Chunk: domain.TextDelta{Text: "the handler"}},
		domain.AgentStreamed{Meta: meta("a"), Chunk: domain.ThinkingDelta{Text: "secret plan"}},
		domain.ToolStarted{Meta: meta("b"), Call: domain.ToolCall{Name: "run_tests"}},
		domain.AgentSaid{Meta: meta("a"), To: "b", Text: "your turn"},
		domain.LayerChanged{Layer: "l1", Done: 1, Total: 2},
		domain.UsageRecorded{Meta: meta("a")},
	} {
		w.Apply(e)
	}
	for range 200 {
		w.Step(epoch)
	}
	a, b := w.agents["a"], w.agents["b"]
	if a.desk == none || b.desk == none || a.moving() || b.moving() {
		t.Fatalf("workers should stand at their desks: a=%+v b=%+v", a, b)
	}
	if b.status != domain.AgentWorking {
		t.Fatalf("a tool call starts work: %v", b.status)
	}
	text := plain(w.Dialogue(k, testWidth, 4))
	if !strings.Contains(text, "patching the handler") || strings.Contains(text, "secret plan") {
		t.Fatalf("dialogue:\n%s", text)
	}
	w.ToggleThinking()
	if text := plain(w.Dialogue(k, testWidth, 6)); !strings.Contains(text, "secret plan") {
		t.Fatalf("thinking toggled on:\n%s", text)
	}
	w.Select(1)
	if text := plain(w.Dialogue(k, testWidth, 4)); !strings.Contains(text, "run_tests") || !strings.Contains(text, "your turn") {
		t.Fatalf("b's dialogue:\n%s", text)
	}
	w.Apply(domain.AgentStatusChanged{Meta: meta("a"), Status: domain.AgentDone})
	w.Apply(domain.AgentStatusChanged{Meta: meta("b"), Status: domain.AgentFailed})
	for range 200 {
		w.Step(epoch.Add(time.Minute))
	}
	if w.Animating() {
		t.Fatal("finished agents must leave the world still")
	}
	if w.counts[bucketDone] != 1 || w.counts[bucketFailed] != 1 {
		t.Fatalf("counts = %v", w.counts)
	}
}

// A thousand agents in one room: the room draws its capacity and
// counts the rest.
func TestCrowdAggregates(t *testing.T) {
	k := kittest.New(t, "mono")
	s := NewScene(SceneOptions{Content: content(t), Config: cfg(), FPS: testFPS})
	for i := range 1000 {
		st := domain.AgentWorking
		if i%4 == 0 {
			st = domain.AgentDone
		}
		s.world.Apply(domain.AgentStatusChanged{Meta: meta(domain.AgentID(fmt.Sprintf("a%d", i))), Status: st})
	}
	run(s, epoch, time.Second)
	lines := s.Lines(k, testWidth, 0)
	r := s.world.lobby
	hidden := 0
	for _, n := range r.hidden {
		hidden += n
	}
	if len(r.seated) > cfg().MaxRoomAgents || len(r.seated)+hidden != 1000 {
		t.Fatalf("seated %d + hidden %d", len(r.seated), hidden)
	}
	if !strings.Contains(plain(lines), fmt.Sprintf("+%d", hidden)) {
		t.Fatalf("no crowd counter:\n%s", plain(lines))
	}
}

// The scene stops asking for frames once still, and Wait wakes it on
// the next event.
func TestSceneIdlesAndWakes(t *testing.T) {
	feed := make(chan domain.Event, 4)
	closed := false
	s := NewScene(SceneOptions{
		Content: content(t), Config: cfg(), FPS: testFPS, Feed: feed, Unsubscribe: func() { closed = true },
	})
	run(s, epoch, time.Second)
	if s.Animating() {
		t.Fatal("idle scene animates")
	}
	feed <- domain.AgentStatusChanged{Meta: meta("x"), Status: domain.AgentWorking}
	if !s.Wait(context.Background()) || !s.Animating() {
		t.Fatal("Wait did not wake on an event")
	}
	run(s, epoch.Add(time.Second), time.Second)
	if _, ok := s.world.agents["x"]; !ok {
		t.Fatal("woken event not applied")
	}
	done := make(chan bool)
	go func() { done <- s.Wait(context.Background()) }()
	s.Close()
	if <-done || !closed {
		t.Fatal("Close must release the feed and end Wait")
	}
	s.Close()
}

// Frames are capped at the world's FPS: ticks between frames do not
// step the world.
func TestFrameCap(t *testing.T) {
	s := demoScene(t, 4)
	s.Tick(epoch)
	before := s.world.steps
	s.Tick(epoch.Add(time.Second / time.Duration(cfg().FPS) / 2))
	if s.world.steps != before {
		t.Fatal("stepped before a frame was due")
	}
	s.Tick(epoch.Add(time.Hour))
	if got := s.world.steps - before; got != cfg().MaxCatchUp {
		t.Fatalf("caught up %d steps, want %d", got, cfg().MaxCatchUp)
	}
}

func TestDemoFinishes(t *testing.T) {
	s := demoScene(t, 30)
	end := run(s, epoch, 30*time.Second)
	run(s, end, 10*time.Second)
	w := s.world
	if s.opts.Source.Running() || w.counts[bucketDone]+w.counts[bucketFailed] != 30 {
		t.Fatalf("demo did not finish: %v", w.counts)
	}
	if s.Animating() {
		t.Fatal("a finished demo must idle")
	}
}

func TestResizeShrinksRooms(t *testing.T) {
	k := kittest.New(t, "ember")
	c := cfg()
	c.Demo.Layers = 6
	cont := content(t)
	d := NewDemo(cont, c.Demo, 60)
	plan := d.Plan()
	s := NewScene(SceneOptions{Content: cont, Config: c, FPS: testFPS, Plan: &plan, Source: d})
	run(s, epoch, 2*time.Second)
	lines := s.Lines(k, 40, 20)
	if len(lines) != 20 {
		t.Fatalf("got %d lines, want 20", len(lines))
	}
	if s.world.hiddenRooms == 0 || !strings.Contains(plain(lines[:1]), "rooms") {
		t.Fatalf("narrow screen should hide rooms:\n%s", plain(lines))
	}
}

// A screen too short for the world and the dialogue box drops the box
// rather than overflowing, so the header above the view stays visible.
func TestShortScreenDropsDialogue(t *testing.T) {
	k := kittest.New(t, "mono")
	s := demoScene(t, 12)
	for _, height := range []int{6, 12, 18} {
		lines := s.Lines(k, testWidth, height)
		if len(lines) != height {
			t.Fatalf("height %d: got %d lines", height, len(lines))
		}
		if strings.Contains(plain(lines), k.Glyphs().Box.TopLeft) {
			t.Fatalf("height %d: dialogue box shown on a short screen", height)
		}
	}
}

// Newcomers never appear on top of each other: every agent that has
// arrived stands on its own spot.
func TestNewcomersDoNotStack(t *testing.T) {
	c := cfg()
	cont := content(t)
	d := NewDemo(cont, c.Demo, 40)
	plan := d.Plan()
	s := NewScene(SceneOptions{Content: cont, Config: c, FPS: testFPS, Plan: &plan, Source: d})
	s.Resize(112, 27)
	w := s.world
	for i := range 90 {
		s.Tick(epoch.Add(time.Duration(i) * time.Second / testFPS))
		for _, r := range w.shownRooms {
			at := map[[2]int]domain.AgentID{}
			for _, a := range r.seated {
				if !a.shown || a.room != r {
					continue
				}
				if b, ok := at[[2]int{a.x, a.y}]; ok {
					t.Fatalf("tick %d: %s and %s share %d,%d", i, a.id, b, a.x, a.y)
				}
				at[[2]int{a.x, a.y}] = a.id
			}
		}
	}
}

func TestFromPlan(t *testing.T) {
	p, err := plan.Build("task", []plan.Step{
		{ID: "a", Category: plan.Explore, Brief: "look"},
		{ID: "b", Category: plan.Implement, Brief: "do", Deps: []domain.StepID{"a"}},
		{ID: "c", Category: plan.Implement, Brief: "do too", Deps: []domain.StepID{"a"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	wp := FromPlan(p, func(id domain.StepID) domain.AgentID { return domain.AgentID("agent-" + id) })
	if len(wp.Layers) != 2 || wp.Layers[1].Steps[0].Agent != "agent-b" {
		t.Fatalf("plan = %+v", wp)
	}
	if cats := wp.Layers[1].categories(); len(cats) != 1 || cats[0] != "implement" {
		t.Fatalf("one desk per category: %v", cats)
	}
	if FromPlan(p, nil).Layers[0].Steps[0].Agent != "" {
		t.Fatal("no assigner, no agents")
	}
}

// TestPlanReadyLaysOutRooms: the executor's PlanReady event lays the
// world out with every agent assigned to its layer and desk.
func TestPlanReadyLaysOutRooms(t *testing.T) {
	w := New(content(t), cfg())
	w.Apply(domain.PlanReady{Layers: []domain.LayerProgress{
		{Layer: "layer-1", Total: 1, Steps: []domain.StepProgress{{Step: "a", Agent: "r/a", Category: "explore"}}},
		{Layer: "layer-2", Total: 2, Steps: []domain.StepProgress{
			{Step: "b", Agent: "r/b", Category: "implement"}, {Step: "c", Agent: "r/c", Category: "test"},
		}},
	}})
	r := w.byLayer["layer-2"]
	if r == nil || !r.planned || len(r.cats) != 2 {
		t.Fatalf("room %+v", r)
	}
	if got := w.assigned["r/c"]; got.layer != "layer-2" || got.cat != "test" {
		t.Fatalf("assignment %+v", got)
	}
	w.Apply(domain.AgentStatusChanged{Meta: meta("r/b"), Status: domain.AgentWorking})
	if w.agents["r/b"].room != r {
		t.Fatal("an assigned agent should appear in its layer's room")
	}
}

func TestLogCap(t *testing.T) {
	var l log
	for range 100 {
		l.write(segText, "héllo ", 32)
		l.write(segNote, "note", 32)
	}
	if l.size > 32 {
		t.Fatalf("size %d over the cap", l.size)
	}
	l = log{}
	l.write(segText, strings.Repeat("é", 40), 9)
	if l.size > 9 || !strings.HasPrefix(string(l.segs[0].text), "é") {
		t.Fatalf("trimmed to %q", l.segs[0].text)
	}
}

func TestWrap(t *testing.T) {
	got := wrap("one two three\nabcdefghij", 5)
	want := []string{"one", "two", "three", "abcde", "fghij"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("wrap = %q", got)
	}
}

func TestClip(t *testing.T) {
	k := kittest.New(t, "mono")
	if got := clip("abcdef", 4, k); got != "abc…" {
		t.Fatalf("clip = %q", got)
	}
	if clip("abc", 0, k) != "" || clip("ab", 5, k) != "ab" {
		t.Fatal("clip bounds")
	}
}

func TestContentErrors(t *testing.T) {
	raw, err := fs.ReadFile(assets.FS(), File)
	if err != nil {
		t.Fatal(err)
	}
	sheet, err := fs.ReadFile(assets.FS(), "world/sprites.json")
	if err != nil {
		t.Fatal(err)
	}
	bad := strings.Replace(string(raw), `"background": "background"`, `"background": "nope"`, 1)
	fsys := fstest.MapFS{File: {Data: []byte(bad)}, "world/sprites.json": {Data: sheet}}
	if _, err := LoadContent(fsys); !errors.Is(err, ErrContent) {
		t.Fatalf("err = %v", err)
	}
}

// A seated worker sits beside the monitor, never over it: no pixel of
// the work pose lands on the monitor, which is everything of the desk
// above its top edge (the first row the desk fills edge to edge).
func TestWorkerClearsMonitor(t *testing.T) {
	c := content(t)
	sp, l := c.sp, c.file.Layout
	desk := sp.deskBusy.At(0)
	top := 0
	for ; top < desk.H; top++ {
		full := true
		for x := range desk.W {
			full = full && desk.Role(x, top) != pixel.Transparent
		}
		if full {
			break
		}
	}
	dy := desk.H - l.Stand
	for _, f := range sp.work.Frames {
		for y := range f.H {
			for x := range f.W {
				ry := dy + y
				if f.Role(x, y) == pixel.Transparent || ry < 0 || ry >= top {
					continue
				}
				if desk.Role(l.Seat+x, ry) != pixel.Transparent {
					t.Fatalf("worker pixel %d,%d covers the monitor at %d,%d", x, y, l.Seat+x, ry)
				}
			}
		}
	}
}

// BenchmarkFrame1000 is one shell frame of a 1000-agent swarm mid-run:
// draining due events, stepping, drawing and encoding, 120×40.
func BenchmarkFrame1000(b *testing.B) {
	k := kittest.New(b, "forest")
	s := demoScene(b, 1000)
	now := run(s, epoch, 5*time.Second)
	step := time.Second / time.Duration(cfg().FPS)
	b.ReportAllocs()
	for b.Loop() {
		now = now.Add(step)
		s.Tick(now)
		s.Lines(k, 120, 40)
	}
}
