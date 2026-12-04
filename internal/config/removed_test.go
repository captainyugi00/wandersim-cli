package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
