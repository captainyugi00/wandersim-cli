package theme

import (
	"encoding/json"
	"errors"
	"testing"
	"testing/fstest"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/registry"
)

func loadEmbedded(t *testing.T) *Registry {
	t.Helper()
	themes, err := Load(assets.FS(), Dir, "mono")
	if err != nil {
		t.Fatal(err)
	}
	reg, err := NewRegistry(themes)
	if err != nil {
		t.Fatal(err)
	}
	return reg
}

func TestEmbeddedThemes(t *testing.T) {
	reg := loadEmbedded(t)
	if got := reg.Keys(); len(got) != 3 || got[0] != "mono" {
		t.Fatalf("themes = %v, want mono first of 3", got)
	}
	for _, th := range reg.Values() {
		for _, tok := range Required() {
			if !th.Color(tok).Opaque() {
				t.Errorf("%s.%s not opaque", th.Name, tok)
			}
		}
	}
}

// The values below are the live site's computed styles; inheritance must
// reproduce the CSS cascade (mono and ember extend forest's :root).
func TestCascadeMatchesSite(t *testing.T) {
	reg := loadEmbedded(t)
	tests := []struct {
		theme Name
		tok   Token
		want  string
	}{
		{"mono", Background, "#0a0a0a"},
		{"mono", Foreground, "#f2f2f2"},
		{"mono", Destructive, "#f07a6a"}, // inherited from :root
		{"mono", Border, "#2f2f2f"},      // #f2f2f2 @ 0x29 over #0a0a0a
		{"mono", Selection, "#f2f2f2"},   // @foreground
		{"forest", Primary, "#f0cf5e"},
		{"forest", Success, "#8fd3a8"}, // @chart_2
		{"ember", Primary, "#ff8a3d"},
		{"ember", StreamWord, "#f0cf5e"}, // inherited from :root
		{"ember", Success, "#3ecf8e"},    // @stream_packet
	}
	for _, tt := range tests {
		th, _ := reg.Get(tt.theme)
		if got := th.Hex(tt.tok); got != tt.want {
			t.Errorf("%s.%s = %s, want %s", tt.theme, tt.tok, got, tt.want)
		}
	}
}

func TestParseHex(t *testing.T) {
	tests := map[string]Color{
		"#fff":      {0xff, 0xff, 0xff, 0xff},
		"#0a0a0a":   {0x0a, 0x0a, 0x0a, 0xff},
		"#f2f2f229": {0xf2, 0xf2, 0xf2, 0x29},
	}
	for in, want := range tests {
		got, err := ParseHex(in)
		if err != nil || got != want {
			t.Errorf("ParseHex(%q) = %v, %v", in, got, err)
		}
	}
	for _, bad := range []string{"fff", "#ff", "#ggg", "#12345"} {
		if _, err := ParseHex(bad); !errors.Is(err, ErrBadColor) {
			t.Errorf("ParseHex(%q) err = %v", bad, err)
		}
	}
}

func TestMix(t *testing.T) {
	a, b := Color{0, 0, 0, 255}, Color{200, 100, 50, 255}
	if a.Mix(b, 0) != a || a.Mix(b, 1) != b || a.Mix(b, 2) != b {
		t.Fatal("mix endpoints")
	}
	if got := a.Mix(b, 0.5); got != (Color{100, 50, 25, 255}) {
		t.Fatalf("mix half = %v", got)
	}
}

func themeFile(t *testing.T, f file) *fstest.MapFile {
	t.Helper()
	b, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	return &fstest.MapFile{Data: b}
}

func fullColors() map[Token]string {
	m := map[Token]string{}
	for _, tok := range Required() {
		m[tok] = "#101010"
	}
	return m
}

func TestLoadErrors(t *testing.T) {
	missing := fullColors()
	delete(missing, Chart5)
	refCycle := fullColors()
	refCycle[Success], refCycle[Warning] = "@warning", "@success"
	unknownRef := fullColors()
	unknownRef[Success] = "@nope"
	badColor := fullColors()
	badColor[Primary] = "red"

	tests := []struct {
		name  string
		files []file
		want  error
	}{
		{"missing token", []file{{Name: "a", Colors: missing}}, ErrMissingToken},
		{"extends cycle", []file{{Name: "a", Extends: "b", Colors: fullColors()}, {Name: "b", Extends: "a"}}, ErrCycle},
		{"unknown parent", []file{{Name: "a", Extends: "zzz", Colors: fullColors()}}, ErrUnknownParent},
		{"ref cycle", []file{{Name: "a", Colors: refCycle}}, ErrCycle},
		{"unknown ref", []file{{Name: "a", Colors: unknownRef}}, ErrUnknownRef},
		{"bad color", []file{{Name: "a", Colors: badColor}}, ErrBadColor},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fsys := fstest.MapFS{}
			for _, f := range tt.files {
				fsys[Dir+"/"+string(f.Name)+fileExt] = themeFile(t, f)
			}
			if _, err := Load(fsys, Dir, "a"); !errors.Is(err, tt.want) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestDuplicateThemeName(t *testing.T) {
	th := Theme{Name: "x"}
	if _, err := NewRegistry([]Theme{th, th}); !errors.Is(err, registry.ErrDuplicate) {
		t.Fatalf("err = %v", err)
	}
}
