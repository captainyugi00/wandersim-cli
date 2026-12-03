package pixel

import (
	"errors"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/charmbracelet/x/ansi"
	"go.uber.org/goleak"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/brand/theme"
	"github.com/captainyugi00/wandersim-cli/internal/testutil/golden"
	"github.com/captainyugi00/wandersim-cli/internal/testutil/kittest"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

const sheetPath = "world/sprites.json"

func loadSheet(t testing.TB) *Sheet {
	t.Helper()
	s, err := LoadSheet(assets.FS(), sheetPath)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func sheetFS(body string) fstest.MapFS {
	return fstest.MapFS{"s.json": {Data: []byte(body)}}
}

func TestSheetErrors(t *testing.T) {
	tests := []struct {
		name, body string
		want       error
	}{
		{"unknown role", `{"transparent":".","palette":{"a":"primary"},"sprites":{"x":{"anims":{"i":{"hold":1,"frames":[["ab"]]}}}}}`, ErrUnknownRole},
		{"unknown token", `{"transparent":".","palette":{"a":"nope"},"sprites":{}}`, ErrUnknownToken},
		{"ragged", `{"transparent":".","palette":{"a":"primary"},"sprites":{"x":{"anims":{"i":{"hold":1,"frames":[["aa","a"]]}}}}}`, ErrRagged},
		{"sizes", `{"transparent":".","palette":{"a":"primary"},"sprites":{"x":{"anims":{"i":{"hold":1,"frames":[["a"],["aa"]]}}}}}`, ErrFrameSize},
		{"hold", `{"transparent":".","palette":{"a":"primary"},"sprites":{"x":{"anims":{"i":{"hold":0,"frames":[["a"]]}}}}}`, ErrBadHold},
		{"empty", `{"transparent":".","palette":{"a":"primary"},"sprites":{"x":{"anims":{"i":{"hold":1,"frames":[]}}}}}`, ErrEmptyAnim},
		{"mirror", `{"transparent":".","palette":{"a":"primary"},"sprites":{"x":{"anims":{},"mirror":{"r":"l"}}}}`, ErrUnknownAnim},
		{"role", `{"transparent":".","palette":{"ab":"primary"},"sprites":{}}`, ErrBadRole},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := LoadSheet(sheetFS(tt.body), "s.json"); !errors.Is(err, tt.want) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
		})
	}
}

// Every agent direction walks in four frames, and right mirrors left.
func TestAgentWalkCycles(t *testing.T) {
	s := loadSheet(t)
	agent, err := s.Sprite("agent")
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"walk_down", "walk_up", "walk_left", "walk_right"} {
		a, err := agent.Anim(dir)
		if err != nil {
			t.Fatal(err)
		}
		if len(a.Frames) != 4 {
			t.Errorf("%s has %d frames, want 4", dir, len(a.Frames))
		}
	}
	l, _ := agent.Anim("walk_left")
	r, _ := agent.Anim("walk_right")
	for x := range agent.W {
		if l.Frames[1].Role(x, 7) != r.Frames[1].Role(agent.W-1-x, 7) {
			t.Fatal("walk_right is not walk_left mirrored")
		}
	}
	if _, err := agent.Anim("nope"); !errors.Is(err, ErrUnknownAnim) {
		t.Fatalf("err = %v", err)
	}
	if _, err := s.Sprite("nope"); !errors.Is(err, ErrUnknownSprite) {
		t.Fatalf("err = %v", err)
	}
}

func TestAnimHold(t *testing.T) {
	a := &Anim{Hold: 2, Frames: []*Frame{{W: 1}, {W: 2}}}
	for n, want := range []int{1, 1, 2, 2, 1} {
		if got := a.At(n).W; got != want {
			t.Errorf("At(%d) = frame %d, want %d", n, got, want)
		}
	}
}

// legend dumps a canvas one character per pixel, by theme token, so
// goldens show the art itself.
func legend(c *Canvas, th theme.Theme) string {
	names := map[theme.Color]byte{}
	for i, tok := range theme.Required() {
		col := th.Color(tok)
		if _, ok := names[col]; !ok {
			names[col] = "0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"[i]
		}
	}
	var b strings.Builder
	for y := range c.Height() {
		for x := range c.Width() {
			b.WriteByte(names[c.At(x, y)])
		}
		b.WriteByte('\n')
	}
	return b.String()
}

