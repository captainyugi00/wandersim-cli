package commands

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/brand/theme"
	"github.com/captainyugi00/wandersim-cli/internal/testutil/golden"
	"github.com/captainyugi00/wandersim-cli/internal/testutil/kittest"
)

type themeHost struct {
	t     *testing.T
	saved string
	kits  map[string]*kit.Kit
}

func newThemeHost(t *testing.T) *themeHost {
	h := &themeHost{t: t, saved: "mono", kits: map[string]*kit.Kit{}}
	for _, n := range kittest.Themes {
		h.kits[string(n)] = kittest.New(t, n)
	}
	return h
}

func (h *themeHost) Themes() []Theme {
	out := make([]Theme, 0, len(kittest.Themes))
	for _, n := range kittest.Themes {
		out = append(out, Theme{Name: string(n), Label: "the " + string(n) + " palette"})
	}
	return out
}

func (h *themeHost) Theme() string { return h.saved }

func (h *themeHost) Kit(name string) (*kit.Kit, error) {
	k, ok := h.kits[name]
	if !ok {
		return nil, errors.New("unknown theme " + name)
	}
	return k, nil
}

func (h *themeHost) SetTheme(name string) error {
	h.saved = name
	return nil
}

func colorSet(t *testing.T, h ThemeHost) *Set {
	t.Helper()
	cat, err := LoadCatalogue(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	s, err := NewSet(subset(cat, HelpName, ColorName), Help(func() []Spec { return nil }), Color(h))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func restyledTo(t *testing.T, h *themeHost, out Outcome) string {
	t.Helper()
	r, ok := out.(Restyle)
	if !ok {
		t.Fatalf("want Restyle, got %+v", out)
	}
	for name, k := range h.kits {
		if k == r.Kit {
			return name
		}
	}
	t.Fatal("restyled to an unknown kit")
	return ""
}

func TestColorDirect(t *testing.T) {
	h := newThemeHost(t)
	out := mustRun(t, colorSet(t, h), "/color ember")
	b, ok := out.(Batch)
	if !ok || len(b) != 2 || restyledTo(t, h, b[0]) != "ember" || h.saved != "ember" {
		t.Fatalf("set: %+v saved %s", out, h.saved)
	}
	if n, ok := mustRun(t, colorSet(t, h), "/color neon").(Notice); !ok || n.Tone != kit.ToneDanger || h.saved != "ember" {
		t.Fatalf("unknown theme: %+v", n)
	}
}

func TestColorLivePreview(t *testing.T) {
	h := newThemeHost(t)
	o, ok := mustRun(t, colorSet(t, h), "/color").(Open)
	if !ok {
		t.Fatal("/color opens a list")
	}
	golden.Assert(t, "color_choices", render(t, o.View))
	p, ok := o.View.(Previewer)
	if !ok {
		t.Fatal("the theme list previews")
	}
	ctx := context.Background()
	o.View.Nav(ctx, NavDown)
	if restyledTo(t, h, p.Preview()) != "forest" || h.saved != "mono" {
		t.Fatal("moving previews without saving")
	}
	out, done := o.View.Nav(ctx, NavCancel)
	if !done || restyledTo(t, h, out) != "mono" {
		t.Fatal("esc puts the saved theme back")
	}

	o = mustRun(t, colorSet(t, h), "/color").(Open)
	o.View.Nav(ctx, NavUp)
	out, done = o.View.Nav(ctx, NavSelect)
	if b, ok := out.(Batch); !done || !ok || restyledTo(t, h, b[0]) != "ember" || h.saved != "ember" {
		t.Fatalf("enter keeps it: %+v", out)
	}
}

func TestShippedThemesAreListed(t *testing.T) {
	all, err := theme.Load(assets.FS(), theme.Dir, "mono")
	if err != nil {
		t.Fatal(err)
	}
	names := make([]theme.Name, 0, len(all))
	for _, th := range all {
		names = append(names, th.Name)
	}
	slices.Sort(names)
	want := slices.Clone(kittest.Themes)
	slices.Sort(want)
	if !slices.Equal(names, want) {
		t.Fatalf("kittest.Themes %v must list the shipped themes %v", want, names)
	}
}
