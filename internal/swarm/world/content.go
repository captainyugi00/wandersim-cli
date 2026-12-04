package world

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"slices"

	"github.com/captainyugi00/wandersim-cli/internal/brand/pixel"
	"github.com/captainyugi00/wandersim-cli/internal/brand/theme"
)

// File is the world's content file, relative to the asset root.
const File = "world/world.json"

// Sprite and animation names the world draws. The art itself lives in
// the sheet; these are only the keys it is looked up by.
const (
	spriteAgent      = "agent"
	spriteDesk       = "desk"
	spriteFloor      = "floor"
	spriteWallTop    = "wall_top"
	spriteWallBottom = "wall_bottom"
	spriteWallSide   = "wall_side"
	spritePlant      = "plant"
	spriteIcons      = "icons"

	animWalkDown  = "walk_down"
	animWalkUp    = "walk_up"
	animWalkLeft  = "walk_left"
	animWalkRight = "walk_right"
	animIdle      = "idle"
	animWork      = "work"
	animTalk      = "talk"
	animDone      = "done"
	animFailed    = "failed"
	animBusy      = "busy"
	animTile      = "tile"
	animThink     = "think"
	animCursor    = "cursor"
)

// tintFailed is the tint drawn over failed agents.
const tintFailed = "failed"

// ErrContent is wrapped by every content validation failure.
var ErrContent = errors.New("world: bad content")

// Style is a text style by theme tokens.
type Style struct {
	FG theme.Token `json:"fg"`
	BG theme.Token `json:"bg"`
}

// Styles are the world's text styles.
type Styles struct {
	Bubble  Style `json:"bubble"`
	Title   Style `json:"title"`
	Label   Style `json:"label"`
	Counter Style `json:"counter"`
}

// Layout spaces the furniture, in pixels.
type Layout struct {
	// Margin keeps desks and floor slots off the side walls.
	Margin int `json:"margin"`
	// DeskGap separates desks; SlotGap and RowGap separate floor slots.
	DeskGap int `json:"desk_gap"`
	SlotGap int `json:"slot_gap"`
	RowGap  int `json:"row_gap"`
	// Stand is how far an agent at a desk overlaps the desk's front.
	Stand int `json:"stand"`
	// Seat is where a desk's worker sits, from the desk's left edge, so
	// the worker sits beside the monitor rather than in front of it.
	Seat int `json:"seat"`
}

// Text is the world's copy, as format strings.
type Text struct {
	Lobby          string `json:"lobby"`
	Progress       string `json:"progress"`
	Said           string `json:"said"`
	Heard          string `json:"heard"`
	Tool           string `json:"tool"`
	Crowd          string `json:"crowd"`
	RoomsHidden    string `json:"rooms_hidden"`
	Summary        string `json:"summary"`
	Working        string `json:"working"`
	Done           string `json:"done"`
	Failed         string `json:"failed"`
	Empty          string `json:"empty"`
	Who            string `json:"who"`
	ThinkingHidden string `json:"thinking_hidden"`
	// Demo starts the census of a demo world: its agents are made up.
	Demo string `json:"demo"`
}

// DemoText is what the synthetic swarm says and does.
type DemoText struct {
	Session    string     `json:"session"`
	Agent      string     `json:"agent"`
	Layers     []string   `json:"layers"`
	Categories []Category `json:"categories"`
	Tools      []string   `json:"tools"`
	Thoughts   []string   `json:"thoughts"`
	Lines      []string   `json:"lines"`
	Handoffs   []string   `json:"handoffs"`
	Failures   []string   `json:"failures"`
	FailRate   float64    `json:"fail_rate"`
	// Tokens caps the tokens one made-up model call spends, at
	// MicrosPerMTok micro-dollars per million; zero spends none.
	Tokens        int64 `json:"tokens"`
	MicrosPerMTok int64 `json:"micros_per_mtok"`
	// Run labels a demo swarm by its number; Task is what it claims to
	// do.
	Run  string `json:"run"`
	Task string `json:"task"`
}

