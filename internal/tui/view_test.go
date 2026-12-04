package tui

import (
	"context"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/commands"
	"github.com/captainyugi00/wandersim-cli/internal/testutil/kittest"
)

// listView is a minimal view: three items, typed text recorded.
type listView struct {
	sel   int
	typed string
}

var listItems = []string{"alpha", "beta", "gamma"}

func (v *listView) Lines(k *kit.Kit, width int) []string {
	out := make([]string, 0, 1+len(listItems))
	out = append(out, "pick one "+v.typed)
	for i, it := range listItems {
		out = append(out, k.Row(it, i == v.sel, width))
	}
	return out
}

func (v *listView) Nav(_ context.Context, n commands.Nav) (commands.Outcome, bool) {
	switch n {
	case commands.NavDown:
		v.sel = (v.sel + 1) % len(listItems)
	case commands.NavUp:
		v.sel = (v.sel + len(listItems) - 1) % len(listItems)
	case commands.NavSelect:
		return commands.Notice{Text: "picked " + listItems[v.sel]}, true
	case commands.NavCancel:
		return commands.None{}, true
	case commands.NavErase:
		v.typed = strings.TrimSuffix(v.typed, v.typed[max(0, len(v.typed)-1):])
	}
	return nil, false
}

func (v *listView) Type(s string) { v.typed += s }

func (v *listView) Click(ctx context.Context, line int) (commands.Outcome, bool) {
	if line < 1 || line > len(listItems) {
		return nil, false
	}
	v.sel = line - 1
	return v.Nav(ctx, commands.NavSelect)
}

func viewModel(t *testing.T) (*Model, *int) {
	t.Helper()
	return openView(t, func() commands.View { return &listView{} })
}

// openView opens the view open makes through a /pick command, and
// counts header refreshes.
func openView(t *testing.T, open func() commands.View) (*Model, *int) {
	t.Helper()
	cat := commands.Catalogue{"pick": {Description: "open a list"}}
	set, err := commands.NewSet(cat, commands.Func{N: "pick", F: func(context.Context, commands.Spec, commands.Invocation) commands.Outcome {
		return commands.Open{View: open()}
	}})
	if err != nil {
		t.Fatal(err)
	}
	refreshed := 0
	m := testModel(t, fullTurn())
	m.opts.Commands = set
	m.opts.Info = func() Info { refreshed++; return Info{Model: "after-pick"} }
	m.editor.SetValue("/pick")
	drive(m, pressCmd(m, "enter"))
	return m, &refreshed
}

// actorView takes the swarms key while it wants it.
type actorView struct {
	listView
	acts []commands.ViewAction
	pass bool
}

func (v *actorView) Act(a commands.ViewAction) bool {
	if v.pass {
		return false
	}
	v.acts = append(v.acts, a)
	return true
}

func TestViewKeysGoToActors(t *testing.T) {
	v := &actorView{}
	m, _ := openView(t, func() commands.View { return v })
	keys := m.opts.Keys.ViewKeys(commands.ViewSwarms)
	if len(keys) == 0 {
		t.Fatal("the keymap binds the swarms key")
	}
	press(m, keys[0])
	if len(v.acts) != 1 || v.acts[0] != commands.ViewSwarms || v.typed != "" {
		t.Fatalf("the bound key is the view's action, not text: %v %q", v.acts, v.typed)
	}
	v.pass = true
	press(m, keys[0])
	if v.typed != keys[0] {
		t.Fatalf("a view that passes gets the key as text: %q", v.typed)
	}
	plain := &listView{}
	m, _ = openView(t, func() commands.View { return plain })
	press(m, keys[0])
	if plain.typed != keys[0] {
		t.Fatal("views without actions type the key")
	}
}

// pagedView records the pages and wheel scrolls it is given.
type pagedView struct {
	listView
	pages  []commands.Page
	scroll int
}

func (v *pagedView) Page(p commands.Page) { v.pages = append(v.pages, p) }

func (v *pagedView) Scroll(lines int) bool {
	v.scroll += lines
	return true
}

func TestViewPagesAndScrolls(t *testing.T) {
	v := &pagedView{}
	m, _ := openView(t, func() commands.View { return v })
	press(m, "pgdown", "pgup", "home", "end", "ctrl+home", "ctrl+end")
	want := []commands.Page{
		commands.PageDown, commands.PageUp, commands.PageTop, commands.PageBottom, commands.PageTop, commands.PageBottom,
	}
	if len(v.pages) != len(want) {
		t.Fatalf("pages = %v, want %v", v.pages, want)
	}
	for i := range want {
		if v.pages[i] != want[i] {
			t.Fatalf("pages = %v, want %v", v.pages, want)
		}
	}
	if m.editor.Value() != "" || !m.transcript.Following() {
		t.Fatal("paging keys belong to the view, not the prompt or the transcript")
	}
	press(m, "down")
	if v.sel != 1 {
		t.Fatal("arrows still navigate the view")
	}
	row := -1
	for i, l := range strings.Split(screen(m), "\n") {
		if strings.Contains(l, "beta") {
			row = i
		}
	}
	step := m.opts.UI.ScrollStep
	m.Update(tea.MouseWheelMsg(tea.Mouse{Button: tea.MouseWheelDown, Y: row}))
	m.Update(tea.MouseWheelMsg(tea.Mouse{Button: tea.MouseWheelDown, Y: row}))
	m.Update(tea.MouseWheelMsg(tea.Mouse{Button: tea.MouseWheelUp, Y: row}))
	if v.scroll != step {
		t.Fatalf("the wheel over the view scrolls it: %d, want %d", v.scroll, step)
	}
	m.Update(tea.MouseWheelMsg(tea.Mouse{Button: tea.MouseWheelUp, Y: transcriptTop}))
	if v.scroll != step {
		t.Fatal("the wheel over the transcript leaves the view alone")
	}
}

