// Package glyph loads the character sets the UI draws with, so no
// component hardcodes a box-drawing or block character.
package glyph

import (
	"encoding/json"
	"fmt"
	"io/fs"
)

// File is the asset path of the glyph sets.
const File = "glyphs.json"

// Tree holds tree-drawing glyphs; each includes its trailing padding.
type Tree struct {
	Branch string `json:"branch"`
	Last   string `json:"last"`
	Pipe   string `json:"pipe"`
	Space  string `json:"space"`
	Open   string `json:"open"`
	Closed string `json:"closed"`
}

// Bar holds progress and price bar glyphs.
type Bar struct {
	Full  string `json:"full"`
	Empty string `json:"empty"`
}

// Box holds frame-drawing glyphs.
type Box struct {
	TopLeft     string `json:"top_left"`
	TopRight    string `json:"top_right"`
	BottomLeft  string `json:"bottom_left"`
	BottomRight string `json:"bottom_right"`
	Horizontal  string `json:"horizontal"`
	Vertical    string `json:"vertical"`
	TeeLeft     string `json:"tee_left"`
	TeeRight    string `json:"tee_right"`
}

// Diff holds the gutter marks of diff lines.
type Diff struct {
	Added   string `json:"added"`
	Removed string `json:"removed"`
	Context string `json:"context"`
}

// Set is one complete glyph set.
type Set struct {
	Caret     string `json:"caret"`
	Prompt    string `json:"prompt"`
	Cursor    string `json:"cursor"`
	Question  string `json:"question"`
	Select    string `json:"select"`
	Section   string `json:"section"`
	Bullet    string `json:"bullet"`
	Dot       string `json:"dot"`
	Close     string `json:"close"`
	Arrow     string `json:"arrow"`
	Separator string `json:"separator"`
	// Of joins a position and a count: "3/42".
	Of       string `json:"of"`
	Ellipsis string `json:"ellipsis"`
	Check    string `json:"check"`
	Cross    string `json:"cross"`
	// Note leads a quiet note under a turn's work, such as a
	// permission granted for the session.
	Note string `json:"note"`
	// Output leads the output shown under a tool call.
	Output string `json:"output"`
	// Mask stands in for each character of a secret being typed.
	Mask        string `json:"mask"`
	ButtonOpen  string `json:"button_open"`
	ButtonClose string `json:"button_close"`
	Tree        Tree   `json:"tree"`
	Bar         Bar    `json:"bar"`
	Rule        string `json:"rule"`
	Box         Box    `json:"box"`
	Diff        Diff   `json:"diff"`
	// HalfBlock is the upper half block the pixel renderer draws two
	// pixels per cell with. A space means the terminal cannot show it:
	// each cell then shows its upper pixel only.
	HalfBlock string `json:"half_block"`
	Thread    Thread `json:"thread"`
	// Working draws the working line above the prompt while a turn runs.
	Working Working `json:"working"`
}

// Working holds the working line's glyphs: the spinner it plays back and
// forth, and the marks of its token counts.
type Working struct {
	// Spinner is played ping-pong on ui.working.glyph_interval; its last
	// glyph stands still when animations are off.
	Spinner []string `json:"spinner"`
	// In, Out and Thinking lead the input, output and thinking tokens.
	In       string `json:"in"`
	Out      string `json:"out"`
	Thinking string `json:"thinking"`
}

// Thread holds the marks of the thread list under the prompt.
type Thread struct {
	// Current marks the main thread while it is viewed or selected;
	// Other marks it otherwise.
	Current string `json:"current"`
	Other   string `json:"other"`
	// On marks the agent or command viewed or selected; Off the rest.
	On  string `json:"on"`
	Off string `json:"off"`
	// Mode leads the permission mode line.
	Mode string `json:"mode"`
	// Tokens leads an agent's token count.
	Tokens string `json:"tokens"`
}

// Sets holds the Unicode set and its ASCII fallback.
type Sets struct {
	Unicode Set `json:"unicode"`
	ASCII   Set `json:"ascii"`
}

// Pick returns the Unicode set, or ASCII when unicode is false.
func (s Sets) Pick(unicode bool) Set {
	if unicode {
		return s.Unicode
	}
	return s.ASCII
}

// Load decodes the glyph sets from fsys.
func Load(fsys fs.FS) (Sets, error) {
	raw, err := fs.ReadFile(fsys, File)
	if err != nil {
		return Sets{}, fmt.Errorf("glyph: %w", err)
	}
	var s Sets
	if err := json.Unmarshal(raw, &s); err != nil {
		return Sets{}, fmt.Errorf("glyph: %w", err)
	}
	return s, nil
}
