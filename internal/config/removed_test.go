package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

func TestRemovedSettingIgnoredWithWarning(t *testing.T) {
	old := Bytes{Label: "old.json", Data: []byte(`{"ui":{"theme":"forest","splash_duration":"1.2s"}}`)}
	c, warns, err := LoadWarn(old)
	if err != nil {
		t.Fatalf("a removed setting must not fail the load: %v", err)
	}
	if c.UI.Theme != "forest" {
		t.Fatalf("theme = %q: the rest of the file must still apply", c.UI.Theme)
	}
	if len(warns) != 1 || warns[0].Key != "ui.splash_duration" || warns[0].Source != "old.json" {
		t.Fatalf("warnings = %+v, want one for ui.splash_duration from old.json", warns)
	}
	line := warns[0].String()
	if strings.Contains(line, "\n") || !strings.Contains(line, "ui.splash_duration") || !strings.Contains(line, "old.json") {
		t.Fatalf("warning %q must be one line naming the file and the setting", line)
	}
	if _, err := Load(old); err != nil {
		t.Fatalf("Load: %v", err)
	}
}

// TestIntentThresholdRemoved: swarm.intent_threshold, from before the
// model started swarms itself, loads with a warning and is ignored.
func TestIntentThresholdRemoved(t *testing.T) {
	old := Bytes{Label: "settings.json", Data: []byte(`{"swarm":{"intent_threshold":0.3,"max_runs":2}}`)}
	c, warns, err := LoadWarn(old)
	if err != nil {
		t.Fatalf("a removed setting must not fail the load: %v", err)
	}
	if c.Swarm.MaxRuns != 2 {
		t.Fatal("the rest of the swarm section must still apply")
	}
	if len(warns) != 1 || warns[0].Key != "swarm.intent_threshold" || !strings.Contains(warns[0].String(), "swarm and agent tools") {
		t.Fatalf("warnings = %+v", warns)
	}
	env := Env{Environ: func() []string { return []string{"WANDERSIM_SWARM__INTENT_THRESHOLD=0.3"} }}
	if _, warns, err := LoadWarn(env); err != nil || len(warns) != 1 {
		t.Fatalf("the environment variable warns too: %v %+v", err, warns)
	}
}

func TestRemovedSettingStillRejectsUnknown(t *testing.T) {
	cases := map[string]string{
		"typo beside a removed key": `{"ui":{"splash_duration":"1s","theem":"forest"}}`,
		"removed name elsewhere":    `{"runtime":{"splash_duration":"1s"}}`,
	}
	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			if _, _, err := LoadWarn(Bytes{Label: "x", Data: []byte(raw)}); err == nil {
				t.Fatal("unknown settings must still fail")
			}
		})
	}
}

func TestRemovedSettingsAreGone(t *testing.T) {
	if len(removedSettings) == 0 {
		t.Skip("no removed settings")
	}
	for _, r := range removedSettings {
		if r.why == "" {
			t.Errorf("%s: removed.json must say what became of it", r.key)
		}
		if _, err := Lookup(Defaults(), r.key); !errors.Is(err, ErrNoSetting) {
			t.Errorf("%s is listed as removed but still a setting", r.key)
		}
	}
}

func TestPatchDropsRemovedSettings(t *testing.T) {
	f := File{Path: filepath.Join(t.TempDir(), "config.json")}
	if err := os.WriteFile(f.Path, []byte(`{"ui":{"splash_duration":"1s"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := f.Patch("ui.theme", "forest"); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(f.Path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "splash_duration") {
		t.Fatalf("rewritten settings still set a removed key:\n%s", raw)
	}
	_, warns, err := LoadWarn(f)
	if err != nil || len(warns) != 0 {
		t.Fatalf("LoadWarn = %v, %v", warns, err)
	}
}

// TestProviderAutoRejected loads an older config that still picks the
// removed auto provider, from a file and from the environment: it must
// fail, naming the setting and both valid values, never fall back to the
// mock.
func TestProviderAutoRejected(t *testing.T) {
	sources := map[string]Source{
		"file": Bytes{Label: "settings.json", Data: []byte(`{"api":{"provider":"auto"}}`)},
		"env":  Env{Environ: func() []string { return []string{"WANDERSIM_API__PROVIDER=auto"} }},
	}
	for name, src := range sources {
		t.Run(name, func(t *testing.T) {
			_, _, err := LoadWarn(src)
			var removed *RemovedValueError
			if !errors.As(err, &removed) || removed.Key != "api.provider" || removed.Value != "auto" {
				t.Fatalf("err = %v, want a removed value error for api.provider", err)
			}
			msg := err.Error()
			for _, want := range []string{"api.provider", `"auto"`, "wandersim", "mock", src.Name()} {
				if !strings.Contains(msg, want) {
					t.Errorf("error %q lacks %q", msg, want)
				}
			}
		})
	}
	if c, err := Load(Bytes{Label: "x", Data: []byte(`{"api":{"provider":"mock"}}`)}); err != nil || c.API.Provider != domain.ProviderMock {
		t.Fatalf("mock stays valid: %v %v", c.API.Provider, err)
	}
	if Defaults().API.Provider != domain.ProviderWandersim {
		t.Fatal("the default provider is wandersim")
	}
}

// TestRemovedValuesAreInvalid checks every removed value says what to
// use instead and is refused by the setting itself, so the list cannot
// shadow a value that still works.
func TestRemovedValuesAreInvalid(t *testing.T) {
	for _, r := range removedValues {
		if r.why == "" {
			t.Errorf("%s %q: removed_values.json must say what to use instead", r.key, r.value)
		}
		raw := map[string]any{}
		if err := setPath(raw, r.path, json.RawMessage(strconv.Quote(r.value)), false); err != nil {
			t.Fatal(err)
		}
		b, err := json.Marshal(raw)
		if err != nil {
			t.Fatal(err)
		}
		c := Defaults()
		if decodeStrict(b, &c) == nil && c.Validate() == nil {
			t.Errorf("%s %q is listed as removed but still valid", r.key, r.value)
		}
	}
}
