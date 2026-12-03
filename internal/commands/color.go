package commands

import (
	"context"

	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
)

// ColorName is the /color command's name.
const ColorName Name = "color"

// Theme is a theme as /color lists it.
type Theme struct {
	Name  string
	Label string
}

// ThemeHost is what /color changes.
type ThemeHost interface {
	Themes() []Theme
	Theme() string
	// Kit builds the kit for a theme without keeping it.
	Kit(name string) (*kit.Kit, error)
	// SetTheme keeps a theme in the user's settings.
	SetTheme(name string) error
}

// Color switches the theme. Without a name it opens a live list: the
// whole shell repaints in the theme under the cursor, esc puts the old
// one back.
func Color(host ThemeHost) Command {
	return Func{N: ColorName, F: func(ctx context.Context, spec Spec, inv Invocation) Outcome {
		set := func(_ context.Context, name string) Outcome {
			k, err := host.Kit(name)
			if err == nil {
				err = host.SetTheme(name)
			}
			if err != nil {
				return Notice{Text: err.Error(), Tone: kit.ToneDanger}
			}
			return Batch{Restyle{Kit: k}, Notice{Text: spec.Msg("set", name), Tone: kit.ToneSuccess}}
		}
		if name := inv.Arg(spec, "theme"); name != "" {
			return set(ctx, name)
		}
		preview := func(name string) Outcome {
			k, err := host.Kit(name)
			if err != nil {
				return None{}
			}
			return Restyle{Kit: k}
		}
		themes := host.Themes()
		choices := make([]Choice, 0, len(themes))
		for _, th := range themes {
			choices = append(choices, Choice{Value: th.Name, Label: th.Name, Detail: th.Label})
		}
		return Open{View: ChooseLive(spec, choices, host.Theme(), set, preview)}
	}}
}
