package tui

import (
	"errors"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/commands"
)

// palette is the command list shown while a command name is typed.
type palette struct {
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

// paletteHits returns the visible matches.
func (m *Model) paletteHits() []commands.Hit {
	q, ok := m.paletteQuery()
	if !ok {
		return nil
	}
	hits := m.opts.Commands.Filter(q)
	if len(hits) > m.opts.UI.PaletteRows {
		hits = hits[:m.opts.UI.PaletteRows]
	}
	return hits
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
	switch act {
	case ActInterrupt:
		m.palette.closed = m.editor.Value()
		return nil, true
	case ActUp, ActDown:
		if n := len(hits); n > 0 {
			step := 1
			if act == ActUp {
				step = n - 1
			}
			m.palette.sel = (m.palette.sel + step) % n
		}
		return nil, true
	case ActComplete:
		if len(hits) > 0 {
			m.complete(hits[m.palette.sel].Spec)
		}
		return nil, true
	case ActSubmit:
		if len(hits) == 0 {
			return nil, false // run as typed: the error names the command
		}
		spec := hits[m.palette.sel].Spec
		if needsArgs(spec) {
			m.complete(spec)
			return nil, true
		}
		m.editor.SetValue(commands.Prefix + string(spec.Name))
		return m.submit(), true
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

// complete fills the prompt with the command and a space for its args.
func (m *Model) complete(s commands.Spec) {
	m.editor.SetValue(commands.Prefix + string(s.Name) + " ")
	m.syncPalette()
}

// paletteLines renders the palette above the prompt.
func (m *Model) paletteLines() []string {
	if _, open := m.paletteQuery(); !open {
		return nil
	}
	k, t := m.opts.Kit, m.opts.Text
	hits := m.paletteHits()
	if len(hits) == 0 {
		return []string{k.Paint(kit.ToneMuted, k.Glyphs().Question+" "+t.PaletteEmpty)}
	}
	opts := make([]kit.Option, 0, len(hits))
	for _, h := range hits {
		opts = append(opts, kit.Option{Label: h.Spec.Usage(), Detail: h.Spec.Description})
	}
	sel := k.Select(kit.Select{Question: t.PaletteTitle, Hint: t.PaletteHint, Options: opts, Cursor: m.palette.sel, Width: m.width})
	return strings.Split(sel, "\n")
}

// clickPalette runs the clicked command; row is the screen row.
func (m *Model) clickPalette(row int) (tea.Cmd, bool) {
	lines := m.paletteLines()
	top := transcriptTop + m.transcriptHeight() + 1
	i := row - top - 1 // the first palette line is its title
	hits := m.paletteHits()
	if len(lines) == 0 || i < 0 || i >= len(hits) {
		return nil, false
	}
	m.palette.sel = i
	cmd, _ := m.paletteKey(ActSubmit)
	return cmd, true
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
		if m.turn == nil {
			return m.stream(o.Run)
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
		m.transcript.Append(&NoticeEntry{Text: m.opts.Text.Welcome, Tone: kit.ToneMuted})
	case commands.Edit:
		return m.editFile(o)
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
