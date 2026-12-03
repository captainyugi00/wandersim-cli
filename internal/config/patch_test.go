package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPatch(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "config.json")
	f := File{Path: path}
	if err := f.Patch("ui.theme", "forest"); err != nil {
		t.Fatal(err)
	}
	if err := f.Patch("ui.fps", 30); err != nil {
		t.Fatal(err)
	}
	if err := f.Patch("ui.theme", "ember"); err != nil {
		t.Fatal(err)
	}
	c, err := Load(f)
	if err != nil {
		t.Fatal(err)
	}
	if c.UI.Theme != "ember" || c.UI.FPS != 30 {
		t.Fatalf("theme %q fps %d", c.UI.Theme, c.UI.FPS)
	}

	before, _ := os.ReadFile(path)
	for _, bad := range []struct {
		key string
		val any
	}{
		{"ui.fps", -1},         // fails validation
		{"ui.no_such_key", 1},  // unknown field
		{"ui.theme.deeper", 1}, // a value is not an object
	} {
		if err := f.Patch(bad.key, bad.val); err == nil {
			t.Errorf("%s=%v must be refused", bad.key, bad.val)
		}
	}
	after, _ := os.ReadFile(path)
	if string(before) != string(after) {
		t.Fatal("a refused patch must not touch the file")
	}
	entries, _ := os.ReadDir(filepath.Dir(path))
	for _, e := range entries {
		if strings.Contains(e.Name(), ".json.") {
			t.Fatalf("temp file left behind: %s", e.Name())
		}
	}
}

func TestLookup(t *testing.T) {
	c := Defaults()
	tests := map[string]string{"ui.fps": "30", "ui.animations": "true", "model.effort": `"medium"`, "runtime.memory_budget": `"256MiB"`}
	for key, want := range tests {
		got, err := Lookup(c, key)
		if err != nil || string(got) != want {
			t.Errorf("%s = %s, %v; want %s", key, got, err, want)
		}
	}
	for _, key := range []string{"ui.nope", "ui.fps.deeper", ""} {
		if _, err := Lookup(c, key); !errors.Is(err, ErrNoSetting) {
			t.Errorf("%q: %v", key, err)
		}
	}
}
