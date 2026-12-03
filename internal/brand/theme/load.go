package theme

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"
)

// Dir is the asset directory holding theme files.
const Dir = "themes"

const (
	fileExt   = ".json"
	refPrefix = "@"
)

// Load errors.
var (
	ErrUnknownParent = errors.New("extends an unknown theme")
	ErrCycle         = errors.New("reference cycle")
	ErrMissingToken  = errors.New("missing token")
	ErrUnknownRef    = errors.New("references an unknown token")
)

// file is the on-disk schema of one theme.
type file struct {
	Name    Name             `json:"name"`
	Label   string           `json:"label"`
	Source  string           `json:"source"`
	Extends Name             `json:"extends"`
	Colors  map[Token]string `json:"colors"`
}

// order is the display order of themes: the live site's theme first,
// then by name. It is the only ordering rule, applied to whatever files
// exist.
func order(files map[Name]file, first Name) []Name {
	names := make([]Name, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	slices.SortFunc(names, func(a, b Name) int {
		switch {
		case a == first:
			return -1
		case b == first:
			return 1
		default:
			return strings.Compare(string(a), string(b))
		}
	})
	return names
}

// Load reads every theme file under dir in fsys, resolves inheritance and
// token references, composites translucent colors over the background,
// and validates that every required token exists. first names the theme
// listed first (the configured default).
func Load(fsys fs.FS, dir string, first Name) ([]Theme, error) {
	entries, err := fs.ReadDir(fsys, dir)
	if err != nil {
		return nil, fmt.Errorf("theme: %w", err)
	}
	files := make(map[Name]file, len(entries))
	for _, e := range entries {
		if e.IsDir() || path.Ext(e.Name()) != fileExt {
			continue
		}
		raw, err := fs.ReadFile(fsys, path.Join(dir, e.Name()))
		if err != nil {
			return nil, fmt.Errorf("theme: %w", err)
		}
		var f file
		if err := json.Unmarshal(raw, &f); err != nil {
			return nil, fmt.Errorf("theme %s: %w", e.Name(), err)
		}
		files[f.Name] = f
	}
	themes := make([]Theme, 0, len(files))
	for _, name := range order(files, first) {
		t, err := resolve(files, name)
		if err != nil {
			return nil, fmt.Errorf("theme %s: %w", name, err)
		}
		themes = append(themes, t)
	}
	return themes, nil
}

func resolve(files map[Name]file, name Name) (Theme, error) {
	raw, err := flatten(files, name, nil)
	if err != nil {
		return Theme{}, err
	}
	colors := make(map[Token]Color, len(raw))
	for tok := range raw {
		c, err := lookup(raw, tok, nil)
		if err != nil {
			return Theme{}, err
		}
		colors[tok] = c
	}
	bg, ok := colors[Background]
	if !ok {
		return Theme{}, fmt.Errorf("%w %s", ErrMissingToken, Background)
	}
	for tok, c := range colors {
		if !c.Opaque() {
			colors[tok] = c.Over(bg)
		}
	}
	for _, tok := range Required() {
		if _, ok := colors[tok]; !ok {
			return Theme{}, fmt.Errorf("%w %s", ErrMissingToken, tok)
		}
	}
	f := files[name]
	return Theme{Name: f.Name, Label: f.Label, Source: f.Source, colors: colors}, nil
}

// flatten merges a theme over its ancestors, like the CSS cascade.
func flatten(files map[Name]file, name Name, seen []Name) (map[Token]string, error) {
	if slices.Contains(seen, name) {
		return nil, fmt.Errorf("%w: %v", ErrCycle, append(seen, name))
	}
	f, ok := files[name]
	if !ok {
		return nil, fmt.Errorf("%w %q", ErrUnknownParent, name)
	}
	out := map[Token]string{}
	if f.Extends != "" {
		parent, err := flatten(files, f.Extends, append(seen, name))
		if err != nil {
			return nil, err
		}
		out = parent
	}
	for tok, v := range f.Colors {
		out[tok] = v
	}
	return out, nil
}

// lookup resolves "@token" references to a color.
func lookup(raw map[Token]string, tok Token, seen []Token) (Color, error) {
	if slices.Contains(seen, tok) {
		return Color{}, fmt.Errorf("%w: %v", ErrCycle, append(seen, tok))
	}
	v, ok := raw[tok]
	if !ok {
		return Color{}, fmt.Errorf("%w %q (via %v)", ErrUnknownRef, tok, seen)
	}
	if ref, ok := strings.CutPrefix(v, refPrefix); ok {
		return lookup(raw, Token(ref), append(seen, tok))
	}
	return ParseHex(v)
}