type contentFile struct {
	Sheet      string                              `json:"sheet"`
	Background theme.Token                         `json:"background"`
	Looks      map[string][]map[string]theme.Token `json:"looks"`
	Tints      map[string]map[string]theme.Token   `json:"tints"`
	Styles     Styles                              `json:"styles"`
	Layout     Layout                              `json:"layout"`
	Text       Text                                `json:"text"`
	Demo       DemoText                            `json:"demo"`
}

// sprites are the decoded sprites the world draws.
type sprites struct {
	agent, desk, floor, wallTop, wallBottom, wallSide, plant, icons *pixel.Sprite

	walk                                [dirCount]*pixel.Anim
	idle, work, talk, done, failed      *pixel.Anim
	deskIdle, deskBusy                  *pixel.Anim
	floorTile, wallTopTile, wallBotTile *pixel.Anim
	wallSideTile, plantIdle             *pixel.Anim
	iconDone, iconFailed, iconThink     *pixel.Anim
	cursor                              *pixel.Anim
}

// Content is the world's decoded, validated content.
type Content struct {
	sheet *pixel.Sheet
	file  contentFile
	sp    sprites
}

// Text returns the world's copy.
func (c *Content) Text() Text { return c.file.Text }

// Demo returns the synthetic swarm's content.
func (c *Content) Demo() DemoText { return c.file.Demo }

