package commands

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

// ModelName is the /model command's name.
const ModelName Name = "model"

// ModelHost is what /model changes.
type ModelHost interface {
	Models() []domain.Model
	Model() domain.Model
	SetModel(ctx context.Context, id domain.ModelID) (domain.Model, error)
}

// Picker sizes the list views commands open.
type Picker struct {
	// Rows caps the visible items.
	Rows int
	// BarWidth is the width of price bars.
	BarWidth int
}

// Model switches the model: directly with an id, or from a picker over
// the catalogue, grouped by family, with tag chips and price bars. While
// unverified reports true (no API key, so the API's model list cannot
// be read) the picker says the list is the embedded catalogue,
// unverified; a nil unverified never says so.
func Model(host ModelHost, p Picker, unverified func() bool) Command {
	return Func{N: ModelName, F: func(ctx context.Context, spec Spec, inv Invocation) Outcome {
		if id := inv.Arg(spec, "id"); id != "" {
			return setModel(ctx, host, spec, domain.ModelID(id))
		}
		v := &modelPicker{host: host, spec: spec, pick: p, unverified: unverified != nil && unverified()}
		v.refilter()
		v.Sel = max(0, slices.IndexFunc(v.shown, func(m domain.Model) bool { return m.ID == host.Model().ID }))
		return Open{View: v}
	}}
}

func setModel(ctx context.Context, host ModelHost, spec Spec, id domain.ModelID) Outcome {
	m, err := host.SetModel(ctx, id)
	if err != nil {
		return Notice{Text: err.Error(), Tone: kit.ToneDanger}
	}
	return Notice{Text: spec.Msg("set", m.ID), Tone: kit.ToneSuccess}
}

type modelPicker struct {
	host ModelHost
	spec Spec
	pick Picker
	// unverified marks the list as the embedded catalogue, not checked
	// against the API.
	unverified bool
	list
	shown []domain.Model
	// first maps rendered lines to items, from the latest render.
	items map[int]int
}

// refilter orders the matching models by family, then id.
func (v *modelPicker) refilter() {
	v.shown = v.shown[:0]
	for _, m := range v.host.Models() {
		if _, ok := Match(v.filter, string(m.ID)); ok {
			v.shown = append(v.shown, m)
		}
	}
	slices.SortStableFunc(v.shown, func(a, b domain.Model) int {
		return cmp.Or(cmp.Compare(a.Family, b.Family), cmp.Compare(a.ID, b.ID))
	})
	v.N, v.Rows = len(v.shown), v.pick.Rows
	v.Sel = min(v.Sel, max(0, len(v.shown)-1))
}

func (v *modelPicker) Type(text string) {
	v.typed(text)
	v.refilter()
}

func (v *modelPicker) Nav(ctx context.Context, n Nav) (Outcome, bool) {
	switch n {
	case NavCancel:
		return None{}, true
	case NavSelect:
		if len(v.shown) == 0 {
			return nil, false
		}
		return setModel(ctx, v.host, v.spec, v.shown[v.Sel].ID), true
	case NavErase:
		v.erase()
		v.refilter()
	case NavUp, NavDown:
		v.move(n)
	}
	return nil, false
}

func (v *modelPicker) Click(ctx context.Context, line int) (Outcome, bool) {
	i, ok := v.items[line]
	if !ok {
		return nil, false
	}
	v.Sel = i
	return v.Nav(ctx, NavSelect)
}

// maxOutput is the highest output price, for scaling the bars.
func (v *modelPicker) maxOutput() domain.Micros {
	var top domain.Micros
	for _, m := range v.host.Models() {
		top = max(top, m.Pricing.OutputPerM)
	}
	return max(top, 1)
}

func (v *modelPicker) Lines(k *kit.Kit, width int) []string {
	g := k.Glyphs()
	head := k.Paint(kit.TonePrimary, g.Question) + " " + k.Paint(kit.ToneStrong, v.spec.Msg("title")) + " " +
		k.Paint(kit.ToneMuted, "("+v.spec.Msg("hint")+")") + v.position(k)
	if v.filter != "" {
		head += " " + k.Paint(kit.ToneText, v.filter) + k.Caret(true)
	}
	out := []string{k.Truncate(head, width)}
	if v.unverified {
		out = append(out, k.Truncate(k.Paint(kit.ToneDanger, "  "+v.spec.Msg("unverified")), width))
	}
	v.items = map[int]int{}
	if len(v.shown) == 0 {
		return append(out, k.Paint(kit.ToneMuted, "  "+v.spec.Msg("empty", v.filter)))
	}
	idWidth := 0
	for _, m := range v.shown {
		idWidth = max(idWidth, kit.Width(string(m.ID)))
	}
	top, current := v.maxOutput(), v.host.Model().ID
	first, last := v.window()
	family := ""
	for i := first; i < last; i++ {
		m := v.shown[i]
		if m.Family != family {
			family = m.Family
			out = append(out, k.Truncate(k.Paint(kit.ToneMuted, g.Tree.Open+family), width))
		}
		v.items[len(out)] = i
		out = append(out, k.Truncate(v.row(k, m, i == v.Sel, m.ID == current, idWidth, top, width), width))
	}
	if first > 0 || last < len(v.shown) {
		out = append(out, k.Paint(kit.ToneDim, "  "+v.spec.Msg("more", len(v.shown)-(last-first))))
	}
	return out
}

// row renders a model: id, tags, price bar and price. The selected row
// is plain text on the selection bar.
func (v *modelPicker) row(k *kit.Kit, m domain.Model, selected, current bool, idWidth int, top domain.Micros, width int) string {
	g := k.Glyphs()
	mark := " "
	if current {
		mark = g.Check
	}
	id := string(m.ID) + strings.Repeat(" ", idWidth-kit.Width(string(m.ID)))
	price := v.spec.Msg("price", m.Pricing.OutputPerM)
	frac := float64(m.Pricing.OutputPerM) / float64(top)
	tags := make([]string, 0, len(m.Tags))
	for _, t := range m.Tags {
		tags = append(tags, t.String())
	}
	if selected {
		bar := k.PlainBar(frac, v.pick.BarWidth)
		return k.Row(strings.Join(append([]string{mark, id, bar, price}, tags...), " "), true, width)
	}
	chips := make([]string, 0, len(tags))
	for _, t := range tags {
		chips = append(chips, k.Chip(t, kit.Outline))
	}
	line := k.Paint(kit.ToneSuccess, mark) + " " + k.Paint(kit.ToneText, id) + " " + k.Bar(frac, v.pick.BarWidth) + " " +
		k.Paint(kit.ToneMuted, price)
	if len(chips) > 0 {
		line += " " + strings.Join(chips, " ")
	}
	return k.Row(line, false, width)
}
