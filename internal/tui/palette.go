package tui

import (
	"errors"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/commands"
)

// palette is the command list shown while a command name is typed. It
// lists every match; at most ui.palette_rows show, and the window
// follows the cursor.
type palette struct {
	// sel is the selected match.
	sel   int
	query string
	// closed hides the palette for this exact input, after esc.
	closed string
}

// paletteQuery returns the command name being typed, if the palette
// should show.
func (m *Model) paletteQuery() (string, bool) {
	v := m.editor.Value()
	if m.opts.Commands == nil || !strings.HasPrefix(v, commands.Prefix) || strings.ContainsAny(v, " \t\n") {
		return "", false
	}
	if m.palette.closed == v {
		return "", false
	}
	return strings.TrimPrefix(v, commands.Prefix), true
}

// paletteHits returns every match, best first.
func (m *Model) paletteHits() []commands.Hit {
	q, ok := m.paletteQuery()
	if !ok {
		return nil
	}
	return m.opts.Commands.Filter(q)
}

// paletteCursor is the selection over hits, sized to the rows that show.
func (m *Model) paletteCursor(hits []commands.Hit) kit.Cursor {
	c := kit.Cursor{Sel: m.palette.sel, N: len(hits), Rows: m.opts.UI.PaletteRows}
	c.Clamp()
	return c
}

// syncPalette resets the selection when the query changes.
func (m *Model) syncPalette() {
	q, _ := m.paletteQuery()
	if q != m.palette.query {
		m.palette.query, m.palette.sel = q, 0
	}
}

// paletteKey handles a key while the palette shows. It reports whether
// the key belonged to the palette.
func (m *Model) paletteKey(act Action) (tea.Cmd, bool) {
	if _, open := m.paletteQuery(); !open {
		return nil, false
	}
	hits := m.paletteHits()
	cur := m.paletteCursor(hits)
	if pg, ok := pageFor[act]; ok {
		pg.Move(&cur)
		m.palette.sel = cur.Sel
		return nil, true
	}
	switch act {
	case ActInterrupt:
		m.palette.closed = m.editor.Value()
		return nil, true
	case ActUp, ActDown:
		step := 1
		if act == ActUp {
			step = -1
		}
		cur.Step(step)
		m.palette.sel = cur.Sel
		return nil, true
	case ActComplete:
		if len(hits) > 0 {
			m.complete(hits[cur.Sel].Spec)
		}
		return nil, true
	case ActSubmit, ActSendNow:
		if len(hits) == 0 {
			return nil, false // run as typed: the error names the command
		}
		spec := hits[cur.Sel].Spec
		if needsArgs(spec) {
			m.complete(spec)
			return nil, true
		}
		m.editor.SetValue(commands.Prefix + string(spec.Name))
		return m.send(act == ActSendNow), true
	default:
		return nil, false
	}
}

func needsArgs(s commands.Spec) bool {
	for _, a := range s.Args {
		if a.Required {
			return true
		}
	}
	return false
}

// completeArg completes the argument of the command typed in the prompt
// (tab), for commands that offer values, such as /merge's run labels.
func (m *Model) completeArg() {
	if m.opts.Commands == nil {
		return
	}
	if line, ok := m.opts.Commands.Complete(m.editor.Value()); ok {
		m.editor.SetValue(line)
		m.syncPalette()
	}
}

// complete fills the prompt with the command and a space for its args.
func (m *Model) complete(s commands.Spec) {
	m.editor.SetValue(commands.Prefix + string(s.Name) + " ")
	m.syncPalette()
}

// paletteLines renders the palette above the prompt: the window of
// matches around the cursor, and where the cursor is when some matches
// do not show.
func (m *Model) paletteLines() []string {
	if _, open := m.paletteQuery(); !open {
		return nil
	}
	k, t := m.opts.Kit, m.opts.Text
	hits := m.paletteHits()
	if len(hits) == 0 {
		return []string{k.Paint(kit.ToneMuted, k.Glyphs().Question+" "+t.PaletteEmpty)}
	}
	cur := m.paletteCursor(hits)
	first, last := cur.Window()
	opts := make([]kit.Option, 0, last-first)
	for _, h := range hits[first:last] {
		tag := m.waitsTag(commands.Prefix + string(h.Spec.Name))
		opts = append(opts, kit.Option{Label: h.Spec.Usage(), Detail: h.Spec.Description, Tag: tag})
	}
	sel := k.Select(kit.Select{
		Question: t.PaletteTitle, Hint: t.PaletteHint, Position: k.Position(cur),
		Options: opts, Cursor: cur.Sel - first, Width: m.width,
	})
	return strings.Split(sel, "\n")
}

