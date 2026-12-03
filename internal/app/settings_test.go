package app

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

func TestSettingsHost(t *testing.T) {
	file := config.File{Path: filepath.Join(t.TempDir(), settingsFile)}
	h := &settingsHost{file: file, sources: []config.Source{file}, models: []domain.Model{{ID: "a"}, {ID: "b"}}}
	for key, raw := range map[string]string{"ui.fps": "60", "ui.animations": "false", "tools.shell_timeout": "3m", "model.effort": "high"} {
		if err := h.Set(key, raw); err != nil {
			t.Fatalf("%s: %v", key, err)
		}
		if got, err := h.Value(key); err != nil || got != raw {
			t.Errorf("%s = %q, %v; want %q", key, got, err, raw)
		}
	}
	if err := h.Set("ui.fps", "fast"); err == nil {
		t.Fatal("a value the config rejects is not saved")
	}
	if got, _ := h.Value("ui.fps"); got != "60" {
		t.Fatalf("a rejected value leaves the file: %q", got)
	}
	if !slices.Equal(h.Choices(modelKey), []string{"a", "b"}) || len(h.Choices(effortKey)) != len(domain.Efforts()) || h.Choices("ui.fps") != nil {
		t.Fatal("choices")
	}
}
