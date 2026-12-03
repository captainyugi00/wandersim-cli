package app

import (
	"fmt"
	"sync"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/brand/glyph"
	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/brand/theme"
	"github.com/captainyugi00/wandersim-cli/internal/commands"
	"github.com/captainyugi00/wandersim-cli/internal/config"
)

// themeKey is the settings key /color writes.
const themeKey = "ui.theme"

// themes builds kits for the shipped themes and keeps the user's choice
// in the settings file. It is /color's host.
type themes struct {
	reg      *theme.Registry
	glyphs   glyph.Set
	settings config.File

	mu      sync.Mutex
	current string
}

func newThemes(cfg config.Config, settings config.File) (*themes, error) {
	all, err := theme.Load(assets.FS(), theme.Dir, theme.Name(cfg.UI.Theme))
	if err != nil {
		return nil, err
	}
	reg, err := theme.NewRegistry(all)
	if err != nil {
		return nil, err
	}
	sets, err := glyph.Load(assets.FS())
	if err != nil {
		return nil, err
	}
	return &themes{reg: reg, glyphs: sets.Pick(true), settings: settings, current: cfg.UI.Theme}, nil
}

// Themes implements commands.ThemeHost.
func (t *themes) Themes() []commands.Theme {
	out := make([]commands.Theme, 0, t.reg.Len())
	for _, th := range t.reg.Values() {
		out = append(out, commands.Theme{Name: string(th.Name), Label: th.Label})
	}
	return out
}

// Theme implements commands.ThemeHost.
func (t *themes) Theme() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.current
}

// Kit implements commands.ThemeHost.
func (t *themes) Kit(name string) (*kit.Kit, error) {
	th, ok := t.reg.Get(theme.Name(name))
	if !ok {
		return nil, fmt.Errorf("unknown theme %q (have %v)", name, t.reg.Keys())
	}
	return kit.New(th, t.glyphs), nil
}

// SetTheme implements commands.ThemeHost.
func (t *themes) SetTheme(name string) error {
	if !t.reg.Has(theme.Name(name)) {
		return fmt.Errorf("unknown theme %q", name)
	}
	if err := t.settings.Patch(themeKey, name); err != nil {
		return err
	}
	t.mu.Lock()
	t.current = name
	t.mu.Unlock()
	return nil
}
