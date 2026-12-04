package tui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/enum"
)

// Backend is which provider answers prompts.
type Backend uint8

// Backends. The API is the zero value: the mock is only ever chosen
// explicitly.
const (
	// BackendAPI is the wandersim API.
	BackendAPI Backend = iota
	// BackendMock is the scripted mock provider; the header and the
	// status bar mark it.
	BackendMock
)

var backends = enum.New[Backend]("backend", "api", "mock")

func (b Backend) String() string { return backends.Name(b) }

// statusPart is one rendered item of the status bar.
type statusPart struct {
	item     config.StatusItem
	priority int
	text     string
	// short, when set, stands in for text before the part is dropped.
	short string
}

// statusGaps is the least blank space the bar keeps between its
// brand, middle and right parts.
const statusGaps = 2

// updatePriority keeps the update and setup hints ahead of every
// configured item.
const updatePriority = -1

// status renders the footer, the screen's last line: the brand, then
// the configured items in order, with the context gauge at the right
// end. When they do not fit, the item with the highest priority number
// goes first, until they do.
func (m *Model) status() string {
	k := m.opts.Kit
	bar := func(parts []statusPart, width int) string {
		center, right := m.statusLayout(parts)
		return k.StatusBar(m.opts.Text.Brand, center, right, width)
	}
	// The parts fit when they leave room for a gap on each side.
	room := m.width - statusGaps
	parts := fitParts(m.statusParts(), func(p []statusPart) bool { return kit.Width(bar(p, room)) <= room })
	return bar(parts, m.width)
}

// fitParts takes the part with the highest priority number down until
// fits says the rest fit, or none is left: to its short form if it has
// one, and then out.
func fitParts(parts []statusPart, fits func([]statusPart) bool) []statusPart {
	for len(parts) > 0 && !fits(parts) {
		worst := 0
		for i, p := range parts {
			if p.priority > parts[worst].priority {
				worst = i
			}
		}
		if p := &parts[worst]; p.short != "" {
			p.text, p.short = p.short, ""
			continue
		}
		parts = slices.Delete(parts, worst, worst+1)
	}
	return parts
}

// modeLine is the line under the prompt's bottom rule: the permission
// mode and the key that changes it, then the other mode line items,
// and on the right the thread list's hint. It is empty when it has
// nothing to say.
func (m *Model) modeLine() string {
	k := m.opts.Kit
	hint, urgent := m.dockHint()
	room := m.width
	if urgent {
		// What a kill asks or did is read before the items.
		hint = k.Truncate(hint, m.width)
		room = m.width - kit.Width(hint) - statusGaps
	}
	parts := fitParts(m.slotParts(m.opts.UI.ModeLine, true), func(p []statusPart) bool {
		return kit.Width(m.joinParts(texts(p)...)) <= room
	})
	left := m.joinParts(texts(parts)...)
	// Otherwise the hint gives way to the items: whole or not at all.
	if !urgent && m.width-kit.Width(left)-statusGaps < kit.Width(hint) {
		hint = ""
	}
	if left == "" && hint == "" {
		return ""
	}
	return k.Spread(left, "", hint, m.width)
}

// texts are the parts' rendered texts.
func texts(parts []statusPart) []string {
	out := make([]string, len(parts))
	for i, p := range parts {
		out[i] = p.text
	}
	return out
}

// joinParts joins painted parts with the separator, skipping empty ones.
func (m *Model) joinParts(parts ...string) string {
	k := m.opts.Kit
	parts = slices.DeleteFunc(parts, func(s string) bool { return s == "" })
	return strings.Join(parts, k.Paint(kit.ToneMuted, " "+k.Glyphs().Separator+" "))
}

// statusLayout joins the parts: the context gauge on the right, the
// rest in the middle.
func (m *Model) statusLayout(parts []statusPart) (center, right string) {
	middle := make([]string, 0, len(parts))
	for _, p := range parts {
		if p.item == config.StatusContext && p.priority != updatePriority {
			right = p.text
			continue
		}
		middle = append(middle, p.text)
	}
	return m.joinParts(middle...), right
}

// statusParts renders every configured item that has something to say,
// in the configured order, after the update hint.
func (m *Model) statusParts() []statusPart {
	k := m.opts.Kit
	t := m.opts.Text
	var parts []statusPart
	if m.update.Version != "" {
		hint := t.StatusUpdate
		if m.update.Installed {
			hint = t.StatusUpdated
		}
		parts = append(parts, statusPart{priority: updatePriority, text: k.Paint(kit.TonePrimary, fmt.Sprintf(hint, m.update.Version))})
	}
	// Until the sidecar and the browser work their setup matters as much
	// as an update.
	if m.setup != nil {
		parts = append(parts, m.setupPart(t.StatusSetup, t.StatusSetupFailed, m.setup.Stage, m.setup.Failed))
	}
	if m.browser != nil {
		parts = append(parts, m.setupPart(t.StatusBrowser, t.StatusBrowserFailed, m.browser.Stage, m.browser.Failed))
	}
	return append(parts, m.slotParts(m.opts.UI.StatusBar, false)...)
}

