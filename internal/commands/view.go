package commands

import (
	"context"
	"strings"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/enum"
)

// Nav is a navigation input to a view. The shell maps its keys to these,
// so views stay independent of the keymap.
type Nav uint8

// Navigation inputs.
const (
	NavUp Nav = iota
	NavDown
	NavSelect
	NavCancel
	NavErase
)

var navs = enum.New[Nav]("nav", "up", "down", "select", "cancel", "erase")

func (n Nav) String() string { return navs.Name(n) }

// View is an interactive panel a command opens, such as a picker. It
// renders itself with the brand kit and reacts to navigation and typed
// text. When Nav reports done, the shell closes the view and applies
// the outcome.
type View interface {
	Lines(k *kit.Kit, width int) []string
	Nav(ctx context.Context, n Nav) (out Outcome, done bool)
	Type(text string)
}

// Previewer is a view that shows the effect of the option under the
// cursor before it is chosen. The shell applies Preview after every
// move; cancelling the view returns the outcome that undoes it.
type Previewer interface {
	Preview() Outcome
}

// Ticker is a live view: while it is open the shell calls Tick on every
// animation frame, and the view rereads its source when it wants to.
type Ticker interface {
	Tick(now time.Time)
}

// Animator is a live view that can be still. While Animating reports
// false the shell stops ticking for it, so an idle view costs nothing.
type Animator interface {
	Animating() bool
}

// Waker is a still live view that has news of its own, such as events
// from the bus. The shell calls Wait when it stops ticking; Wait blocks
// until there is news (true: tick again), or the view closes or ctx
// ends (false).
type Waker interface {
	Wait(ctx context.Context) bool
}

// Closer is a view that holds something to release when it closes.
type Closer interface {
	Close()
}

// Sizer is a view that fits the space the shell gives it: width cells
// and at most height rows. The shell calls Resize when the view opens
// and when the terminal changes size.
type Sizer interface {
	Resize(width, height int)
}

// Page is a paging input to a view longer than it shows. The shell maps
// its keys to these, like [Nav].
type Page uint8

// Paging inputs.
const (
	PageUp Page = iota
	PageDown
	PageTop
	PageBottom
)

var pages = enum.New[Page]("page", "up", "down", "top", "bottom")

func (p Page) String() string { return pages.Name(p) }

// Pager is a view that pages: up and down by the rows it shows, or to
// its top and bottom.
type Pager interface {
	Page(p Page)
}

// Scroller is a view that scrolls under the mouse wheel. Scroll moves
// by lines, down when positive, and reports whether the view used it.
type Scroller interface {
	Scroll(lines int) bool
}

// ViewAction is a key a view binds for itself, beyond navigation and
// paging: the keymap's "views" section names its keys, so a view never
// hardcodes one.
type ViewAction uint8

// View actions.
const (
	// ViewSwarms opens or closes a view's swarm selector.
	ViewSwarms ViewAction = iota
)

var viewActions = enum.New[ViewAction]("view action", "swarms")

func (a ViewAction) String() string                { return viewActions.Name(a) }
func (a *ViewAction) UnmarshalText(b []byte) error { return viewActions.Unmarshal(a, b) }

// ViewActions lists every view action.
func ViewActions() []ViewAction { return viewActions.All() }

// Actor is a view with keys of its own. The shell offers it a bound
// view action before treating the key as typed text; Act reports
// whether the view used it (a view may pass, for instance while its
// input takes text).
type Actor interface {
	Act(a ViewAction) bool
}

// Clicker is a view that reacts to a click on one of its lines.
type Clicker interface {
	Click(ctx context.Context, line int) (out Outcome, done bool)
}

// list is the cursor and filter shared by list views. The cursor is
// the kit's, so every list scrolls the way the command palette does.
type list struct {
	filter string
	kit.Cursor
}

// move steps the cursor, wrapping at the ends.
func (l *list) move(n Nav) {
	switch n {
	case NavUp:
		l.Step(-1)
	case NavDown:
		l.Step(1)
	case NavSelect, NavCancel, NavErase:
	}
}

// Move pages a cursor by the rows it shows, or to an end, stopping at
// the ends rather than wrapping.
func (p Page) Move(c *kit.Cursor) {
	switch p {
	case PageUp:
		c.Jump(-c.PageSize())
	case PageDown:
		c.Jump(c.PageSize())
	case PageTop:
		c.First()
	case PageBottom:
		c.Last()
	}
}

// Page moves the cursor by a page or to an end. List views embed list,
// so they are Pagers.
func (l *list) Page(p Page) { p.Move(&l.Cursor) }

// Scroll moves the cursor under the mouse wheel, stopping at the ends.
// List views embed list, so they are Scrollers.
func (l *list) Scroll(lines int) bool {
	l.Jump(lines)
	return l.N > 0
}

// position is the cursor's place in a list longer than it shows, dim,
// with a leading space; empty when every item shows.
func (l *list) position(k *kit.Kit) string {
	if pos := k.Position(l.Cursor); pos != "" {
		return " " + k.Paint(kit.ToneDim, pos)
	}
	return ""
}

// typed extends the filter; the cursor returns to the top.
func (l *list) typed(text string) {
	if text != "" {
		l.filter += text
		l.Sel = 0
	}
}

// erase drops the filter's last character.
func (l *list) erase() {
	if r := []rune(l.filter); len(r) > 0 {
		l.filter = string(r[:len(r)-1])
		l.Sel = 0
	}
}

// window returns the first and last+1 item indexes to show.
func (l *list) window() (int, int) { return l.Window() }

// splitLines splits rendered text into lines.
func splitLines(s string) []string { return strings.Split(s, "\n") }

// readOnly is the input handling of panels that only show something:
// typing does nothing, and esc or enter closes them.
type readOnly struct{}

func (readOnly) Type(string) {}

func (readOnly) Nav(_ context.Context, n Nav) (Outcome, bool) {
	if n == NavCancel || n == NavSelect {
		return None{}, true
	}
	return nil, false
}

// panelHead is a panel's title line: section glyph, the spec's "title"
// and "hint" messages.
func panelHead(k *kit.Kit, spec Spec, width int) string {
	return k.Truncate(k.Paint(kit.TonePrimary, k.Glyphs().Section)+" "+k.Paint(kit.ToneStrong, spec.Msg("title"))+" "+
		k.Paint(kit.ToneMuted, "("+spec.Msg("hint")+")"), width)
}

// pad fills s with spaces to w cells, for columns.
func pad(s string, w int) string {
	return s + strings.Repeat(" ", max(0, w-kit.Width(s)))
}
