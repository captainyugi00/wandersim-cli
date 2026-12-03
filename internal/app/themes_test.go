package app

import (
	"path/filepath"
	"testing"

	"github.com/captainyugi00/wandersim-cli/internal/config"
)

func TestThemesPersist(t *testing.T) {
	file := config.File{Path: filepath.Join(t.TempDir(), settingsFile)}
	th, err := newThemes(config.Defaults(), file)
	if err != nil {
		t.Fatal(err)
	}
	if len(th.Themes()) < 3 {
		t.Fatalf("themes %+v", th.Themes())
	}
	if err := th.SetTheme("forest"); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(file)
	if err != nil || cfg.UI.Theme != "forest" || th.Theme() != "forest" {
		t.Fatalf("saved %q, err %v", cfg.UI.Theme, err)
	}
	if err := th.SetTheme("neon"); err == nil {
		t.Fatal("unknown themes are refused")
	}
	if _, err := th.Kit("neon"); err == nil {
		t.Fatal("no kit for an unknown theme")
	}
}
