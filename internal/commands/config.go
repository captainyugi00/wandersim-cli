package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"slices"
	"strings"

	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/enum"
)

// ConfigName is the /config command's name.
const ConfigName Name = "config"

// SettingsFile is the embedded list of settings /config shows.
const SettingsFile = "settings.json"

// SettingKind is how /config edits a setting.
type SettingKind uint8

// Setting kinds.
const (
	// SettingToggle flips between true and false.
	SettingToggle SettingKind = iota
	// SettingChoice cycles through the host's choices.
	SettingChoice
	// SettingValue is typed in.
	SettingValue
)

var settingKinds = enum.New[SettingKind]("setting kind", "toggle", "choice", "value")

func (k SettingKind) String() string                { return settingKinds.Name(k) }
func (k *SettingKind) UnmarshalText(b []byte) error { return settingKinds.Unmarshal(k, b) }

// Setting is one row of /config.
type Setting struct {
	Key         string      `json:"key"`
	Kind        SettingKind `json:"kind"`
	Label       string      `json:"label"`
	Description string      `json:"description"`
}

// section is the setting's first key segment, which groups rows.
func (s Setting) section() string {
	sec, _, _ := strings.Cut(s.Key, ".")
	return sec
}

// LoadSettings reads the settings /config shows, in order.
func LoadSettings(fsys fs.FS) ([]Setting, error) {
	raw, err := fs.ReadFile(fsys, SettingsFile)
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var out []Setting
	if err := dec.Decode(&out); err != nil {
		return nil, fmt.Errorf("commands: %s: %w", SettingsFile, err)
	}
	for _, s := range out {
		if s.Key == "" || s.Label == "" {
			return nil, fmt.Errorf("commands: %s: every setting needs a key and a label", SettingsFile)
		}
	}
	return out, nil
}

// ConfigHost reads and writes the user's settings file.
type ConfigHost interface {
	// Value is the setting's effective value as text.
	Value(key string) (string, error)
	// Choices are the values a choice setting cycles through.
	Choices(key string) []string
	// Set parses raw for key, validates the whole configuration and
	// saves it.
	Set(key, raw string) error
	// Path is the settings file.
	Path() string
}

// Config opens a form of the settings, or sets one directly with
// "/config <key> <value>".
func Config(host ConfigHost, settings []Setting, p Panel) Command {
	return Func{N: ConfigName, F: func(_ context.Context, spec Spec, inv Invocation) Outcome {
		key, raw := inv.Arg(spec, "key"), inv.Arg(spec, "value")
		if key != "" && raw != "" {
			if err := host.Set(key, raw); err != nil {
				return Notice{Text: err.Error(), Tone: kit.ToneDanger}
			}
			return Notice{Text: spec.Msg("saved", key, raw, host.Path()), Tone: kit.ToneSuccess}
		}
		v := &configView{host: host, spec: spec, panel: p, settings: settings}
		v.list.n = len(settings)
		if key != "" {
			i := slices.IndexFunc(settings, func(s Setting) bool { return s.Key == key })
			if i < 0 {
				return Notice{Text: spec.Msg("unknown", key), Tone: kit.ToneDanger}
			}
			v.list.sel = i
		}
		return Open{View: v}
	}}
}

type configView struct {
	host     ConfigHost
	spec     Spec
	panel    Panel
	settings []Setting
	list     list
	// editing holds the typed value while a value row is being edited.
	editing *string
	status  string
	tone    kit.Tone
}

func (v *configView) selected() Setting { return v.settings[v.list.sel] }

func (v *configView) Type(s string) {
	if v.editing != nil {
		*v.editing += s
	}
}

func (v *configView) Nav(_ context.Context, n Nav) (Outcome, bool) {
	if v.editing != nil {
		return v.navEditing(n)
	}
	switch n {
	case NavCancel:
		return None{}, true
	case NavSelect:
		v.activate()
	case NavUp, NavDown:
		v.list.move(n)
		v.status = ""
	case NavErase:
	}
	return nil, false
}

func (v *configView) navEditing(n Nav) (Outcome, bool) {
	switch n {
	case NavCancel:
		v.editing = nil
	case NavSelect:
		raw := strings.TrimSpace(*v.editing)
		v.editing = nil
		v.save(raw)
	case NavErase:
		if r := []rune(*v.editing); len(r) > 0 {
			*v.editing = string(r[:len(r)-1])
		}
	case NavUp, NavDown:
	}
	return nil, false
}

// activate edits the selected setting the way its kind is edited.
func (v *configView) activate() {
	s := v.selected()
	cur, err := v.host.Value(s.Key)
	if err != nil {
		v.status, v.tone = err.Error(), kit.ToneDanger
		return
	}
	switch s.Kind {
	case SettingToggle:
		v.save(fmt.Sprint(cur != "true"))
	case SettingChoice:
		choices := v.host.Choices(s.Key)
		if len(choices) == 0 {
			return
		}
		next := (slices.Index(choices, cur) + 1) % len(choices)
		v.save(choices[next])
	case SettingValue:
		v.editing = &cur
	}
}

func (v *configView) save(raw string) {
	key := v.selected().Key
	if err := v.host.Set(key, raw); err != nil {
		v.status, v.tone = err.Error(), kit.ToneDanger
		return
	}
	v.status, v.tone = v.spec.Msg("saved", key, raw, v.host.Path()), kit.ToneSuccess
}

func (v *configView) Lines(k *kit.Kit, width int) []string {
	w := min(width, v.panel.Width)
	labelWidth := 0
	for _, s := range v.settings {
		labelWidth = max(labelWidth, kit.Width(s.Label))
	}
	out := []string{panelHead(k, v.spec, width)}
	section := ""
	for i, s := range v.settings {
		if sec := s.section(); sec != section {
			section = sec
			out = append(out, k.Paint(kit.ToneMuted, "  "+k.Glyphs().Section+" "+sec))
		}
		label := s.Label + strings.Repeat(" ", labelWidth-kit.Width(s.Label))
		out = append(out, k.Truncate(k.Row(label+"  "+v.shown(k, s, i == v.list.sel), i == v.list.sel, w), width))
	}
	foot := k.Paint(kit.ToneMuted, "  "+v.selected().Description)
	if v.status != "" {
		foot = k.Paint(v.tone, "  "+v.status)
	}
	return append(out, k.Truncate(foot, width))
}

// shown is the value a row displays: the edit buffer while editing.
func (v *configView) shown(k *kit.Kit, s Setting, selected bool) string {
	if selected && v.editing != nil {
		return *v.editing + k.Glyphs().Caret
	}
	cur, err := v.host.Value(s.Key)
	switch {
	case err != nil:
		return k.Glyphs().Cross
	case s.Kind == SettingToggle && cur == "true":
		return v.spec.Msg("on")
	case s.Kind == SettingToggle:
		return v.spec.Msg("off")
	case cur == "":
		return v.spec.Msg("unset")
	}
	return cur
}
