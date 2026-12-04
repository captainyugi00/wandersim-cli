package commands

import (
	"context"

	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
)

// Choice is one option in a choice view.
type Choice struct {
	Value  string
	Label  string
	Detail string
}

// choiceView is a short list of options on the brand's select prompt:
// arrows or a click to move, typing to filter, enter to pick.
type choiceView struct {
	spec    Spec
	all     []Choice
	shown   []Choice
	current string
	list
	pick func(ctx context.Context, value string) Outcome
	// preview, if set, shows a value before it is picked.
	preview func(value string) Outcome
}

// Choose opens a choice view titled by the spec's "title" and "hint"
// messages, with the cursor on current. pick runs on enter.
func Choose(spec Spec, choices []Choice, current string, pick func(ctx context.Context, value string) Outcome) View {
	return newChoiceView(spec, choices, current, pick)
}

func newChoiceView(spec Spec, choices []Choice, current string, pick func(ctx context.Context, value string) Outcome) *choiceView {
	v := &choiceView{spec: spec, all: choices, current: current, pick: pick}
	v.refilter()
	for i, c := range v.shown {
		if c.Value == current {
			v.Sel = i
		}
	}
	return v
}

// ChooseWindow is Choose for long lists: at most rows options show, and
// the window follows the cursor.
func ChooseWindow(spec Spec, choices []Choice, current string, rows int, pick func(ctx context.Context, value string) Outcome) View {
	v := newChoiceView(spec, choices, current, pick)
	v.Rows = rows
	return v
}

// ChooseLive is Choose with a live preview: preview runs for the option
// under the cursor as it moves, and for current again on cancel.
func ChooseLive(spec Spec, choices []Choice, current string, pick func(ctx context.Context, value string) Outcome, preview func(value string) Outcome) View {
	v := newChoiceView(spec, choices, current, pick)
	v.preview = preview
	return livePreview{v}
}

// livePreview exposes Preview only on views that have one.
type livePreview struct{ *choiceView }

func (l livePreview) Preview() Outcome {
	if len(l.shown) == 0 {
		return None{}
	}
	return l.preview(l.shown[l.Sel].Value)
}

func (l livePreview) Nav(ctx context.Context, n Nav) (Outcome, bool) {
	if n == NavCancel {
		return l.preview(l.current), true
	}
	return l.choiceView.Nav(ctx, n)
}

func (v *choiceView) refilter() {
	v.shown = v.shown[:0]
	for _, c := range v.all {
		if _, ok := Match(v.filter, c.Label); ok {
			v.shown = append(v.shown, c)
		}
	}
	v.N = len(v.shown)
}

func (v *choiceView) Type(text string) {
	v.typed(text)
	v.refilter()
}

func (v *choiceView) Nav(ctx context.Context, n Nav) (Outcome, bool) {
	switch n {
	case NavCancel:
		return None{}, true
	case NavSelect:
		if len(v.shown) == 0 {
			return nil, false
		}
		return v.pick(ctx, v.shown[v.Sel].Value), true
	case NavErase:
		v.erase()
		v.refilter()
	case NavUp, NavDown:
		v.move(n)
	}
	return nil, false
}

// Click picks the clicked option; line 0 is the question.
func (v *choiceView) Click(ctx context.Context, line int) (Outcome, bool) {
	first, last := v.window()
	if line < 1 || line > last-first {
		return nil, false
	}
	v.Sel = first + line - 1
	return v.Nav(ctx, NavSelect)
}

func (v *choiceView) Lines(k *kit.Kit, width int) []string {
	first, last := v.window()
	opts := make([]kit.Option, 0, last-first)
	for _, c := range v.shown[first:last] {
		label := c.Label
		if c.Value == v.current {
			label = k.Glyphs().Check + " " + label
		} else {
			label = "  " + label
		}
		opts = append(opts, kit.Option{Label: label, Detail: c.Detail})
	}
	hint := v.spec.Msg("hint")
	if v.filter != "" {
		hint += " " + v.filter
	}
	return splitLines(k.Select(kit.Select{Question: v.spec.Msg("title"), Hint: hint, Position: k.Position(v.Cursor), Options: opts, Cursor: v.Sel - first, Width: width}))
}
