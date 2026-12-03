package commands

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/testutil/golden"
)

// prefs is a ConfigHost over a map; "ui.fps" refuses anything but digits.
type prefs map[string]string

func (p prefs) Value(key string) (string, error) { return p[key], nil }

func (p prefs) Choices(key string) []string {
	if key == "model.effort" {
		return []string{"low", "medium", "high", "max"}
	}
	return nil
}

func (p prefs) Set(key, raw string) error {
	if key == "ui.fps" && strings.Trim(raw, "0123456789") != "" {
		return errors.New("ui.fps must be a whole number")
	}
	p[key] = raw
	return nil
}

func (p prefs) Path() string { return "~/.wandersim/config.json" }

var testSettings = []Setting{
	{Key: "ui.animations", Kind: SettingToggle, Label: "animations", Description: "spinners and motion"},
	{Key: "ui.fps", Kind: SettingValue, Label: "frames per second", Description: "redraws per second"},
	{Key: "model.effort", Kind: SettingChoice, Label: "default effort", Description: "effort new sessions start with"},
	{Key: "model.default", Kind: SettingChoice, Label: "default model", Description: "the model new sessions start with"},
}

func configSet(t *testing.T, p prefs) *Set {
	t.Helper()
	cat, err := LoadCatalogue(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	s, err := NewSet(subset(cat, ConfigName), Config(p, testSettings, Panel{Width: 48}))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func openConfig(t *testing.T, p prefs, line string) *configView {
	t.Helper()
	o, ok := mustRun(t, configSet(t, p), line).(Open)
	if !ok {
		t.Fatalf("%s opens the form", line)
	}
	return o.View.(*configView)
}

func nav(v View, ns ...Nav) {
	for _, n := range ns {
		v.Nav(context.Background(), n)
	}
}

func TestConfigForm(t *testing.T) {
	p := prefs{"ui.animations": "true", "ui.fps": "30", "model.effort": "medium"}
	v := openConfig(t, p, "/config")
	golden.Assert(t, "config_form", render(t, v))

	nav(v, NavSelect)
	if p["ui.animations"] != "false" || !strings.Contains(render(t, v), "saved ui.animations = false") {
		t.Fatalf("enter flips a toggle and saves: %v\n%s", p, render(t, v))
	}
	nav(v, NavDown, NavSelect)
	v.Type("x")
	nav(v, NavErase, NavErase, NavErase)
	v.Type("60")
	golden.Assert(t, "config_editing", render(t, v))
	nav(v, NavSelect)
	if p["ui.fps"] != "60" {
		t.Fatalf("enter saves the typed value: %v", p)
	}
	nav(v, NavSelect)
	v.Type("fast")
	nav(v, NavSelect)
	if p["ui.fps"] != "60" || !strings.Contains(render(t, v), "whole number") {
		t.Fatalf("a rejected value is shown and not saved:\n%s", render(t, v))
	}
	nav(v, NavSelect)
	v.Type("1")
	nav(v, NavCancel)
	if v.editing != nil || p["ui.fps"] != "60" {
		t.Fatal("esc abandons an edit without closing")
	}
	nav(v, NavDown, NavSelect, NavSelect, NavSelect)
	if p["model.effort"] != "low" {
		t.Fatalf("enter cycles choices and wraps: %v", p)
	}
	nav(v, NavDown, NavSelect)
	if _, ok := p["model.default"]; ok {
		t.Fatal("a choice with no choices does nothing")
	}
	if _, done := v.Nav(context.Background(), NavCancel); !done {
		t.Fatal("esc closes the form")
	}
}

func TestConfigDirect(t *testing.T) {
	p := prefs{}
	s := configSet(t, p)
	if n, ok := mustRun(t, s, "/config ui.fps 45").(Notice); !ok || n.Tone != kit.ToneSuccess || p["ui.fps"] != "45" {
		t.Fatalf("set directly: %+v %v", n, p)
	}
	if n, ok := mustRun(t, s, "/config ui.fps lots").(Notice); !ok || n.Tone != kit.ToneDanger {
		t.Fatalf("rejected: %+v", n)
	}
	if v := openConfig(t, p, "/config model.effort"); v.selected().Key != "model.effort" {
		t.Fatal("a key alone opens the form there")
	}
	if n, ok := mustRun(t, s, "/config ui.nope").(Notice); !ok || n.Tone != kit.ToneDanger {
		t.Fatal("unknown keys are named")
	}
}

func TestShippedSettings(t *testing.T) {
	settings, err := LoadSettings(assets.FS())
	if err != nil || len(settings) == 0 {
		t.Fatalf("%v %v", settings, err)
	}
}
