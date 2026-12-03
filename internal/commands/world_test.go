package commands

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

// fakeScene records what the view asks of it.
type fakeScene struct {
	demo            int
	ticks, selected int
	thinking        bool
	closed          bool
	w, h            int
	pick            domain.AgentID
}

func (f *fakeScene) Lines(_ *kit.Kit, width, height int) []string {
	return []string{fmt.Sprintf("scene %dx%d demo=%d sel=%d thinking=%v", width, height, f.demo, f.selected, f.thinking)}
}
func (f *fakeScene) Resize(w, h int)            { f.w, f.h = w, h }
func (f *fakeScene) Tick(time.Time)             { f.ticks++ }
func (f *fakeScene) Animating() bool            { return f.ticks < 2 }
func (f *fakeScene) Wait(context.Context) bool  { return !f.closed }
func (f *fakeScene) Close()                     { f.closed = true }
func (f *fakeScene) Select(d int)               { f.selected += d }
func (f *fakeScene) ToggleThinking()            { f.thinking = !f.thinking }
func (f *fakeScene) Selected() domain.AgentID   { return f.pick }
func (h *worldHosts) Live() (Scene, error)      { h.last = &fakeScene{}; return h.last, h.err }
func (h *worldHosts) Demo(n int) (Scene, error) { h.last = &fakeScene{demo: n}; return h.last, h.err }

func (h *worldHosts) Focus(_ context.Context, id domain.AgentID) Outcome {
	h.focused = id
	return Notice{Text: "focus " + string(id)}
}

type worldHosts struct {
	last    *fakeScene
	err     error
	focused domain.AgentID
}

func worldSet(t *testing.T, h *worldHosts) *Set {
	t.Helper()
	cat, err := LoadCatalogue(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	s, err := NewSet(subset(cat, WorldName), World(h, DemoLimits{Default: 12, Max: 100}))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestWorldOpensAScene(t *testing.T) {
	h := &worldHosts{}
	s := worldSet(t, h)
	tests := []struct {
		input string
		demo  int
	}{
		{"/world", 0},
		{"/world live", 0},
		{"/world demo", 12},
		{"/world demo 40", 40},
	}
	for _, tt := range tests {
		o, ok := mustRun(t, s, tt.input).(Open)
		if !ok {
			t.Fatalf("%s: want a view", tt.input)
		}
		if h.last.demo != tt.demo {
			t.Fatalf("%s: demo = %d", tt.input, h.last.demo)
		}
		v := o.View
		for _, iface := range []bool{is[Ticker](v), is[Animator](v), is[Waker](v), is[Closer](v), is[Sizer](v)} {
			if !iface {
				t.Fatalf("%s: the world view is a live, sized, closable view", tt.input)
			}
		}
	}
}

func is[T any](v View) bool { _, ok := v.(T); return ok }

func TestWorldViewControls(t *testing.T) {
	h := &worldHosts{}
	o, _ := mustRun(t, worldSet(t, h), "/world demo 5").(Open)
	v := o.View
	v.(Sizer).Resize(80, 20)
	if h.last.w != 80 || h.last.h != 19 {
		t.Fatalf("the scene gets the room below the title: %dx%d", h.last.w, h.last.h)
	}
	ctx := context.Background()
	v.Nav(ctx, NavDown)
	v.Nav(ctx, NavDown)
	v.Nav(ctx, NavUp)
	v.Nav(ctx, NavSelect)
	v.Type("x")
	v.Type("t")
	out := render(t, v)
	if !strings.Contains(out, "world") || !strings.Contains(out, "sel=1 thinking=false") || !strings.Contains(out, "x19") {
		t.Fatalf("view:\n%s", out)
	}
	v.(Ticker).Tick(time.Now())
	v.(Ticker).Tick(time.Now())
	if v.(Animator).Animating() || !v.(Waker).Wait(ctx) {
		t.Fatal("animating and wait pass through")
	}
	if _, done := v.Nav(ctx, NavCancel); !done || !h.last.closed {
		t.Fatal("esc closes the view and the scene")
	}
	v.(Closer).Close()
}

func TestLiveWorldEnterFocusesTheSelectedAgent(t *testing.T) {
	h := &worldHosts{}
	v := mustRun(t, worldSet(t, h), "/world").(Open).View
	ctx := context.Background()
	// Nothing selected yet: enter toggles thinking.
	if _, done := v.Nav(ctx, NavSelect); done || !h.last.thinking {
		t.Fatal("enter with no selection toggles thinking")
	}
	h.last.pick = "run/s1"
	out, done := v.Nav(ctx, NavSelect)
	if n, ok := out.(Notice); !done || !ok || n.Text != "focus run/s1" || h.focused != "run/s1" || !h.last.closed {
		t.Fatalf("enter hands over to the focus view: %#v %v", out, done)
	}
}

func TestDemoWorldEnterTogglesThinking(t *testing.T) {
	h := &worldHosts{}
	v := mustRun(t, worldSet(t, h), "/world demo 3").(Open).View
	h.last.pick = "demo-1"
	if _, done := v.Nav(context.Background(), NavSelect); done || !h.last.thinking || h.focused != "" {
		t.Fatal("demo agents are made up: enter toggles thinking")
	}
}

func TestWorldErrors(t *testing.T) {
	h := &worldHosts{err: errors.New("boom")}
	s := worldSet(t, h)
	if n, ok := mustRun(t, s, "/world").(Notice); !ok || !strings.Contains(n.Text, "boom") {
		t.Fatalf("host error: %#v", n)
	}
	if n, ok := mustRun(t, s, "/world demo 1000").(Notice); !ok || !strings.Contains(n.Text, "100") {
		t.Fatalf("over the limit: %#v", n)
	}
}
