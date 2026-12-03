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
	cat := commands.Catalogue{"pick": {Description: "open a list"}}
	set, err := commands.NewSet(cat, commands.Func{N: "pick", F: func(context.Context, commands.Spec, commands.Invocation) commands.Outcome {
		return commands.Open{View: &listView{}}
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
