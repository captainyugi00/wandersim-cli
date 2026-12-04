package commands

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/config"
)

// StatusName is the /status command's name.
const StatusName Name = "status"

// StatusHost lists the effective configuration.
type StatusHost interface {
	Settings() []config.Traced
}

// GateHost is a StatusHost that also reports the account gate, whose
// limit adapts to the upstream's load: /status shows it live above the
// settings.
type GateHost interface {
	Gate() GateState
}

// GateState is the account gate at one moment.
type GateState struct {
	// Limit is the current limit, Max the one it grows back to.
	Limit, Max int
	// InFlight hold a slot; Waiting queue for one.
	InFlight, Waiting int
}

// Status opens a read-only list of every effective setting, with its
// value and the layer it came from. Typing filters by key.
func Status(host StatusHost, secrets Secrets, p Panel) Command {
	return Func{N: StatusName, F: func(_ context.Context, spec Spec, _ Invocation) Outcome {
		v := &statusView{spec: spec, panel: p, all: host.Settings(), secrets: secrets}
		v.gate, _ = host.(GateHost)
		v.refilter()
		return Open{View: v}
	}}
}

type statusView struct {
	spec    Spec
	panel   Panel
	secrets Secrets
	all     []config.Traced
	// gate, when the host reports it, is shown live above the list.
	gate GateHost
	// shown are the settings the filter keeps, as indexes into all.
	shown []int
	list
}

// statusChrome is the rows around the list: the title and the footer.
const statusChrome = 2

// Resize implements Sizer.
func (v *statusView) Resize(_, height int) {
	chrome := statusChrome
	if v.gate != nil {
		chrome++
	}
	v.Rows = max(1, height-chrome)
}

func (v *statusView) refilter() {
	v.shown = v.shown[:0]
	for i, s := range v.all {
		if v.filter == "" || strings.Contains(s.Key, strings.ToLower(v.filter)) {
			v.shown = append(v.shown, i)
		}
	}
	v.N = len(v.shown)
	v.Clamp()
}

func (v *statusView) Type(text string) {
	v.typed(text)
	v.refilter()
}

func (v *statusView) Nav(_ context.Context, n Nav) (Outcome, bool) {
	switch n {
	case NavCancel:
		return None{}, true
	case NavUp, NavDown:
		v.move(n)
	case NavErase:
		v.erase()
		v.refilter()
	case NavSelect:
	}
	return nil, false
}

// value is how a setting's value shows: strings without quotes, and
// secrets hidden.
func (v *statusView) value(s config.Traced) string {
	if v.secrets.Hides(s.Key) {
		return v.spec.Msg("hidden")
	}
	var str string
	if json.Unmarshal([]byte(s.Value), &str) == nil {
		if str == "" {
			return v.spec.Msg("empty")
		}
		return str
	}
	return s.Value
}

func (v *statusView) Lines(k *kit.Kit, width int) []string {
	w := min(width, v.panel.Width)
	head := panelHead(k, v.spec, width)
	if v.filter != "" {
		head = k.Truncate(head+" "+k.Paint(kit.ToneText, v.filter+k.Glyphs().Caret), width)
	}
	out := []string{head}
	if v.gate != nil {
		g := v.gate.Gate()
		out = append(out, k.Truncate(k.Paint(kit.ToneMuted, "  "+v.spec.Msg("gate", g.InFlight, g.Limit, g.Max, g.Waiting)), width))
	}
	if v.N == 0 {
		return append(out, k.Paint(kit.ToneMuted, "  "+v.spec.Msg("none")))
	}
	first, last := v.window()
	keyWidth, originWidth := 0, 0
	for _, i := range v.shown[first:last] {
		keyWidth = max(keyWidth, kit.Width(v.all[i].Key))
		originWidth = max(originWidth, kit.Width(v.all[i].Origin.String()))
	}
	// The key column gives way to the value on narrow panels.
	rowRoom := w - kit.Width(k.Glyphs().Select) - 1
	keyWidth = min(keyWidth, max(0, rowRoom/2))
	for _, i := range v.shown[first:last] {
		s := v.all[i]
		valueRoom := max(0, rowRoom-keyWidth-originWidth-2*len(statusGap))
		val := k.Truncate(v.value(s), valueRoom)
		text := pad(k.Truncate(s.Key, keyWidth), keyWidth) + statusGap + pad(val, valueRoom) + statusGap + s.Origin.String()
		out = append(out, k.Truncate(k.Row(text, i == v.shown[v.Sel], w), width))
	}
	return append(out, k.Truncate(k.Paint(kit.ToneMuted, "  "+v.foot()), width))
}

// statusGap separates the columns.
const statusGap = "  "

// foot names the selected setting and where it came from.
func (v *statusView) foot() string {
	s := v.all[v.shown[v.Sel]]
	at := v.spec.Msg("position", v.Sel+1, v.N)
	if s.From != "" {
		return v.spec.Msg("from_file", s.Key, s.Origin, s.From) + "  " + at
	}
	return v.spec.Msg("from", s.Key, s.Origin) + "  " + at
}
