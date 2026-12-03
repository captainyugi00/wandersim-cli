package pixel

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"math"
	"slices"

	"github.com/captainyugi00/wandersim-cli/internal/brand/theme"
)

// Transparent is the role of pixels that keep what is below them.
const Transparent uint8 = 0

// Sheet errors.
var (
	ErrUnknownRole   = errors.New("unknown palette role")
	ErrUnknownToken  = errors.New("unknown theme token")
	ErrRagged        = errors.New("frame rows differ in width")
	ErrFrameSize     = errors.New("frames of one sprite differ in size")
	ErrEmptyAnim     = errors.New("animation has no frames")
	ErrBadHold       = errors.New("hold must be positive")
	ErrUnknownSprite = errors.New("unknown sprite")
	ErrUnknownAnim   = errors.New("unknown animation")
	ErrBadRole       = errors.New("palette roles are single characters")
)

// Frame is one decoded image: a role per pixel, row by row.
type Frame struct {
	W, H int
	px   []uint8
}

// Role returns the role of pixel x,y.
func (f *Frame) Role(x, y int) uint8 { return f.px[y*f.W+x] }

// Anim is a looping sequence of frames, each held for Hold steps.
type Anim struct {
	Hold   int
	Frames []*Frame
}

// At returns the frame shown at animation step n.
func (a *Anim) At(n int) *Frame {
	return a.Frames[(max(0, n)/a.Hold)%len(a.Frames)]
}

// Sprite is a set of named animations of one size.
type Sprite struct {
	W, H  int
	anims map[string]*Anim
}

// Anim returns the named animation.
func (s *Sprite) Anim(name string) (*Anim, error) {
	a, ok := s.anims[name]
	if !ok {
		return nil, fmt.Errorf("pixel: %w %q", ErrUnknownAnim, name)
	}
	return a, nil
}

// Paint maps roles to colors; index Transparent is never drawn.
type Paint []theme.Color

// Sheet is a decoded sprite sheet: a palette of roles bound to theme
// tokens, and sprites drawn in those roles.
type Sheet struct {
	roles   map[rune]uint8
	tokens  []theme.Token // by role; tokens[Transparent] is unused
	sprites map[string]*Sprite
}

// sheetFile is the JSON form of a sheet.
type sheetFile struct {
	// Transparent is the character of see-through pixels.
	Transparent string `json:"transparent"`
	// Palette binds each role character to a theme token, so sprites
	// recolor with the theme.
	Palette map[string]theme.Token `json:"palette"`
	Sprites map[string]spriteFile  `json:"sprites"`
}

type spriteFile struct {
	Anims map[string]animFile `json:"anims"`
	// Mirror defines an animation as another one flipped left to right.
	Mirror map[string]string `json:"mirror"`
}

type animFile struct {
	Hold   int        `json:"hold"`
	Frames [][]string `json:"frames"`
}