// spriteStrip draws every agent animation frame side by side.
func spriteStrip(t *testing.T, th theme.Theme) *Canvas {
	t.Helper()
	s := loadSheet(t)
	agent, _ := s.Sprite("agent")
	names := []string{"walk_down", "walk_up", "walk_left", "walk_right", "work", "talk", "done", "failed"}
	var frames []*Frame
	for _, n := range names {
		a, err := agent.Anim(n)
		if err != nil {
			t.Fatal(err)
		}
		frames = append(frames, a.Frames...)
	}
	c := NewCanvas(len(frames)*(agent.W+1), agent.H)
	c.Clear(th.Color(theme.Background))
	p := s.Paint(th)
	for i, f := range frames {
		c.Draw(f, i*(agent.W+1), 0, p)
	}
	return c
}

func TestSpriteGolden(t *testing.T) {
	th := kittest.New(t, "mono").Theme()
	c := spriteStrip(t, th)
	golden.Assert(t, "agent_frames", legend(c, th))
	e := NewEncoder(TrueColor, kittest.New(t, "mono").Glyphs().HalfBlock)
	golden.Assert(t, "agent_frames_truecolor", strings.Join(e.Encode(c), "\n")+"\n")
	e256 := NewEncoder(ANSI256, kittest.New(t, "mono").Glyphs().HalfBlock)
	golden.Assert(t, "agent_frames_ansi256", strings.Join(e256.Encode(c), "\n")+"\n")
}

// In every theme the 256-color rendering keeps the sprite readable: the
// body, skin and floor stay distinct palette entries, and no truecolor
// sequence is written.
func TestDegradesTo256(t *testing.T) {
	for _, name := range kittest.Themes {
		k := kittest.New(t, name)
		th := k.Theme()
		c := spriteStrip(t, th)
		out := strings.Join(NewEncoder(ANSI256, k.Glyphs().HalfBlock).Encode(c), "\n")
		if strings.Contains(out, "38;2;") || strings.Contains(out, "48;2;") {
			t.Errorf("%s: truecolor sequence in 256-color output", name)
		}
		bg := ansi.Convert256(th.Color(theme.Background))
		for _, tok := range []theme.Token{theme.Primary, theme.Foreground} {
			if ansi.Convert256(th.Color(tok)) == bg {
				t.Errorf("%s: %s collapses into the background", name, tok)
			}
		}
		// A person reads through its outline: in 256 colors the outline
		// must still differ from the floor, skin, hair and shirt.
		floor := ansi.Convert256(th.Color(theme.Card))
		outline := ansi.Convert256(th.Color(theme.Outline))
		if outline == floor {
			t.Errorf("%s: outline collapses into the floor", name)
		}
		for _, tok := range []theme.Token{
			theme.Skin1, theme.Skin2, theme.Skin3, theme.Hair1, theme.Hair2, theme.Hair3, theme.Hair4,
			theme.Shirt1, theme.Shirt2, theme.Shirt3, theme.Shirt4, theme.Trousers,
		} {
			if c := ansi.Convert256(th.Color(tok)); c == outline || c == floor {
				t.Errorf("%s: %s collapses into the outline or floor", name, tok)
			}
		}
		// A seated worker's shirt sits on the desk and the chair: no
		// shirt may share their color, in truecolor or in 256 colors.
		for _, f := range []theme.Token{theme.Desk, theme.DeskShade, theme.Chair} {
			for _, s := range []theme.Token{theme.Shirt1, theme.Shirt2, theme.Shirt3, theme.Shirt4} {
				if th.Color(f) == th.Color(s) || ansi.Convert256(th.Color(f)) == ansi.Convert256(th.Color(s)) {
					t.Errorf("%s: %s and %s share a color", name, f, s)
				}
			}
		}
	}
}

