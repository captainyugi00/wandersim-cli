package config

import (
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
