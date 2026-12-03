package theme

import "github.com/captainyugi00/wandersim-cli/internal/registry"

// Name identifies a theme ("mono", "forest", "ember").
type Name string

// Theme is a resolved palette: every required token, opaque.
type Theme struct {
	Name   Name
	Label  string
	Source string
	colors map[Token]Color
}

// Color returns the color of tok. Themes are validated at load, so every
// required token is present.
func (t Theme) Color(tok Token) Color { return t.colors[tok] }

// Hex returns the color of tok as #rrggbb.
func (t Theme) Hex(tok Token) string { return t.colors[tok].Hex() }

// Registry holds the loaded themes in declared order.
type Registry = registry.Registry[Name, Theme]

// registryKind names the set in registry errors.
const registryKind = "theme"

// NewRegistry registers themes, failing on duplicate names.
func NewRegistry(themes []Theme) (*Registry, error) {
	r := registry.New[Name, Theme](registryKind)
	for _, t := range themes {
		if err := r.Register(t.Name, t); err != nil {
			return nil, err
		}
	}
	return r, nil
}