func TestEncoderDiffsRows(t *testing.T) {
	k := kittest.New(t, "mono")
	th := k.Theme()
	c := NewCanvas(8, 6)
	c.Clear(th.Color(theme.Background))
	e := NewEncoder(TrueColor, k.Glyphs().HalfBlock)
	first := append([]string(nil), e.Encode(c)...)
	if e.Dirty() != 3 {
		t.Fatalf("first frame dirty = %d, want every row", e.Dirty())
	}
	if e.Encode(c); e.Dirty() != 0 {
		t.Fatalf("unchanged frame dirty = %d", e.Dirty())
	}
	c.Set(3, 3, th.Color(theme.Primary))
	lines := e.Encode(c)
	if e.Dirty() != 1 || lines[1] == first[1] || lines[0] != first[0] {
		t.Fatalf("one changed pixel re-encoded %d rows", e.Dirty())
	}
	c.Text(0, 2, "hi", th.Color(theme.Foreground), th.Color(theme.Background))
	lines = e.Encode(c)
	if e.Dirty() != 1 || !strings.Contains(ansi.Strip(lines[2]), "hi") {
		t.Fatalf("text row: dirty %d, %q", e.Dirty(), ansi.Strip(lines[2]))
	}
	for _, l := range lines {
		if w := ansi.StringWidth(l); w != c.Width() {
			t.Fatalf("line width %d, want %d", w, c.Width())
		}
	}
}

func TestSolidFallback(t *testing.T) {
	k := kittest.New(t, "mono")
	c := NewCanvas(2, 2)
	c.Clear(k.Theme().Color(theme.Background))
	c.Set(0, 1, k.Theme().Color(theme.Primary))
	out := NewEncoder(TrueColor, " ").Encode(c)[0]
	if strings.Contains(out, k.Glyphs().HalfBlock) || ansi.StringWidth(out) != 2 {
		t.Fatalf("solid fallback drew %q", out)
	}
}

func TestTextClipsAndSanitizes(t *testing.T) {
	c := NewCanvas(4, 2)
	col := theme.Color{A: 0xff}
	if n := c.Text(-1, 0, "ab\x07界z", col, col); n != 5 {
		t.Fatalf("n = %d", n)
	}
	if c.text[0].r != 'b' || c.text[1].r != ' ' || c.text[2].r != ' ' || c.text[3].r != 'z' {
		t.Fatalf("text = %+v", c.text)
	}
	if c.Text(0, 5, "x", col, col) != 0 {
		t.Fatal("text off the canvas")
	}
}

func TestTileAndFillClip(t *testing.T) {
	c := NewCanvas(5, 3)
	if c.Height() != 4 || c.Rows() != 2 {
		t.Fatalf("height %d rows %d: odd heights round up to whole cells", c.Height(), c.Rows())
	}
	a, b := theme.Color{R: 1, A: 0xff}, theme.Color{R: 2, A: 0xff}
	c.Clear(a)
	c.Fill(-2, -2, 4, 4, b)
	if c.At(1, 1) != b || c.At(2, 2) != a || c.At(9, 9) != (theme.Color{}) {
		t.Fatal("fill not clipped")
	}
	f := &Frame{W: 2, H: 1, px: []uint8{1, Transparent}}
	c.Clear(a)
	c.Tile(f, 1, 0, 3, 1, Paint{{}, b})
	if c.At(1, 0) != b || c.At(2, 0) != a || c.At(3, 0) != b || c.At(4, 0) != a {
		t.Fatal("tile pattern")
	}
}

func TestProfileText(t *testing.T) {
	var p Profile
	if err := p.UnmarshalText([]byte("ansi256")); err != nil || p != ANSI256 || !p.Valid() {
		t.Fatalf("p = %v, %v", p, err)
	}
	if b, _ := p.MarshalText(); string(b) != "ansi256" {
		t.Fatal(string(b))
	}
}

func BenchmarkEncode(b *testing.B) {
	k := kittest.New(b, "forest")
	th := k.Theme()
	s := loadSheet(b)
	agent, _ := s.Sprite("agent")
	walk, _ := agent.Anim("walk_down")
	p := s.Paint(th)
	c := NewCanvas(160, 80)
	e := NewEncoder(TrueColor, k.Glyphs().HalfBlock)
	b.ReportAllocs()
	for i := 0; b.Loop(); i++ {
		c.Clear(th.Color(theme.Card))
		for a := range 40 {
			c.Draw(walk.At(i+a), (a*7+i)%160, (a*3)%72, p)
		}
		e.Encode(c)
	}
}