// setupPart is the hint for background setup at stage, or its failure.
func (m *Model) setupPart(running, failure string, stage fmt.Stringer, failed bool) statusPart {
	k := m.opts.Kit
	hint := k.Paint(kit.TonePrimary, fmt.Sprintf(running, stage))
	if failed {
		hint = k.Paint(kit.ToneDanger, failure)
	}
	return statusPart{priority: updatePriority, text: hint}
}

// slotParts renders the slots that have something to say. On the mode
// line the permissions item reads as a mode, with the key that changes
// it.
func (m *Model) slotParts(slots []config.StatusSlot, mode bool) []statusPart {
	k := m.opts.Kit
	parts := make([]statusPart, 0, len(slots))
	for _, slot := range slots {
		text, tone := m.statusItem(slot.Item)
		if text == "" {
			continue
		}
		part := statusPart{item: slot.Item, priority: slot.Priority, text: k.Paint(tone, text)}
		if mode && slot.Item == config.StatusPermissions {
			// The mode leads, dim while tools ask first and in the
			// danger tone once nothing asks; the key that changes it
			// goes before the mode does.
			part.short = k.Paint(tone, k.Glyphs().Thread.Mode+" "+text)
			part.text = part.short + " " + k.Paint(kit.ToneDim, fmt.Sprintf(m.opts.Text.ModeHint, m.keyName(ActPermissions)))
		}
		parts = append(parts, part)
	}
	return parts
}

// statusItem is one item's text and tone; empty text hides it.
func (m *Model) statusItem(item config.StatusItem) (string, kit.Tone) {
	t := m.opts.Text
	in := &m.info
	switch item {
	case config.StatusModel:
		return in.Model, kit.ToneMuted
	case config.StatusProvider:
		return m.backendItem()
	case config.StatusKey:
		switch {
		case in.NoKey:
			// The provider item already says so, in the error style.
			return "", kit.ToneMuted
		case in.Key.Empty():
			return t.StatusNoKey, kit.ToneMuted
		}
		return fmt.Sprintf(t.StatusKey, in.Key), kit.ToneMuted
	case config.StatusEffort:
		return fmt.Sprintf(t.StatusEffort, in.Effort), kit.ToneMuted
	case config.StatusPermissions:
		switch {
		case in.Asks == nil:
			return "", kit.ToneMuted
		case len(in.Asks) == 0:
			return t.StatusAsksNone, kit.ToneDanger
		}
		names := make([]string, len(in.Asks))
		for i, e := range in.Asks {
			names[i] = e.String()
		}
		return fmt.Sprintf(t.StatusAsks, strings.Join(names, t.StatusListSep)), kit.ToneMuted
	case config.StatusTheme:
		return shown(t.StatusTheme, in.Theme), kit.ToneMuted
	case config.StatusWorkspace:
		return shown(t.StatusWorkspace, in.Workspace), kit.ToneMuted
	case config.StatusBranch:
		return shown(t.StatusBranch, in.Branch), kit.ToneMuted
	case config.StatusContext:
		return fmt.Sprintf(t.StatusContext, int(in.Context*kit.Percent)), kit.ToneStrong
	case config.StatusCost:
		return in.Cost.String(), kit.ToneMuted
	case config.StatusTokens:
		return fmt.Sprintf(t.StatusTokens, kit.Count(in.Usage.Total())), kit.ToneMuted
	case config.StatusQueue:
		return counted(t.StatusQueue, len(m.queue.items)), kit.TonePrimary
	case config.StatusSwarms:
		swarms, _, _ := m.running()
		return counted(t.StatusSwarms, swarms), kit.TonePrimary
	case config.StatusAgents:
		_, agents, _ := m.running()
		return counted(t.StatusAgents, agents), kit.TonePrimary
	case config.StatusCommands:
		_, _, cmds := m.running()
		return counted(t.StatusCommands, cmds), kit.TonePrimary
	default:
		return "", kit.ToneMuted
	}
}

// running counts what runs: from the dock, which follows it live, or
// from the info without one.
func (m *Model) running() (swarms, agents, cmds int) {
	if m.opts.Dock != nil {
		return m.dockCounts()
	}
	return m.info.Swarms, m.info.Agents, m.info.Commands
}

// backendItem names the provider only when something is wrong: "no
// key" in the error style while the API should answer but cannot, and
// the MOCK marker, in the same style, while the scripted mock answers.
// The API answering normally needs no word.
func (m *Model) backendItem() (string, kit.Tone) {
	t := m.opts.Text
	switch m.info.Backend {
	case BackendAPI:
		if m.info.NoKey {
			return t.StatusNoKey, kit.ToneDanger
		}
		return "", kit.ToneMuted
	case BackendMock:
		return t.StatusMock, kit.ToneDanger
	default:
		return "", kit.ToneMuted
	}
}

// shown formats value, or hides the item when there is none.
func shown(format, value string) string {
	if value == "" {
		return ""
	}
	return fmt.Sprintf(format, value)
}

// counted formats n, or hides the item when there is nothing to count.
func counted(format string, n int) string {
	if n <= 0 {
		return ""
	}
	return fmt.Sprintf(format, n)
}