// LoadContent decodes and validates the world's content.
func LoadContent(fsys fs.FS) (*Content, error) {
	raw, err := fs.ReadFile(fsys, File)
	if err != nil {
		return nil, fmt.Errorf("world: %w", err)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var f contentFile
	if err := dec.Decode(&f); err != nil {
		return nil, fmt.Errorf("world: %s: %w", File, err)
	}
	sheet, err := pixel.LoadSheet(fsys, f.Sheet)
	if err != nil {
		return nil, err
	}
	c := &Content{sheet: sheet, file: f}
	if err := c.bind(); err != nil {
		return nil, err
	}
	return c, c.validate()
}

// bind looks up every sprite and animation the world draws.
func (c *Content) bind() error {
	var errs []error
	sprite := func(name string) *pixel.Sprite {
		s, err := c.sheet.Sprite(name)
		errs = append(errs, err)
		return s
	}
	anim := func(s *pixel.Sprite, name string) *pixel.Anim {
		if s == nil {
			return nil
		}
		a, err := s.Anim(name)
		errs = append(errs, err)
		return a
	}
	sp := &c.sp
	sp.agent, sp.desk, sp.floor = sprite(spriteAgent), sprite(spriteDesk), sprite(spriteFloor)
	sp.wallTop, sp.wallBottom, sp.wallSide = sprite(spriteWallTop), sprite(spriteWallBottom), sprite(spriteWallSide)
	sp.plant, sp.icons = sprite(spritePlant), sprite(spriteIcons)
	for d, name := range [dirCount]string{animWalkDown, animWalkUp, animWalkLeft, animWalkRight} {
		sp.walk[d] = anim(sp.agent, name)
	}
	sp.idle, sp.work, sp.talk = anim(sp.agent, animIdle), anim(sp.agent, animWork), anim(sp.agent, animTalk)
	sp.done, sp.failed = anim(sp.agent, animDone), anim(sp.agent, animFailed)
	sp.deskIdle, sp.deskBusy = anim(sp.desk, animIdle), anim(sp.desk, animBusy)
	sp.floorTile, sp.wallTopTile = anim(sp.floor, animTile), anim(sp.wallTop, animTile)
	sp.wallBotTile, sp.wallSideTile = anim(sp.wallBottom, animTile), anim(sp.wallSide, animTile)
	sp.plantIdle = anim(sp.plant, animIdle)
	sp.iconDone, sp.iconFailed = anim(sp.icons, animDone), anim(sp.icons, animFailed)
	sp.iconThink, sp.cursor = anim(sp.icons, animThink), anim(sp.icons, animCursor)
	if err := errors.Join(errs...); err != nil {
		return fmt.Errorf("world: %w", err)
	}
	return nil
}

func (c *Content) validate() error {
	f := c.file
	var errs []error
	fail := func(format string, args ...any) {
		errs = append(errs, fmt.Errorf("%w: "+format, append([]any{ErrContent}, args...)...))
	}
	required := theme.Required()
	tokens := []theme.Token{
		f.Background, f.Styles.Bubble.FG, f.Styles.Bubble.BG, f.Styles.Title.FG, f.Styles.Title.BG,
		f.Styles.Label.FG, f.Styles.Label.BG, f.Styles.Counter.FG, f.Styles.Counter.BG,
	}
	for _, tok := range tokens {
		if !slices.Contains(required, tok) {
			fail("unknown token %q", tok)
		}
	}
	if len(f.Looks) == 0 {
		fail("no looks")
	}
	for slot, opts := range f.Looks {
		if len(opts) == 0 {
			fail("look %q has no options", slot)
		}
		for _, o := range opts {
			errs = append(errs, c.sheet.CheckOverride(o))
		}
	}
	for _, o := range f.Tints {
		errs = append(errs, c.sheet.CheckOverride(o))
	}
	if l := f.Layout; l.Seat < 0 || l.Seat+c.sp.agent.W > c.sp.desk.W || l.Stand < 0 || l.Stand > c.sp.desk.H {
		fail("layout seat and stand must keep the worker on its desk")
	}
	if f.Text.Demo == "" {
		fail("text needs a demo marker")
	}
	d := f.Demo
	if len(d.Layers) == 0 || len(d.Categories) == 0 || len(d.Tools) == 0 || len(d.Thoughts) == 0 ||
		len(d.Lines) == 0 || len(d.Handoffs) == 0 || len(d.Failures) == 0 {
		fail("demo needs layers, categories, tools, thoughts, lines, handoffs and failures")
	}
	if d.FailRate < 0 || d.FailRate > 1 {
		fail("demo fail_rate must be in 0..1")
	}
	return errors.Join(errs...)
}

// palette is the content bound to one theme: every paint and text color.
type palette struct {
	th       theme.Theme
	bg       theme.Color
	base     pixel.Paint
	variants []pixel.Paint
	failed   []pixel.Paint
	bubble   [2]theme.Color
	title    [2]theme.Color
	label    [2]theme.Color
	counter  [2]theme.Color
}

func (c *Content) palette(th theme.Theme) *palette {
	f := c.file
	pair := func(s Style) [2]theme.Color { return [2]theme.Color{th.Color(s.FG), th.Color(s.BG)} }
	p := &palette{
		th: th, bg: th.Color(f.Background), base: c.sheet.Paint(th),
		bubble: pair(f.Styles.Bubble), title: pair(f.Styles.Title), label: pair(f.Styles.Label),
		counter: pair(f.Styles.Counter),
	}
	for i := range c.lookCount() {
		look := c.look(i)
		p.variants = append(p.variants, c.sheet.Paint(th, look...))
		p.failed = append(p.failed, c.sheet.Paint(th, append(look, f.Tints[tintFailed])...))
	}
	return p
}

// lookCount is how many distinct looks the slots combine into.
func (c *Content) lookCount() int {
	n := 1
	for _, opts := range c.file.Looks {
		n *= len(opts)
	}
	return n
}

// look returns the overrides of look i: one option per slot, read as the
// digits of i in the slots' mixed radix, slots in name order.
func (c *Content) look(i int) []map[string]theme.Token {
	slots := make([]string, 0, len(c.file.Looks))
	for slot := range c.file.Looks {
		slots = append(slots, slot)
	}
	slices.Sort(slots)
	out := make([]map[string]theme.Token, 0, len(slots))
	for _, slot := range slots {
		opts := c.file.Looks[slot]
		out = append(out, opts[i%len(opts)])
		i /= len(opts)
	}
	return out
}