// paletteRow is the match at a screen row, if the row shows one.
func (m *Model) paletteRow(row int) (int, bool) {
	hits := m.paletteHits()
	if len(hits) == 0 {
		return 0, false
	}
	first, last := m.paletteCursor(hits).Window()
	i := m.footerLine(row) - 1 // the first palette line is its title
	return first + i, i >= 0 && i < last-first
}

// clickPalette runs the clicked command; row is the screen row.
func (m *Model) clickPalette(row int) (tea.Cmd, bool) {
	i, on := m.paletteRow(row)
	if !on {
		return nil, false
	}
	m.palette.sel = i
	cmd, _ := m.paletteKey(ActSubmit)
	return cmd, true
}

// wheelPalette moves the palette's cursor when the wheel turns over it;
// lines are positive downward.
func (m *Model) wheelPalette(row, lines int) bool {
	if line := m.footerLine(row); line < 0 || line >= len(m.paletteLines()) {
		return false
	}
	cur := m.paletteCursor(m.paletteHits())
	cur.Jump(lines)
	m.palette.sel = cur.Sel
	return true
}

// runCommand runs a command line and shows its outcome.
func (m *Model) runCommand(line string) tea.Cmd {
	m.transcript.Append(&UserEntry{Text: line})
	out, err := m.opts.Commands.Run(m.opts.context(), line)
	if err != nil {
		m.transcript.Append(&NoticeEntry{Text: m.commandError(err), Tone: kit.ToneDanger})
		return nil
	}
	return m.apply(out)
}

// apply carries out a command's outcome.
func (m *Model) apply(out commands.Outcome) tea.Cmd {
	switch o := out.(type) {
	case commands.Notice:
		m.transcript.Append(&NoticeEntry{Text: o.Text, Tone: o.Tone})
	case commands.Listing:
		m.transcript.Append(&ListingEntry{Rows: o.Rows})
	case commands.Submit:
		if m.turn == nil {
			m.transcript.Append(&UserEntry{Text: o.Text})
			return m.startTurn(o.Text)
		}
		m.transcript.Append(&NoticeEntry{Text: m.opts.Text.Busy, Tone: kit.ToneMuted})
	case commands.Quit:
		return tea.Quit
	case commands.Open:
		if c, ok := m.panel.(commands.Closer); ok && m.panel != o.View {
			c.Close()
		}
		m.panel, m.waking = o.View, false
		m.fitPanel()
		if _, live := o.View.(commands.Ticker); live {
			return m.startTicks()
		}
	case commands.Restyle:
		m.opts.Kit = o.Kit
	case commands.Stream:
		switch {
		case m.turn == nil:
			return m.stream(o.Run)
		case o.Aside:
			return m.streamAside(o.Run)
		}
		m.transcript.Append(&NoticeEntry{Text: m.opts.Text.Busy, Tone: kit.ToneMuted})
	case commands.Loop:
		return m.startLoop(o)
	case commands.LoopStop:
		m.stopLoop(m.opts.Text.LoopStopped)
	case commands.Replay:
		m.replay(o.Messages)
	case commands.Reset:
		m.transcript.Clear()
		m.welcome()
		m.refreshInfo()
		return m.heroTicks()
	case commands.Edit:
		return m.editFile(o)
	case commands.Task:
		return m.runTask(o)
	case commands.Failure:
		m.fail(o.Err)
	case commands.Batch:
		cmds := make([]tea.Cmd, 0, len(o))
		for _, each := range o {
			cmds = append(cmds, m.apply(each))
		}
		return tea.Batch(cmds...)
	case commands.None:
	}
	m.refreshInfo()
	return nil
}

// taskMsg carries the outcome of a finished task.
type taskMsg struct{ out commands.Outcome }

// runTask runs a task off the update loop; its outcome comes back as a
// taskMsg.
func (m *Model) runTask(t commands.Task) tea.Cmd {
	ctx := m.opts.context()
	return func() tea.Msg { return taskMsg{out: t.Run(ctx)} }
}

// commandError words a command failure for the transcript.
func (m *Model) commandError(err error) string {
	t := m.opts.Text
	var ce *commands.Error
	switch {
	case errors.As(err, &ce) && errors.Is(err, commands.ErrUnknown):
		return fmt.Sprintf(t.UnknownCommand, commands.Prefix+string(ce.Name), commands.Prefix+string(commands.HelpName))
	case errors.As(err, &ce) && ce.Spec != nil:
		return fmt.Sprintf(t.CommandUsage, err, ce.Spec.Usage())
	}
	return err.Error()
}