// LoadSheet decodes the sheet at path in fsys.
func LoadSheet(fsys fs.FS, path string) (*Sheet, error) {
	raw, err := fs.ReadFile(fsys, path)
	if err != nil {
		return nil, fmt.Errorf("pixel: %w", err)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var f sheetFile
	if err := dec.Decode(&f); err != nil {
		return nil, fmt.Errorf("pixel: %s: %w", path, err)
	}
	s, err := f.compile()
	if err != nil {
		return nil, fmt.Errorf("pixel: %s: %w", path, err)
	}
	return s, nil
}

func (f sheetFile) compile() (*Sheet, error) {
	tr := []rune(f.Transparent)
	if len(tr) != 1 {
		return nil, fmt.Errorf("%w: transparent %q", ErrBadRole, f.Transparent)
	}
	s := &Sheet{roles: map[rune]uint8{tr[0]: Transparent}, tokens: []theme.Token{""}, sprites: map[string]*Sprite{}}
	required := theme.Required()
	for _, key := range slices.Sorted(maps.Keys(f.Palette)) {
		r := []rune(key)
		if len(r) != 1 {
			return nil, fmt.Errorf("%w: %q", ErrBadRole, key)
		}
		tok := f.Palette[key]
		if !slices.Contains(required, tok) {
			return nil, fmt.Errorf("%w %q for role %q", ErrUnknownToken, tok, key)
		}
		if len(s.tokens) > math.MaxUint8 {
			return nil, fmt.Errorf("%w: more than %d roles", ErrBadRole, math.MaxUint8)
		}
		s.roles[r[0]] = uint8(len(s.tokens)) //nolint:gosec // bounded just above
		s.tokens = append(s.tokens, tok)
	}
	for name, sf := range f.Sprites {
		sp, err := s.compileSprite(sf)
		if err != nil {
			return nil, fmt.Errorf("sprite %q: %w", name, err)
		}
		s.sprites[name] = sp
	}
	return s, nil
}

func (s *Sheet) compileSprite(sf spriteFile) (*Sprite, error) {
	sp := &Sprite{W: -1, anims: map[string]*Anim{}}
	for name, af := range sf.Anims {
		if af.Hold <= 0 {
			return nil, fmt.Errorf("anim %q: %w", name, ErrBadHold)
		}
		if len(af.Frames) == 0 {
			return nil, fmt.Errorf("anim %q: %w", name, ErrEmptyAnim)
		}
		a := &Anim{Hold: af.Hold}
		for i, rows := range af.Frames {
			fr, err := s.compileFrame(rows)
			if err != nil {
				return nil, fmt.Errorf("anim %q frame %d: %w", name, i, err)
			}
			if sp.W < 0 {
				sp.W, sp.H = fr.W, fr.H
			}
			if fr.W != sp.W || fr.H != sp.H {
				return nil, fmt.Errorf("anim %q frame %d: %w", name, i, ErrFrameSize)
			}
			a.Frames = append(a.Frames, fr)
		}
		sp.anims[name] = a
	}
	for name, src := range sf.Mirror {
		a, ok := sp.anims[src]
		if !ok {
			return nil, fmt.Errorf("mirror %q: %w %q", name, ErrUnknownAnim, src)
		}
		m := &Anim{Hold: a.Hold, Frames: make([]*Frame, len(a.Frames))}
		for i, fr := range a.Frames {
			m.Frames[i] = fr.mirrored()
		}
		sp.anims[name] = m
	}
	return sp, nil
}

func (s *Sheet) compileFrame(rows []string) (*Frame, error) {
	f := &Frame{H: len(rows)}
	for y, row := range rows {
		rs := []rune(row)
		if y == 0 {
			f.W = len(rs)
			f.px = make([]uint8, 0, f.W*f.H)
		}
		if len(rs) != f.W {
			return nil, fmt.Errorf("row %d: %w", y, ErrRagged)
		}
		for _, r := range rs {
			role, ok := s.roles[r]
			if !ok {
				return nil, fmt.Errorf("row %d: %w %q", y, ErrUnknownRole, r)
			}
			f.px = append(f.px, role)
		}
	}
	return f, nil
}

func (f *Frame) mirrored() *Frame {
	m := &Frame{W: f.W, H: f.H, px: make([]uint8, len(f.px))}
	for y := range f.H {
		for x := range f.W {
			m.px[y*f.W+x] = f.px[y*f.W+f.W-1-x]
		}
	}
	return m
}

// Sprite returns the named sprite.
func (s *Sheet) Sprite(name string) (*Sprite, error) {
	sp, ok := s.sprites[name]
	if !ok {
		return nil, fmt.Errorf("pixel: %w %q", ErrUnknownSprite, name)
	}
	return sp, nil
}

// Paint binds the palette to th. Overrides rebind roles, by role
// character, for variants such as a shirt color or a failure tint.
func (s *Sheet) Paint(th theme.Theme, overrides ...map[string]theme.Token) Paint {
	p := make(Paint, len(s.tokens))
	for role, tok := range s.tokens {
		if role != int(Transparent) {
			p[role] = th.Color(tok)
		}
	}
	for _, o := range overrides {
		for key, tok := range o {
			if role, ok := s.role(key); ok {
				p[role] = th.Color(tok)
			}
		}
	}
	return p
}

// CheckOverride reports an override that names an unknown role or token.
func (s *Sheet) CheckOverride(o map[string]theme.Token) error {
	for key, tok := range o {
		if _, ok := s.role(key); !ok {
			return fmt.Errorf("pixel: %w %q", ErrUnknownRole, key)
		}
		if !slices.Contains(theme.Required(), tok) {
			return fmt.Errorf("pixel: %w %q", ErrUnknownToken, tok)
		}
	}
	return nil
}

func (s *Sheet) role(key string) (uint8, bool) {
	r := []rune(key)
	if len(r) != 1 {
		return 0, false
	}
	role, ok := s.roles[r[0]]
	return role, ok && role != Transparent
}
