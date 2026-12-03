package plan

import (
	"fmt"
	"io/fs"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
)

// TextFile holds the plan view's copy, relative to the asset root.
const TextFile = "plan.json"

// Text is the plan view's copy.
type Text struct {
	// Layer labels a layer; %d is its 1-based number.
	Layer string `json:"layer"`
	// Count follows a layer's label; %d is its number of steps.
	Count string `json:"count"`
	// More stands in for steps a layer hides; %d is how many.
	More string `json:"more"`
}

// ErrText is returned when the plan view's copy is incomplete.
var ErrText = fmt.Errorf("plan: %s needs layer, count and more", TextFile)

// LoadText reads the plan view's copy.
func LoadText(fsys fs.FS) (Text, error) {
	var t Text
	if err := assets.Decode(fsys, TextFile, &t); err != nil {
		return Text{}, fmt.Errorf("plan: %w", err)
	}
	if t.Layer == "" || t.Count == "" || t.More == "" {
		return Text{}, ErrText
	}
	return t, nil
}

// View renders plans as a site-style tree: one open folder per layer,
// one leaf per step with its category as a chip.
type View struct {
	Text Text
	// Mark returns an already-styled marker shown after a step, such as
	// its progress; nil or "" shows nothing.
	Mark func(Step) string
	// MaxPerLayer caps the steps listed per layer; the rest collapse
	// into one line. Zero lists every step.
	MaxPerLayer int
}

// Render draws p with k.
func (v View) Render(k *kit.Kit, p Plan) string {
	nodes := make([]kit.Node, len(p.Layers))
	for i, l := range p.Layers {
		shown := l.Steps
		if v.MaxPerLayer > 0 && len(shown) > v.MaxPerLayer {
			shown = shown[:v.MaxPerLayer]
		}
		children := make([]kit.Node, 0, len(shown)+1)
		for _, s := range shown {
			suffix := k.Chip(s.Category.String(), kit.Outline)
			if v.Mark != nil {
				if m := v.Mark(s); m != "" {
					suffix += " " + m
				}
			}
			children = append(children, kit.Node{Label: s.Brief, Suffix: suffix})
		}
		if hidden := len(l.Steps) - len(shown); hidden > 0 {
			children = append(children, kit.Node{Label: fmt.Sprintf(v.Text.More, hidden)})
		}
		nodes[i] = kit.Node{
			Label:    fmt.Sprintf(v.Text.Layer, i+1),
			Suffix:   k.Paint(kit.ToneMuted, fmt.Sprintf(v.Text.Count, len(l.Steps))),
			Open:     true,
			Children: children,
		}
	}
	return k.Tree(nodes)
}