func TestViewTakesKeys(t *testing.T) {
	m, refreshed := viewModel(t)
	if m.panel == nil || !strings.Contains(screen(m), "pick one") {
		t.Fatalf("the view opens above the prompt:\n%s", screen(m))
	}
	typeText(m, "xy")
	press(m, "backspace", "down", "down", "up")
	if m.editor.Value() != "" || !strings.Contains(screen(m), "pick one x") {
		t.Fatalf("keys belong to the view:\n%s", screen(m))
	}
	drive(m, pressCmd(m, "enter"))
	if m.panel != nil || !strings.Contains(screen(m), "picked beta") {
		t.Fatalf("enter closes it with its outcome:\n%s", screen(m))
	}
	if *refreshed == 0 || !strings.Contains(screen(m), "after-pick") {
		t.Fatal("the header refreshes after a command")
	}
}

func TestViewCancelAndClick(t *testing.T) {
	m, _ := viewModel(t)
	press(m, "esc")
	if m.panel != nil {
		t.Fatal("esc closes the view")
	}
	m.editor.SetValue("/pick")
	drive(m, pressCmd(m, "enter"))
	row := -1
	for i, l := range strings.Split(screen(m), "\n") {
		if strings.Contains(l, "gamma") {
			row = i
		}
	}
	m.Update(clickAt(row))
	if m.panel != nil || !strings.Contains(screen(m), "picked gamma") {
		t.Fatalf("a click picks:\n%s", screen(m))
	}
}

func clickAt(row int) tea.MouseClickMsg { return tea.MouseClickMsg(tea.Mouse{X: 4, Y: row}) }

func TestRestyleRepaints(t *testing.T) {
	m := testModel(t, fullTurn())
	before := m.render()
	forest := kittest.New(t, "forest")
	m.apply(commands.Batch{commands.Restyle{Kit: forest}, commands.Notice{Text: "theme · forest"}})
	if m.opts.Kit != forest || m.render() == before || !strings.Contains(screen(m), "theme · forest") {
		t.Fatal("a restyle repaints everything, the transcript included")
	}
}

func TestResetEmptiesTheScreen(t *testing.T) {
	m := testModel(t, fullTurn())
	submit(m, "go")
	m.apply(commands.Batch{commands.Reset{}, commands.Notice{Text: "fresh context"}})
	s := screen(m)
	if strings.Contains(s, "> go") || !strings.Contains(s, "fresh context") || !strings.Contains(s, m.opts.Text.Welcome) {
		t.Fatalf("reset shows the welcome and the notice only:\n%s", s)
	}
}

// tickView counts ticks.
type tickView struct {
	listView
	ticks int
}

func (v *tickView) Tick(time.Time) { v.ticks++ }

// stillView is a live view that idles until woken.
type stillView struct {
	tickView
	moving  bool
	news    chan bool
	closed  bool
	w, h    int
	resized int
}

func (v *stillView) Animating() bool           { return v.moving }
func (v *stillView) Wait(context.Context) bool { return <-v.news }
func (v *stillView) Close()                    { v.closed = true }
func (v *stillView) Resize(w, h int)           { v.w, v.h, v.resized = w, h, v.resized+1 }
func newStillView(moving bool) *stillView {
	return &stillView{moving: moving, news: make(chan bool, 1)}
}
func (v *stillView) wake(more bool) *stillView        { v.news <- more; return v }
func (v *stillView) Lines(k *kit.Kit, w int) []string { return v.listView.Lines(k, w) }

func TestStillViewsStopTickingAndWake(t *testing.T) {
	m := testModel(t, fullTurn())
	m.opts.UI.Animations = true
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 30})
	v := newStillView(true)
	m.apply(commands.Open{View: v})
	if v.resized != 1 || v.w != 80 || v.h <= 0 || v.h >= 30 {
		t.Fatalf("an opened view is sized: %dx%d", v.w, v.h)
	}
	if cmd := m.onAnim(animTick{gen: m.animGen}); cmd == nil {
		t.Fatal("a moving view keeps ticking")
	}
	v.moving = false
	wait := m.onAnim(animTick{gen: m.animGen})
	if wait == nil || m.ticking {
		t.Fatal("a still view stops the ticks and waits for news")
	}
	if again := m.waitPanel(); again != nil {
		t.Fatal("one wait at a time")
	}
	v.wake(true)
	msg := wait()
	if _, cmd := m.Update(msg); cmd == nil || !m.ticking {
		t.Fatal("news restarts the ticks")
	}
	m.Update(tea.WindowSizeMsg{Width: 60, Height: 30})
	if v.resized != 2 || v.w != 60 {
		t.Fatal("a resize reaches the view")
	}
	m.closeView(commands.None{}, true)
	if !v.closed {
		t.Fatal("closing the view releases it")
	}
	if _, cmd := m.Update(wakeMsg{view: v, more: true}); cmd != nil {
		t.Fatal("a stale wake is ignored")
	}
}

func TestLiveViewsKeepTicking(t *testing.T) {
	m := testModel(t, fullTurn())
	m.opts.UI.Animations = true
	v := &tickView{}
	if cmd := m.apply(commands.Open{View: v}); cmd == nil {
		t.Fatal("opening a live view starts the ticks")
	}
	if cmd := m.onAnim(animTick{gen: m.animGen}); cmd == nil || v.ticks != 1 {
		t.Fatalf("ticks continue while it is open: %d", v.ticks)
	}
	m.panel = nil
	if cmd := m.onAnim(animTick{gen: m.animGen}); cmd != nil {
		t.Fatal("and stop once it closes")
	}
}
