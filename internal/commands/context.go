package commands

import (
	"context"
	"fmt"
	"strings"

	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

// ContextName is the /context command's name.
const ContextName Name = "context"

// ContextHost reports the context the next turn would start with.
type ContextHost interface {
	Model() domain.Model
	Footprint(ctx context.Context) (domain.Footprint, error)
}

// Grid sizes /context's grid; each cell is an equal share of the window.
type Grid struct {
	Cols int
	Rows int
}

// part is one slice of the window as the grid shows it.
type part struct {
	key    string
	tokens int64
	tone   kit.Tone
	cells  int
}

// Context opens a grid of the model's context window: system prompt,
// tool definitions, conversation, and what is free.
func Context(host ContextHost, g Grid) Command {
	return Func{N: ContextName, F: func(ctx context.Context, spec Spec, _ Invocation) Outcome {
		f, err := host.Footprint(ctx)
		if err != nil {
			return Notice{Text: err.Error(), Tone: kit.ToneDanger}
		}
		return Open{View: &contextView{spec: spec, grid: g, model: host.Model(), parts: layout(f, host.Model().ContextTokens, g.Cols*g.Rows)}}
	}}
}

// layout shares out cells: every used part gets at least one, free space
// gets the rest.
func layout(f domain.Footprint, window int64, cells int) []part {
	window = max(window, f.Total(), 1)
	parts := make([]part, 0, 4) //nolint:mnd // three used parts and free
	parts = append(parts,
		part{key: "system", tokens: f.System, tone: kit.ToneThinking},
		part{key: "tools", tokens: f.Tools, tone: kit.TonePrimary},
		part{key: "messages", tokens: f.Messages, tone: kit.ToneStrong},
	)
	used := 0
	for i := range parts {
		if parts[i].tokens > 0 {
			parts[i].cells = max(1, int(parts[i].tokens*int64(cells)/window))
			used += parts[i].cells
		}
	}
	free := part{key: freeKey, tokens: window - f.Total(), tone: kit.ToneDim, cells: max(0, cells-used)}
	return append(parts, free)
}

// freeKey names the unused part of the window.
const freeKey = "free"

// glyph is a full cell for used parts and an empty one for free space.
func (p part) glyph(k *kit.Kit) string {
	if p.key == freeKey {
		return k.Glyphs().Bar.Empty
	}
	return k.Glyphs().Bar.Full
}

type contextView struct {
	readOnly
	spec  Spec
	grid  Grid
	model domain.Model
	parts []part
}

func (v *contextView) Lines(k *kit.Kit, width int) []string {
	cells := make([]string, 0, v.grid.Cols*v.grid.Rows)
	for _, p := range v.parts {
		for range p.cells {
			cells = append(cells, k.Paint(p.tone, p.glyph(k)))
		}
	}
	cells = cells[:min(len(cells), v.grid.Cols*v.grid.Rows)]
	window := max(v.model.ContextTokens, 1)
	out := []string{panelHead(k, v.spec, width)}
	for row := range v.grid.Rows {
		lo, hi := min(row*v.grid.Cols, len(cells)), min((row+1)*v.grid.Cols, len(cells))
		line := "  " + strings.Join(cells[lo:hi], " ")
		if row < len(v.parts) {
			p := v.parts[row]
			line += "   " + k.Paint(p.tone, p.glyph(k)) + " " + k.Paint(kit.ToneText, v.spec.Msg(p.key)) + " " +
				k.Paint(kit.ToneMuted, fmt.Sprintf("%s · %d%%", kit.Count(p.tokens), p.tokens*kit.Percent/window))
		}
		out = append(out, k.Truncate(line, width))
	}
	used := window - v.parts[len(v.parts)-1].tokens
	return append(out, k.Paint(kit.ToneMuted, "  "+v.spec.Msg("window", v.model.ID, kit.Count(used), kit.Count(window))))
}
